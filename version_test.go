package cilikube

import (
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	t.Chdir(t.TempDir())
	previous := BuildVersion
	t.Cleanup(func() { BuildVersion = previous })
	for _, tc := range []struct{ env, build, want string }{
		{"", "", strings.TrimSpace(sourceVersion)},
		{" ", "dev", strings.TrimSpace(sourceVersion)},
		{"", "v2.3.4", "2.3.4"},
		{" v2.3.5-rc.1 ", "2.3.4", "2.3.5-rc.1"},
	} {
		t.Setenv("CILIKUBE_VERSION", tc.env)
		BuildVersion = tc.build
		if got := Version(); got != tc.want || got == "" {
			t.Errorf("Version() with env %q and build %q = %q, want %q", tc.env, tc.build, got, tc.want)
		}
	}
}
