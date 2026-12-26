package store

import "time"

type OIDCPolicy struct {
	ID          int    `gorm:"primaryKey;autoIncrement:false"`
	Revision    int64  `gorm:"not null"`
	Sequence    int64  `gorm:"not null;default:0"`
	ProviderKey string `gorm:"size:64"`
	ConfigKey   string `gorm:"size:64"`
	UpdatedAt   time.Time
}

func (OIDCPolicy) TableName() string { return "oidc_policies" }

// Each mapping has a platform role and an optional project scope. No rule
// can grant the protected local administrator role.
type OIDCRule struct {
	Group     string `gorm:"column:group_name;primaryKey;size:256" json:"group"`
	Role      string `gorm:"size:16;not null" json:"role"`
	ProjectID string `gorm:"primaryKey;size:36;not null;index" json:"projectId"`
}

func (OIDCRule) TableName() string { return "oidc_rules" }

// A principal is indexed by issuer + subject, never by email, preferred
// username or display name. Raw tokens and group lists are not persisted.
type OIDCIdentity struct {
	Principal     string `gorm:"primaryKey;size:64"`
	UserID        uint   `gorm:"uniqueIndex;not null"`
	Authorization string `gorm:"size:64"`
	Generation    string `gorm:"size:36"`
	SyncedAt      time.Time
}

func (OIDCIdentity) TableName() string { return "oidc_identities" }

// Short-lived ordering marker, including for a first sign-in still in flight.
type OIDCBarrier struct {
	Principal string    `gorm:"primaryKey;size:64"`
	Sequence  int64     `gorm:"not null"`
	ExpiresAt time.Time `gorm:"not null;index"`
}
