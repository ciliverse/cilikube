//go:build integration

package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/ciliverse/cilikube/configs"
	"github.com/stretchr/testify/require"
)

// CILIKUBE_TEST_LOKI selects a local executable, never a server URL.
// Only synthetic log lines are pushed to a new loopback-only instance.
func TestLocalLoki(t *testing.T) {
	exe := os.Getenv("CILIKUBE_TEST_LOKI")
	if exe == "" {
		t.Skip("set CILIKUBE_TEST_LOKI to a local Loki executable")
	}
	exe, err := filepath.Abs(exe)
	require.NoError(t, err)
	dir := t.TempDir()
	httpListener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer httpListener.Close()
	grpcListener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer grpcListener.Close()
	port := httpListener.Addr().(*net.TCPAddr).Port
	grpcPort := grpcListener.Addr().(*net.TCPAddr).Port
	config := fmt.Sprintf(`auth_enabled: true
server:
  http_listen_address: 127.0.0.1
  grpc_listen_address: 127.0.0.1
  http_listen_port: %d
  grpc_listen_port: %d
common:
  instance_addr: 127.0.0.1
  path_prefix: %q
  replication_factor: 1
  ring:
    kvstore:
      store: inmemory
  storage:
    filesystem:
      chunks_directory: %q
      rules_directory: %q
schema_config:
  configs:
    - from: "2024-01-01"
      store: tsdb
      object_store: filesystem
      schema: v13
      index:
        prefix: test_
        period: 24h
ingester:
  lifecycler:
    min_ready_duration: 0s
analytics:
  reporting_enabled: false
`, port, grpcPort, dir, filepath.Join(dir, "chunks"), filepath.Join(dir, "rules"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "loki.yaml"), []byte(config), 0600))
	cmd := exec.CommandContext(t.Context(), exe, "-config.file=loki.yaml", "-log.level=warn")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
	var output bytes.Buffer
	cmd.Stderr = &output
	cmd.Stdout = &output
	_ = httpListener.Close()
	_ = grpcListener.Close()
	require.NoError(t, cmd.Start())
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
		if t.Failed() {
			t.Log(output.String())
		}
	})
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ready := false
	for i := 0; i < 150; i++ {
		select {
		case <-exited:
			t.Fatal("Loki exited during setup")
		case <-time.After(200 * time.Millisecond):
		}
		res, err := client.Get(base + "/ready")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == 200 {
				ready = true
				break
			}
		}
	}
	require.True(t, ready, "Loki readiness")
	end := time.Now().UTC().Add(-time.Minute).Truncate(time.Second)
	start := end.Add(-time.Minute)
	stamp := func(at time.Time) string { return strconv.FormatInt(at.UnixNano(), 10) }
	literal := `checkout "timeout"`
	const trace = "0123456789abcdef0123456789abcdef"
	stream := func(ns, cluster string, values ...[]any) map[string]any {
		return map[string]any{"stream": map[string]string{"namespace": ns, "cluster": cluster, "app": "cart", "pod": "removed-123", "container": "web", "k8s_pod_uid": "old-123"}, "values": values}
	}
	unrelated := []any{stamp(start.Add(time.Second)), literal + " another source"}
	for tenant, streams := range map[string][]any{
		"other": {stream("shop", "east", unrelated)},
		"retained": {
			stream("other", "east", unrelated), stream("shop", "west", unrelated),
			stream("shop", "east", []any{stamp(start.Add(-time.Nanosecond)), literal + " before"},
				[]any{stamp(start), literal + " first"}, []any{stamp(start.Add(time.Second)), "not a match"},
				[]any{stamp(end.Add(-time.Nanosecond)), literal + " last", map[string]string{"trace_id": trace}},
				[]any{stamp(end), literal + " after"}),
		},
	} {
		body, err := json.Marshal(map[string]any{"streams": streams})
		require.NoError(t, err)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/loki/api/v1/push", bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Scope-OrgID", tenant)
		res, err := client.Do(req)
		require.NoError(t, err)
		_ = res.Body.Close()
		require.Equal(t, http.StatusNoContent, res.StatusCode)
	}
	east := configs.LokiSource{PodUIDLabel: "k8s_pod_uid", URL: base, Tenant: "retained", ClusterLabel: "cluster", ClusterValue: "east", TraceURL: "https://trace.example/{traceId}"}
	west := east
	west.ClusterValue = "west"
	history := NewLogHistory(map[string]configs.LokiSource{"a": east, "b": west}, "")
	q := HistoryRequest{Start: start, End: end, Pod: "removed-123", Container: "web", App: "cart", Contains: literal, Limit: 8}
	data, err := history.Read(t.Context(), "a", "shop", q)
	require.NoError(t, err)
	require.Equal(t, "ready", data.State)
	require.Len(t, data.Lines, 2)
	require.Equal(t, end.Add(-time.Nanosecond), data.Lines[0].At)
	require.Equal(t, "https://trace.example/"+trace, data.Lines[0].TraceLink)
	require.Equal(t, start, data.Lines[1].At)
	q.PodUID = "replacement"
	changed, err := history.Read(t.Context(), "a", "shop", q)
	require.NoError(t, err)
	require.Equal(t, "noData", changed.State)
	q.PodUID = "old-123"
	q.Limit = 1
	one, err := history.Read(t.Context(), "a", "shop", q)
	require.NoError(t, err)
	require.True(t, one.Limited)
	require.Equal(t, data.Lines[:1], one.Lines)
	q.Contains = "unknown message"
	empty, err := history.Read(t.Context(), "a", "shop", q)
	require.NoError(t, err)
	require.Equal(t, "noData", empty.State)
}
