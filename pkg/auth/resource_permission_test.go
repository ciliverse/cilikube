package auth

import "testing"

func TestPreviewUsesExactResourcePolicy(t *testing.T) {
	const route = "/api/v1/namespaces/:namespace/deployments/:name"
	const path = "/api/v1/namespaces/default/deployments/web"
	for _, suffix := range []string{"/_run", "/_run/_preview", "/_preview", "/_rollback/_preview", "/_history", "/_rollback", "/_if-current"} {
		if resourcePermissionPath(route+suffix, path+suffix) != path {
			t.Fatalf("unexpected policy for %s", suffix)
		}
	}
	if resourcePermissionPath(route, path+"/_preview") != path+"/_preview" {
		t.Fatal("unregistered suffix changed policy")
	}
	if resourcePermissionPath(route, path+"/_if-current") != path+"/_if-current" {
		t.Fatal("object name changed delete policy")
	}
}
