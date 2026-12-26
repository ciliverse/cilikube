package handlers

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

type ProvisionHandler struct {
	svc *service.ProvisionService
}

func NewProvisionHandler(svc *service.ProvisionService) *ProvisionHandler {
	return &ProvisionHandler{svc: svc}
}

func (h *ProvisionHandler) Defaults(c *gin.Context) {
	utils.ApiSuccess(c, service.ProvisionDefaultsResponse(), "")
}

// Versions lists the Kubernetes releases in the package repository given by mirror, proxy, or
// plan_id. When the repository cannot be read it returns the built-in list with live=false.
func (h *ProvisionHandler) Versions(c *gin.Context) {
	q := service.VersionsQuery{
		Mirror:  c.Query("mirror"),
		Proxy:   c.Query("proxy"),
		PlanID:  c.Query("plan_id"),
		Refresh: c.Query("refresh") == "1",
	}
	if c.Request.Method == http.MethodPost {
		if err := c.ShouldBindJSON(&q); err != nil {
			utils.ApiError(c, http.StatusBadRequest, "invalid version request")
			return
		}
	}
	view, err := h.svc.KubernetesVersions(c.Request.Context(), q)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, view, "")
}

func (h *ProvisionHandler) CheckPackageMirror(c *gin.Context) {
	var in service.PackageMirrorCheckInput
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid package mirror check")
		return
	}
	result, err := h.svc.CheckPackageMirror(c.Request.Context(), in)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, result, "")
}

// UpdateHost edits a host. An empty secret keeps the stored one.
func (h *ProvisionHandler) UpdateHost(c *gin.Context) {
	var in service.HostInput
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid host")
		return
	}
	item, err := h.svc.UpdateHost(c.Param("id"), in)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, item, "updated")
}

// UpdatePlan edits a plan that has never installed anything.
func (h *ProvisionHandler) UpdatePlan(c *gin.Context) {
	var in service.PlanInput
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid plan")
		return
	}
	item, err := h.svc.UpdatePlan(c.Param("id"), in)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, item, "updated")
}

func (h *ProvisionHandler) ListHosts(c *gin.Context) {
	items, err := h.svc.ListHosts()
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	utils.ApiSuccess(c, items, "")
}

func (h *ProvisionHandler) CreateHost(c *gin.Context) {
	var in service.HostInput
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid host")
		return
	}
	item, err := h.svc.CreateHost(in)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, item, "created")
}

func (h *ProvisionHandler) DeleteHost(c *gin.Context) {
	if err := h.svc.DeleteHost(c.Param("id")); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"deleted": true}, "")
}

func (h *ProvisionHandler) ListPlans(c *gin.Context) {
	items, err := h.svc.ListPlans()
	if err != nil {
		utils.ApiError(c, http.StatusInternalServerError, err.Error())
		return
	}
	utils.ApiSuccess(c, items, "")
}

func (h *ProvisionHandler) CreatePlan(c *gin.Context) {
	var in service.PlanInput
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid plan")
		return
	}
	item, err := h.svc.CreatePlan(in)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, item, "created")
}

func (h *ProvisionHandler) DeletePlan(c *gin.Context) {
	if err := h.svc.DeletePlan(c.Param("id")); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"deleted": true}, "")
}

func (h *ProvisionHandler) GetPlan(c *gin.Context) {
	item, err := h.svc.GetPlan(c.Param("id"))
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, err.Error())
		return
	}
	utils.ApiSuccess(c, item, "")
}

// RunPlan starts a deploy. Body {"mode":"resume"} continues from the failed step, {"mode":"check"}
// runs only the preflight checks, and anything else starts over.
func (h *ProvisionHandler) RunPlan(c *gin.Context) {
	var body struct {
		Mode               string  `json:"mode"`
		CNIImageRepository *string `json:"cni_image_repository"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		utils.ApiError(c, http.StatusBadRequest, "invalid run request")
		return
	}
	var err error
	if body.CNIImageRepository != nil {
		if body.Mode != "resume" {
			utils.ApiError(c, http.StatusBadRequest, "a network plugin repository override requires resume mode")
			return
		}
		err = h.svc.ResumeWithCNIRepository(c.Param("id"), *body.CNIImageRepository)
	} else {
		err = h.svc.Start(c.Param("id"), body.Mode)
	}
	if err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"started": true}, "started")
}

// ScalePlan adds or removes workers on a finished install.
func (h *ProvisionHandler) ScalePlan(c *gin.Context) {
	var body struct {
		AddWorkerIDs    []string `json:"add_worker_ids"`
		RemoveWorkerIDs []string `json:"remove_worker_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid scale request")
		return
	}
	if err := h.svc.StartScale(c.Param("id"), body.AddWorkerIDs, body.RemoveWorkerIDs); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"started": true}, "started")
}

