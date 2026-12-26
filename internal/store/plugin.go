package store

import "time"

// A setting pins the reviewed manifest and entry file. Changing a package
// cannot silently re-enable it or add permissions after an administrator vote.
type PluginSetting struct {
	ID        string `gorm:"primaryKey;size:64"`
	Enabled   bool   `gorm:"not null"`
	Digest    string `gorm:"not null;size:64"`
	Revision  int64  `gorm:"not null"`
	UpdatedBy uint   `gorm:"not null"`
	UpdatedAt time.Time
}
