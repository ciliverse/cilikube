package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ciliverse/cilikube/internal/store"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrOIDCUnavailable = errors.New("OIDC is not available")
	ErrOIDCRejected    = errors.New("identity or login request rejected")
	ErrOIDCMapping     = errors.New("no matching OIDC access rule")
	ErrOIDCRevision    = errors.New("OIDC configuration changed")
	ErrOIDCRule        = errors.New("invalid group, role or project")
)

type OIDCSettings struct {
	Enabled        bool             `json:"enabled"`
	Configured     bool             `json:"configured"`
	Name           string           `json:"name"`
	Issuer         string           `json:"issuer"`
	ClientID       string           `json:"clientId"`
	RedirectURL    string           `json:"redirectUrl"`
	GroupsClaim    string           `json:"groupsClaim"`
	SessionMinutes int              `json:"sessionMinutes"`
	Revision       int64            `json:"revision"`
	Rules          []store.OIDCRule `json:"rules"`
	Accounts       int64            `json:"accounts"`
	Sessions       int64            `json:"sessions"`
}

type OIDCMappingInput struct {
	Revision int64            `json:"revision"`
	Rules    []store.OIDCRule `json:"rules"`
	Revoke   bool             `json:"revoke"`
}

func oidcKey(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Serializes policy changes and sign-ins across replicas without holding
// any lock during discovery, code exchange, token validation or user I/O.
func (s *OIDCService) policyLock(tx *gorm.DB) (store.OIDCPolicy, error) {
	var row store.OIDCPolicy
	if err := tx.Model(&row).Where("id=1").UpdateColumn("revision", gorm.Expr("revision")).Error; err != nil {
		return row, err
	}
	err := tx.First(&row, 1).Error
	return row, err
}

func revokeFederated(tx *gorm.DB, uid uint) error {
	ids := tx.Model(&store.User{}).Select("id").Where("auth_source=?", "oidc")
	if uid != 0 {
		ids = ids.Where("id=?", uid)
	}
	if err := tx.Where("user_id IN (?)", ids).Delete(&store.UserSession{}).Error; err != nil {
		return err
	}
	if err := tx.Where("user_id IN (?)", ids).Delete(&store.UserRole{}).Error; err != nil {
		return err
	}
	if err := tx.Where("user_id IN (?) AND source=?", ids, "oidc").Delete(&store.ProjectMember{}).Error; err != nil {
		return err
	}
	return tx.Model(&store.OIDCIdentity{}).Where("user_id IN (?)", ids).Updates(map[string]any{"authorization": "", "generation": uuid.NewString(), "synced_at": time.Now().UTC()}).Error
}

func (s *OIDCService) Bootstrap() error {
	if s == nil || s.db == nil {
		return nil
	}
	key := oidcKey([]string{s.cfg.Issuer, s.cfg.ClientID})
	return s.db.Transaction(func(tx *gorm.DB) error {
		create := store.OIDCPolicy{ID: 1, Revision: 1, ProviderKey: key, ConfigKey: s.configKey}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&create).Error; err != nil {
			return err
		}
		row, err := s.policyLock(tx)
		if err != nil {
			return err
		}
		if row.ConfigKey == s.configKey {
			return nil
		}
		// A different issuer/client must never inherit the old tenant's rules.
		if !s.ready {
			key = row.ProviderKey
		}
		if row.ProviderKey != key {
			if err := tx.Where("1=1").Delete(&store.OIDCRule{}).Error; err != nil {
				return err
			}
		}
		if err := revokeFederated(tx, 0); err != nil {
			return err
		}
		return tx.Model(&row).Updates(map[string]any{"revision": row.Revision + 1, "provider_key": key, "config_key": s.configKey}).Error
	})
}

