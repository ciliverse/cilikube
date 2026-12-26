package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/util/validation"
)

type RecoveryHandler struct {
	Manager *k8s.ClusterManager
	DB      *gorm.DB
	Velero  string
}

func (h RecoveryHandler) scope(c *gin.Context, write bool) (service.VolumeRecovery, uint, bool, bool) {
	c.Header("Cache-Control", "no-store")
	user, _, role, ok := auth.GetCurrentUser(c)
	ns, id := c.Param("namespace"), strings.TrimSpace(c.Query("clusterId"))
	v := service.VolumeRecovery{DB: h.DB, ClusterID: id, Namespace: ns, Velero: h.Velero}
	if v.Velero == "" {
		v.Velero = "velero"
	}
	if !ok || user == 0 {
		utils.ApiError(c, 401, "login required")
		return v, 0, false, false
	}
	if len(validation.IsDNS1123Label(ns)) > 0 || len(c.QueryArray("clusterId")) != 1 || id == "" || len(validation.IsDNS1123Label(v.Velero)) > 0 {
		utils.ApiError(c, 400, "explicit cluster and namespace required")
		return v, 0, false, false
	}
	cl, allowed := k8s.GetClientFor(c, h.Manager, id, ns)
	if !allowed {
		return v, 0, false, false
	}
	v.CS = cl.Clientset
	if !k8s.IsShowcaseConfig(cl.Config) {
		v.Dynamic = cl.DynamicClient
	}
	full := k8s.AllowClusterAccess(c, id, "*")
	manage := full && role == "admin" && v.DB != nil && v.Dynamic != nil
	if write && !manage {
		utils.ApiError(c, 403, "drills require administrator and database access")
		return v, 0, false, false
	}
	return v, user, full, manage
}

func recoveryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrRecoveryChanged), errors.Is(err, store.ErrStaleConfirmation):
		utils.ApiError(c, 409, "recheck source, destination and preview")
	case errors.Is(err, service.ErrRecoveryBlocked):
		utils.ApiError(c, 422, "volume drill prerequisites not met")
	case errors.Is(err, service.ErrRecoveryUnknown):
		utils.ApiError(c, 502, "check the saved drill and Velero before retrying")
	case errors.Is(err, store.ErrConfirmationLimit):
		utils.ApiError(c, 429, "too many outstanding previews")
	default:
		utils.ApiError(c, resourceErrorCode(err), "volume operation unavailable")
	}
}

func (h RecoveryHandler) Report(c *gin.Context) {
	v, user, full, manage := h.scope(c, false)
	if user == 0 {
		return
	}
	respondScoped(c, v.ClusterID, v.Report(c.Request.Context(), full, manage))
}

func recoveryBinding(v service.VolumeRecovery) string {
	return strings.Join([]string{"drill", v.ClusterID, v.Namespace, v.Velero}, "\x00")
}

func (h RecoveryHandler) Preview(c *gin.Context) {
	v, user, _, _ := h.scope(c, true)
	if user == 0 {
		return
	}
	var body service.RecoveryRequest
	if !strictBody(c, &body, 4096) || !body.Valid() {
		utils.ApiError(c, 400, "invalid recovery request")
		return
	}
	auth.SetAuditObject(c, body.Source.UID, body.Source.Name)
	auditChanges(c, "preview", previewResult{})
	ctx, cancel := context.WithTimeout(c.Request.Context(), 18*time.Second)
	defer cancel()
	plan, err := v.Preview(ctx, user, body)
	if err != nil {
		recoveryError(c, err)
		return
	}
	ticket, expires, err := store.IssueConfirmation(ctx, h.DB, user, recoveryBinding(v), plan, time.Now())
	if err != nil {
		recoveryError(c, err)
		return
	}
	utils.ApiSuccess(c, gin.H{"clusterId": v.ClusterID, "plan": plan, "ticket": ticket, "expiresAt": expires, "dryRun": true}, "")
}

func (h RecoveryHandler) Confirm(c *gin.Context) {
	v, user, _, _ := h.scope(c, true)
	if user == 0 {
		return
	}
	var body struct {
		Ticket string `json:"ticket"`
	}
	if !strictBody(c, &body, 512) || len(body.Ticket) != 36 {
		utils.ApiError(c, 400, "confirmation required")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 18*time.Second)
	defer cancel()
	var plan service.RecoveryPlan
	if err := store.ConsumeConfirmation(ctx, v.DB, user, recoveryBinding(v), body.Ticket, time.Now(), &plan); err != nil {
		recoveryError(c, err)
		return
	}
	auth.SetAuditObject(c, plan.Request.Source.UID, plan.ID)
	auditChanges(c, "submitted", previewResult{})
	op, err := v.Confirm(ctx, user, plan)
	if err != nil {
		recoveryError(c, err)
		return
	}
	auth.SetAuditObject(c, op.UID, op.ID)
	auditChanges(c, "applied", previewResult{})
	utils.ApiSuccess(c, op, "")
}

func (h RecoveryHandler) Verify(c *gin.Context) {
	v, user, _, _ := h.scope(c, true)
	if user == 0 {
		return
	}
	var body service.RecoveryVerification
	if !strictBody(c, &body, 2048) || !body.Sample.Valid() || body.Simulated == nil {
		utils.ApiError(c, 400, "sample report required")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	op, err := v.Verify(ctx, user, c.Param("id"), body)
	if err != nil {
		recoveryError(c, err)
		return
	}
	auth.SetAuditObject(c, op.UID, op.ID)
	utils.ApiSuccess(c, op, "")
}

func (h RecoveryHandler) Evidence(c *gin.Context) {
	v, user, _, _ := h.scope(c, true)
	if user == 0 {
		return
	}
	out, err := v.Evidence(c.Request.Context(), c.Param("id"))
	if errors.Is(err, service.ErrEvidenceMissing) {
		utils.ApiError(c, 404, "recovery drill not found")
		return
	}
	if err != nil {
		recoveryError(c, err)
		return
	}
	auth.SetAuditObject(c, out.UID, out.Name)
	respondScoped(c, v.ClusterID, out)
}
