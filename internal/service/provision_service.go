package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ciliverse/cilikube/internal/models"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	k8sVersionRE  = regexp.MustCompile(`^1\.(2[4-9]|[3-9][0-9])\.\d+$`)
	repoRE        = regexp.MustCompile(`^[a-z0-9][a-z0-9.:/_-]{2,200}$`)
	dnsRE         = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+$`)
	clusterNameRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	ifaceRE       = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,15}$`)
	certKeyRE     = regexp.MustCompile(`^[a-f0-9]{32,64}$`)
	imageRefRE    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,254}$`)
	noProxyRE     = regexp.MustCompile(`^[A-Za-z0-9.*:/_\[\]-]{1,253}$`)
	aptMirrorRE   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+(:[0-9]{1,5})?$`)
	supportedOS   = []string{"ubuntu", "debian", "rocky", "almalinux", "centos", "rhel", "ol"}
)

// validateHTTPURL accepts an empty value or an absolute http(s) URL. The value lands in shell
// scripts and systemd units, so quotes, spaces, and shell metacharacters are refused.
func validateHTTPURL(label, raw string) error {
	if raw == "" {
		return nil
	}
	if strings.Contains(raw, maskedPassword) {
		return fmt.Errorf("%s still shows a masked password; enter the password again", label)
	}
	if strings.ContainsAny(raw, " \t\r\n\"'`$\\;|&<>(){}") {
		return fmt.Errorf("%s contains characters that are not allowed in a URL", label)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an http:// or https:// URL", label)
	}
	return nil
}

// ProvisionService stores hosts and plans and runs kubeadm installs over SSH.
// One deploy runs at a time; its steps are persisted so the UI can show progress
// and a failed run can resume from the step that failed.
type ProvisionService struct {
	coordinator  *store.Coordinator
	rolloutProbe rolloutProbe
	lease        atomic.Pointer[store.Lease]
	bundleDir    string

	db               *gorm.DB
	key              []byte
	clusters         *ClusterService
	dial             dialFunc
	importKubeconfig func(name, kubeconfig string) (string, error)
	deleteCluster    func(id string) error
	renewKubeconfig  func(id string, conf []byte) error
	// parallelCap overrides maxParallelHosts when positive.
	parallelCap int
	// now names backups and restore directories; nil uses time.Now.
	now func() time.Time
	// fetchIndex reads package repository indexes; nil uses HTTP.
	fetchIndex fetchFunc
	versions   versionCache

	dbMu   sync.Mutex
	fpMu   sync.Mutex
	fpSeen map[string]string

	mu        sync.Mutex
	draining  bool
	runDone   chan struct{}
	runningID string
	cancel    context.CancelFunc
}

func NewProvisionService(db *gorm.DB, encryptionKey string, clusters *ClusterService) *ProvisionService {
	return NewCoordinatedProvisionService(db, encryptionKey, clusters, nil)
}

func NewCoordinatedProvisionService(db *gorm.DB, encryptionKey string, clusters *ClusterService, coordinator *store.Coordinator) *ProvisionService {
	sum := sha256.Sum256([]byte(encryptionKey))
	svc := &ProvisionService{
		db: db, coordinator: coordinator,
		key:      sum[:],
		clusters: clusters,
	}
	svc.bundleDir = os.Getenv("CILIKUBE_BUNDLE_DIR")
	if svc.bundleDir == "" {
		svc.bundleDir = "data/provision-bundles"
	}
	svc.importKubeconfig = svc.importCreatedCluster
	svc.deleteCluster = svc.deleteImportedCluster
	if clusters != nil {
		svc.renewKubeconfig = clusters.k8sManager.RenewKubeadmCredentials
	}
	if coordinator == nil {
		svc.recoverOrphans()
	}
	svc.seedShowcaseProvision()
	return svc
}

type HostInput struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	AuthKind string `json:"auth_kind"`
	Secret   string `json:"secret"`
}

type HostView struct {
	ID                 string           `json:"id"`
	Name               string           `json:"name"`
	Address            string           `json:"address"`
	Port               int              `json:"port"`
	User               string           `json:"user"`
	AuthKind           string           `json:"auth_kind"`
	HostKeyFingerprint string           `json:"host_key_fingerprint"`
	OS                 string           `json:"os"`
	OSVersion          string           `json:"os_version"`
	Arch               string           `json:"arch"`
	Kernel             string           `json:"kernel"`
	Hostname           string           `json:"hostname"`
	CPUs               int              `json:"cpus"`
	MemoryMB           int              `json:"memory_mb"`
	SSHConnected       *bool            `json:"ssh_connected"`
	CheckReport        *PreflightReport `json:"check_report,omitempty"`
	CheckStatus        string           `json:"check_status"`
	CheckMessage       string           `json:"check_message"`
	CheckedAt          *time.Time       `json:"checked_at"`
	CreatedAt          time.Time        `json:"created_at"`
}

type PlanInput struct {
	OfflineBundleID      *string  `json:"offline_bundle_id,omitempty"`
	Name                 string   `json:"name"`
	ClusterName          string   `json:"cluster_name"`
	KubernetesVersion    string   `json:"kubernetes_version"`
	Topology             string   `json:"topology"`
	EndpointMode         string   `json:"endpoint_mode"`
	ControlPlaneEndpoint string   `json:"control_plane_endpoint"`
	APIPort              int      `json:"api_port"`
	CNI                  string   `json:"cni"`
	Runtime              string   `json:"runtime"`
	PodCIDR              string   `json:"pod_cidr"`
	ServiceCIDR          string   `json:"service_cidr"`
	ImageRepository      string   `json:"image_repository"`
	CNIImageRepository   string   `json:"cni_image_repository"`
	DNSDomain            string   `json:"dns_domain"`
	ExtraSANs            string   `json:"extra_sans"`
	VIPInterface         string   `json:"vip_interface"`
	AllowSchedule        *bool    `json:"allow_schedule"`
	KubeVIPImage         string   `json:"kube_vip_image"`
	HTTPProxy            string   `json:"http_proxy"`
	HTTPSProxy           string   `json:"https_proxy"`
	NoProxy              string   `json:"no_proxy"`
	PackageMirror        string   `json:"package_mirror"`
	AptMirror            string   `json:"apt_mirror"`
	Addons               []string `json:"addons"`
	ControlPlaneHostIDs  []string `json:"control_plane_host_ids"`
	WorkerHostIDs        []string `json:"worker_host_ids"`
	DualRoleHostIDs      []string `json:"dual_role_host_ids"`
}

