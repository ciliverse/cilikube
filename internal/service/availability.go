package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ciliverse/cilikube"
	"github.com/ciliverse/cilikube/configs"
	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

type AvailabilityService struct {
	Coordinator *store.Coordinator
	cfg         *configs.Config
	manager     *k8s.ClusterManager
	permissions *PermissionService
	tag         string
	mu          sync.Mutex
	revision    store.ControlRevision
	beat        atomic.Int64
}

type AvailabilityReport struct {
	Enabled          bool             `json:"enabled"`
	Database         string           `json:"database"`
	ClusterVersion   int64            `json:"clusterVersion"`
	PolicyVersion    int64            `json:"policyVersion"`
	Instance         string           `json:"instance"`
	CollectedAt      time.Time        `json:"collectedAt"`
	Replicas         []store.Replica  `json:"replicas"`
	Leases           []store.JobLease `json:"leases"`
	Consistent       bool             `json:"consistent"`
	LeaseSeconds     int              `json:"leaseSeconds"`
	HeartbeatSeconds int              `json:"heartbeatSeconds"`
	TTLSeconds       int              `json:"ttlSeconds"`
}

const replicaInterval = 5 * time.Second

func NewAvailability(cfg *configs.Config, db *gorm.DB, cm *k8s.ClusterManager) *AvailabilityService {
	a := &AvailabilityService{cfg: cfg, manager: cm}
	if cfg.HighAvailability {
		a.Coordinator = store.NewCoordinator(db)
	}
	return a
}

// Compare deployment inputs without exposing configuration or a reusable
// credential hash in the status response. Listen addresses need not match.
func deploymentTag(cfg configs.Config) (string, error) {
	cfg.Server.Port, cfg.Server.Host, cfg.Server.WebRoot = "", "", ""
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(cfg.Server.EncryptionKey))
	_, _ = mac.Write(data)
	for _, name := range []string{"CILIKUBE_LOKI_TOKENS", "CILIKUBE_ALERT_WEBHOOK_URL", "CILIKUBE_ALERTMANAGER_TOKENS", "CILIKUBE_AUDIT_WEBHOOK_URL", "CILIKUBE_AUDIT_WEBHOOK_TOKEN", "CILIKUBE_VELERO_NAMESPACE", "CILIKUBE_OIDC_CLIENT_SECRET", "CILIKUBE_OIDC_REVOKE_TOKEN", "CILIKUBE_PRIVACY_IPS"} {
		_, _ = mac.Write([]byte("\x00" + name + "=" + os.Getenv(name)))
	}
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (a *AvailabilityService) Configure(services *AppServices) error {
	c := a.Coordinator
	if c == nil {
		return nil
	}
	tag, err := deploymentTag(*a.cfg)
	if err != nil {
		return err
	}
	a.tag = tag
	if err = c.InstallRevisions(); err != nil {
		return err
	}
	if err = c.Register(context.Background(), cilikube.Version(), tag); err != nil {
		return err
	}
	a.beat.Store(time.Now().UnixMilli())
	a.permissions = services.PermissionService
	a.permissions.shared = c.DB
	services.ClusterService.coordinator = c
	services.MonitoringService.coordinator = c
	services.AuditService.Maintenance.coordinator = c
	services.TimelineService.coordinator = c
	key := []byte(a.cfg.Server.EncryptionKey)
	services.AuthService.mfa.shared = &store.SharedChallenges{DB: c.DB, Key: key, Domain: "totp"}
	services.AuthService.passkeys.shared = &store.SharedChallenges{DB: c.DB, Key: key, Domain: "passkey"}
	return nil
}

