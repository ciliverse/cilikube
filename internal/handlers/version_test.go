package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/ciliverse/cilikube"
	"github.com/ciliverse/cilikube/configs"
)

func TestVersionMatchesSystemInfo(t *testing.T) {
	t.Setenv("CILIKUBE_VERSION", "v2.3.4")
	for _, handler := range []gin.HandlerFunc{GetVersion, NewSystemSettingsHandler(&configs.Config{}).GetSystemInfo} {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		handler(ctx)
		require.Equal(t, http.StatusOK, rec.Code)
		var body struct{ Data VersionInfo }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.Equal(t, "2.3.4", body.Data.Version)
		require.Equal(t, cilikube.BuildTime, body.Data.BuildTime)
	}
}
