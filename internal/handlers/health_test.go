package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestHealthCheck(t *testing.T) {
	// Set Gin to test mode
	gin.SetMode(gin.TestMode)

	// Create router
	router := gin.New()
	router.GET("/health", HealthCheck)

	// Create test request
	req, _ := http.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()

	// Execute request
	router.ServeHTTP(w, req)

	// Verify response
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "healthy")
	assert.Contains(t, w.Body.String(), "timestamp")
	assert.Contains(t, w.Body.String(), "uptime")
}

func TestReadinessCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name     string
		required bool
		err      error
		code     int
		check    string
	}{
		{"memory", false, nil, 200, "disabled"},
		{"available", true, nil, 200, "ok"},
		{"unavailable", true, errors.New("private connection info"), 503, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			called := false
			router.GET("/ready", ReadinessCheck(tc.required, func(ctx context.Context) error {
				called = true
				_, bounded := ctx.Deadline()
				assert.True(t, bounded)
				return tc.err
			}))
			router.GET("/live", LivenessCheck)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))
			assert.Equal(t, tc.required, called)
			assert.Equal(t, tc.code, w.Code)
			var body HealthResponse
			assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, map[string]string{"database": tc.check}, body.Checks)
			assert.NotContains(t, w.Body.String(), "private")
			w = httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/live", nil))
			assert.Equal(t, 200, w.Code)
		})
	}
}

func TestLivenessCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.GET("/live", LivenessCheck)

	req, _ := http.NewRequest("GET", "/live", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "alive")
}
