package handlers

import (
	"net/http"
	"runtime"

	"github.com/gin-gonic/gin"

	"github.com/ciliverse/cilikube"
)

// VersionInfo version information structure
type VersionInfo struct {
	Version   string `json:"version"`
	BuildTime string `json:"build_time"`
	GitCommit string `json:"git_commit"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
	Arch      string `json:"arch"`
}

// GetVersion retrieves version information
func GetVersion(c *gin.Context) {
	versionInfo := VersionInfo{
		Version:   cilikube.Version(),
		BuildTime: cilikube.BuildTime,
		GitCommit: cilikube.GitCommit,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS,
		Arch:      runtime.GOARCH,
	}

	c.JSON(http.StatusOK, gin.H{
		"code":    200,
		"data":    versionInfo,
		"message": "success",
	})
}