// ProvisionDefaultsView is the plan form defaults plus the OS IDs and add-ons the installer accepts.
type ProvisionDefaultsView struct {
	PlanInput
	VersionPresets  []KubernetesRelease   `json:"version_presets"`
	PreflightChecks []string              `json:"preflight_checks"`
	PackageMirrors  []PackageMirrorPreset `json:"package_mirrors"`
	SupportedOS     []string              `json:"supported_os"`
	SupportedAddons []string              `json:"supported_addons"`
}

// PlanProgress summarises the steps of the latest run.
type PlanProgress struct {
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Failed    int    `json:"failed"`
	Running   int    `json:"running"`
	Phase     string `json:"phase"`
	StepKey   string `json:"step_key"`
	StepHost  string `json:"step_host"`
	StepError string `json:"step_error"`
}

type PlanView struct {
	OfflineBundleID      string   `json:"offline_bundle_id"`
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	ClusterName          string   `json:"cluster_name"`
	KubernetesVersion    string   `json:"kubernetes_version"`
	Topology             string   `json:"topology"`
	EndpointMode         string   `json:"endpoint_mode"`
	ControlPlaneEndpoint string   `json:"control_plane_endpoint"`
	APIPort              int      `json:"api_port"`
	CNI                  string   `json:"cni"`
	Runtime              string   `json:"runtime"`
	PodCIDR              string   `json:"pod_cidr"`
	ServiceCIDR          string   `json:"service_cidr"`
	ImageRepository      string   `json:"image_repository"`
	CNIImageRepository   string   `json:"cni_image_repository"`
	DNSDomain            string   `json:"dns_domain"`
	ExtraSANs            string   `json:"extra_sans"`
	VIPInterface         string   `json:"vip_interface"`
	AllowSchedule        bool     `json:"allow_schedule"`
	KubeVIPImage         string   `json:"kube_vip_image"`
	HTTPProxy            string   `json:"http_proxy"`
	HTTPSProxy           string   `json:"https_proxy"`
	NoProxy              string   `json:"no_proxy"`
	PackageMirror        string   `json:"package_mirror"`
	AptMirror            string   `json:"apt_mirror"`
	Addons               []string `json:"addons"`
	ControlPlaneIDs      []string `json:"control_plane_host_ids"`
	WorkerIDs            []string `json:"worker_host_ids"`
	DualRoleHostIDs      []string `json:"dual_role_host_ids"`
	Status               string   `json:"status"`
	TargetVersion        string   `json:"target_version"`
	// UpgradeUntouched is true while an unfinished upgrade has not changed any node yet, so it
	// can take another version or be abandoned.
	UpgradeUntouched bool         `json:"upgrade_untouched"`
	Attempt          int          `json:"attempt"`
	ClusterID        string       `json:"cluster_id"`
	Log              string       `json:"log,omitempty"`
	Progress         PlanProgress `json:"progress"`
	StartedAt        *time.Time   `json:"started_at"`
	FinishedAt       *time.Time   `json:"finished_at"`
	CreatedAt        time.Time    `json:"created_at"`
	UpdatedAt        time.Time    `json:"updated_at"`
}

type StepView struct {
	Seq         int              `json:"seq"`
	Key         string           `json:"key"`
	Phase       string           `json:"phase"`
	HostID      string           `json:"host_id"`
	HostName    string           `json:"host_name"`
	Status      string           `json:"status"`
	Message     string           `json:"message"`
	Output      string           `json:"output"`
	CheckReport *PreflightReport `json:"check_report,omitempty"`
	StartedAt   *time.Time       `json:"started_at"`
	FinishedAt  *time.Time       `json:"finished_at"`
}

type PlanDetail struct {
	PlanView
	Steps []StepView `json:"steps"`
}

func ProvisionDefaults() PlanInput {
	return PlanInput{
		ClusterName:       "kubernetes",
		KubernetesVersion: defaultKubernetesVersion,
		Topology:          "single",
		EndpointMode:      "node",
		APIPort:           defaultAPIPort,
		CNI:               "calico",
		Runtime:           "containerd",
		PodCIDR:           defaultPodCIDR,
		ServiceCIDR:       defaultServiceCIDR,
		ImageRepository:   defaultImageRepository,
		DNSDomain:         defaultDNSDomain,
		Addons:            []string{},
	}
}

func ProvisionDefaultsResponse() ProvisionDefaultsView {
	var keys []string
	for _, item := range preflightReport(hostFacts{}, "", false, PlanSpec{}, nil).Items {
		keys = append(keys, item.Key)
	}
	return ProvisionDefaultsView{
		PlanInput:       ProvisionDefaults(),
		VersionPresets:  builtinReleaseList(),
		PreflightChecks: keys,
		PackageMirrors:  packageMirrorPresets,
		SupportedOS:     append([]string{}, supportedOS...),
		SupportedAddons: append([]string{}, supportedAddons...),
	}
}

func (s *ProvisionService) ready() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("provision store is not available")
	}
	return nil
}

