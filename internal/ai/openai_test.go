package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/pkg/k8s"
)

func TestOpenAIModelAndToolRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		model string
		want  string
		luna  bool
	}{
		{"", "gpt-6-luna", true},
		{"   ", "gpt-6-luna", true},
		{"gpt-6-luna", "gpt-6-luna", true},
		{"openai/gpt-6-luna", "openai/gpt-6-luna", true},
		{"gpt-6-luna-2026-10-01", "gpt-6-luna-2026-10-01", true},
		{" MyProvider/Model ", "MyProvider/Model", false},
		{"gpt-6-luna-custom", "gpt-6-luna-custom", false},
	} {
		t.Run("model="+tc.model, func(t *testing.T) {
			var mu sync.Mutex
			var requests []map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" ||
					r.Header.Get("Authorization") != "Bearer test-only" || json.NewDecoder(r.Body).Decode(&body) != nil {
					http.Error(w, "unexpected completion request", http.StatusBadRequest)
					return
				}
				mu.Lock()
				requests = append(requests, body)
				round := len(requests)
				mu.Unlock()
				if _, set := body["temperature"]; tc.luna && (set || body["reasoning_effort"] != "none") {
					http.Error(w, "unsupported parameters", http.StatusBadRequest)
					return
				}
				msg := oaiMsg{Role: "assistant", Content: "Checked the cluster."}
				if round == 1 {
					msg = oaiMsg{Role: "assistant", ToolCalls: []oaiToolCall{{
						ID: "tool-1", Type: "function", Function: oaiFunction{Name: "get_cluster_overview", Arguments: "{}"},
					}}}
				}
				json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
			}))
			cfg := &configs.Config{AI: configs.AIConfig{
				Provider: "openai", Enabled: true, Model: tc.model, APIKey: "test-only", BaseURL: server.URL + "/v1/",
			}}
			client := &k8s.Client{Clientset: fake.NewSimpleClientset()}
			req := &ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "Check the cluster"}}}
			var events []string
			ProcessChat(context.Background(), cfg, client, nil, req, func(ev SSEEvent) {
				events = append(events, ev.Event)
			})
			server.Close()
			require.Equal(t, []string{"tool_call", "tool_result", "message", "done"}, events)
			require.Len(t, requests, 2)
			for _, body := range requests {
				require.Equal(t, tc.want, body["model"])
				require.NotEmpty(t, body["tools"])
				require.Equal(t, "auto", body["tool_choice"])
				if tc.luna {
					require.NotContains(t, body, "temperature")
					require.Equal(t, "none", body["reasoning_effort"])
				} else {
					require.Equal(t, 0.2, body["temperature"])
					require.NotContains(t, body, "reasoning_effort")
				}
			}
			messages := requests[1]["messages"].([]any)
			last := messages[len(messages)-1].(map[string]any)
			require.Equal(t, "tool", last["role"])
			require.Equal(t, "tool-1", last["tool_call_id"])
			require.NotEmpty(t, last["content"])
		})
	}
}
