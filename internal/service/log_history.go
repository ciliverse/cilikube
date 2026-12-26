package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ciliverse/cilikube/configs"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	DefaultHistoryLimit = 200
	logHistoryLimit     = 500
	logResponseBytes    = 4 << 20
	logLineBytes        = 8192
)

type HistoryRequest struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Pod       string    `json:"pod"`
	PodUID    string    `json:"podUid,omitempty"`
	Container string    `json:"container"`
	App       string    `json:"app"`
	Contains  string    `json:"contains"`
	Limit     int       `json:"limit"`
}

type HistoryLine struct {
	At        time.Time `json:"at"`
	Pod       string    `json:"pod,omitempty"`
	Container string    `json:"container,omitempty"`
	App       string    `json:"app,omitempty"`
	Text      string    `json:"text"`
	Shortened bool      `json:"shortened,omitempty"`
	TraceID   string    `json:"traceId,omitempty"`
	TraceLink string    `json:"traceLink,omitempty"`
}

type HistoryResult struct {
	ClusterID   string        `json:"clusterId"`
	Namespace   string        `json:"namespace"`
	PodUID      string        `json:"podUid,omitempty"`
	CollectedAt time.Time     `json:"collectedAt"`
	Start       time.Time     `json:"start"`
	End         time.Time     `json:"end"`
	State       string        `json:"state"`
	Limited     bool          `json:"limited"`
	Lines       []HistoryLine `json:"lines"`
}

type LogHistory struct {
	sources       map[string]configs.LokiSource
	tokens        map[string]string
	invalidTokens bool
	client        *http.Client
}