// recoverInterrupted marks runs that were cut off by an API restart as failed so they can be resumed.
func (s *ProvisionService) recoverInterrupted(db *gorm.DB) error {
	if err := db.Model(&store.ProvisionPlan{}).Where("bundle_build_status = ?", "building").Updates(map[string]any{"bundle_build_status": "failed", "bundle_build_message": "Interrupted by a server restart"}).Error; err != nil {
		return err
	}
	now := time.Now()
	var plans []store.ProvisionPlan
	if err := db.Where("status = ?", "running").Find(&plans).Error; err != nil {
		return err
	}
	for _, plan := range plans {
		line := now.Format("15:04:05") + " interrupted: the API server restarted during the deploy"
		log := plan.Log
		if log != "" {
			log += "\n"
		}
		if err := db.Model(&store.ProvisionPlan{}).Where("id = ? AND status = ?", plan.ID, "running").Updates(map[string]any{
			"status": "failed", "finished_at": now, "log": log + line,
		}).Error; err != nil {
			return err
		}
		if err := db.Model(&store.ProvisionStep{}).Where("plan_id = ? AND status = ?", plan.ID, "running").Updates(map[string]any{
			"status": "failed", "finished_at": now, "message": "interrupted by an API restart",
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *ProvisionService) CreateHost(in HostInput) (*HostView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	host, err := normalizeHost(in, true)
	if err != nil {
		return nil, err
	}
	if host.AuthKind == "key" {
		if _, err := sshAuth("key", host.SecretPlain); err != nil {
			return nil, err
		}
	}
	enc, err := store.Encrypt([]byte(host.SecretPlain), s.key)
	if err != nil {
		return nil, err
	}
	row := store.ProvisionHost{
		ID:       uuid.NewString(),
		Name:     host.Name,
		Address:  host.Address,
		Port:     host.Port,
		User:     host.User,
		AuthKind: host.AuthKind,
		Secret:   enc,
	}
	if err := s.write(func(db *gorm.DB) error { return db.Create(&row).Error }); err != nil {
		return nil, err
	}
	view := toHostView(row)
	return &view, nil
}

func (s *ProvisionService) ListHosts() ([]HostView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	var rows []store.ProvisionHost
	if err := s.db.Order("created_at desc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]HostView, 0, len(rows))
	for _, row := range rows {
		out = append(out, toHostView(row))
	}
	return out, nil
}

func (s *ProvisionService) DeleteHost(id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	var plans []store.ProvisionPlan
	if err := s.db.Find(&plans).Error; err != nil {
		return err
	}
	for _, plan := range plans {
		for _, used := range append(decodeIDs(plan.ControlPlaneIDs), decodeIDs(plan.WorkerIDs)...) {
			if used == id {
				return fmt.Errorf("host is used by plan %s; delete the plan first", plan.Name)
			}
		}
	}
	var res *gorm.DB
	err := s.write(func(db *gorm.DB) error {
		res = db.Delete(&store.ProvisionHost{}, "id = ?", id)
		return res.Error
	})
	if err != nil {
		return err
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("host not found")
	}
	return nil
}

// UpdateHost edits a host. An empty secret keeps the stored one. A new address or port
// clears the trusted host key, the last check result, and the collected facts, since they
// belong to the old machine.
func (s *ProvisionService) UpdateHost(id string, in HostInput) (*HostView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	_, release, err := s.acquire("host:" + id)
	if err != nil {
		return nil, err
	}
	defer release()
	var row store.ProvisionHost
	if err := s.db.First(&row, "id = ?", id).Error; err != nil {
		return nil, fmt.Errorf("host not found")
	}
	if err := s.refuseIfRunning(id); err != nil {
		return nil, err
	}
	host, err := normalizeHost(in, false)
	if err != nil {
		return nil, err
	}
	keepSecret := strings.TrimSpace(host.SecretPlain) == ""
	if keepSecret && host.AuthKind != row.AuthKind {
		return nil, fmt.Errorf("secret is required when the auth kind changes")
	}
	var count int64
	if err := s.db.Model(&store.ProvisionHost{}).Where("name = ? AND id <> ?", host.Name, id).Count(&count).Error; err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, fmt.Errorf("a host named %s already exists", host.Name)
	}
	updates := map[string]any{
		"name": host.Name, "address": host.Address, "port": host.Port, "user": host.User, "auth_kind": host.AuthKind,
	}
	if !keepSecret {
		if host.AuthKind == "key" {
			if _, err := sshAuth("key", host.SecretPlain); err != nil {
				return nil, err
			}
		}
		enc, err := store.Encrypt([]byte(host.SecretPlain), s.key)
		if err != nil {
			return nil, err
		}
		updates["secret"] = enc
	}
	moved := host.Address != row.Address || host.Port != row.Port
	if moved {
		updates["host_key_fingerprint"] = ""
		for k, v := range (hostFacts{}).columns() {
			updates[k] = v
		}
	}
	if moved || !keepSecret || host.User != row.User || host.AuthKind != row.AuthKind {
		updates["ssh_connected"] = nil
		updates["check_status"] = ""
		updates["check_report"] = ""
		updates["check_message"] = ""
		updates["checked_at"] = nil
	}
	if err := s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionHost{}).Where("id = ?", id).Updates(updates).Error
	}); err != nil {
		return nil, err
	}
	if moved {
		s.fpMu.Lock()
		delete(s.fpSeen, id)
		s.fpMu.Unlock()
	}
	var saved store.ProvisionHost
	if err := s.db.First(&saved, "id = ?", id).Error; err != nil {
		return nil, err
	}
	view := toHostView(saved)
	return &view, nil
}

// refuseIfRunning fails when a running plan uses the host.
func (s *ProvisionService) refuseIfRunning(hostID string) error {
	var plans []store.ProvisionPlan
	if err := s.db.Where("status = ?", "running").Find(&plans).Error; err != nil {
		return err
	}
	for _, plan := range plans {
		for _, used := range append(decodeIDs(plan.ControlPlaneIDs), decodeIDs(plan.WorkerIDs)...) {
			if used == hostID {
				return fmt.Errorf("host is used by running plan %s", plan.Name)
			}
		}
	}
	return nil
}

