package initialization

import (
	"io"
	"log"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
)

// A request URL may include WebSocket tokens, OAuth codes and proxy paths.
// Only log the route registered at startup, even on a miss or panic.
func accessLog(out io.Writer) gin.HandlerFunc {
	logger := log.New(out, "[HTTP] ", log.LstdFlags)
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = "(unmatched)"
		}
		logger.Printf("%d %s %s %s", c.Writer.Status(), c.Request.Method, route, time.Since(start))
	}
}

func recoverRequest(out io.Writer) gin.HandlerFunc {
	logger := log.New(out, "[Recovery] ", log.LstdFlags)
	// Preserve Gin's handling of broken pipes. Disable its raw request dump
	// and avoid formatting panic values that may contain user data.
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, cause any) {
		logger.Printf("%s %s panic (%T)\n%s", c.Request.Method, c.FullPath(), cause, debug.Stack())
		c.AbortWithStatus(http.StatusInternalServerError)
	})
}
