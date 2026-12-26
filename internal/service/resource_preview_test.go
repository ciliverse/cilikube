package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// Exercise the actual HTTP transport. The fake Kubernetes tracker can persist
// dry-run actions and does not validate query parameter encoding.
func TestPreviewRequestsAreAlwaysDryRun(t *testing.T) {
	for _, update := range []bool{false, true} {
		method, path := "POST", "/apis/apps/v1/namespaces/team/deployments"
		if update {
			method = "PUT"
			path += "/web"
		}
		t.Run(method, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != method || r.URL.Path != path || r.URL.Query().Get("dryRun") != "All" || r.URL.Query().Get("fieldValidation") != "Strict" {
					t.Errorf("expected strict dry run, got %s %s", r.Method, r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"web","namespace":"team"}}`)
			}))
			defer upstream.Close()
			client, err := kubernetes.NewForConfig(&rest.Config{Host: upstream.URL})
			if err != nil {
				t.Fatal(err)
			}
			svc := NewBaseResourceService[*appsv1.Deployment](&DeploymentClient{})
			obj := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "team"}}
			result, err := svc.Preview(context.Background(), client, "team", obj, update)
			if err != nil || result.Name != "web" {
				t.Fatalf("preview failed: %v", err)
			}
		})
	}
}

type logReader struct {
	io.Reader
	closed bool
}

func (r *logReader) Close() error { r.closed = true; return nil }

func TestLogStreamPreservesUTF8AndClose(t *testing.T) {
	line := strings.Repeat("a", 511) + "预演通过 · ready"
	stream := &logReader{Reader: strings.NewReader(line)}
	converted := ConvertIfGBK(stream)
	b, err := io.ReadAll(converted)
	if err != nil || string(b) != line {
		t.Fatal("failed to preserve UTF-8 logs")
	}
	converted.Close()
	if !stream.closed {
		t.Fatal("stream was not closed")
	}
}