// CheckHost connects to the host, collects facts, and stores them on the host row.
func (s *ProvisionService) CheckHost(ctx context.Context, id string) (*HostView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if err := s.refuseIfRunning(id); err != nil {
		return nil, err
	}
	h, err := s.loadHost(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	spec, err := s.checkSpec(h)
	if err != nil {
		return nil, err
	}
	facts, err := s.collectFacts(ctx, h, spec)
	report := preflightReport(facts, "", false, spec, err)
	if werr := s.recordHostCheck(h, facts, err, report); werr != nil {
		return nil, werr
	}
	var row store.ProvisionHost
	if err := s.db.First(&row, "id = ?", id).Error; err != nil {
		return nil, err
	}
	view := toHostView(row)
	return &view, nil
}

// Both the inventory check and a plan preflight update the same observation.
func (s *ProvisionService) recordHostCheck(h loadedHost, facts hostFacts, probeErr error, report PreflightReport) error {
	if errors.Is(probeErr, context.Canceled) {
		return probeErr
	}
	updates := map[string]any{"checked_at": time.Now(), "ssh_connected": true, "check_report": report.encoded()}
	status := "ok"
	if probeErr != nil {
		var dialErr *sshConnectError
		updates["ssh_connected"] = !errors.As(probeErr, &dialErr)
		updates["check_message"] = trimText(probeErr.Error(), 2000)
		status = "fail"
	} else {
		for k, v := range facts.columns() {
			updates[k] = v
		}
		fatal, warn := report.problems()
		notice := report.notice(warn)
		updates["check_message"] = strings.TrimSuffix(strings.Join(append(fatal, notice), "; "), "; ")
		if len(fatal) > 0 {
			status = "fail"
		} else if notice != "" {
			status = "warn"
		}
	}
	updates["check_status"] = status
	return s.write(func(db *gorm.DB) error {
		// An edit during a slow probe invalidates results from the old SSH login.
		res := db.Model(&store.ProvisionHost{}).Where(&h.row, "id", "address", "port", "user", "secret").Updates(updates)
		if res.Error == nil && res.RowsAffected == 0 {
			return fmt.Errorf("host changed during the check; check the current login again")
		}
		return res.Error
	})
}

func (s *ProvisionService) CreatePlan(in PlanInput) (*PlanView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	row, err := s.planRow(&in, "")
	if err != nil {
		return nil, err
	}
	row.ID = uuid.NewString()
	row.Status = "draft"
	if err := s.write(func(db *gorm.DB) error { return db.Create(&row).Error }); err != nil {
		return nil, err
	}
	view := toPlanView(row, nil)
	return &view, nil
}

// UpdatePlan edits a plan that has never installed anything: draft, checked, or a check
// that failed or was canceled before any install attempt. The plan returns to draft and its
// steps are cleared, so the old preflight result does not stand for the new settings.
// A proxy or mirror URL sent back exactly as the masked view keeps the stored password.
func (s *ProvisionService) UpdatePlan(id string, in PlanInput) (*PlanView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.lockEdit(id)
	if err != nil {
		return nil, err
	}
	defer release()
	var current store.ProvisionPlan
	if err := s.db.First(&current, "id = ?", id).Error; err != nil {
		return nil, fmt.Errorf("plan not found")
	}
	if err := planEditable(current); err != nil {
		return nil, err
	}
	if in.OfflineBundleID == nil {
		in.OfflineBundleID = &current.OfflineBundleID
	}
	in.HTTPProxy = unmaskURL(strings.TrimSpace(in.HTTPProxy), current.HTTPProxy)
	in.HTTPSProxy = unmaskURL(strings.TrimSpace(in.HTTPSProxy), current.HTTPSProxy)
	in.PackageMirror = unmaskURL(strings.TrimSpace(in.PackageMirror), current.PackageMirror)
	row, err := s.planRow(&in, id)
	if err != nil {
		return nil, err
	}
	row.Status = "draft"
	fields := []string{
		"Name", "OfflineBundleID", "ClusterName", "KubernetesVersion", "Topology", "EndpointMode", "ControlPlaneEndpoint",
		"APIPort", "CNI", "Runtime", "PodCIDR", "ServiceCIDR", "ImageRepository", "CNIImageRepository", "DNSDomain", "ExtraSANs",
		"VIPInterface", "AllowSchedule", "KubeVIPImage", "HTTPProxy", "HTTPSProxy", "NoProxy", "PackageMirror",
		"AptMirror", "Addons", "ControlPlaneIDs", "WorkerIDs", "DualRoleIDs", "Status", "Log", "StartedAt", "FinishedAt",
	}
	if err := s.write(func(db *gorm.DB) error {
		// The status guard closes the gap between the check above and a Start that began meanwhile.
		res := db.Model(&store.ProvisionPlan{}).Where("id = ? AND status = ? AND attempt = 0", id, current.Status).
			Select(fields).Updates(&row)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("plan changed while it was being edited; reload and try again")
		}
		return db.Where("plan_id = ?", id).Delete(&store.ProvisionStep{}).Error
	}); err != nil {
		return nil, err
	}
	var saved store.ProvisionPlan
	if err := s.db.First(&saved, "id = ?", id).Error; err != nil {
		return nil, err
	}
	view := toPlanView(saved, nil)
	return &view, nil
}

func planEditable(plan store.ProvisionPlan) error {
	switch plan.Status {
	case "draft", "checked", "failed", "canceled":
		if plan.Attempt == 0 {
			return nil
		}
		return fmt.Errorf("plan has already run an install; only a plan that never installed can be edited")
	default:
		return fmt.Errorf("plan cannot be edited from status %s", plan.Status)
	}
}

// planRow applies defaults, validates the input, and builds the row without ID or status.
// selfID excludes the plan being edited from the name uniqueness check.
func (s *ProvisionService) planRow(in *PlanInput, selfID string) (store.ProvisionPlan, error) {
	applyPlanDefaults(in)
	if err := validatePlanShape(*in); err != nil {
		return store.ProvisionPlan{}, err
	}
	if err := s.hostsExist(append(append([]string{}, in.ControlPlaneHostIDs...), in.WorkerHostIDs...)); err != nil {
		return store.ProvisionPlan{}, err
	}
	if err := s.endpointNotANode(*in); err != nil {
		return store.ProvisionPlan{}, err
	}
	addons, err := normalizeAddons(in.Addons)
	if err != nil {
		return store.ProvisionPlan{}, err
	}
	cp, _ := json.Marshal(in.ControlPlaneHostIDs)
	wk, _ := json.Marshal(in.WorkerHostIDs)
	dual, _ := json.Marshal(in.DualRoleHostIDs)
	row := store.ProvisionPlan{
		Name:                 strings.TrimSpace(in.Name),
		ClusterName:          in.ClusterName,
		KubernetesVersion:    strings.TrimPrefix(strings.TrimSpace(in.KubernetesVersion), "v"),
		Topology:             in.Topology,
		EndpointMode:         in.EndpointMode,
		ControlPlaneEndpoint: strings.TrimSpace(in.ControlPlaneEndpoint),
		APIPort:              in.APIPort,
		CNI:                  in.CNI,
		Runtime:              in.Runtime,
		PodCIDR:              strings.TrimSpace(in.PodCIDR),
		ServiceCIDR:          strings.TrimSpace(in.ServiceCIDR),
		ImageRepository:      strings.TrimSpace(in.ImageRepository),
		CNIImageRepository:   in.CNIImageRepository,
		DNSDomain:            strings.TrimSpace(in.DNSDomain),
		ExtraSANs:            strings.TrimSpace(in.ExtraSANs),
		VIPInterface:         strings.TrimSpace(in.VIPInterface),
		AllowSchedule:        boolVal(in.AllowSchedule),
		KubeVIPImage:         strings.TrimSpace(in.KubeVIPImage),
		HTTPProxy:            in.HTTPProxy,
		HTTPSProxy:           in.HTTPSProxy,
		NoProxy:              in.NoProxy,
		PackageMirror:        in.PackageMirror,
		AptMirror:            in.AptMirror,
		Addons:               encodeAddons(addons),
		ControlPlaneIDs:      string(cp),
		WorkerIDs:            string(wk),
		DualRoleIDs:          string(dual),
	}
	if in.OfflineBundleID != nil && *in.OfflineBundleID != "" {
		row.OfflineBundleID = *in.OfflineBundleID
		spec := specFromPlan(&row)
		if err := s.configureOffline(&row, &spec); err != nil {
			return store.ProvisionPlan{}, err
		}
	}
	var count int64
	if err := s.db.Model(&store.ProvisionPlan{}).Where("name = ? AND id <> ?", row.Name, selfID).Count(&count).Error; err != nil {
		return store.ProvisionPlan{}, err
	}
	if count > 0 {
		return store.ProvisionPlan{}, fmt.Errorf("a plan named %s already exists", row.Name)
	}
	return row, nil
}

