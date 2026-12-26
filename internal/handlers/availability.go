package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

func Availability(s *service.AvailabilityService) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		result, err := s.Report(c.Request.Context())
		if err != nil {
			utils.ApiError(c, 503, "replica status unavailable")
			return
		}
		utils.ApiSuccess(c, result, "")
	}
}

const replicaSyncKey = "cilikube.replicaSync"

func RequireSynchronized(s *service.AvailabilityService) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Second)
		defer cancel()
		if err := s.Sync(ctx); err != nil {
			c.Abort()
			utils.ApiError(c, http.StatusServiceUnavailable, "shared state unavailable")
			return
		}
		c.Set(replicaSyncKey, s)
	}
}
