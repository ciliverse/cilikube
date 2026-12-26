package models

import "time"

// ResourceBackup is a YAML snapshot of namespaced workloads stored in the app database.
type ResourceBackup struct {
	ID             string    `json:"id" gorm:"primaryKey;size:36"`
	ClusterID      string    `json:"cluster_id" gorm:"index;size:64"`
	Namespace      string    `json:"namespace" gorm:"size:253"`
	Name           string    `json:"name"`
	CreatedBy      string    `json:"created_by"`
	ResourceCount  int       `json:"resource_count"`
	IncludeSecrets bool      `json:"include_secrets"`
	Manifest       string    `json:"manifest,omitempty" gorm:"type:text"`
	CreatedAt      time.Time `json:"created_at"`
}

// RestoreItem exposes object identity and progress only, never manifest data or raw API errors.
type RestoreItem struct {
	APIVersion string `json:"api_version"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
}

// ApprovalRequest is a pending decision for a change that should not apply immediately.
type ApprovalRequest struct {
	Change       *DeploymentChange `json:"change,omitempty" gorm:"serializer:json;type:text;column:deployment_change"`
	ExpiresAt    *time.Time        `json:"expires_at,omitempty"`
	Verification string            `json:"verification,omitempty"`
	Generation   int64             `json:"generation,omitempty"`
	ID           string            `json:"id" gorm:"primaryKey;size:36"`
	Kind         string            `json:"kind" gorm:"size:64;index"`
	Status       string            `json:"status" gorm:"size:32;index"`
	Title        string            `json:"title"`
	BackupID     string            `json:"backup_id" gorm:"size:36;index"`
	ClusterID    string            `json:"cluster_id" gorm:"size:64"`
	Namespace    string            `json:"namespace" gorm:"size:253"`
	RequestedBy  string            `json:"requested_by"`
	DecidedBy    string            `json:"decided_by"`
	Reason       string            `json:"reason" gorm:"type:text"`
	CreatedAt    time.Time         `json:"created_at"`
	Results      []RestoreItem     `json:"results,omitempty" gorm:"serializer:json;type:text"`
	RunID        string            `json:"-" gorm:"size:36"`
	LeaseUntil   *time.Time        `json:"lease_until,omitempty"`
	DecidedAt    *time.Time        `json:"decided_at,omitempty"`
}

// Store masked differences and only the identifiers needed for execution.
// Never persist a Pod template, which may contain environment credentials.
type ApprovalField struct {
	Field  string    `json:"field"`
	Values [3]string `json:"values"`
}

type DeploymentChange struct {
	Diff           []ApprovalField `json:"diff,omitempty"`
	Name           string          `json:"name"`
	UID            string          `json:"uid"`
	Version        string          `json:"version"`
	Images         []ImageChange   `json:"images,omitempty"`
	Revision       int64           `json:"revision,omitempty"`
	ReplicaSet     string          `json:"replicaSet,omitempty"`
	ReplicaUID     string          `json:"replicaUid,omitempty"`
	ReplicaVersion string          `json:"replicaVersion,omitempty"`
}
type ImageChange struct {
	Container string `json:"container"`
	Init      bool   `json:"init,omitempty"`
	From      string `json:"from"`
	To        string `json:"to"`
}
