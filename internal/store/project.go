package store

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ScopeLock records that this account has opted into explicit grants. Removing
// the last membership must not reactivate the legacy no-grants default.
type ScopeLock struct {
	UserID uint `gorm:"primaryKey;autoIncrement:false"`
}

func RestrictUser(tx *gorm.DB, user uint) error {
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ScopeLock{UserID: user}).Error
}

type Team struct {
	ID        string    `gorm:"primaryKey;size:36" json:"id"`
	Name      string    `gorm:"size:80;not null;uniqueIndex" json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

type TeamMember struct {
	TeamID string `gorm:"primaryKey;size:36" json:"teamId"`
	UserID uint   `gorm:"primaryKey;autoIncrement:false;index" json:"userId"`
	Role   string `gorm:"size:16;not null" json:"role"`
}

// ProjectMember is a direct, source-specific binding independent of team
// membership. Removing an identity provider binding preserves manual access.
type ProjectMember struct {
	ProjectID string `gorm:"primaryKey;size:36" json:"projectId"`
	UserID    uint   `gorm:"primaryKey;autoIncrement:false;index" json:"userId"`
	Source    string `gorm:"primaryKey;size:64" json:"source"`
	Role      string `gorm:"size:16;not null" json:"role"`
}

// Quantities are integers in explicit units so admission never rounds a
// fractional CPU or a binary storage quantity through floating point.
type Budget struct {
	CPUMilli  int64 `gorm:"column:cpu_milli;not null" json:"cpuMilli"`
	MemoryMi  int64 `gorm:"column:memory_mi;not null" json:"memoryMi"`
	StorageGi int64 `gorm:"column:storage_gi;not null" json:"storageGi"`
	Pods      int64 `gorm:"not null" json:"pods"`
}

func (b Budget) Valid() bool {
	return b.CPUMilli > 0 && b.CPUMilli <= 1_000_000_000 && b.MemoryMi > 0 && b.MemoryMi <= 1_000_000_000 && b.StorageGi >= 0 && b.StorageGi <= 1_000_000_000 && b.Pods > 0 && b.Pods <= 1_000_000
}
func (b Budget) Add(o Budget) Budget {
	return Budget{b.CPUMilli + o.CPUMilli, b.MemoryMi + o.MemoryMi, b.StorageGi + o.StorageGi, b.Pods + o.Pods}
}
func (b Budget) Covers(o Budget) bool {
	return b.CPUMilli >= o.CPUMilli && b.MemoryMi >= o.MemoryMi && b.StorageGi >= o.StorageGi && b.Pods >= o.Pods
}

type Project struct {
	ID        string    `gorm:"primaryKey;size:36" json:"id"`
	TeamID    string    `gorm:"index;size:36;not null" json:"teamId"`
	Name      string    `gorm:"size:80;not null;uniqueIndex" json:"name"`
	Budget    Budget    `gorm:"embedded" json:"budget"`
	Revision  int64     `gorm:"not null" json:"revision"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type ProjectNamespace struct {
	ID           string    `gorm:"primaryKey;size:36" json:"id"`
	ProjectID    string    `gorm:"index;size:36;not null" json:"projectId"`
	ClusterID    string    `gorm:"uniqueIndex:project_scope;size:36;not null" json:"clusterId"`
	Namespace    string    `gorm:"uniqueIndex:project_scope;size:63;not null" json:"namespace"`
	NamespaceUID string    `gorm:"size:128" json:"namespaceUid"`
	QuotaUID     string    `gorm:"size:128" json:"quotaUid"`
	LimitUID     string    `gorm:"size:128" json:"limitUid"`
	Allocation   Budget    `gorm:"embedded" json:"allocation"`
	Adopted      bool      `json:"adopted"`
	State        string    `gorm:"size:16;not null" json:"state"`
	CreatedBy    uint      `json:"createdBy"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Single-statement snapshot. A tombstone has no cluster and grants nothing.
// Only fully initialized namespaces can contribute derived permissions.
func (s *DatabaseStore) EffectiveGrants(user uint) ([]AccessGrant, bool, error) {
	const query = `
    SELECT id,user_id,cluster_id,namespace,'direct' AS source,'' AS project_id,'' AS namespace_uid,'' AS scope_role
      FROM access_grants WHERE user_id=?
    UNION ALL
    SELECT 0,user_id,'','','restricted','','','' FROM scope_locks WHERE user_id=?
    UNION ALL
    SELECT 0,m.user_id,n.cluster_id,n.namespace,'team',p.id,n.namespace_uid,m.role
      FROM team_members m JOIN projects p ON p.team_id=m.team_id
      JOIN project_namespaces n ON n.project_id=p.id AND n.state='active' WHERE m.user_id=?
    UNION ALL
    SELECT 0,m.user_id,n.cluster_id,n.namespace,m.source,m.project_id,n.namespace_uid,m.role
      FROM project_members m JOIN project_namespaces n ON n.project_id=m.project_id AND n.state='active' WHERE m.user_id=?`
	var rows []struct {
		ID, UserID                                                       uint
		ClusterID, Namespace, Source, ProjectID, NamespaceUID, ScopeRole string
	}
	if err := s.db.Raw(query, user, user, user, user).Scan(&rows).Error; err != nil {
		return nil, true, err
	}
	grants := make([]AccessGrant, 0, len(rows))
	for _, r := range rows {
		if r.ClusterID == "" {
			continue
		}
		grants = append(grants, AccessGrant{ID: r.ID, UserID: r.UserID, ClusterID: r.ClusterID, Namespace: r.Namespace, Source: r.Source, ProjectID: r.ProjectID, NamespaceUID: r.NamespaceUID, ScopeRole: r.ScopeRole})
	}
	return grants, len(rows) > 0, nil
}
