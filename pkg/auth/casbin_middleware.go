package auth

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/casbin/casbin/v2"
	gormadapter "github.com/casbin/gorm-adapter/v3"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type CasbinBuilder struct {
	IgnorePaths []string
}

func NewCasbinBuilder() *CasbinBuilder {
	return &CasbinBuilder{}
}

// IgnorePath allows chained calls to add paths that need to be ignored
func (r *CasbinBuilder) IgnorePath(path string) *CasbinBuilder {
	r.IgnorePaths = append(r.IgnorePaths, path)
	return r
}

const readPermissionKey = "cilikube.readPermission"

// RecheckReadPermission uses the exact subject and route authorized at
// admission. Ignored routes and installations without Casbin have no hook.
func RecheckReadPermission(c *gin.Context) bool {
	v, ok := c.Get(readPermissionKey)
	if !ok {
		return true
	}
	check, ok := v.(func() bool)
	return ok && check()
}

// Respond with the standard API envelope while keeping error for clients
// built against the original permission middleware.
func abortPermission(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"code": status, "message": message, "error": message})
}

// CasbinMiddleware returns a Gin middleware handler function
func (r *CasbinBuilder) CasbinMiddleware(e casbin.IEnforcer) gin.HandlerFunc {
	return func(c *gin.Context) {
		reqPath := c.Request.URL.Path
		// Skip ignored routes
		for _, path := range r.IgnorePaths {
			if pathIgnored(path, reqPath) {
				c.Next()
				return
			}
		}

		// Get user ID from context (set by JWT middleware)
		userIDVal, exist := c.Get("user_id")
		if !exist {
			abortPermission(c, http.StatusUnauthorized, "Unable to get user information, please login first")
			return
		}

		userID, ok := userIDVal.(uint)
		if !ok {
			abortPermission(c, http.StatusUnauthorized, "User information format is incorrect")
			return
		}

		obj := resourcePermissionPath(c.FullPath(), reqPath)
		act := c.Request.Method

		// Use user-based permission checking instead of role-based
		userSubject := fmt.Sprintf("user:%d", userID)

		// Use Casbin Enforcer to verify permissions
		allowed, err := e.Enforce(userSubject, obj, act)
		// An update preview or rollback also reads the current object.
		if err == nil && allowed && act == http.MethodPut && obj != reqPath {
			allowed, err = e.Enforce(userSubject, obj, http.MethodGet)
		}
		if err == nil && allowed && strings.HasSuffix(strings.TrimSuffix(c.FullPath(), "/_preview"), "/cronjobs/:name/_run") {
			allowed, err = e.Enforce(userSubject, "/api/v1/namespaces/"+c.Param("namespace")+"/jobs", http.MethodPost)
		}
		if err != nil {
			log.Printf("Casbin check failed for %s %s (%T)", act, c.FullPath(), err)
			abortPermission(c, http.StatusInternalServerError, "Internal error occurred during permission check")
			return
		}

		if allowed {
			if act == http.MethodGet || c.FullPath() == "/api/v1/logs/history" {
				c.Set(readPermissionKey, func() bool {
					yes, err := e.Enforce(userSubject, obj, act)
					return err == nil && yes
				})
			}
			c.Next()
		} else {
			abortPermission(c, http.StatusForbidden, "You do not have permission to perform this operation")
		}
	}
}

func pathIgnored(pattern, reqPath string) bool {
	if reqPath == pattern {
		return true
	}
	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "/*")
		return reqPath == prefix || strings.HasPrefix(reqPath, prefix+"/")
	}
	if strings.HasSuffix(pattern, "/") {
		return strings.HasPrefix(reqPath, pattern)
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(reqPath, strings.TrimSuffix(pattern, "*"))
	}
	matched, _ := filepath.Match(pattern, reqPath)
	return matched
}

// InitCasbin initializes RBAC permission control
func InitCasbin(db *gorm.DB) (casbin.IEnforcer, error) {
	if db == nil {
		return nil, fmt.Errorf("database connection (gorm.DB) is nil, cannot initialize Casbin Adapter")
	}

	log.Println("Initializing Casbin Adapter...")
	adapter, err := gormadapter.NewAdapterByDB(db)
	if err != nil {
		return nil, fmt.Errorf("failed to create Casbin GORM Adapter: %w", err)
	}

	log.Println("Initializing Casbin Enforcer...")
	modelPath := os.Getenv("CILIKUBE_CASBIN_MODEL")
	if modelPath == "" {
		modelPath = "./pkg/auth/model.conf"
	}
	e, err := casbin.NewSyncedEnforcer(modelPath, adapter)
	if err != nil {
		return nil, fmt.Errorf("failed to create Casbin Enforcer: %w", err)
	}

	// The built-in trace includes user IDs and raw proxy paths. The HTTP
	// middleware records the route template and outcome instead.
	e.EnableLog(false)

	// Auto-save policy changes to database
	e.EnableAutoSave(true)

	log.Println("Loading policies from database...")
	if err = e.LoadPolicy(); err != nil {
		log.Printf("Failed to load policies (may be first run, no policies): %v", err)
		// Should not Fatal here, as having no policies on first run is normal
	}

	// Legacy demo roles — do NOT grant GET /api/v1/* (would allow exec/secrets via keyMatch).
	// Real permissions are seeded by PermissionService.InitializeDefaultPolicies (admin/editor/viewer).
	if _, err := e.RemoveFilteredPolicy(0, "normal_user"); err != nil {
		log.Printf("warning: failed to remove legacy normal_user policies: %v", err)
	}

	log.Printf("RBAC permission control initialization completed!")
	return e, nil
}

// Map only registered subroutes. A resource named "_preview" must retain its own policy.
func resourcePermissionPath(route, path string) string {
	if strings.HasSuffix(route, "/:name/_if-current") {
		return strings.TrimSuffix(path, "/_if-current")
	}
	for _, suffix := range []string{"/_run/_preview", "/_run", "/_rollback/_preview", "/_preview", "/_history", "/_rollback"} {
		if strings.HasSuffix(route, suffix) {
			return strings.TrimSuffix(path, suffix)
		}
	}
	return path
}