func (s *OIDCService) Settings(ctx context.Context) (OIDCSettings, error) {
	cfg := s.cfg
	result := OIDCSettings{Enabled: cfg.Enabled, Configured: s.ready, Name: cfg.Name, Issuer: cfg.Issuer, ClientID: cfg.ClientID, RedirectURL: cfg.RedirectURL,
		GroupsClaim: cfg.GroupsClaim, SessionMinutes: cfg.SessionMinutes, Rules: []store.OIDCRule{}}
	if !s.ready {
		result.Issuer, result.RedirectURL, result.ClientID = "", "", ""
	}
	if s.db == nil {
		return result, nil
	}
	db := s.db.WithContext(ctx)
	var current store.OIDCPolicy
	if err := db.First(&current, 1).Error; err != nil {
		return result, err
	}
	result.Revision = current.Revision
	if err := db.Order("group_name,project_id").Find(&result.Rules).Error; err != nil {
		return result, err
	}
	if err := db.Model(&store.OIDCIdentity{}).Count(&result.Accounts).Error; err != nil {
		return result, err
	}
	err := db.Model(&store.UserSession{}).Where("user_id IN (?) AND is_active=? AND expires_at>?", db.Model(&store.OIDCIdentity{}).Select("user_id"), true, time.Now()).Count(&result.Sessions).Error
	return result, err
}

func (s *OIDCService) Replace(ctx context.Context, input OIDCMappingInput) error {
	if !s.ready {
		return ErrOIDCUnavailable
	}
	if input.Rules == nil || len(input.Rules) > 100 || !input.Revoke {
		return ErrOIDCRule
	}
	seen := map[[2]string]bool{}
	projectIDs := map[string]bool{}
	for _, r := range input.Rules {
		k := [2]string{r.Group, r.ProjectID}
		if r.Group == "" || !utf8.ValidString(r.Group) || utf8.RuneCountInString(r.Group) > 256 || strings.TrimSpace(r.Group) != r.Group ||
			strings.IndexFunc(r.Group, unicode.IsControl) >= 0 || (r.Role != "viewer" && r.Role != "editor") || seen[k] {
			return ErrOIDCRule
		}
		if r.ProjectID != "" {
			if uuid.Validate(r.ProjectID) != nil {
				return ErrOIDCRule
			}
			projectIDs[r.ProjectID] = true
		}
		seen[k] = true
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := s.policyLock(tx)
		if err != nil {
			return err
		}
		if current.Revision != input.Revision || current.ConfigKey != s.configKey {
			return ErrOIDCRevision
		}
		if len(projectIDs) > 0 {
			ids := make([]string, 0, len(projectIDs))
			for id := range projectIDs {
				ids = append(ids, id)
			}
			var projects []store.Project
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").Where("id IN ?", ids).Order("id").Find(&projects).Error; err != nil {
				return err
			}
			if len(projects) != len(ids) {
				return ErrOIDCRule
			}
		}
		if err := tx.Where("1=1").Delete(&store.OIDCRule{}).Error; err != nil {
			return err
		}
		if len(input.Rules) > 0 {
			if err := tx.Create(&input.Rules).Error; err != nil {
				return err
			}
		}
		if err := revokeFederated(tx, 0); err != nil {
			return err
		}
		return tx.Model(&current).Update("revision", current.Revision+1).Error
	})
}

func matchingRules(rules []store.OIDCRule, groups []string) (string, map[string]string) {
	byProject := map[string]string{}
	role := ""
	for _, r := range rules {
		if !slices.Contains(groups, r.Group) || (r.Role != "viewer" && r.Role != "editor") {
			continue
		}
		if role == "" || r.Role == "editor" {
			role = r.Role
		}
		if r.ProjectID != "" && byProject[r.ProjectID] != "editor" {
			byProject[r.ProjectID] = r.Role
		}
	}
	return role, byProject
}

type oidcClaims struct {
	Sequence int64
	Subject  string
	Name     string
	Groups   []string
	Expiry   time.Time
}

