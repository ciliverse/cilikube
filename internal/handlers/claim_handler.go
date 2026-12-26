package handlers

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/ciliverse/cilikube/internal/store"
	"gorm.io/gorm"
	"strings"
	"sync"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/util/validation"
)

type ClaimHandler struct {
	Shared      *gorm.DB
	manager     *k8s.ClusterManager
	permissions *service.PermissionService
	mu          sync.Mutex
	pending     map[string]snapshotTicket
}
type claimTarget struct {
	user                     uint
	cluster, namespace, name string
	client                   *k8s.Client
}
type snapshotTicket struct {
	target  claimTarget
	plan    service.SnapshotPlan
	expires time.Time
}

func NewClaimHandler(cm *k8s.ClusterManager, p *service.PermissionService) *ClaimHandler {
	return &ClaimHandler{manager: cm, permissions: p, pending: make(map[string]snapshotTicket)}
}

func (h *ClaimHandler) target(c *gin.Context, write bool) (claimTarget, bool, bool) {
	c.Header("Cache-Control", "no-store")
	user, _, _, ok := auth.GetCurrentUser(c)
	if !ok || user == 0 {
		utils.ApiError(c, 401, "login required")
		return claimTarget{}, false, false
	}
	id, ns, name := strings.TrimSpace(c.Query("clusterId")), c.Param("namespace"), c.Param("name")
	if id == "" || len(c.QueryArray("clusterId")) != 1 || len(validation.IsDNS1123Label(ns)) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		utils.ApiError(c, 400, "explicit cluster, namespace and claim required")
		return claimTarget{}, false, false
	}
	client, ok := k8s.GetClientFor(c, h.manager, id, ns)
	if !ok {
		return claimTarget{}, false, false
	}
	full := k8s.AllowClusterAccess(c, id, "*")
	mayWrite := full && !k8s.IsShowcaseConfig(client.Config) && h.permissions.CanCreateSnapshot(user, ns, name)
	if write && !mayWrite {
		utils.ApiError(c, 403, "volume snapshot creation is not allowed")
		return claimTarget{}, false, false
	}
	return claimTarget{user, id, ns, name, client}, full, mayWrite
}

func (h *ClaimHandler) Diagnose(c *gin.Context) {
	t, full, mayWrite := h.target(c, false)
	if t.client == nil {
		return
	}
	dyn := t.client.DynamicClient
	if k8s.IsShowcaseConfig(t.client.Config) {
		dyn = nil
	}
	data, err := service.DiagnoseClaim(c.Request.Context(), t.client.Clientset, dyn, t.cluster, t.namespace, t.name, c.Query("uid"), full, mayWrite)
	if err != nil {
		claimError(c, err)
		return
	}
	auth.SetAuditObject(c, data.UID, t.name)
	respondScoped(c, t.cluster, data)
}

func claimError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrClaimChanged):
		utils.ApiError(c, 409, "storage objects changed, refresh before continuing")
	case errors.Is(err, service.ErrSnapshotBlocked):
		utils.ApiError(c, 422, "volume snapshot prerequisites not met")
	case errors.Is(err, service.ErrSnapshotAdmission):
		utils.ApiError(c, 502, "unexpected admission result, check current snapshots")
	default:
		utils.ApiError(c, resourceErrorCode(err), "storage request failed")
	}
}

// A short-lived, single-use handle binds the exact dry-run to its principal,
// API client and resource. HA uses a shared ticket and a stable connection binding.
func (h *ClaimHandler) issue(t claimTarget, plan service.SnapshotPlan, now time.Time) (string, time.Time) {
	if h.Shared != nil {
		key, expires, err := store.IssueConfirmation(context.Background(), h.Shared, t.user, snapshotBinding(t), plan, now)
		if err != nil {
			return "", time.Time{}
		}
		return key, expires
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	count := 0
	for id, entry := range h.pending {
		if !entry.expires.After(now) {
			delete(h.pending, id)
		} else if entry.target.user == t.user {
			count++
		}
	}
	if len(h.pending) >= 1024 || count >= 32 {
		return "", time.Time{}
	}
	key, expires := uuid.NewString(), now.Add(5*time.Minute)
	h.pending[key] = snapshotTicket{t, plan, expires}
	return key, expires
}

func (h *ClaimHandler) take(t claimTarget, key string, now time.Time) (service.SnapshotPlan, bool) {
	if h.Shared != nil {
		var plan service.SnapshotPlan
		err := store.ConsumeConfirmation(context.Background(), h.Shared, t.user, snapshotBinding(t), key, now, &plan)
		return plan, err == nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.pending[key]
	if !ok || entry.target != t {
		return service.SnapshotPlan{}, false
	}
	delete(h.pending, key)
	if !entry.expires.After(now) {
		return service.SnapshotPlan{}, false
	}
	return entry.plan, true
}

func snapshotBinding(t claimTarget) string {
	if t.client == nil || t.client.Config == nil {
		return ""
	}
	cfg := t.client.Config
	return fmt.Sprintf("snapshot\x00%s\x00%s\x00%s\x00%s\x00%x", t.cluster, t.namespace, t.name, cfg.Host, sha256.Sum256(cfg.CAData))
}

func (h *ClaimHandler) Preview(c *gin.Context) {
	t, _, _ := h.target(c, true)
	if t.client == nil {
		return
	}
	var req service.VolumeSnapshotRequest
	if !strictBody(c, &req, 4096) || !req.ValidFor(t.name) {
		utils.ApiError(c, 400, "invalid snapshot request")
		return
	}
	auditChanges(c, "preview", previewResult{})
	plan, err := service.SubmitVolumeSnapshot(c.Request.Context(), t.client.Clientset, t.client.DynamicClient, t.namespace, req, nil)
	if err != nil {
		claimError(c, err)
		return
	}
	auth.SetAuditObject(c, plan.Claim.UID, t.name)
	key, expires := h.issue(t, plan, time.Now().UTC())
	if key == "" {
		utils.ApiError(c, 429, "too many outstanding previews")
		return
	}
	utils.ApiSuccess(c, gin.H{"clusterId": t.cluster, "namespace": t.namespace, "plan": plan, "dryRun": true, "ticket": key, "expiresAt": expires}, "")
}

func (h *ClaimHandler) Create(c *gin.Context) {
	t, _, _ := h.target(c, true)
	if t.client == nil {
		return
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if !strictBody(c, &body, 512) || len(body.Ticket) != 36 || uuid.Validate(body.Ticket) != nil {
		utils.ApiError(c, 400, "snapshot confirmation required")
		return
	}
	plan, ok := h.take(t, body.Ticket, time.Now())
	if !ok {
		utils.ApiError(c, 409, "preview expired or changed")
		return
	}
	auth.SetAuditObject(c, plan.Claim.UID, t.name)
	auditChanges(c, "submitted", previewResult{})
	_, err := service.SubmitVolumeSnapshot(c.Request.Context(), t.client.Clientset, t.client.DynamicClient, t.namespace, plan.VolumeSnapshotRequest, &plan)
	if err != nil {
		claimError(c, err)
		return
	}
	auditChanges(c, "applied", previewResult{})
	utils.ApiSuccess(c, gin.H{"clusterId": t.cluster, "namespace": t.namespace, "name": plan.Name, "submitted": true}, "")
}
