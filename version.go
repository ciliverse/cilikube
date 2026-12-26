// Package cilikube provides release metadata shared by all server entry points.
package cilikube

import (
	_ "embed"
	"os"
	"strings"
)

//go:embed VERSION
var sourceVersion string

// BuildVersion, BuildTime and GitCommit can be set with go build -ldflags -X.
var (
	BuildVersion string
	BuildTime    = "unknown"
	GitCommit    = "unknown"
)

// Version keeps desktop and deployment overrides while allowing a standalone
// binary to report its own version regardless of its working directory.
func Version() string {
	for _, raw := range []string{os.Getenv("CILIKUBE_VERSION"), BuildVersion, sourceVersion} {
		v := strings.TrimPrefix(strings.TrimSpace(raw), "v")
		if v != "" && v != "dev" {
			return v
		}
	}
	return "dev"
}