func (s *ProvisionService) ListPlans() ([]PlanView, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	var rows []store.ProvisionPlan
	if err := s.db.Order("created_at desc").Find(&rows).Error; err != nil {
		return nil, err
	}
	var steps []store.ProvisionStep
	if err := s.db.Select("plan_id", "seq", "key", "phase", "host_name", "status", "message").Order("seq").Find(&steps).Error; err != nil {
		return nil, err
	}
	byPlan := map[string][]store.ProvisionStep{}
	for _, step := range steps {
		byPlan[step.PlanID] = append(byPlan[step.PlanID], step)
	}
	out := make([]PlanView, 0, len(rows))
	for _, row := range rows {
		view := toPlanView(row, byPlan[row.ID])
		view.Log = ""
		out = append(out, view)
	}
	return out, nil
}

func (s *ProvisionService) GetPlan(id string) (*PlanDetail, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	var row store.ProvisionPlan
	if err := s.db.First(&row, "id = ?", id).Error; err != nil {
		return nil, fmt.Errorf("plan not found")
	}
	var steps []store.ProvisionStep
	if err := s.db.Where("plan_id = ?", id).Order("seq").Find(&steps).Error; err != nil {
		return nil, err
	}
	detail := &PlanDetail{PlanView: toPlanView(row, steps), Steps: make([]StepView, 0, len(steps))}
	for _, step := range steps {
		detail.Steps = append(detail.Steps, StepView{
			Seq: step.Seq, Key: step.Key, Phase: step.Phase, HostID: step.HostID, HostName: step.HostName,
			Status: step.Status, Message: step.Message, Output: step.Output, CheckReport: decodePreflight(step.CheckReport),
			StartedAt: step.StartedAt, FinishedAt: step.FinishedAt,
		})
	}
	return detail, nil
}

func (s *ProvisionService) DeletePlan(id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	release, err := s.lockEdit(id)
	if err != nil {
		return err
	}
	defer release()
	var row store.ProvisionPlan
	if err := s.db.First(&row, "id = ?", id).Error; err != nil {
		return fmt.Errorf("plan not found")
	}
	if row.Status == "running" {
		return fmt.Errorf("plan is running")
	}
	var backups int64
	if err := s.db.Model(&store.ProvisionBackup{}).
		Where("plan_id = ? AND remote_path <> ''", id).Count(&backups).Error; err != nil {
		return err
	}
	if backups > 0 {
		return fmt.Errorf("plan has backup files; delete its backups first")
	}
	return s.write(func(db *gorm.DB) error {
		if err := db.Where("plan_id = ?", id).Delete(&store.ProvisionStep{}).Error; err != nil {
			return err
		}
		if err := db.Where("plan_id = ?", id).Delete(&store.ProvisionBackup{}).Error; err != nil {
			return err
		}
		if err := db.Where("plan_id = ?", id).Delete(&store.ProvisionSchedule{}).Error; err != nil {
			return err
		}
		return db.Delete(&row).Error
	})
}

// write serialises database writes and retries briefly when SQLite reports a lock held by a
// reader, so step status is not lost while the UI polls.
func (s *ProvisionService) write(fn func(db *gorm.DB) error) error {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if lease := s.lease.Load(); lease != nil {
		return lease.Fenced(s.db, fn)
	}
	var err error
	for attempt := 0; attempt < 40; attempt++ {
		err = fn(s.db)
		if err == nil || !isSQLiteBusy(err) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}

func isSQLiteBusy(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "locked") || strings.Contains(msg, "busy")
}

type loadedHost struct {
	row    store.ProvisionHost
	secret string
}

func (s *ProvisionService) loadHost(id string) (loadedHost, error) {
	var row store.ProvisionHost
	if err := s.db.First(&row, "id = ?", id).Error; err != nil {
		return loadedHost{}, fmt.Errorf("host %s not found", id)
	}
	raw, err := store.Decrypt(row.Secret, s.key)
	if err != nil {
		return loadedHost{}, fmt.Errorf("host %s secret: %w", row.Name, err)
	}
	return loadedHost{row: row, secret: string(raw)}, nil
}

func (s *ProvisionService) hostsExist(ids []string) error {
	for _, id := range ids {
		var n int64
		if err := s.db.Model(&store.ProvisionHost{}).Where("id = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("host %s not found", id)
		}
	}
	return nil
}

type normalizedHost struct {
	Name, Address, User, AuthKind, SecretPlain string
	Port                                       int
}

func normalizeHost(in HostInput, requireSecret bool) (normalizedHost, error) {
	h := normalizedHost{
		Name:        strings.TrimSpace(in.Name),
		Address:     strings.TrimSpace(in.Address),
		Port:        in.Port,
		User:        strings.TrimSpace(in.User),
		AuthKind:    strings.TrimSpace(in.AuthKind),
		SecretPlain: in.Secret,
	}
	if h.Name == "" || h.Address == "" || h.User == "" {
		return h, fmt.Errorf("name, address, and user are required")
	}
	if h.Port == 0 {
		h.Port = 22
	}
	if h.Port < 1 || h.Port > 65535 {
		return h, fmt.Errorf("port must be 1-65535")
	}
	if h.AuthKind == "" {
		h.AuthKind = "password"
	}
	if h.AuthKind != "password" && h.AuthKind != "key" {
		return h, fmt.Errorf("auth kind must be password or key")
	}
	if requireSecret && strings.TrimSpace(h.SecretPlain) == "" {
		return h, fmt.Errorf("secret is required")
	}
	return h, nil
}

