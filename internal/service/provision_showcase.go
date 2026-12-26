package service

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/ciliverse/cilikube/pkg/k8s"
	"gorm.io/gorm"
)

const (
	showcaseHostCP1     = "showcase-host-cp1"
	showcaseHostCP2     = "showcase-host-cp2"
	showcaseHostCP3     = "showcase-host-cp3"
	showcaseHostWorker  = "showcase-host-worker1"
	showcasePlanLab     = "showcase-plan-lab"
	showcasePlanDraft   = "showcase-plan-draft"
	showcaseBackupDemo  = "showcase-backup-1"
	showcaseSecretPlain = "showcase-demo-only"
)

// seedShowcaseProvision fills demo hosts, plans, steps and one backup when
// CILIKUBE_SHOWCASE=1 and nothing has been seeded yet. Existing rows are left alone.
func (s *ProvisionService) seedShowcaseProvision() {
	if !k8s.IsShowcase() || s.db == nil {
		return
	}
	var n int64
	if err := s.db.Model(&store.ProvisionHost{}).Where("id = ?", showcaseHostCP1).Count(&n).Error; err != nil || n > 0 {
		return
	}
	if err := s.writeShowcaseSeed(); err != nil {
		slog.Warn("showcase: failed to seed provision demo data", "error", err)
		return
	}
	slog.Info("showcase: provision demo hosts and plans seeded")
}

