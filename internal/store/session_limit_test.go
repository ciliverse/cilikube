package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSessionAdmissionOrderingAndIsolation(t *testing.T) {
	for name, db := range map[string]Store{"memory": NewMemoryStore(), "sqlite": identitySQLite(t)} {
		t.Run(name, func(t *testing.T) {
			user := &User{Username: "member", Email: "member@example.org", IsActive: true}
			other := &User{Username: "other", Email: "other@example.org", IsActive: true}
			require.NoError(t, db.CreateUser(user))
			require.NoError(t, db.CreateUser(other))
			admit := func(userID uint, number, limit int) []UserSession {
				entry := UserSession{
					UserID: userID, SessionID: fmt.Sprint(number), UserAgent: fmt.Sprintf("device-%d", number),
					// Deliberately simulate clock skew between two processes.
					CreatedAt: time.Now().Add(-time.Duration(number) * time.Minute), ExpiresAt: time.Now().Add(time.Hour),
				}
				evicted, err := db.AdmitUserSession(&entry, limit)
				require.NoError(t, err)
				return evicted
			}
			require.Empty(t, admit(other.ID, 0, 1))
			for i := 1; i <= 4; i++ {
				require.Empty(t, admit(user.ID, i, 0))
			}
			removed := admit(user.ID, 5, 2)
			require.Len(t, removed, 3)
			for _, session := range removed {
				require.Empty(t, session.SessionID)
				require.Equal(t, user.ID, session.UserID)
			}
			for _, key := range []string{"1", "2", "3"} {
				_, err := db.GetUserSession(key)
				require.Error(t, err)
			}
			for _, key := range []string{"0", "4", "5"} {
				_, err := db.GetUserSession(key)
				require.NoError(t, err)
			}
			require.NoError(t, db.SetUserActive(user, false))
			_, err := db.AdmitUserSession(&UserSession{UserID: user.ID, SessionID: "blocked"}, 3)
			require.ErrorIs(t, err, errSessionAccount)
			sessions, err := db.GetUserSessions(user.ID)
			require.NoError(t, err)
			require.Empty(t, sessions)
		})
	}
}

func TestSessionAdmissionRollsBackOnStorageFailure(t *testing.T) {
	s := identitySQLite(t)
	user := &User{Username: "worker", Email: "worker@example.org", IsActive: true}
	require.NoError(t, s.CreateUser(user))
	admit := func(name string) error {
		_, err := s.AdmitUserSession(&UserSession{UserID: user.ID, SessionID: name}, 1)
		return err
	}
	require.NoError(t, admit("original"))
	require.NoError(t, s.db.Exec("CREATE TRIGGER fail_rotation BEFORE DELETE ON user_sessions BEGIN SELECT RAISE(ABORT, 'test failure'); END").Error)
	require.ErrorContains(t, admit("new"), "test failure")
	entries, err := s.GetUserSessions(user.ID)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "original", entries[0].SessionID)
	require.NoError(t, s.db.Exec("DROP TRIGGER fail_rotation").Error)
	require.NoError(t, admit("new"))
	_, err = s.GetUserSession("original")
	require.Error(t, err)
}
