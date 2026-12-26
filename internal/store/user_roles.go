package store

import (
	"errors"
	"slices"

	"gorm.io/gorm"
)

var ErrRoleConflict = errors.New("role assignments changed, refresh and retry")

// Profile is optional. Only the administrator-editable fields are persisted.
type RoleChange struct {
	UserID, Actor uint
	Before, After []uint
	Profile       *User
}

func roleSet(ids []uint) []uint {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// CreateUserWithRoles never publishes a partially provisioned account.
// A custom role may grant less access than the default viewer role.
func (s *DatabaseStore) CreateUserWithRoles(user *User, roleIDs []uint, actor uint) error {
	next := *user
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&next).Error; err != nil {
			return err
		}
		return setMemberships(tx, next.ID, actor, nil, roleSet(roleIDs))
	})
	if err == nil {
		*user = next
	}
	return err
}

func (s *MemoryStore) CreateUserWithRoles(user *User, roleIDs []uint, actor uint) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	for _, id := range roleIDs {
		if s.roles[id] == nil {
			return ErrRoleConflict
		}
	}
	if err := s.createUserLocked(user); err != nil {
		return err
	}
	s.userRoles[user.ID] = roleSet(roleIDs)
	return nil
}

// A single write lock orders competing edits across replicas. Preserve the
// original attribution of retained memberships. Readers must never see a
// partially replaced set or an old session after a role change.
func (s *DatabaseStore) ChangeUserRoles(change RoleChange) error {
	userID, actor := change.UserID, change.Actor
	before, after := roleSet(change.Before), roleSet(change.After)
	return s.db.Transaction(func(tx *gorm.DB) error {
		// The first write takes a reserved SQLite lock or a PostgreSQL
		// row lock. No-op edits leave the profile timestamp untouched.
		lock := tx.Model(&User{}).Where("id = ? AND COALESCE(auth_source, '') <> 'oidc'", userID)
		if profile := change.Profile; profile != nil {
			if profile.ID != userID {
				return ErrRoleConflict
			}
			next := *profile
			lock = lock.Where("updated_at = ?", profile.UpdatedAt).
				Select("Email", "DisplayName", "AvatarURL", "IsActive", "UpdatedAt").Updates(&next)
		} else {
			lock = lock.UpdateColumn("updated_at", gorm.Expr("updated_at"))
		}
		if lock.Error != nil {
			return lock.Error
		}
		if lock.RowsAffected != 1 {
			return ErrRoleConflict
		}
		var existing []uint
		if err := tx.Model(&UserRole{}).Where("user_id = ?", userID).Pluck("role_id", &existing).Error; err != nil {
			return err
		}
		if !slices.Equal(roleSet(existing), before) {
			return ErrRoleConflict
		}
		if slices.Equal(before, after) {
			if change.Profile != nil && !change.Profile.IsActive {
				return tx.Where("user_id = ?", userID).Delete(&UserSession{}).Error
			}
			return nil
		}
		if err := setMemberships(tx, userID, actor, before, after); err != nil {
			return err
		}
		return tx.Where("user_id = ?", userID).Delete(&UserSession{}).Error
	})
}

func setMemberships(tx *gorm.DB, userID, actor uint, before, after []uint) error {
	if len(after) != 0 {
		var count int64
		if err := tx.Model(&Role{}).Where("id IN ?", after).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(after)) {
			return ErrRoleConflict
		}
	}
	if len(before) > 0 {
		remove := tx.Where("user_id = ?", userID)
		if len(after) != 0 {
			remove = remove.Where("role_id NOT IN ?", after)
		}
		if err := remove.Delete(&UserRole{}).Error; err != nil {
			return err
		}
	}
	for _, id := range after {
		if _, retained := slices.BinarySearch(before, id); retained {
			continue
		}
		row := UserRole{UserID: userID, RoleID: id}
		if actor != 0 {
			row.AssignedBy = &actor
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *MemoryStore) ChangeUserRoles(change RoleChange) error {
	userID := change.UserID
	s.mutex.Lock()
	defer s.mutex.Unlock()
	before, after := roleSet(change.Before), roleSet(change.After)
	user := s.users[userID]
	if user == nil || user.AuthSource == "oidc" || !slices.Equal(roleSet(s.userRoles[userID]), before) {
		return ErrRoleConflict
	}
	for _, roleID := range after {
		if s.roles[roleID] == nil {
			return ErrRoleConflict
		}
	}
	if profile := change.Profile; profile != nil {
		if profile.ID != userID || !profile.UpdatedAt.Equal(user.UpdatedAt) {
			return ErrRoleConflict
		}
		next := *user
		next.Email, next.DisplayName, next.AvatarURL = profile.Email, profile.DisplayName, profile.AvatarURL
		next.IsActive, next.UpdatedAt = profile.IsActive, profile.UpdatedAt
		if err := replaceMemoryUser(s.users, s.usersByName, s.usersByEmail, user, &next); err != nil {
			return err
		}
	}
	if !slices.Equal(before, after) || change.Profile != nil && !change.Profile.IsActive {
		s.userRoles[userID] = after
		s.deleteUserSessionsLocked(userID)
	}
	return nil
}

// SetUserActive commits disabling and revocation as one operation. Re-enabling
// an account must never make sessions from before the suspension usable.
func (s *DatabaseStore) SetUserActive(user *User, active bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		update := tx.Model(&User{}).Where("id = ? AND updated_at = ?", user.ID, user.UpdatedAt).
			Update("is_active", active)
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return ErrRoleConflict
		}
		if !active {
			return tx.Where("user_id = ?", user.ID).Delete(&UserSession{}).Error
		}
		return nil
	})
}

func (s *MemoryStore) SetUserActive(user *User, active bool) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	current := s.users[user.ID]
	if current == nil || !current.UpdatedAt.Equal(user.UpdatedAt) {
		return ErrRoleConflict
	}
	next := *current
	next.IsActive = active
	if err := replaceMemoryUser(s.users, s.usersByName, s.usersByEmail, current, &next); err != nil {
		return err
	}
	if !active {
		s.deleteUserSessionsLocked(user.ID)
	}
	return nil
}