// Poll the small revision row before authorization. A failed refresh blocks
// the request, rather than authorizing from a stale role or cluster client.
func (a *AvailabilityService) Sync(ctx context.Context) error {
	if a == nil || a.Coordinator == nil {
		return nil
	}
	if time.Since(time.UnixMilli(a.beat.Load())) >= store.ReplicaTTL {
		return store.ErrReplicaConflict
	}
	current, err := a.Coordinator.Snapshot(ctx)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// Concurrent requests can acquire the mutex out of read order. Never
	// restore an older selection after another request applied a newer one.
	if current.PolicyVersion < a.revision.PolicyVersion || current.ClusterVersion < a.revision.ClusterVersion {
		current, err = a.Coordinator.Snapshot(ctx)
		if err != nil {
			return err
		}
	}
	if a.revision.PolicyVersion != current.PolicyVersion {
		if err = a.permissions.reload(); err != nil {
			return err
		}
	}
	if a.revision.ClusterVersion != current.ClusterVersion {
		if err = a.manager.ReconcileShared(current.ActiveCluster); err != nil {
			return err
		}
	}
	a.revision = current
	return nil
}

func (a *AvailabilityService) Run(ctx context.Context) {
	c := a.Coordinator
	if c == nil {
		return
	}
	ticker := time.NewTicker(replicaInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			probe, cancel := context.WithTimeout(ctx, 4*time.Second)
			a.mu.Lock()
			observed := a.revision
			a.mu.Unlock()
			err := c.Heartbeat(probe, a.tag, observed)
			if errors.Is(err, store.ErrReplicaConflict) {
				err = c.Register(probe, cilikube.Version(), a.tag)
			}
			if err == nil {
				a.beat.Store(time.Now().UnixMilli())
				err = a.Sync(probe)
			}
			if err != nil && ctx.Err() == nil {
				slog.Warn("replica coordination unavailable")
			}
			c.Pause(err != nil)
			cancel()
		}
	}
}
func (a *AvailabilityService) Close() {
	if a == nil || a.Coordinator == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = a.Coordinator.Retire(ctx)
}
func (a *AvailabilityService) Report(ctx context.Context) (AvailabilityReport, error) {
	out := AvailabilityReport{Enabled: a.Coordinator != nil, Database: a.cfg.Database.Type, CollectedAt: time.Now().UTC(), Replicas: []store.Replica{}, Leases: []store.JobLease{}, Consistent: true,
		LeaseSeconds: int(store.DefaultLeaseDuration / time.Second), HeartbeatSeconds: int(replicaInterval / time.Second), TTLSeconds: int(store.ReplicaTTL / time.Second)}
	if !a.cfg.Database.Enabled {
		out.Database = "memory"
	}
	if a.Coordinator == nil {
		return out, nil
	}
	out.Instance = a.Coordinator.Owner
	a.mu.Lock()
	out.ClusterVersion, out.PolicyVersion = a.revision.ClusterVersion, a.revision.PolicyVersion
	a.mu.Unlock()
	db := a.Coordinator.DB.WithContext(ctx)
	now, err := store.DatabaseTime(db)
	if err != nil {
		return out, err
	}
	out.CollectedAt = now
	if err = db.Where("seen_at > ?", now.Add(-store.ReplicaTTL)).Order("started_at").Limit(200).Find(&out.Replicas).Error; err != nil {
		return out, err
	}
	local := false
	for _, row := range out.Replicas {
		if row.ID == out.Instance {
			local = true
		}
		if row.ConfigTag != a.tag {
			out.Consistent = false
		}
	}
	out.Consistent = out.Consistent && local
	err = db.Where("expires_at > ?", now).Order("name").Limit(100).Find(&out.Leases).Error
	return out, err
}

func (m *MonitoringService) emailWorker(parent context.Context) {
	if !m.emailConfigured() {
		return
	}
	if m.coordinator == nil {
		m.deliverPendingEmail(parent)
		return
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	lease, err := m.coordinator.Claim(ctx, "alert-email", "", store.DefaultLeaseDuration)
	if err != nil {
		return
	}
	release := lease.Hold(cancel)
	defer release()
	m.deliverPendingEmail(ctx)
}
