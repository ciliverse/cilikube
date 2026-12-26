package store

import (
	"errors"
	"slices"

	"gorm.io/gorm"
)

var errSessionAccount = errors.New("session requires an active account")

// AdmitUserSession serializes logins with other logins, account suspension
// and role replacement, including requests handled by another replica.
// The old sessions are removed only if the new row can be committed.
func (s *DatabaseStore) AdmitUserSession(session *UserSession, limit int) ([]UserSession, error) {
	next := *session
	var evicted []UserSession
	err := s.db.Transaction(func(tx *gorm.DB) error {
		lock := tx.Model(&User{}).Where("id = ? AND is_active = ?", next.UserID, true).
			UpdateColumn("updated_at", gorm.Expr("updated_at"))
		if lock.Error != nil {
			return lock.Error
		}
		if lock.RowsAffected != 1 {
			return errSessionAccount
		}
		if err := tx.Create(&next).Error; err != nil {
			return err
		}
		if limit <= 0 {
			return nil
		}
		// IDs reflect insertion order while the account lock is held.
		// Replica wall clocks may disagree. Never audit the session key.
		if err := tx.Select("id", "user_id", "ip_address", "user_agent").
			Where("user_id = ? AND is_active = ?", next.UserID, true).
			Order("id DESC").Offset(limit).Find(&evicted).Error; err != nil {
			return err
		}
		for batch := range slices.Chunk(evicted, 500) {
			if err := tx.Where("user_id = ?", next.UserID).Delete(&batch).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	*session = next
	return evicted, nil
}

func (s *MemoryStore) AdmitUserSession(session *UserSession, limit int) ([]UserSession, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	id := session.UserID
	if user := s.users[id]; user == nil || !user.IsActive {
		return nil, errSessionAccount
	}
	if err := s.createUserSessionLocked(session); err != nil {
		return nil, err
	}
	active := s.sessionsByUser[id]
	if limit <= 0 || len(active) <= limit {
		return nil, nil
	}
	evicted := make([]UserSession, 0, len(active)-limit)
	for _, key := range active[:len(active)-limit] {
		prev := s.sessions[key]
		evicted = append(evicted, UserSession{UserID: id, IPAddress: prev.IPAddress, UserAgent: prev.UserAgent})
		delete(s.sessions, key)
	}
	s.sessionsByUser[id] = slices.Delete(active, 0, len(active)-limit)
	return evicted, nil
}
