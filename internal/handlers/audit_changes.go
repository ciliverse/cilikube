package handlers

import (
	"regexp"
	"strings"

	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/gin-gonic/gin"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
)

func auditObject(c *gin.Context, obj runtime.Object) {
	if m, err := meta.Accessor(obj); err == nil {
		auth.SetAuditObject(c, string(m.GetUID()), m.GetName())
	}
}

// Persist only a bounded subset of the already masked preview. Even a field
// path can carry private information (e.g. Secret keys, labels, annotations).
var auditField = regexp.MustCompile(`^spec\.(replicas|suspend|minReadySeconds|template\.spec\.(initContainers|containers)\.[0-9]{1,5}\.(image|imagePullPolicy))$`)
var auditValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,191}(@sha256:[a-fA-F0-9]{64})?$`)

func auditChanges(c *gin.Context, stage string, preview previewResult) {
	const limit = 24
	rows := make([]fieldChange, 0, min(limit, len(preview.Changes)))
	for _, row := range preview.Changes {
		if len(rows) == limit {
			break
		}
		if !auditField.MatchString(row.Field) {
			continue
		}
		for i, value := range row.Values {
			if value != "—" && (!auditValue.MatchString(value) || strings.Contains(value, "://")) {
				row.Values[i] = "•••"
			}
		}
		rows = append(rows, row)
	}
	c.Set("audit.changes", rows)
	c.Set("audit.stage", stage)
	c.Set("audit.limited", preview.Truncated || len(rows) < len(preview.Changes))
}
