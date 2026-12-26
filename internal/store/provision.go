package store

import "time"

// ProvisionHost is a Linux machine the deploy plan can SSH into.
// Secret is AES-GCM ciphertext. API responses never include it.
// The fact columns are the last result of a connection check.
type ProvisionHost struct {
	ID                 string     `gorm:"type:varchar(36);primaryKey" json:"id"`
	Name               string     `gorm:"type:varchar(100);not null;uniqueIndex" json:"name"`
	Address            string     `gorm:"type:varchar(255);not null" json:"address"`
	Port               int        `gorm:"not null" json:"port"`
	User               string     `gorm:"type:varchar(64);not null" json:"user"`
	AuthKind           string     `gorm:"type:varchar(16);not null" json:"auth_kind"`
	Secret             []byte     `json:"-"`
	HostKeyFingerprint string     `gorm:"type:varchar(128)" json:"host_key_fingerprint"`
	OS                 string     `gorm:"type:varchar(64)" json:"os"`
	OSVersion          string     `gorm:"type:varchar(64)" json:"os_version"`
	Arch               string     `gorm:"type:varchar(32)" json:"arch"`
	Kernel             string     `gorm:"type:varchar(128)" json:"kernel"`
	Hostname           string     `gorm:"type:varchar(255)" json:"hostname"`
	CPUs               int        `json:"cpus"`
	MemoryMB           int        `json:"memory_mb"`
	SSHConnected       *bool      `json:"ssh_connected"`
	CheckReport        string     `gorm:"type:text" json:"-"`
	CheckStatus        string     `gorm:"type:varchar(16)" json:"check_status"`
	CheckMessage       string     `gorm:"type:text" json:"check_message"`
	CheckedAt          *time.Time `json:"checked_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

func (ProvisionHost) TableName() string { return "provision_hosts" }

// ProvisionPlan is one kubeadm install over existing hosts.
// Topology single uses one control plane. Topology ha uses three, behind kube-vip or an external load balancer.
type ProvisionPlan struct {
	OfflineBundleID      string `gorm:"type:varchar(64)"`
	BundleBuildStatus    string `gorm:"type:varchar(16)"`
	BundleBuildProgress  string `gorm:"type:text" json:"-"`
	BundleBuildMessage   string `gorm:"type:text"`
	BuiltBundleID        string `gorm:"type:varchar(64)"`
	ID                   string `gorm:"type:varchar(36);primaryKey" json:"id"`
	Name                 string `gorm:"type:varchar(100);not null;uniqueIndex" json:"name"`
	ClusterName          string `gorm:"type:varchar(63);not null" json:"cluster_name"`
	KubernetesVersion    string `gorm:"type:varchar(32);not null" json:"kubernetes_version"`
	Topology             string `gorm:"type:varchar(16);not null" json:"topology"`
	EndpointMode         string `gorm:"type:varchar(16);not null" json:"endpoint_mode"`
	ControlPlaneEndpoint string `gorm:"type:varchar(255)" json:"control_plane_endpoint"`
	APIPort              int    `gorm:"not null" json:"api_port"`
	CNI                  string `gorm:"type:varchar(32);not null" json:"cni"`
	Runtime              string `gorm:"type:varchar(32);not null" json:"runtime"`
	PodCIDR              string `gorm:"type:varchar(64);not null" json:"pod_cidr"`
	ServiceCIDR          string `gorm:"type:varchar(64);not null" json:"service_cidr"`
	ImageRepository      string `gorm:"type:varchar(255);not null" json:"image_repository"`
	CNIImageRepository   string `gorm:"type:varchar(255);column:cni_image_repository" json:"cni_image_repository"`
	DNSDomain            string `gorm:"type:varchar(253);not null" json:"dns_domain"`
	ExtraSANs            string `gorm:"type:text" json:"extra_sans"`
	VIPInterface         string `gorm:"type:varchar(32)" json:"vip_interface"`
	AllowSchedule        bool   `gorm:"column:allow_schedule" json:"allow_schedule"`
	KubeVIPImage         string `gorm:"type:varchar(255);column:kube_vip_image" json:"kube_vip_image"`
	HTTPProxy            string `gorm:"type:varchar(512);column:http_proxy" json:"http_proxy"`
	HTTPSProxy           string `gorm:"type:varchar(512);column:https_proxy" json:"https_proxy"`
	NoProxy              string `gorm:"type:text;column:no_proxy" json:"no_proxy"`
	PackageMirror        string `gorm:"type:varchar(512);column:package_mirror" json:"package_mirror"`
	AptMirror            string `gorm:"type:varchar(255);column:apt_mirror" json:"apt_mirror"`
	// Addons is a comma-separated list such as "metrics-server,local-path".
	Addons string `gorm:"type:text;column:addons" json:"addons"`
	// TargetVersion is set while an upgrade has not finished; it is cleared when the upgrade succeeds.
	TargetVersion   string     `gorm:"type:varchar(32);column:target_version" json:"target_version"`
	ControlPlaneIDs string     `gorm:"type:text" json:"-"`
	WorkerIDs       string     `gorm:"type:text" json:"-"` // Hosts that join as dedicated workers.
	DualRoleIDs     string     `gorm:"type:text" json:"-"` // Subset of control planes that also run workloads.
	Status          string     `gorm:"type:varchar(32);not null;index" json:"status"`
	Attempt         int        `json:"attempt"`
	ClusterID       string     `gorm:"type:varchar(36)" json:"cluster_id"`
	Log             string     `gorm:"type:text" json:"log"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (ProvisionPlan) TableName() string { return "provision_plans" }

// ProvisionStep is one unit of a deploy run, such as preparing one host or joining one worker.
// Output keeps the tail of the remote command output.
type ProvisionStep struct {
	ID          uint       `gorm:"primaryKey" json:"-"`
	PlanID      string     `gorm:"type:varchar(36);not null;index" json:"plan_id"`
	Seq         int        `gorm:"not null" json:"seq"`
	Key         string     `gorm:"type:varchar(128);not null" json:"key"`
	Phase       string     `gorm:"type:varchar(32);not null" json:"phase"`
	HostID      string     `gorm:"type:varchar(36)" json:"host_id"`
	HostName    string     `gorm:"type:varchar(100)" json:"host_name"`
	Status      string     `gorm:"type:varchar(16);not null" json:"status"`
	Message     string     `gorm:"type:text" json:"message"`
	Output      string     `gorm:"type:text" json:"output"`
	CheckReport string     `gorm:"type:text" json:"-"`
	StartedAt   *time.Time `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

func (ProvisionStep) TableName() string { return "provision_steps" }

// ProvisionBackup is one etcd snapshot kept on the first control plane of a plan.
// Status is succeeded or failed. RemotePath is empty when the snapshot never reached the host.
type ProvisionBackup struct {
	Scheduled  bool   `json:"scheduled"`
	ID         string `gorm:"type:varchar(36);primaryKey" json:"id"`
	PlanID     string `gorm:"type:varchar(36);not null;index" json:"plan_id"`
	Name       string `gorm:"type:varchar(64);not null" json:"name"`
	HostID     string `gorm:"type:varchar(36)" json:"host_id"`
	RemotePath string `gorm:"type:varchar(255)" json:"remote_path"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `gorm:"type:varchar(64);column:sha256" json:"sha256"`
	// KubernetesVersion is the cluster version when the snapshot was taken; empty on old rows.
	KubernetesVersion string    `gorm:"type:varchar(32)" json:"kubernetes_version"`
	Status            string    `gorm:"type:varchar(16);not null" json:"status"`
	Message           string    `gorm:"type:text" json:"message"`
	CreatedAt         time.Time `json:"created_at"`
}

func (ProvisionBackup) TableName() string { return "provision_backups" }

// ProvisionSchedule holds a maintenance policy and its most recent outcome.
// A missing row represents an opted-out plan.
type ProvisionSchedule struct {
	PlanID          string     `gorm:"type:varchar(36);primaryKey" json:"-"`
	Kind            string     `gorm:"type:varchar(16);primaryKey" json:"kind"`
	Enabled         bool       `json:"enabled"`
	Cron            string     `gorm:"type:varchar(128)" json:"cron"`
	RenewBeforeDays int        `json:"renew_before_days"`
	NextRun         *time.Time `gorm:"index" json:"next_run"`
	LastRun         *time.Time `json:"last_run"`
	LastStatus      string     `gorm:"type:varchar(16)" json:"last_status"`
	Message         string     `gorm:"type:text" json:"message"`
}
