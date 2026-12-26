package service

import (
	"context"
	"errors"
	"time"

	"github.com/ciliverse/cilikube"
	"github.com/ciliverse/cilikube/internal/store"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrPluginMissing = errors.New("plugin is unavailable")
	ErrPluginChanged = errors.New("plugin changed, refresh before updating")
	ErrPluginInvalid = errors.New("the plugin cannot be enabled")
)

type PluginService struct {
	Root, Version string
	DB            *gorm.DB
	Resources     *ResourceServiceFactory
}

func NewPluginService(root string, db *gorm.DB, resources *ResourceServiceFactory) *PluginService {
	if root == "" {
		root = "plugins"
	}
	return &PluginService{Root: root, Version: cilikube.Version(), DB: db, Resources: resources}
}

type PluginReport struct {
	Plugin
	Active      bool       `json:"active"`
	Problem     string     `json:"problem"`
	NeedsReview bool       `json:"needsReview"`
	Revision    int64      `json:"revision"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy   uint       `json:"updatedBy,omitempty"`
}

type PluginCatalog struct {
	HostVersion string         `json:"hostVersion"`
	Persistent  bool           `json:"persistent"`
	Items       []PluginReport `json:"items"`
}

type PluginSwitch struct {
	Enabled  *bool  `json:"enabled"`
	Digest   string `json:"digest"`
	Revision int64  `json:"revision"`
}

func (r *PluginReport) apply(setting store.PluginSetting) {
	if setting.ID == "" {
		return
	}
	r.Revision = setting.Revision
	r.UpdatedAt = &setting.UpdatedAt
	r.UpdatedBy = setting.UpdatedBy
	r.NeedsReview = r.Problem == "" && setting.Digest != r.Digest
	r.Active = r.Active && !r.NeedsReview && setting.Enabled
}

func (s *PluginService) Catalog(ctx context.Context) (PluginCatalog, error) {
	catalog := PluginCatalog{HostVersion: s.Version, Persistent: s.DB != nil, Items: []PluginReport{}}
	ids, err := s.ids()
	if err != nil {
		return catalog, err
	}
	settings := map[string]store.PluginSetting{}
	if s.DB != nil && len(ids) > 0 {
		var rows []store.PluginSetting
		if err = s.DB.WithContext(ctx).Find(&rows).Error; err != nil {
			return catalog, err
		}
		for _, r := range rows {
			settings[r.ID] = r
		}
	}
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return catalog, err
		}
		row, _ := s.scan(id, true)
		row.apply(settings[id])
		catalog.Items = append(catalog.Items, row)
	}
	return catalog, nil
}

func (s *PluginService) List(ctx context.Context, role string) ([]Plugin, error) {
	report, err := s.Catalog(ctx)
	out := []Plugin{}
	if err != nil {
		return out, err
	}
	for _, r := range report.Items {
		if r.Active && r.allowed(role) {
			out = append(out, r.Plugin)
		}
	}
	return out, nil
}

// Load and digest the file once. An old list result cannot be used to open
// a replaced, disabled or differently permissioned entry.
func (s *PluginService) Entry(ctx context.Context, id, role, digest string) (string, error) {
	r, html := s.scan(id, true)
	if !r.Active || !r.allowed(role) {
		return "", ErrPluginMissing
	}
	if s.DB != nil {
		var setting store.PluginSetting
		if err := s.DB.WithContext(ctx).Where("id=?", id).Limit(1).Find(&setting).Error; err != nil {
			return "", err
		}
		r.apply(setting)
	}
	if !r.Active {
		return "", ErrPluginMissing
	}
	if digest != r.Digest {
		return "", ErrPluginChanged
	}
	return string(html), nil
}

func (s *PluginService) Set(ctx context.Context, user uint, id string, change PluginSwitch) (PluginReport, error) {
	r, _ := s.scan(id, true)
	if s.DB == nil || change.Enabled == nil || user == 0 || change.Revision < 0 || r.Problem != "" {
		return r, ErrPluginInvalid
	}
	if change.Digest != r.Digest {
		return r, ErrPluginChanged
	}
	next := store.PluginSetting{ID: id, Enabled: *change.Enabled, Digest: r.Digest, Revision: change.Revision + 1, UpdatedAt: time.Now().UTC(), UpdatedBy: user}
	db := s.DB.WithContext(ctx)
	var op *gorm.DB
	if change.Revision == 0 {
		op = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&next)
	} else {
		op = db.Model(&store.PluginSetting{}).Where("id=? AND revision=?", id, change.Revision).
			Select("enabled", "revision", "digest", "updated_by", "updated_at").Updates(&next)
	}
	if op.Error != nil {
		return r, op.Error
	}
	if op.RowsAffected != 1 {
		return r, ErrPluginChanged
	}
	r.apply(next)
	return r, nil
}