func (s *ProvisionService) writeShowcaseSeed() error {
	now := time.Now().UTC()
	checked := now.Add(-15 * time.Minute)
	started := now.Add(-40 * time.Minute)
	finished := now.Add(-25 * time.Minute)
	secret, err := store.Encrypt([]byte(showcaseSecretPlain), s.key)
	if err != nil {
		return err
	}

	hosts := []store.ProvisionHost{
		showcaseHostRow(showcaseHostCP1, "cp-1", "192.0.2.11", "cp-1", secret, &checked, now),
		showcaseHostRow(showcaseHostCP2, "cp-2", "192.0.2.12", "cp-2", secret, &checked, now),
		showcaseHostRow(showcaseHostCP3, "cp-3", "192.0.2.13", "cp-3", secret, &checked, now),
		showcaseHostRow(showcaseHostWorker, "worker-1", "192.0.2.21", "worker-1", secret, &checked, now),
	}

	cpIDs, _ := json.Marshal([]string{showcaseHostCP1, showcaseHostCP2, showcaseHostCP3})
	wkIDs, _ := json.Marshal([]string{showcaseHostWorker})
	lab := store.ProvisionPlan{
		ID:                   showcasePlanLab,
		Name:                 "lab-ha",
		ClusterName:          "lab",
		KubernetesVersion:    defaultKubernetesVersion,
		Topology:             "ha",
		EndpointMode:         "vip",
		ControlPlaneEndpoint: "192.0.2.10",
		APIPort:              defaultAPIPort,
		CNI:                  "calico",
		Runtime:              "containerd",
		PodCIDR:              defaultPodCIDR,
		ServiceCIDR:          defaultServiceCIDR,
		ImageRepository:      defaultImageRepository,
		DNSDomain:            defaultDNSDomain,
		AllowSchedule:        false,
		KubeVIPImage:         kubeVIPImage,
		Addons:               "metrics-server,local-path",
		ControlPlaneIDs:      string(cpIDs),
		WorkerIDs:            string(wkIDs),
		Status:               "dry_run",
		Attempt:              1,
		ClusterID:            k8s.ShowcaseClusterID,
		Log:                  "15:04:05 showcase dry run finished\n15:04:06 cluster linked as lab-ha",
		StartedAt:            &started,
		FinishedAt:           &finished,
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	draftCP, _ := json.Marshal([]string{showcaseHostCP1})
	draftWK, _ := json.Marshal([]string{})
	draft := store.ProvisionPlan{
		ID:                showcasePlanDraft,
		Name:              "try-single",
		ClusterName:       "try",
		KubernetesVersion: defaultKubernetesVersion,
		Topology:          "single",
		EndpointMode:      "node",
		APIPort:           defaultAPIPort,
		CNI:               "flannel",
		Runtime:           "containerd",
		PodCIDR:           "10.244.0.0/16",
		ServiceCIDR:       defaultServiceCIDR,
		ImageRepository:   defaultImageRepository,
		DNSDomain:         defaultDNSDomain,
		AllowSchedule:     true,
		Addons:            "metrics-server",
		ControlPlaneIDs:   string(draftCP),
		WorkerIDs:         string(draftWK),
		Status:            "draft",
		Attempt:           0,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	steps := showcaseLabSteps(lab.ID, started, finished)
	backup := store.ProvisionBackup{
		ID:         showcaseBackupDemo,
		PlanID:     lab.ID,
		Name:       "etcd-20261130-120000",
		HostID:     showcaseHostCP1,
		RemotePath: "/var/lib/cilikube/backups/etcd-20261130-120000.db",
		SizeBytes:  1048576,
		SHA256:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Status:     "succeeded",
		Message:    "showcase snapshot",
		CreatedAt:  finished,

		KubernetesVersion: lab.KubernetesVersion,
	}

	return s.write(func(db *gorm.DB) error {
		for i := range hosts {
			if err := db.Create(&hosts[i]).Error; err != nil {
				return err
			}
		}
		if err := db.Create(&lab).Error; err != nil {
			return err
		}
		if err := db.Create(&draft).Error; err != nil {
			return err
		}
		for i := range steps {
			if err := db.Create(&steps[i]).Error; err != nil {
				return err
			}
		}
		return db.Create(&backup).Error
	})
}

func showcaseHostRow(id, name, addr, hostname string, secret []byte, checked *time.Time, now time.Time) store.ProvisionHost {
	return store.ProvisionHost{
		ID:                 id,
		Name:               name,
		Address:            addr,
		Port:               22,
		User:               "root",
		AuthKind:           "password",
		Secret:             secret,
		OS:                 "ubuntu",
		OSVersion:          "24.04",
		Arch:               "x86_64",
		Kernel:             "6.8.0-showcase",
		Hostname:           hostname,
		CPUs:               4,
		MemoryMB:           8192,
		CheckStatus:        "ok",
		CheckMessage:       "showcase host looks ready",
		HostKeyFingerprint: "SHA256:showcase" + name,
		CheckedAt:          checked,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
}

func showcaseLabSteps(planID string, started, finished time.Time) []store.ProvisionStep {
	type item struct {
		key, phase, hostID, hostName string
	}
	items := []item{
		{"preflight:" + showcaseHostCP1, "preflight", showcaseHostCP1, "cp-1"},
		{"preflight:" + showcaseHostCP2, "preflight", showcaseHostCP2, "cp-2"},
		{"preflight:" + showcaseHostCP3, "preflight", showcaseHostCP3, "cp-3"},
		{"preflight:" + showcaseHostWorker, "preflight", showcaseHostWorker, "worker-1"},
		{"prepare:" + showcaseHostCP1, "prepare", showcaseHostCP1, "cp-1"},
		{"prepare:" + showcaseHostCP2, "prepare", showcaseHostCP2, "cp-2"},
		{"prepare:" + showcaseHostCP3, "prepare", showcaseHostCP3, "cp-3"},
		{"prepare:" + showcaseHostWorker, "prepare", showcaseHostWorker, "worker-1"},
		{"init", "init", showcaseHostCP1, "cp-1"},
		{"network", "network", showcaseHostCP1, "cp-1"},
		{"join-cp:" + showcaseHostCP2, "join", showcaseHostCP2, "cp-2"},
		{"join-cp:" + showcaseHostCP3, "join", showcaseHostCP3, "cp-3"},
		{"join-worker:" + showcaseHostWorker, "join", showcaseHostWorker, "worker-1"},
		{"verify", "verify", showcaseHostCP1, "cp-1"},
		{"addons", "addons", showcaseHostCP1, "cp-1"},
		{"import", "import", showcaseHostCP1, "cp-1"},
	}
	out := make([]store.ProvisionStep, 0, len(items))
	for i, it := range items {
		st, fin := started.Add(time.Duration(i)*time.Minute), started.Add(time.Duration(i)*time.Minute+30*time.Second)
		if i == len(items)-1 {
			fin = finished
		}
		out = append(out, store.ProvisionStep{
			PlanID: planID, Seq: i + 1, Key: it.key, Phase: it.phase,
			HostID: it.hostID, HostName: it.hostName, Status: "succeeded",
			Message: "showcase", Output: "showcase: " + it.key + " ok\n",
			StartedAt: &st, FinishedAt: &fin,
		})
	}
	return out
}
