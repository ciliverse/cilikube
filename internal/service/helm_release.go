package service

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"k8s.io/apimachinery/pkg/util/validation"
)

type helmRevision struct {
	Revision int    `json:"revision"`
	Chart    string `json:"chart"`
	Status   string `json:"status"`
	Updated  string `json:"updated"`
}

type helmDetail struct {
	Busy    bool           `json:"busy"`
	History []helmRevision `json:"history"`
	Values  map[string]any `json:"values"`
}
type helmDelta struct {
	Field  string    `json:"field"`
	Values [2]string `json:"values"`
}
type helmReview struct {
	Preview bool        `json:"preview"`
	Changes []helmDelta `json:"changes"`
}

// Serialize a local check-and-write per release. Helm remains authoritative
// for competing writers on other API instances.
var helmBusy sync.Map
var pinnedVersion = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

func validRelease(ns, name string) bool {
	return len(validation.IsDNS1123Label(ns)) == 0 && len(name) <= 53 && len(validation.IsDNS1123Subdomain(name)) == 0
}

func (s *HelmService) releaseHistory(kc, ns, name string) ([]helmRevision, error) {
	out, err := s.runHelm(kc, "history", name, "-n", ns, "--max", "100", "-o", "json")
	if err != nil {
		return nil, err
	}
	var rows []helmRevision
	if json.Unmarshal(out, &rows) != nil || len(rows) == 0 {
		return nil, fmt.Errorf("no readable Helm history")
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Revision > rows[j].Revision })
	return rows, nil
}

func (s *HelmService) releaseValues(kc, ns, name string, revision int) (map[string]any, error) {
	out, err := s.runHelm(kc, "get", "values", name, "-n", ns, "--revision", strconv.Itoa(revision), "-o", "json")
	if err != nil {
		return nil, err
	}
	var values map[string]any
	if json.Unmarshal(out, &values) != nil {
		return nil, fmt.Errorf("cannot read release values")
	}
	if values == nil {
		values = map[string]any{}
	}
	return values, nil
}

// Arbitrary chart keys can contain credentials. Only expose documented scalar
// settings. Lists may include literal env, command arguments and private keys.
func safeHelmValues(v map[string]any) map[string]any {
	out := map[string]any{}
	for k, x := range v {
		out[k] = "•••"
		switch k {
		case "replicaCount", "replicas", "port":
			if _, ok := x.(float64); ok {
				out[k] = x
			}
		case "enabled":
			if _, ok := x.(bool); ok {
				out[k] = x
			}
		case "service", "autoscaling", "ingress":
			if nested, ok := x.(map[string]any); ok {
				out[k] = safeHelmValues(nested)
			}
		}
	}
	return out
}

func helmDiff(before, after map[string]any, chart, target string) []helmDelta {
	rows := []helmDelta{{Field: "Chart", Values: [2]string{chart, target}}}
	a, b := safeHelmValues(before), safeHelmValues(after)
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	for k := range keys {
		old, found := before[k]
		next, exists := after[k]
		if found == exists && reflect.DeepEqual(old, next) {
			continue
		}
		values := [2]string{"—", "—"}
		if found {
			v, _ := json.Marshal(a[k])
			values[0] = string(v)
		}
		if exists {
			v, _ := json.Marshal(b[k])
			values[1] = string(v)
		}
		if values[0] == values[1] {
			values = [2]string{"••• 1", "••• 2"}
		}
		rows = append(rows, helmDelta{Field: "values." + k, Values: values})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Field < rows[j].Field })
	return rows
}

func (s *HelmService) GetRelease(id, ns, name string) (helmDetail, error) {
	var d helmDetail
	if !validRelease(ns, name) {
		return d, fmt.Errorf("invalid release")
	}
	if showcaseHelmActive() {
		for _, r := range showcaseHelmReleases(ns) {
			if r.Name == name {
				rev, _ := strconv.Atoi(r.Revision)
				d.History = []helmRevision{{rev, r.Chart, r.Status, r.Updated}}
				d.Values = map[string]any{}
				return d, nil
			}
		}
		return d, fmt.Errorf("unknown release")
	}
	err := s.withKubeconfig(id, func(kc string) error {
		history, err := s.releaseHistory(kc, ns, name)
		if err != nil {
			return err
		}
		values, err := s.releaseValues(kc, ns, name, history[0].Revision)
		if err != nil {
			return err
		}
		_, d.Busy = helmBusy.Load([3]string{id, ns, name})
		d.History = history
		d.Values = safeHelmValues(values)
		return nil
	})
	return d, err
}

func (s *HelmService) ChangeRelease(id, ns, name string, req HelmUpgradeRequest, dry bool) (helmReview, error) {
	review := helmReview{Preview: dry}
	if showcaseHelmActive() {
		return review, errShowcaseHelmReadOnly
	}
	if !validRelease(ns, name) || req.Current < 1 || req.Revision < 0 || req.Revision >= req.Current || len(req.Values) > 1024*1024 {
		return review, fmt.Errorf("invalid release, revision or values")
	}
	if req.Revision == 0 && (validateChartRef(req.Chart) != nil || !pinnedVersion.MatchString(req.Version) || req.Repo != "") {
		return review, fmt.Errorf("specify repository/chart and exact version")
	}
	key := [3]string{id, ns, name}
	if _, busy := helmBusy.LoadOrStore(key, true); busy {
		return review, fmt.Errorf("release change in progress")
	}
	defer helmBusy.Delete(key)
	err := s.withKubeconfig(id, func(kc string) error {
		history, err := s.releaseHistory(kc, ns, name)
		if err != nil {
			return err
		}
		current := history[0]
		if current.Revision != req.Current || strings.HasPrefix(current.Status, "pending") {
			return fmt.Errorf("release changed or pending, refresh history")
		}
		var before, after map[string]any
		if dry {
			before, err = s.releaseValues(kc, ns, name, req.Current)
			if err != nil {
				return err
			}
		}
		target := req.Chart + "-" + req.Version
		if req.Revision > 0 {
			found := false
			for _, r := range history {
				if r.Revision == req.Revision {
					target = r.Chart
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("revision not retained")
			}
			if !dry {
				_, err = s.runHelm(kc, "rollback", name, strconv.Itoa(req.Revision), "-n", ns)
				return err
			}
			after, err = s.releaseValues(kc, ns, name, req.Revision)
			if err != nil {
				return err
			}
		} else {
			args := []string{"upgrade", name, req.Chart, "-n", ns, "--version", req.Version, "--reuse-values", "-o", "json"}
			if req.Values != "" {
				f, err := os.CreateTemp("", "cilikube-override-*.yaml")
				if err != nil {
					return err
				}
				defer os.Remove(f.Name())
				_, err = f.WriteString(req.Values)
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					return fmt.Errorf("cannot write values")
				}
				args = append(args, "-f", f.Name())
			}
			if dry {
				args = append(args, "--dry-run=server", "--hide-secret")
			}
			out, err := s.runHelm(kc, args...)
			if err != nil || !dry {
				return err
			}
			var rendered struct {
				Config  map[string]any `json:"config"`
				Version int            `json:"version"`
			}
			if json.Unmarshal(out, &rendered) != nil || rendered.Version != req.Current+1 {
				return fmt.Errorf("unexpected Helm preview, refresh release")
			}
			after = rendered.Config
		}
		review.Changes = helmDiff(before, after, current.Chart, target)
		return nil
	})
	return review, err
}