// UninstallPlan resets every node in the plan. delete_cluster defaults to true and
// removes the imported cluster from CiliKube after the resets succeed.
func (h *ProvisionHandler) UninstallPlan(c *gin.Context) {
	var body struct {
		DeleteCluster *bool `json:"delete_cluster"`
	}
	if err := c.ShouldBindJSON(&body); err != nil && !errors.Is(err, io.EOF) {
		utils.ApiError(c, http.StatusBadRequest, "invalid uninstall request")
		return
	}
	deleteCluster := true
	if body.DeleteCluster != nil {
		deleteCluster = *body.DeleteCluster
	}
	if err := h.svc.StartUninstall(c.Param("id"), deleteCluster); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"started": true}, "started")
}

// UpgradePlan upgrades the cluster. Body {"version":"1.33.1"}; the same version again resumes
// an upgrade that failed.
func (h *ProvisionHandler) UpgradePlan(c *gin.Context) {
	var body struct {
		Version string `json:"version"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid upgrade request")
		return
	}
	if err := h.svc.StartUpgrade(c.Param("id"), body.Version); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"started": true}, "started")
}

// AbandonUpgrade drops an unfinished upgrade that has not changed any node yet.
func (h *ProvisionHandler) AbandonUpgrade(c *gin.Context) {
	if err := h.svc.AbandonUpgrade(c.Param("id")); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"abandoned": true}, "abandoned")
}

// InstallAddons installs add-ons on a finished cluster. Body {"addons":["metrics-server"]}.
func (h *ProvisionHandler) InstallAddons(c *gin.Context) {
	var body struct {
		Addons []string `json:"addons"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		utils.ApiError(c, http.StatusBadRequest, "invalid add-on request")
		return
	}
	if err := h.svc.StartAddons(c.Param("id"), body.Addons); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"started": true}, "started")
}

func (h *ProvisionHandler) ListBackups(c *gin.Context) {
	items, err := h.svc.ListBackups(c.Param("id"))
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, err.Error())
		return
	}
	utils.ApiSuccess(c, items, "")
}

// CreateBackup starts an etcd snapshot on the first control plane.
func (h *ProvisionHandler) CreateBackup(c *gin.Context) {
	if err := h.svc.StartBackup(c.Param("id")); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"started": true}, "started")
}

// DeleteBackup removes the snapshot file when it can and always removes the record.
func (h *ProvisionHandler) DeleteBackup(c *gin.Context) {
	removed, warning, err := h.svc.DeleteBackup(c.Request.Context(), c.Param("id"), c.Param("bid"))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"deleted": true, "file_removed": removed, "warning": warning}, "")
}

// DownloadBackup streams the snapshot from the control plane. Errors before the first byte are
// JSON. A failure mid-stream leaves the body shorter than Content-Length, so the server closes
// the connection and the client sees a truncated download; X-Content-SHA256 lets it verify.
func (h *ProvisionHandler) DownloadBackup(c *gin.Context) {
	item, err := h.svc.BackupForDownload(c.Param("id"), c.Param("bid"))
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, err.Error())
		return
	}
	header := c.Writer.Header()
	header.Set("Content-Type", "application/octet-stream")
	header.Set("Content-Disposition", `attachment; filename="`+item.Name+`.db"`)
	header.Set("Content-Length", strconv.FormatInt(item.SizeBytes, 10))
	header.Set("X-Content-SHA256", item.SHA256)
	w := &countingWriter{w: c.Writer}
	if err := h.svc.DownloadBackup(c.Request.Context(), c.Param("id"), c.Param("bid"), w); err != nil {
		if w.n == 0 {
			for _, k := range []string{"Content-Type", "Content-Disposition", "Content-Length", "X-Content-SHA256"} {
				header.Del(k)
			}
			utils.ApiError(c, http.StatusBadGateway, err.Error())
			return
		}
		_ = c.Error(err)
		c.Abort()
	}
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	cw.n += int64(n)
	return n, err
}

