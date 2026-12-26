package handlers

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestHistoryUnavailable(t *testing.T) {
	for _, tc := range []struct {
		query string
		code  int
	}{{"", 200}, {"?interval=0s", 400}, {"?period=-1m", 400}} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/api/v1/monitoring/metrics/history"+tc.query, nil)
		NewMonitoringHandler(nil).GetMetricsHistory(c)
		require.Equal(t, tc.code, w.Code)
		if tc.code == 200 {
			require.Contains(t, w.Body.String(), `"available":false`)
			require.Contains(t, w.Body.String(), `"timestamps":[]`)
			require.Contains(t, w.Body.String(), `"series":{}`)
		}
	}
}
