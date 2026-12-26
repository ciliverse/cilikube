package store

import "time"

// RolloutGate contains aggregate checks only. Keep SSH output, kubeconfig,
// host addresses and individual workload evidence in their original stores.
type RolloutGate struct {
	At       time.Time  `json:"at"`
	Phase    string     `json:"phase"`
	Version  string     `json:"version"`
	Score    int        `json:"score"`
	Coverage int        `json:"coverage"`
	Nodes    int        `json:"nodes"`
	Samples  int        `json:"samples"`
	BackupAt *time.Time `json:"backupAt,omitempty"`
	Blocked  []string   `json:"blocked"`
	Unknown  []string   `json:"unknown"`
	Warnings []string   `json:"warnings"`
}

type RolloutTarget struct {
	PlanID      string       `json:"planId"`
	Name        string       `json:"name"`
	ClusterID   string       `json:"clusterId"`
	Environment string       `json:"environment"`
	Version     string       `json:"version"`
	Batch       int          `json:"batch"`
	Status      string       `json:"status"`
	Attempts    int          `json:"attempts"`
	Dispatched  bool         `json:"dispatched"`
	Upgraded    bool         `json:"upgraded"`
	SystemUID   string       `json:"systemUid,omitempty"`
	Preflight   *RolloutGate `json:"preflight,omitempty"`
	Health      *RolloutGate `json:"health,omitempty"`
}

type UpgradeRollout struct {
	ID             string          `gorm:"size:36;primaryKey" json:"id"`
	Name           string          `gorm:"size:80;not null" json:"name"`
	TargetVersion  string          `gorm:"size:32;not null" json:"targetVersion"`
	Simulation     bool            `gorm:"not null" json:"simulation"`
	Scenario       string          `gorm:"size:32" json:"scenario"`
	MinScore       int             `json:"minScore"`
	MinCoverage    int             `json:"minCoverage"`
	StableSeconds  int             `json:"stableSeconds"`
	Targets        []RolloutTarget `gorm:"serializer:json;type:text;not null" json:"targets"`
	Bindings       []string        `gorm:"serializer:json;type:text;not null" json:"-"`
	Batch          int             `json:"batch"`
	Batches        int             `json:"batches"`
	Status         string          `gorm:"size:16;not null;index" json:"status"`
	Reason         string          `gorm:"size:48" json:"reason"`
	Revision       int64           `gorm:"not null" json:"revision"`
	RunID          string          `gorm:"size:36" json:"-"`
	PauseRequested bool            `json:"pauseRequested"`
	CreatedBy      uint            `json:"createdBy"`
	UpdatedBy      uint            `json:"updatedBy"`
	CreatedAt      time.Time       `gorm:"index" json:"createdAt"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

type RolloutEvent struct {
	ID        uint         `gorm:"primaryKey" json:"id"`
	RolloutID string       `gorm:"index;size:36;not null" json:"-"`
	At        time.Time    `json:"at"`
	Actor     uint         `json:"actor"`
	Batch     int          `json:"batch"`
	PlanID    string       `gorm:"size:36" json:"planId,omitempty"`
	Kind      string       `gorm:"size:48" json:"kind"`
	Gate      *RolloutGate `gorm:"serializer:json;type:text" json:"gate,omitempty"`
}
