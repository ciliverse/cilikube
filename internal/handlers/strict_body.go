package handlers

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Accept one bounded JSON object. Reject unknown fields, null and trailing
// documents before a log query, a snapshot action or an audit retry.
func strictBody[T any](c *gin.Context, body *T, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	dec.DisallowUnknownFields()
	return dec.Decode(&body) == nil && body != nil && dec.Decode(new(any)) == io.EOF
}