func NewLogHistory(sources map[string]configs.LokiSource, rawTokens string) *LogHistory {
	svc := &LogHistory{sources: sources, client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if rawTokens != "" && (json.Unmarshal([]byte(rawTokens), &svc.tokens) != nil || svc.tokens == nil) {
		svc.invalidTokens = true
	}
	return svc
}

func (q HistoryRequest) Valid(now time.Time) bool {
	return q.Start.Unix() > 0 && q.End.After(q.Start) && q.End.Sub(q.Start) <= 24*time.Hour && !q.End.After(now.Add(time.Minute)) &&
		q.Limit > 0 && q.Limit <= logHistoryLimit && len(q.Contains) <= 256 && utf8.ValidString(q.Contains) && !strings.ContainsAny(q.Contains, "\r\n\x00") &&
		(q.Pod == "" || len(validation.IsDNS1123Subdomain(q.Pod)) == 0) &&
		(q.PodUID == "" || q.Pod != "" && incidentUID.MatchString(q.PodUID)) &&
		(q.Container == "" || len(validation.IsDNS1123Label(q.Container)) == 0) &&
		(q.App == "" || len(validation.IsValidLabelValue(q.App)) == 0)
}

var incidentUID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
var lokiLabel = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)
var lokiTenant = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,150}$`)
var traceIDPattern = regexp.MustCompile(`(?i)^(?:[0-9a-f]{16}|[0-9a-f]{32})$`)
var traceInLine = regexp.MustCompile(`(?i)(?:^|[\s,{])"?(?:trace_id|traceid)"?\s*[:=]\s*"?([a-f0-9]{32}|[a-f0-9]{16})(?:$|["\s,}])`)
var traceParent = regexp.MustCompile(`(?i)(?:^|[\s,{])"?traceparent"?\s*[:=]\s*"?[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}(?:$|["\s,}])`)

func validTraceID(s string) string {
	if !traceIDPattern.MatchString(s) || strings.Trim(s, "0") == "" {
		return ""
	}
	return strings.ToLower(s)
}

func logTrace(text string, metadata, stream map[string]string) string {
	for _, m := range []map[string]string{metadata, stream} {
		for _, k := range []string{"trace_id", "traceId", "traceID"} {
			if id := validTraceID(m[k]); id != "" {
				return id
			}
		}
	}
	for _, pattern := range []*regexp.Regexp{traceInLine, traceParent} {
		if m := pattern.FindStringSubmatch(text); len(m) > 1 {
			return validTraceID(m[1])
		}
	}
	return ""
}

// A trace can contribute only a hexadecimal identifier. The destination is
// configured by the operator, never taken from a log line or request parameter.
func traceLink(template, id string) string {
	if validTraceID(id) == "" || strings.Count(template, "{traceId}") != 1 || len(template) > 1024 || strings.ContainsAny(template, "\\\r\n\t ") {
		return ""
	}
	link := strings.Replace(template, "{traceId}", id, 1)
	u := integrationEndpoint(link)
	if u == nil || u.Scheme != "https" || !strings.HasPrefix(template, "https://"+u.Host+"/") {
		return ""
	}
	return link
}

func lokiURL(raw string) *url.URL {
	u := integrationEndpoint(raw)
	if u == nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return nil
	}
	u.Host = strings.ToLower(u.Host)
	if u.Port() == "443" && u.Scheme == "https" || u.Port() == "80" && u.Scheme == "http" {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	return u.JoinPath("loki/api/v1/query_range")
}

func lokiLabels(cfg configs.LokiSource) ([4]string, bool) {
	labels := [4]string{cfg.NamespaceLabel, cfg.PodLabel, cfg.ContainerLabel, cfg.AppLabel}
	seen := map[string]bool{}
	for i, def := range []string{"namespace", "pod", "container", "app"} {
		if labels[i] == "" {
			labels[i] = def
		}
		key := labels[i]
		if seen[key] || !lokiLabel.MatchString(key) || strings.HasPrefix(key, "__") {
			return labels, false
		}
		seen[key] = true
	}
	if key := cfg.PodUIDLabel; key != "" {
		if seen[key] || !lokiLabel.MatchString(key) || strings.HasPrefix(key, "__") {
			return labels, false
		}
		seen[key] = true
	}
	if cfg.ClusterLabel != "" || cfg.ClusterValue != "" {
		if !lokiLabel.MatchString(cfg.ClusterLabel) || seen[cfg.ClusterLabel] || strings.HasPrefix(cfg.ClusterLabel, "__") || cfg.ClusterValue == "" || len(cfg.ClusterValue) > 253 || strings.ContainsAny(cfg.ClusterValue, "\r\n\x00") {
			return labels, false
		}
	}
	return labels, true
}

func (s *LogHistory) isolated(id string, cfg configs.LokiSource, endpoint *url.URL) bool {
	for other, source := range s.sources {
		if other == id {
			continue
		}
		next := lokiURL(source.URL)
		if next == nil || next.String() != endpoint.String() {
			continue
		}
		if cfg.Tenant != "" && source.Tenant != "" && cfg.Tenant != source.Tenant {
			continue
		}
		if cfg.ClusterLabel != "" && cfg.ClusterLabel == source.ClusterLabel && cfg.ClusterValue != "" && source.ClusterValue != "" && cfg.ClusterValue != source.ClusterValue {
			continue
		}
		return false
	}
	return true
}

func logSelector(cfg configs.LokiSource, labels [4]string, ns string, q HistoryRequest) string {
	match := []string{}
	for i, value := range []string{ns, q.Pod, q.Container, q.App} {
		if value != "" {
			match = append(match, labels[i]+"="+strconv.Quote(value))
		}
	}
	if q.PodUID != "" {
		match = append(match, cfg.PodUIDLabel+"="+strconv.Quote(q.PodUID))
	}
	if cfg.ClusterLabel != "" {
		match = append(match, cfg.ClusterLabel+"="+strconv.Quote(cfg.ClusterValue))
	}
	selector := "{" + strings.Join(match, ",") + "}"
	if q.Contains != "" {
		selector += " |= " + strconv.Quote(q.Contains)
	}
	return selector
}

var ErrHistoryQuery = errors.New("invalid historical log scope, filters or time range")

func (s *LogHistory) Read(ctx context.Context, id, ns string, q HistoryRequest) (HistoryResult, error) {
	now := time.Now().UTC()
	if q.Limit == 0 {
		q.Limit = DefaultHistoryLimit
	}
	out := HistoryResult{ClusterID: id, Namespace: ns, PodUID: q.PodUID, CollectedAt: now, Start: q.Start.UTC(), End: q.End.UTC(), State: "unconfigured", Lines: []HistoryLine{}}
	if id == "" || len(validation.IsDNS1123Label(ns)) > 0 || !q.Valid(now) {
		return out, ErrHistoryQuery
	}
	if s == nil {
		return out, nil
	}
	cfg, ok := s.sources[id]
	if !ok || cfg.URL == "" {
		return out, nil
	}
	labels, valid := lokiLabels(cfg)
	endpoint := lokiURL(cfg.URL)
	token, withToken := s.tokens[id]
	out.State = "invalid"
	if !valid || endpoint == nil || !s.isolated(id, cfg, endpoint) || s.invalidTokens ||
		(cfg.Tenant != "" && (!lokiTenant.MatchString(cfg.Tenant) || cfg.Tenant == "." || cfg.Tenant == "..")) ||
		(withToken && (endpoint.Scheme != "https" || token == "" || !validIntegrationToken(token))) ||
		(cfg.TraceURL != "" && traceLink(cfg.TraceURL, "0123456789abcdef") == "") {
		return out, nil
	}
	// An incident tied to an exact instance must never degrade silently
	// into a name-only query, including after a label migration.
	if q.PodUID != "" && cfg.PodUIDLabel == "" {
		out.State = "identityUnavailable"
		return out, nil
	}
	params := url.Values{}
	params.Set("query", logSelector(cfg, labels, ns, q))
	params.Set("start", strconv.FormatInt(q.Start.UnixNano(), 10))
	params.Set("end", strconv.FormatInt(q.End.UnixNano(), 10))
	params.Set("limit", strconv.Itoa(q.Limit))
	params.Set("direction", "backward")
	endpoint.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return out, nil
	}
	req.Header.Set("Accept", "application/json")
	if cfg.Tenant != "" {
		req.Header.Set("X-Scope-OrgID", cfg.Tenant)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := s.client.Do(req)
	if err != nil {
		out.State = "unavailable"
		return out, nil
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 401, 403:
		out.State = "forbidden"
		return out, nil
	case 429:
		out.State = "throttled"
		return out, nil
	case http.StatusOK:
	default:
		out.State = "unavailable"
		return out, nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, logResponseBytes+1))
	if err != nil {
		out.State = "unavailable"
		return out, nil
	}
	if len(raw) > logResponseBytes {
		out.State = "tooLarge"
		return out, nil
	}
	out.decode(raw, cfg, labels, q)
	return out, nil
}

// The tenant and namespace selector are access boundaries. Reject the entire
// response on a mismatch, even if prior streams were valid. Limit both the
// upstream response and individual lines before returning data to the client.
func (out *HistoryResult) decode(raw []byte, cfg configs.LokiSource, labels [4]string, q HistoryRequest) {
	var resp struct {
		Status string `json:"status"`
		Data   struct {
			Kind   string `json:"resultType"`
			Result []struct {
				Stream map[string]string   `json:"stream"`
				Values [][]json.RawMessage `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &resp) != nil || resp.Status != "success" || resp.Data.Kind != "streams" || resp.Data.Result == nil {
		return
	}
	lines := make([]HistoryLine, 0, q.Limit)
	for _, stream := range resp.Data.Result {
		values := stream.Stream
		if values[labels[0]] != out.Namespace || (cfg.ClusterLabel != "" && values[cfg.ClusterLabel] != cfg.ClusterValue) || stream.Values == nil {
			return
		}
		pod, container, app := values[labels[1]], values[labels[2]], values[labels[3]]
		if (q.PodUID != "" && (cfg.PodUIDLabel == "" || values[cfg.PodUIDLabel] != q.PodUID)) ||
			(q.Pod != "" && q.Pod != pod) || (q.Container != "" && q.Container != container) || (q.App != "" && q.App != app) {
			return
		}
		if len(validation.IsDNS1123Subdomain(pod)) > 0 {
			pod = ""
		}
		if len(validation.IsDNS1123Label(container)) > 0 {
			container = ""
		}
		if len(validation.IsValidLabelValue(app)) > 0 {
			app = ""
		}
		for _, pair := range stream.Values {
			var ns, text string
			var metadata map[string]string
			if len(lines) >= q.Limit || (len(pair) != 2 && len(pair) != 3) || json.Unmarshal(pair[0], &ns) != nil ||
				len(pair[1]) == 0 || pair[1][0] != '"' || json.Unmarshal(pair[1], &text) != nil || (len(pair) == 3 && (json.Unmarshal(pair[2], &metadata) != nil || metadata == nil)) {
				return
			}
			nanos, err := strconv.ParseInt(ns, 10, 64)
			if err != nil || nanos < q.Start.UnixNano() || nanos >= q.End.UnixNano() || !strings.Contains(text, q.Contains) {
				return
			}
			trace := logTrace(text, metadata, values)
			shortened := len(text) > logLineBytes
			if shortened {
				// Drop an incomplete final rune without exceeding the byte cap.
				text = strings.ToValidUTF8(text[:logLineBytes], "")
			}
			lines = append(lines, HistoryLine{At: time.Unix(0, nanos).UTC(), Pod: pod, Container: container, App: app, Text: text, Shortened: shortened, TraceID: trace, TraceLink: traceLink(cfg.TraceURL, trace)})
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].At.After(lines[j].At) })
	out.Lines = lines
	out.Limited = len(lines) == q.Limit
	out.State = "ready"
	if len(lines) == 0 {
		out.State = "noData"
	}
}
