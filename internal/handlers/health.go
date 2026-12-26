package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// HealthResponse health check response structure
type HealthResponse struct {
	Status    string            `json:"status"`
	Timestamp time.Time         `json:"timestamp"`
	Version   string            `json:"version,omitempty"`
	Uptime    string            `json:"uptime,omitempty"`
	Checks    map[string]string `json:"checks,omitempty"`
}

var startTime = time.Now()

// HealthCheck basic health check
func HealthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, HealthResponse{
		Status:    "healthy",
		Timestamp: time.Now(),
		Uptime:    time.Since(startTime).String(),
	})
}

// ReadinessCheck tests only dependencies needed to serve the management API.
// A managed cluster can be offline without taking the console out of service.
func ReadinessCheck(databaseRequired bool, ping func(context.Context) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		checks := map[string]string{"database": "disabled"}
		status, code := "ready", http.StatusOK
		if databaseRequired {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			if ping == nil || ping(ctx) != nil {
				checks["database"] = "unavailable"
				status, code = "not ready", http.StatusServiceUnavailable
			} else {
				checks["database"] = "ok"
			}
		}
		c.JSON(code, HealthResponse{Status: status, Timestamp: time.Now(), Uptime: time.Since(startTime).String(), Checks: checks})
	}
}

// LivenessCheck liveness check
func LivenessCheck(c *gin.Context) {
	c.JSON(http.StatusOK, HealthResponse{
		Status:    "alive",
		Timestamp: time.Now(),
		Uptime:    time.Since(startTime).String(),
	})
}