func applyPlanDefaults(in *PlanInput) {
	def := ProvisionDefaults()
	in.CNIImageRepository = strings.TrimRight(strings.TrimSpace(in.CNIImageRepository), "/")
	if strings.TrimSpace(in.KubernetesVersion) == "" {
		in.KubernetesVersion = def.KubernetesVersion
	}
	if strings.TrimSpace(in.Topology) == "" {
		in.Topology = def.Topology
	}
	if strings.TrimSpace(in.CNI) == "" {
		in.CNI = def.CNI
	}
	if strings.TrimSpace(in.Runtime) == "" {
		in.Runtime = def.Runtime
	}
	if strings.TrimSpace(in.PodCIDR) == "" {
		in.PodCIDR = def.PodCIDR
	}
	if strings.TrimSpace(in.ServiceCIDR) == "" {
		in.ServiceCIDR = def.ServiceCIDR
	}
	if in.APIPort == 0 {
		in.APIPort = def.APIPort
	}
	if strings.TrimSpace(in.ImageRepository) == "" {
		in.ImageRepository = def.ImageRepository
	}
	if strings.TrimSpace(in.DNSDomain) == "" {
		in.DNSDomain = def.DNSDomain
	}
	if strings.TrimSpace(in.EndpointMode) == "" {
		if in.Topology == "ha" {
			in.EndpointMode = "vip"
		} else {
			in.EndpointMode = def.EndpointMode
		}
	}
	if strings.TrimSpace(in.ClusterName) == "" {
		in.ClusterName = sanitizeClusterName(in.Name)
	}
	in.KubeVIPImage = strings.TrimSpace(in.KubeVIPImage)
	in.HTTPProxy = strings.TrimSpace(in.HTTPProxy)
	in.HTTPSProxy = strings.TrimSpace(in.HTTPSProxy)
	in.NoProxy = strings.Join(splitSANs(in.NoProxy), ",")
	in.PackageMirror = strings.TrimRight(strings.TrimSpace(in.PackageMirror), "/")
	mirror := strings.TrimSpace(in.AptMirror)
	mirror = strings.TrimPrefix(strings.TrimPrefix(mirror, "https://"), "http://")
	in.AptMirror = strings.ToLower(strings.TrimRight(mirror, "/"))
	// Older callers specify one scheduling policy for all control planes.
	if in.DualRoleHostIDs == nil {
		allow := strings.TrimSpace(in.Topology) == "single" && len(in.WorkerHostIDs) == 0
		if in.AllowSchedule != nil {
			allow = *in.AllowSchedule
		}
		in.DualRoleHostIDs = []string{}
		if allow {
			in.DualRoleHostIDs = append(in.DualRoleHostIDs, in.ControlPlaneHostIDs...)
		}
	}
	all := len(in.ControlPlaneHostIDs) > 0 && len(in.ControlPlaneHostIDs) == len(in.DualRoleHostIDs)
	in.AllowSchedule = &all
}

func validatePlanShape(in PlanInput) error {
	if strings.TrimSpace(in.Name) == "" {
		return fmt.Errorf("name is required")
	}
	version := strings.TrimPrefix(strings.TrimSpace(in.KubernetesVersion), "v")
	if !k8sVersionRE.MatchString(version) {
		return fmt.Errorf("kubernetes version must look like 1.32.2")
	}
	switch in.Topology {
	case "single":
		if len(in.ControlPlaneHostIDs) != 1 {
			return fmt.Errorf("single topology needs exactly 1 control plane")
		}
		if in.EndpointMode == "vip" {
			return fmt.Errorf("kube-vip is only used for high availability")
		}
	case "ha":
		if len(in.ControlPlaneHostIDs) != 3 {
			return fmt.Errorf("high availability needs exactly 3 control planes")
		}
		if in.EndpointMode != "vip" && in.EndpointMode != "external" {
			return fmt.Errorf("high availability needs kube-vip or an external load balancer")
		}
	default:
		return fmt.Errorf("topology must be single or ha")
	}
	if in.EndpointMode != "node" && in.EndpointMode != "vip" && in.EndpointMode != "external" {
		return fmt.Errorf("endpoint mode must be node, vip, or external")
	}
	if in.EndpointMode == "vip" || in.EndpointMode == "external" {
		if net.ParseIP(strings.TrimSpace(in.ControlPlaneEndpoint)) == nil {
			return fmt.Errorf("control plane endpoint must be an IP address")
		}
	}
	if in.EndpointMode == "node" && strings.TrimSpace(in.ControlPlaneEndpoint) != "" && net.ParseIP(in.ControlPlaneEndpoint) == nil {
		return fmt.Errorf("control plane endpoint must be an IP address")
	}
	if in.APIPort < 1 || in.APIPort > 65535 {
		return fmt.Errorf("api port must be 1-65535")
	}
	switch in.CNI {
	case "calico", "flannel", "cilium":
	default:
		return fmt.Errorf("cni must be calico, flannel, or cilium")
	}
	if in.Runtime != "containerd" {
		return fmt.Errorf("runtime must be containerd")
	}
	if _, _, err := net.ParseCIDR(strings.TrimSpace(in.PodCIDR)); err != nil {
		return fmt.Errorf("pod CIDR: %w", err)
	}
	if _, _, err := net.ParseCIDR(strings.TrimSpace(in.ServiceCIDR)); err != nil {
		return fmt.Errorf("service CIDR: %w", err)
	}
	if cidrsOverlap(in.PodCIDR, in.ServiceCIDR) {
		return fmt.Errorf("pod CIDR and service CIDR overlap")
	}
	if err := validateCNIRepository(in.CNI, in.CNIImageRepository); err != nil {
		return err
	}
	if !repoRE.MatchString(in.ImageRepository) {
		return fmt.Errorf("image repository is not a host/path")
	}
	if !dnsRE.MatchString(in.DNSDomain) {
		return fmt.Errorf("dns domain is invalid")
	}
	if !clusterNameRE.MatchString(in.ClusterName) {
		return fmt.Errorf("cluster name must be a DNS label")
	}
	if in.VIPInterface != "" && !ifaceRE.MatchString(in.VIPInterface) {
		return fmt.Errorf("vip interface name is invalid")
	}
	if img := strings.TrimSpace(in.KubeVIPImage); img != "" && !imageRefRE.MatchString(img) {
		return fmt.Errorf("kube-vip image is not an image reference")
	}
	for _, san := range splitSANs(in.ExtraSANs) {
		if net.ParseIP(san) == nil && !dnsRE.MatchString(san) && !clusterNameRE.MatchString(san) {
			return fmt.Errorf("extra SAN %s is not an IP or DNS name", san)
		}
	}
	if err := validateHTTPURL("http proxy", in.HTTPProxy); err != nil {
		return err
	}
	if err := validateHTTPURL("https proxy", in.HTTPSProxy); err != nil {
		return err
	}
	for _, entry := range splitSANs(in.NoProxy) {
		if !noProxyRE.MatchString(entry) {
			return fmt.Errorf("no_proxy entry %s is not a host, domain, IP, or CIDR", entry)
		}
	}
	if err := validateHTTPURL("package mirror", in.PackageMirror); err != nil {
		return err
	}
	if in.AptMirror != "" && !aptMirrorRE.MatchString(in.AptMirror) {
		return fmt.Errorf("apt mirror must be a host name such as mirrors.aliyun.com")
	}
	seen := map[string]bool{}
	for _, id := range append(append([]string{}, in.ControlPlaneHostIDs...), in.WorkerHostIDs...) {
		if id == "" || seen[id] {
			return fmt.Errorf("each host can only be used once in a plan")
		}
		seen[id] = true
	}
	for i, id := range in.DualRoleHostIDs {
		if !slices.Contains(in.ControlPlaneHostIDs, id) || slices.Contains(in.DualRoleHostIDs[:i], id) {
			return fmt.Errorf("dual-role hosts must be distinct selected control planes")
		}
	}
	return nil
}