// RestoreBackup restores etcd from a backup. Only single control plane plans are accepted.
func (h *ProvisionHandler) RestoreBackup(c *gin.Context) {
	if err := h.svc.StartRestore(c.Param("id"), c.Param("bid")); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"started": true}, "started")
}

func (h *ProvisionHandler) CancelPlan(c *gin.Context) {
	if err := h.svc.Cancel(c.Param("id")); err != nil {
		utils.ApiError(c, http.StatusConflict, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"canceled": true}, "canceled")
}

func (h *ProvisionHandler) CheckHost(c *gin.Context) {
	item, err := h.svc.CheckHost(c.Request.Context(), c.Param("id"))
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, item, "")
}

func (h *ProvisionHandler) ForgetHostKey(c *gin.Context) {
	if err := h.svc.ForgetHostKey(c.Param("id")); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, gin.H{"cleared": true}, "")
}

func (h *ProvisionHandler) Schedules(c *gin.Context) {
	items, err := h.svc.Schedules(c.Param("id"))
	if err != nil {
		utils.ApiError(c, http.StatusNotFound, err.Error())
		return
	}
	utils.ApiSuccess(c, items, "")
}

func (h *ProvisionHandler) SetSchedule(c *gin.Context) {
	var in service.ScheduleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	row, err := h.svc.SetSchedule(c.Param("id"), c.Param("kind"), in)
	if err != nil {
		utils.ApiError(c, http.StatusBadRequest, err.Error())
		return
	}
	utils.ApiSuccess(c, row, "")
}

func (h *ProvisionHandler) ListBundles(c *gin.Context) {
	rows, err := h.svc.ListBundles()
	if err != nil {
		utils.ApiError(c, 500, err.Error())
		return
	}
	utils.ApiSuccess(c, rows, "")
}
func (h *ProvisionHandler) OfflineState(c *gin.Context) {
	state, err := h.svc.OfflineState(c.Param("id"))
	if err != nil {
		utils.ApiError(c, 404, err.Error())
		return
	}
	utils.ApiSuccess(c, state, "")
}
func (h *ProvisionHandler) BindBundle(c *gin.Context) {
	var in struct {
		BundleID *string `json:"bundle_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, 400, err.Error())
		return
	}
	if err := h.svc.BindBundle(c.Param("id"), *in.BundleID); err != nil {
		utils.ApiError(c, 409, err.Error())
		return
	}
	utils.ApiSuccess(c, true, "")
}
func (h *ProvisionHandler) BuildBundle(c *gin.Context) {
	var in struct {
		HostID string `json:"host_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		utils.ApiError(c, 400, err.Error())
		return
	}
	if err := h.svc.StartBundleBuild(c.Param("id"), in.HostID); err != nil {
		utils.ApiError(c, 409, err.Error())
		return
	}
	utils.ApiSuccess(c, true, "")
}
func (h *ProvisionHandler) UploadBundle(c *gin.Context) {
	rc := http.NewResponseController(c.Writer)
	deadline := time.Now().Add(2 * time.Hour)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.MaxBundleBytes)
	row, err := h.svc.SaveBundle(c.Request.Body)
	if err != nil {
		utils.ApiError(c, 400, err.Error())
		return
	}
	utils.ApiSuccess(c, row, "")
}
func (h *ProvisionHandler) DownloadBundle(c *gin.Context) {
	id := c.Param("bundle")
	f, err := h.svc.OpenBundle(id)
	if err != nil {
		utils.ApiError(c, 404, "bundle not found")
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		utils.ApiError(c, 500, err.Error())
		return
	}
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(2 * time.Hour))
	name := "cilikube-" + id[:12] + ".tar"
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Header("Content-Type", "application/x-tar")
	c.Header("X-Content-SHA256", id)
	http.ServeContent(c.Writer, c.Request, name, stat.ModTime(), f)
}