// No email-based linking. A dedicated account has no local password or
// alternate sign-in mechanism. A missing group claim is an empty grant set.
func (s *OIDCService) syncIdentity(ctx context.Context, claims oidcClaims, revision int64) (store.User, store.OIDCIdentity, error) {
	principal := oidcKey([]string{s.cfg.Issuer, claims.Subject})
	var user store.User
	var identity store.OIDCIdentity
	granted := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := s.policyLock(tx)
		if err != nil {
			return err
		}
		if current.ConfigKey != s.configKey || current.Revision != revision {
			return ErrOIDCRevision
		}
		if err := oidcBarrier(tx, principal, claims.Sequence); err != nil {
			return err
		}
		var rules []store.OIDCRule
		if err := tx.Find(&rules).Error; err != nil {
			return err
		}
		role, projects := matchingRules(rules, claims.Groups)
		q := tx.Where("principal=?", principal).Limit(1).Find(&identity)
		if q.Error != nil {
			return q.Error
		}
		if role == "" {
			if q.RowsAffected == 1 {
				return revokeFederated(tx, identity.UserID)
			}
			return nil
		}
		now := time.Now().UTC()
		if q.RowsAffected == 0 {
			// Reserve a distinct local handle even if someone already
			// registered the preferred username or the IdP email.
			name := "oidc-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
			display := strings.TrimSpace(claims.Name)
			if display == "" || len(display) > 256 || strings.IndexFunc(display, unicode.IsControl) >= 0 {
				display = name
			}
			user = store.User{Username: name, Email: name + "@sso.invalid", DisplayName: display, PasswordHash: "!", AuthSource: "oidc", IsActive: true}
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
			identity = store.OIDCIdentity{Principal: principal, UserID: user.ID, SyncedAt: now}
			if err := tx.Create(&identity).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id=? AND auth_source='oidc' AND deleted_at IS NULL", identity.UserID).Error; err != nil {
				return err
			}
			if !user.IsActive {
				return revokeFederated(tx, user.ID)
			}
		}
		if err := store.RestrictUser(tx, user.ID); err != nil {
			return err
		}
		authorization := oidcKey([]any{role, projects, revision})
		if identity.Authorization != authorization {
			if err := revokeFederated(tx, user.ID); err != nil {
				return err
			}
			var bound store.Role
			if err := tx.Where("name=? AND is_system=?", role, true).First(&bound).Error; err != nil {
				return err
			}
			if err := tx.Create(&store.UserRole{UserID: user.ID, RoleID: bound.ID}).Error; err != nil {
				return err
			}
			for project, access := range projects {
				if err := tx.Create(&store.ProjectMember{ProjectID: project, UserID: user.ID, Role: access, Source: "oidc"}).Error; err != nil {
					return err
				}
			}
			identity.Authorization, identity.Generation = authorization, uuid.NewString()
		}
		identity.SyncedAt = now
		granted = true
		return tx.Model(&identity).Select("authorization", "generation", "synced_at").Updates(&identity).Error
	})
	if err != nil {
		return user, identity, err
	}
	if !granted {
		if identity.UserID != 0 && s.auth.syncRoles != nil {
			_ = s.auth.syncRoles(identity.UserID)
		}
		return user, identity, ErrOIDCMapping
	}
	return user, identity, nil
}

// An authenticated lifecycle notification can only revoke an existing
// identity. It cannot create accounts, set groups, or grant roles.
func (s *OIDCService) Revoke(ctx context.Context, issuer, subject string) error {
	if !s.ready || issuer != s.cfg.Issuer || subject == "" || len(subject) > 255 {
		return ErrOIDCRejected
	}
	var identity store.OIDCIdentity
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row, err := s.policyLock(tx)
		if err != nil {
			return err
		}
		if row.ConfigKey != s.configKey {
			return ErrOIDCRevision
		}
		principal := oidcKey([]string{issuer, subject})
		// Do not let an older, still pending authorization undo revocation.
		next := row.Sequence + 1
		if err = tx.Model(&row).UpdateColumn("sequence", next).Error; err != nil {
			return err
		}
		if err = oidcBarrier(tx, principal, next); err != nil {
			return err
		}
		q := tx.Where("principal=?", principal).Limit(1).Find(&identity)
		if q.Error != nil || q.RowsAffected == 0 {
			return q.Error
		}
		return revokeFederated(tx, identity.UserID)
	})
	if err == nil && identity.UserID != 0 && s.auth.syncRoles != nil {
		err = s.auth.syncRoles(identity.UserID)
	}
	return err
}

// Called with the policy row locked. The shared counter orders sign-ins
// across processes without relying on synchronized system clocks.
func oidcBarrier(tx *gorm.DB, principal string, seq int64) error {
	now, err := store.DatabaseTime(tx)
	if err != nil {
		return err
	}
	if err = tx.Where("expires_at <= ?", now).Delete(&store.OIDCBarrier{}).Error; err != nil {
		return err
	}
	var previous store.OIDCBarrier
	if err = tx.Where("principal=?", principal).Limit(1).Find(&previous).Error; err != nil {
		return err
	}
	if seq <= previous.Sequence {
		return ErrOIDCRevision
	}
	row := store.OIDCBarrier{Principal: principal, Sequence: seq, ExpiresAt: now.Add(2 * challengeLifetime)}
	return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
}
