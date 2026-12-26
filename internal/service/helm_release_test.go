package service

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHelmMaskedSettingsAndDiff(t *testing.T) {
	before := map[string]any{"replicaCount": float64(2), "password": "private-first", "env": []string{"private-env"}, "service": map[string]any{"port": float64(8080), "password": "private-service"}}
	after := map[string]any{"replicaCount": float64(3), "password": "private-second", "arbitrary": "private-extra"}
	safe := safeHelmValues(before)
	delta := helmDiff(before, after, "old", "new")
	raw, _ := json.Marshal([]any{safe, delta})
	if strings.Contains(string(raw), "private-") || safe["replicaCount"] != float64(2) {
		t.Fatalf("bad projection: %s", raw)
	}
	for _, r := range delta {
		if r.Field == "values.password" && r.Values[0] != r.Values[1] {
			return
		}
	}
	t.Fatal("masked changes must remain visible")
}
func TestHelmRequiresPinnedRelease(t *testing.T) {
	if validRelease("ops", "--debug") || validRelease("../default", "app") || !validRelease("ops", "app") {
		t.Fatal("release validation")
	}
	for _, version := range []string{"", ">=1.0.0", "latest", "1.0.*", "--test"} {
		if pinnedVersion.MatchString(version) {
			t.Fatalf("accepted %q", version)
		}
	}
	if !pinnedVersion.MatchString("1.2.3-rc.2+build") {
		t.Fatal("semver rejected")
	}
}
