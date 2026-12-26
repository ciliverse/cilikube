package store

import "time"

// VolumeOperation records intent before talking to Velero. Pending or unknown
// outcomes are never retried implicitly. No paths, contents or credentials.
type VolumeOperation struct {
	ID              string `gorm:"primaryKey;size:63" json:"id"`
	ClusterID       string `gorm:"index:idx_drill_scope,priority:1" json:"clusterId"`
	Namespace       string `gorm:"index:idx_drill_scope,priority:2" json:"namespace"`
	Velero          string `json:"velero"`
	Actor           uint   `json:"actor"`
	Action          string `json:"action"`
	State           string `json:"state"`
	UID             string `json:"uid"`
	Claim           string `json:"claim"`
	ClaimUID        string `json:"claimUid"`
	StorageClassUID string `json:"-"`
	StorageClass    string `json:"storageClass"`
	Location        string `json:"location"`
	LocationUID     string `json:"-"`
	Backup          string `json:"backup"`
	BackupUID       string `json:"backupUid,omitempty"`
	Target          string `json:"target,omitempty"`
	TargetUID       string `json:"targetUid,omitempty"`
	// Recorded identities are separate from the latest live inventory. Empty
	// fields on older drills cannot be inferred from current object names.
	PolicyUID         string     `json:"-"`
	BackupCompletedAt *time.Time `json:"-"`
	UploadUID         string     `json:"-"`
	DownloadUID       string     `json:"-"`
	ProbeName         string     `json:"-"`
	ProbeUID          string     `json:"-"`
	RestoredPV        string     `json:"-"`
	RestoredPVUID     string     `json:"-"`
	ReclaimPolicy     string     `json:"-"`
	CreatedAt         time.Time  `gorm:"index:idx_drill_scope,priority:3" json:"createdAt"`
	SampleAt          time.Time  `json:"sampleAt"`
	SampleDigest      string     `json:"-"`
	RPOLimit          int64      `json:"rpoLimit,omitempty"`
	RTOLimit          int64      `json:"rtoLimit,omitempty"`
	VerifiedAt        *time.Time `json:"verifiedAt,omitempty"`
	VerifiedBy        uint       `json:"verifiedBy,omitempty"`
	RestoredUID       string     `json:"restoredUid,omitempty"`
	ChecksumOK        bool       `json:"checksumOK"`
	ReadWriteOK       bool       `json:"readWriteOK"`
	AppReady          bool       `json:"appReady"`
	RPOSeconds        int64      `json:"rpoSeconds"`
	RTOSeconds        int64      `json:"rtoSeconds"`
	Simulated         bool       `json:"simulated"`
}