func (s *ProvisionService) endpointNotANode(in PlanInput) error {
	if in.EndpointMode != "vip" {
		return nil
	}
	ids := append(append([]string{}, in.ControlPlaneHostIDs...), in.WorkerHostIDs...)
	var hosts []store.ProvisionHost
	if err := s.db.Where("id IN ?", ids).Find(&hosts).Error; err != nil {
		return err
	}
	for _, h := range hosts {
		if h.Address == in.ControlPlaneEndpoint {
			return fmt.Errorf("kube-vip address must not be one of the node addresses")
		}
	}
	return nil
}

func toHostView(row store.ProvisionHost) HostView {
	// Before ssh_connected was stored, only successful fact collection could yield ok or warn.
	if row.SSHConnected == nil && (row.CheckStatus == "ok" || row.CheckStatus == "warn") {
		connected := true
		row.SSHConnected = &connected
	}
	return HostView{
		ID: row.ID, Name: row.Name, Address: row.Address, Port: row.Port,
		User: row.User, AuthKind: row.AuthKind, HostKeyFingerprint: row.HostKeyFingerprint,
		OS: row.OS, OSVersion: row.OSVersion, Arch: row.Arch, Kernel: row.Kernel, Hostname: row.Hostname,
		CPUs: row.CPUs, MemoryMB: row.MemoryMB, CheckStatus: row.CheckStatus, CheckMessage: row.CheckMessage,
		CheckReport: decodePreflight(row.CheckReport), SSHConnected: row.SSHConnected, CheckedAt: row.CheckedAt, CreatedAt: row.CreatedAt,
	}
}

func dualRoleIDs(plan *store.ProvisionPlan) []string {
	if plan.DualRoleIDs == "" && plan.AllowSchedule {
		return decodeIDs(plan.ControlPlaneIDs)
	}
	return decodeIDs(plan.DualRoleIDs)
}

