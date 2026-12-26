package service

import (
	"fmt"

	gormadapter "github.com/casbin/gorm-adapter/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A replacement must be one database commit. Otherwise a second replica
// could reload an empty or half-populated policy during startup or an edit.
func (s *PermissionService) replaceShared(roles []string, policies []rolePolicy, bootstrap bool) error {
	err := s.shared.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(112900101, 3)").Error; err != nil {
			return err
		}
		if err := tx.Where("ptype = ? AND v0 IN ?", "p", roles).Delete(&gormadapter.CasbinRule{}).Error; err != nil {
			return err
		}
		rules := make([]gormadapter.CasbinRule, 0, len(policies))
		for _, p := range policies {
			rules = append(rules, gormadapter.CasbinRule{Ptype: "p", V0: p.role, V1: p.object, V2: p.action})
		}
		if len(rules) > 0 {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rules, 100).Error; err != nil {
				return err
			}
		}
		if bootstrap {
			if err := tx.Where("ptype = ? AND v0 LIKE ?", "g", "user:%").Delete(&gormadapter.CasbinRule{}).Error; err != nil {
				return err
			}
			return insertUserGroups(tx, 0)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.reload()
}

func insertUserGroups(tx *gorm.DB, user uint) error {
	// Resolve the full set, including roles beyond the first user-list page.
	query := `INSERT INTO casbin_rule (ptype,v0,v1,v2,v3,v4,v5)
  SELECT DISTINCT 'g','user:' || CAST(ur.user_id AS TEXT),r.name,'','','',''
  FROM user_roles ur JOIN roles r ON r.id=ur.role_id JOIN users u ON u.id=ur.user_id
  WHERE u.is_active AND u.deleted_at IS NULL`
	args := []any{}
	if user != 0 {
		query += " AND ur.user_id = ?"
		args = append(args, user)
	}
	return tx.Exec(query+" ON CONFLICT DO NOTHING", args...).Error
}

func (s *PermissionService) syncSharedRoles(user uint) error {
	err := s.shared.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(112900101, 3)").Error; err != nil {
			return err
		}
		if err := tx.Where("ptype = ? AND v0 = ?", "g", fmt.Sprintf("user:%d", user)).Delete(&gormadapter.CasbinRule{}).Error; err != nil {
			return err
		}
		return insertUserGroups(tx, user)
	})
	if err != nil {
		return err
	}
	return s.reload()
}

func (s *PermissionService) reload() error {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	return s.enforcer.LoadPolicy()
}
