package handlers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

// Kubernetes continuation strings can contain storage keys of objects that
// a namespace-filtered caller cannot see. Never send those tokens directly.
// All replicas derive the same dedicated key from shared server configuration.
const resourceReadsKey = "cilikube.resourceReads"
const cursorLifetime = 5 * time.Minute
const cursorPrefix = "ck1."

type pageCodec struct {
	key    [32]byte
	access *service.AccessService
}

func ResourceReads(secret string, access *service.AccessService) gin.HandlerFunc {
	codec := &pageCodec{key: sha256.Sum256([]byte("cilikube/resource-pages/v1\x00" + secret)), access: access}
	if secret == "" {
		rand.Read(codec.key[:])
	}
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet || c.FullPath() == "/api/v1/logs/history" {
			c.Set(resourceReadsKey, codec)
		}
	}
}

type resourceCursor struct {
	Scope  [32]byte `json:"scope"`
	Issued int64    `json:"issued"`
	Token  string   `json:"token"`
}

func (p *pageCodec) binding(c *gin.Context, cluster, kind string) [32]byte {
	uid, _ := service.UserIDFromContext(c)
	// Include the whole request shape, with route namespace distinct from
	// a query namespace. Sort grants before hashing to tolerate DB ordering.
	grants := []string{}
	if p.access != nil {
		grants = p.access.DecisionFromContext(c).ReadScope(cluster, c.Param("namespace"))
	}
	data, _ := json.Marshal([]any{uid, service.RoleFromContext(c), cluster, kind, c.Param("namespace"), c.Query("namespace"), grants,
		c.Query("view"), c.Query("limit"), c.Query("labelSelector"), c.Query("nameContains"), c.Query("matchUID")})
	return sha256.Sum256(data)
}

func (p *pageCodec) seal(scope [32]byte, token string, now time.Time) (string, error) {
	if token == "" {
		return "", nil
	}
	if len(token) > 8192 {
		return "", errors.New("resource cursor too large")
	}
	body, err := json.Marshal(resourceCursor{Scope: scope, Issued: now.Unix(), Token: token})
	if err != nil {
		return "", err
	}
	sealed, err := store.Encrypt(body, p.key[:])
	if err != nil {
		return "", err
	}
	return cursorPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (p *pageCodec) open(scope [32]byte, token string, now time.Time) (string, bool) {
	if token == "" {
		return "", true
	}
	encoded, ok := strings.CutPrefix(token, cursorPrefix)
	if !ok || len(encoded) > 16*1024 || strings.ContainsAny(encoded, "\n\r") {
		return "", false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", false
	}
	body, err := store.Decrypt(raw, p.key[:])
	if err != nil {
		return "", false
	}
	var cursor resourceCursor
	if json.Unmarshal(body, &cursor) != nil || cursor.Scope != scope || cursor.Token == "" || cursor.Issued > now.Unix() ||
		now.Unix()-cursor.Issued >= int64(cursorLifetime/time.Second) {
		return "", false
	}
	return cursor.Token, true
}

func validateResourceList(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	for _, key := range []string{"clusterId", "namespace", "view", "limit", "continue", "nameContains", "labelSelector", "matchUID"} {
		if len(c.QueryArray(key)) > 1 {
			utils.ApiError(c, 400, "ambiguous collection parameters")
			return false
		}
	}
	if c.Query("view") != "" && strings.TrimSpace(c.Query("clusterId")) == "" {
		utils.ApiError(c, 400, "explicit cluster required for a paged view")
		return false
	}
	return true
}

// Open only after the normal request-level permission and scope checks.
// Respond with 410 so stale views restart without exposing upstream details.
func scopedCursor(c *gin.Context, cluster, kind string) (string, func(string) (string, bool), bool) {
	v, _ := c.Get(resourceReadsKey)
	codec, _ := v.(*pageCodec)
	if codec == nil {
		utils.ApiError(c, 503, "resource paging unavailable")
		return "", nil, false
	}
	var scope [32]byte
	in := c.Query("continue")
	if in != "" {
		scope = codec.binding(c, cluster, kind)
	}
	token, valid := codec.open(scope, in, time.Now())
	if !valid {
		utils.ApiError(c, 410, "list scope changed or cursor expired, restart from the first page")
		return "", nil, false
	}
	return token, func(next string) (string, bool) {
		if !confirmResourceScope(c, cluster) {
			return "", false
		}
		if next == "" {
			return "", true
		}
		if next == token {
			utils.ApiError(c, 410, "resource cursor did not advance")
			return "", false
		}
		if in == "" {
			scope = codec.binding(c, cluster, kind)
		}
		out, err := codec.seal(scope, next, time.Now())
		if err != nil {
			utils.ApiError(c, 503, "resource paging unavailable")
			return "", false
		}
		return out, true
	}, true
}

// Streaming connections cannot write a JSON error after upgrade. Keep the
// decision separate from the HTTP response to let them close on revocation.
func resourceReadAllowed(c *gin.Context, cluster string) bool {
	if v, ok := c.Get(replicaSyncKey); ok {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Second)
		defer cancel()
		if err := v.(*service.AvailabilityService).Sync(ctx); err != nil {
			return false
		}
	}
	v, _ := c.Get(resourceReadsKey)
	codec, _ := v.(*pageCodec)
	// A route without the read middleware cannot verify a previous decision.
	return codec != nil && codec.access != nil && auth.RecheckReadPermission(c) && codec.access.ReadStillAllowed(c, cluster)
}

func confirmResourceScope(c *gin.Context, cluster string) bool {
	if !resourceReadAllowed(c, cluster) {
		utils.ApiError(c, 403, "access changed during this request")
		return false
	}
	return true
}

func respondScoped(c *gin.Context, cluster string, data any) {
	if confirmResourceScope(c, cluster) {
		utils.ApiSuccess(c, data, "")
	}
}