func toPlanView(row store.ProvisionPlan, steps []store.ProvisionStep) PlanView {
	return PlanView{
		OfflineBundleID: row.OfflineBundleID,
		ID:              row.ID, Name: row.Name, ClusterName: row.ClusterName, KubernetesVersion: row.KubernetesVersion,
		Topology: row.Topology, EndpointMode: row.EndpointMode, ControlPlaneEndpoint: row.ControlPlaneEndpoint,
		APIPort: row.APIPort, CNI: row.CNI, Runtime: row.Runtime, PodCIDR: row.PodCIDR, ServiceCIDR: row.ServiceCIDR,
		CNIImageRepository: row.CNIImageRepository, ImageRepository: row.ImageRepository, DNSDomain: row.DNSDomain, ExtraSANs: row.ExtraSANs, VIPInterface: row.VIPInterface,
		AllowSchedule: row.AllowSchedule, KubeVIPImage: row.KubeVIPImage,
		HTTPProxy: maskURLPassword(row.HTTPProxy), HTTPSProxy: maskURLPassword(row.HTTPSProxy), NoProxy: row.NoProxy,
		PackageMirror: maskURLPassword(row.PackageMirror), AptMirror: row.AptMirror, Addons: decodeAddons(row.Addons),
		ControlPlaneIDs: decodeIDs(row.ControlPlaneIDs), WorkerIDs: decodeIDs(row.WorkerIDs), DualRoleHostIDs: dualRoleIDs(&row),
		Status: row.Status, TargetVersion: row.TargetVersion, Attempt: row.Attempt, ClusterID: row.ClusterID, Log: row.Log,
		UpgradeUntouched: row.TargetVersion != "" && row.Status != "running" && upgradeStepsUntouched(steps),
		Progress:         summarizeSteps(steps),
		StartedAt:        row.StartedAt, FinishedAt: row.FinishedAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func summarizeSteps(steps []store.ProvisionStep) PlanProgress {
	p := PlanProgress{Total: len(steps)}
	for _, step := range steps {
		switch step.Status {
		case "succeeded", "skipped":
			p.Done++
		case "failed":
			p.Failed++
			if p.StepError == "" {
				p.Phase, p.StepKey, p.StepHost, p.StepError = step.Phase, step.Key, step.HostName, step.Message
			}
		case "running":
			p.Running++
			if p.StepKey == "" {
				p.Phase, p.StepKey, p.StepHost = step.Phase, step.Key, step.HostName
			}
		}
	}
	return p
}

// specFromPlan resolves the stored plan. An http proxy alone is also used for https, since
// package and image downloads are https; an https proxy alone is not copied to http.
func specFromPlan(plan *store.ProvisionPlan) PlanSpec {
	httpsProxy := plan.HTTPSProxy
	if httpsProxy == "" {
		httpsProxy = plan.HTTPProxy
	}
	return PlanSpec{
		ClusterName: plan.ClusterName, KubernetesVersion: plan.KubernetesVersion, Topology: plan.Topology,
		EndpointMode: plan.EndpointMode, ControlPlaneEndpoint: plan.ControlPlaneEndpoint, APIPort: plan.APIPort,
		CNI: plan.CNI, Runtime: plan.Runtime, PodCIDR: plan.PodCIDR, ServiceCIDR: plan.ServiceCIDR,
		CNIImageRepository: plan.CNIImageRepository, ImageRepository: plan.ImageRepository, DNSDomain: plan.DNSDomain, ExtraSANs: splitSANs(plan.ExtraSANs),
		VIPInterface: plan.VIPInterface, AllowSchedule: plan.AllowSchedule, KubeVIPImage: plan.KubeVIPImage,
		HTTPProxy: plan.HTTPProxy, HTTPSProxy: httpsProxy, NoProxy: plan.NoProxy,
		PackageMirror: plan.PackageMirror, AptMirror: plan.AptMirror,
	}
}

// specForHosts resolves the plan spec and, when a proxy is set, extends no_proxy with the
// cluster networks, node addresses, and the control plane endpoint so in-cluster traffic
// never goes through the proxy.
func specForHosts(plan *store.ProvisionPlan, hosts []loadedHost) PlanSpec {
	spec := specFromPlan(plan)
	addrs := make([]string, 0, len(hosts))
	for _, h := range hosts {
		addrs = append(addrs, h.row.Address)
	}
	spec.NoProxy = mergeNoProxy(spec, addrs)
	return spec
}

func mergeNoProxy(spec PlanSpec, addresses []string) string {
	if spec.HTTPProxy == "" && spec.HTTPSProxy == "" {
		return spec.NoProxy
	}
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	for _, v := range splitSANs(spec.NoProxy) {
		add(v)
	}
	add(spec.PodCIDR)
	add(spec.ServiceCIDR)
	for _, a := range addresses {
		add(a)
	}
	add(spec.ControlPlaneEndpoint)
	for _, v := range []string{"localhost", "127.0.0.1", ".svc", ".cluster.local"} {
		add(v)
	}
	if spec.DNSDomain != "" {
		add("." + spec.DNSDomain)
	}
	return strings.Join(out, ",")
}

// checkSpec uses the proxy, mirror, version, and API port of the newest plan that holds the
// host, so a standalone check probes the same repository the install will use.
func (s *ProvisionService) checkSpec(h loadedHost) (PlanSpec, error) {
	var plans []store.ProvisionPlan
	if err := s.db.Order("updated_at desc").Find(&plans).Error; err == nil {
		for i := range plans {
			for _, used := range append(decodeIDs(plans[i].ControlPlaneIDs), decodeIDs(plans[i].WorkerIDs)...) {
				if used == h.row.ID {
					spec := specForHosts(&plans[i], []loadedHost{h})
					err := s.configureOffline(&plans[i], &spec)
					return spec, err
				}
			}
		}
	}
	return PlanSpec{KubernetesVersion: defaultKubernetesVersion, APIPort: defaultAPIPort}, nil
}

func (s PlanSpec) summary() string {
	ep := s.EndpointMode
	if s.endpoint() != "" {
		ep = s.endpoint() + " (" + s.EndpointMode + ")"
	}
	return fmt.Sprintf("using %s topology=%s endpoint=%s cni=%s runtime=%s pod=%s service=%s images=%s dns=%s",
		s.versionTag(), s.Topology, ep, s.CNI, s.Runtime, s.PodCIDR, s.ServiceCIDR, s.ImageRepository, s.DNSDomain)
}

func decodeIDs(raw string) []string {
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil || ids == nil {
		return []string{}
	}
	return ids
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func validJoin(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || strings.ContainsAny(cmd, "\n;&|`$<>") {
		return false
	}
	return strings.HasPrefix(cmd, "kubeadm join ")
}

func parseCertKey(raw string) (string, error) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if certKeyRE.MatchString(line) {
			return line, nil
		}
	}
	return "", fmt.Errorf("control plane did not return a certificate key")
}

func splitSANs(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func sanitizeClusterName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			continue
		}
		if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" || !clusterNameRE.MatchString(out) {
		return "kubernetes"
	}
	if len(out) > 63 {
		return out[:63]
	}
	return out
}

func advertiseIP(h loadedHost) string {
	ip := net.ParseIP(strings.TrimSpace(h.row.Address))
	if ip == nil {
		return ""
	}
	return ip.String()
}

func cidrsOverlap(a, b string) bool {
	_, na, err1 := net.ParseCIDR(strings.TrimSpace(a))
	_, nb, err2 := net.ParseCIDR(strings.TrimSpace(b))
	if err1 != nil || err2 != nil {
		return false
	}
	return na.Contains(nb.IP) || nb.Contains(na.IP)
}

func firstJoinLine(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "kubeadm join ") {
			return line
		}
	}
	return strings.TrimSpace(raw)
}

func (s *ProvisionService) importCreatedCluster(name, kubeconfig string) (string, error) {
	if s.clusters == nil {
		return "", fmt.Errorf("cluster service is not available")
	}
	return s.clusters.CreateCluster(models.CreateClusterRequest{
		Name:           name,
		KubeconfigData: base64.StdEncoding.EncodeToString([]byte(kubeconfig)),
		Provider:       "kubeadm",
		Description:    "installed by a cilikube provision plan",
	})
}

func (s *ProvisionService) deleteImportedCluster(id string) error {
	if s.clusters == nil {
		return fmt.Errorf("cluster service is not available")
	}
	return s.clusters.DeleteClusterByID(id)
}

func boolVal(p *bool) bool {
	return p != nil && *p
}

// ForgetHostKey clears a stored host key so the next connection trusts the key it sees.
// A host that belongs to a running plan keeps its fingerprint.
func (s *ProvisionService) ForgetHostKey(id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	_, release, err := s.acquire("host:" + id)
	if err != nil {
		return err
	}
	defer release()
	var host store.ProvisionHost
	if err := s.db.First(&host, "id = ?", id).Error; err != nil {
		return fmt.Errorf("host not found")
	}
	if err := s.refuseIfRunning(id); err != nil {
		return err
	}
	s.fpMu.Lock()
	defer s.fpMu.Unlock()
	delete(s.fpSeen, id)
	return s.write(func(db *gorm.DB) error {
		return db.Model(&store.ProvisionHost{}).Where("id = ?", id).Update("host_key_fingerprint", "").Error
	})
}

func trimText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}
