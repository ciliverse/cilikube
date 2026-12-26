package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/pkg/k8s"
)

// PrometheusService queries an external Prometheus server via its HTTP API.
// In public showcase mode (no real URL), it serves synthetic PromQL responses.
type PrometheusService struct {
	config *configs.Config
	client *http.Client
}

func NewPrometheusService(config *configs.Config) *PrometheusService {
	timeout := 15 * time.Second
	if cfg := config.PrometheusSnapshot(); cfg.Timeout > 0 {
		timeout = cfg.Timeout
	}
	return &PrometheusService{
		config: config,
		client: &http.Client{Timeout: timeout},
	}
}

// ForCluster binds instant, range, AI and topology queries to one configured
// endpoint. Never reuse the global URL across multiple registered clusters.
func (s *PrometheusService) ForCluster(id string, manager *k8s.ClusterManager) *PrometheusService {
	if s == nil {
		return nil
	}
	var clusters []k8s.ClusterInfoResponse
	if manager != nil {
		clusters = manager.ListClusterInfo()
	}
	return s.scoped(id, clusters)
}

func (s *PrometheusService) scoped(id string, clusters []k8s.ClusterInfoResponse) *PrometheusService {
	cfg := s.config.PrometheusSnapshot()
	registered := false
	for _, cluster := range clusters {
		if id != "" && cluster.ID == id {
			registered = true
			break
		}
	}
	if len(cfg.ClusterURLs) > 0 || len(clusters) != 1 {
		cfg.URL = cfg.ClusterURLs[id]
	}
	if !registered {
		cfg.URL = ""
	}
	cfg.ClusterURLs = nil
	return NewPrometheusService(&configs.Config{Prometheus: cfg})
}

func (s *PrometheusService) Enabled() bool {
	if s.showcasePrometheusActive() {
		return true
	}
	return s.config != nil && s.config.Prometheus.Enabled && s.config.Prometheus.URL != ""
}

func (s *PrometheusService) baseURL() string {
	if s.showcasePrometheusActive() {
		return "showcase://prometheus"
	}
	if s.config == nil {
		return ""
	}
	return s.config.Prometheus.URL
}

// PromQueryResult is a simplified Prometheus API response payload.
type PromQueryResult struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Error  string          `json:"error,omitempty"`
	Type   string          `json:"errorType,omitempty"`
}

// Query executes an instant PromQL query.
func (s *PrometheusService) Query(ctx context.Context, query string, ts *time.Time) (*PromQueryResult, error) {
	if s.showcasePrometheusActive() {
		if query == "" {
			return nil, fmt.Errorf("query is required")
		}
		return showcaseQueryResult(query, ts)
	}
	if !s.Enabled() {
		return nil, fmt.Errorf("prometheus integration is disabled or URL is not configured")
	}
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}

	params := url.Values{}
	params.Set("query", query)
	if ts != nil {
		params.Set("time", strconv.FormatInt(ts.Unix(), 10))
	}
	return s.doGet(ctx, "/api/v1/query", params)
}

// QueryRange executes a range PromQL query.
func (s *PrometheusService) QueryRange(ctx context.Context, query string, start, end time.Time, step string) (*PromQueryResult, error) {
	if s.showcasePrometheusActive() {
		if query == "" {
			return nil, fmt.Errorf("query is required")
		}
		return showcaseQueryRangeResult(query, start, end, step)
	}
	if !s.Enabled() {
		return nil, fmt.Errorf("prometheus integration is disabled or URL is not configured")
	}
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}
	if step == "" {
		step = "60s"
	}

	params := url.Values{}
	params.Set("query", query)
	params.Set("start", strconv.FormatInt(start.Unix(), 10))
	params.Set("end", strconv.FormatInt(end.Unix(), 10))
	params.Set("step", step)
	return s.doGet(ctx, "/api/v1/query_range", params)
}

// GetStatus returns basic connectivity info for the configured Prometheus.
func (s *PrometheusService) GetStatus(ctx context.Context) (map[string]interface{}, error) {
	if s.showcasePrometheusActive() {
		return showcasePromStatus(), nil
	}
	if s.config == nil || !s.config.Prometheus.Enabled || s.config.Prometheus.URL == "" {
		return map[string]interface{}{
			"enabled": false,
			"url":     "",
			"healthy": false,
			"mode":    "off",
		}, nil
	}

	result, err := s.doGet(ctx, "/api/v1/status/buildinfo", nil)
	if err != nil {
		return map[string]interface{}{
			"enabled": true,
			"url":     s.baseURL(),
			"healthy": false,
			"mode":    "remote",
			"error":   err.Error(),
		}, nil
	}

	return map[string]interface{}{
		"enabled": true,
		"url":     s.baseURL(),
		"healthy": result.Status == "success",
		"mode":    "remote",
		"data":    result.Data,
	}, nil
}

type prometheusHTTPError struct {
	code int
	body string
}

func (e *prometheusHTTPError) Error() string {
	return fmt.Sprintf("prometheus returned status %d: %s", e.code, e.body)
}

func (s *PrometheusService) doGet(ctx context.Context, path string, params url.Values) (*PromQueryResult, error) {
	base := strings.TrimRight(s.config.Prometheus.URL, "/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	endpoint := base + path
	if len(params) > 0 {
		endpoint = endpoint + "?" + params.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prometheus request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("failed to read prometheus response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, &prometheusHTTPError{resp.StatusCode, string(body)}
	}

	var result PromQueryResult
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to decode prometheus response: %w", err)
	}
	if result.Status != "success" && result.Error != "" {
		return &result, fmt.Errorf("prometheus query error: %s", result.Error)
	}
	return &result, nil
}
