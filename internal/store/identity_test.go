package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func identitySQLite(t *testing.T) *DatabaseStore {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sql, err := db.DB()
	require.NoError(t, err)
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sql.Close() })
	require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &WebAuthnCredential{}))
	return &DatabaseStore{db: db}
}

func TestMemoryUserIndexesStayConsistent(t *testing.T) {
	for name, users := range map[string]UserStore{"memory": NewMemoryStore(), "auth": NewMemoryAuthStore()} {
		t.Run(name, func(t *testing.T) {
			account := &User{Username: "one", Email: "one@example.org", IsActive: true}
			require.NoError(t, account.HashPassword("Before1!"))
			require.NoError(t, users.CreateUser(account))
			require.NoError(t, users.CreateUser(&User{Username: "two", Email: "two@example.org"}))
			require.NoError(t, account.HashPassword("After2!"))
			require.NoError(t, users.UpdateUser(account))
			bad := *account
			bad.Username, bad.Email = "changed", "two@example.org"
			require.Error(t, users.UpdateUser(&bad))
			_, err := users.GetUserByUsername("changed")
			require.Error(t, err)
			byID, err := users.GetUserByID(account.ID)
			require.NoError(t, err)
			byName, err := users.GetUserByUsername("one")
			require.NoError(t, err)
			byEmail, err := users.GetUserByEmail("one@example.org")
			require.NoError(t, err)
			require.Equal(t, byID, byName)
			require.Equal(t, byID, byEmail)
			require.False(t, byName.CheckPassword("Before1!"))
			require.True(t, byEmail.CheckPassword("After2!"))
			byID.Email = "renamed@example.org"
			byID.Username = "renamed"
			require.NoError(t, users.UpdateUser(byID))
			_, err = users.GetUserByUsername("one")
			require.Error(t, err)
			_, err = users.GetUserByEmail("one@example.org")
			require.Error(t, err)
			renamed, err := users.GetUserByEmail("renamed@example.org")
			require.NoError(t, err)
			require.Equal(t, byID.ID, renamed.ID)
		})
	}
}

func TestAccountVersionProtectsSecuritySettings(t *testing.T) {
	for name, users := range map[string]UserStore{"sqlite": identitySQLite(t), "memory": NewMemoryStore(), "auth": NewMemoryAuthStore()} {
		t.Run(name, func(t *testing.T) { checkAccountVersion(t, users) })
	}
}

func checkAccountVersion(t *testing.T, users UserStore) {
	t.Helper()
	account := &User{Username: "viewer", Email: "viewer@example.org", IsActive: true}
	require.NoError(t, account.HashPassword("Before1!"))
	require.NoError(t, users.CreateUser(account))
	current, err := users.GetUserByID(account.ID)
	require.NoError(t, err)
	stale := *current
	login := time.Now().Truncate(time.Microsecond)
	require.NoError(t, users.UpdateLoginTime(account.ID, login))
	current.TOTPEnabled, current.TOTPSecret = true, "temporary-test-secret"
	current.PasswordHash, current.Username, current.IsActive = "unrelated", "unrelated", false
	require.NoError(t, users.UpdateTOTP(current))
	got, err := users.GetUserByUsername("viewer")
	require.NoError(t, err)
	require.True(t, got.IsActive && got.TOTPEnabled)
	require.Equal(t, current.TOTPSecret, got.TOTPSecret)
	require.Equal(t, stale.PasswordHash, got.PasswordHash)
	require.True(t, got.LastLoginAt.Equal(login))
	require.False(t, got.UpdatedAt.Equal(stale.UpdatedAt))
	require.Error(t, users.UpdateTOTP(&stale))
	require.Error(t, users.UpdateUser(&stale))
	got.TOTPEnabled, got.TOTPSecret = false, ""
	require.NoError(t, users.UpdateTOTP(got))
	got, err = users.GetUserByEmail("viewer@example.org")
	require.NoError(t, err)
	require.False(t, got.TOTPEnabled)
	require.Empty(t, got.TOTPSecret)
	newLogin := login.Add(time.Minute)
	require.NoError(t, users.UpdateLoginTime(got.ID, newLogin))
	got.DisplayName = "new name"
	require.NoError(t, users.UpdateUser(got))
	after, err := users.GetUserByID(got.ID)
	require.NoError(t, err)
	require.True(t, after.LastLoginAt.Equal(newLogin))
	after.IsActive = false
	require.NoError(t, users.UpdateUser(after))
	after, err = users.GetUserByID(account.ID)
	require.NoError(t, err)
	require.False(t, after.IsActive)
	require.Error(t, users.UpdateLoginTime(got.ID, login))
	require.Error(t, users.UpdateTOTP(after))
	require.NoError(t, users.DeleteUser(got.ID))
	require.Error(t, users.UpdateUser(after))
	_, err = users.GetUserByID(account.ID)
	require.Error(t, err)
}

func TestUserSessionHeartbeatCannotReviveRevokedSession(t *testing.T) {
	for name, s := range map[string]Store{"sqlite": identitySQLite(t), "memory": NewMemoryStore()} {
		t.Run(name, func(t *testing.T) { checkSessionHeartbeat(t, s) })
	}
}

func checkSessionHeartbeat(t *testing.T, s Store) {
	t.Helper()
	account := &User{Username: "session", Email: "session@example.org", IsActive: true}
	require.NoError(t, s.CreateUser(account))
	now := time.Now().Truncate(time.Microsecond)
	expires := now.Add(time.Hour)
	require.NoError(t, s.CreateUserSession(&UserSession{
		SessionID: "first", UserID: account.ID, LastSeen: now, ExpiresAt: expires, IsActive: true,
	}))
	_, err := NewMemoryStore().GetUserSession("first")
	require.Error(t, err)
	beat, err := s.GetUserSession("first")
	require.NoError(t, err)
	beat.UserID++
	require.Error(t, s.UpdateUserSession(beat))
	beat.UserID = account.ID
	beat.ExpiresAt = expires.Add(time.Hour)
	beat.LastSeen = now.Add(time.Minute)
	require.NoError(t, s.UpdateUserSession(beat))
	beat.LastSeen = now
	require.NoError(t, s.UpdateUserSession(beat))
	current, err := s.GetUserSession("first")
	require.NoError(t, err)
	require.True(t, current.ExpiresAt.Equal(expires))
	require.True(t, current.LastSeen.Equal(now.Add(time.Minute)))
	require.NoError(t, s.DeleteUserSession("first"))
	require.Error(t, s.UpdateUserSession(beat))
	_, err = s.GetUserSession("first")
	require.Error(t, err)
}

func TestPasskeyIDsSurviveRemoval(t *testing.T) {
	for name, storage := range map[string]Store{"sqlite": identitySQLite(t), "memory": NewMemoryStore()} {
		t.Run(name, func(t *testing.T) {
			create := func(id string) uint {
				cred := &WebAuthnCredential{UserID: 1, CredentialID: []byte(id), CredentialJSON: "{}"}
				require.NoError(t, storage.SaveWebAuthnCredential(cred))
				return cred.ID
			}
			create("first")
			retained := create("second")
			require.Error(t, storage.DeleteWebAuthnCredential(2, []byte("first")))
			require.NoError(t, storage.DeleteWebAuthnCredential(1, []byte("first")))
			require.NotEqual(t, retained, create("third"))
			require.Error(t, storage.SaveWebAuthnCredential(&WebAuthnCredential{UserID: 2, CredentialID: []byte("second")}))
			list, err := storage.ListWebAuthnCredentials(1)
			require.NoError(t, err)
			require.Len(t, list, 2)
			list[0].CredentialID[0] = 'x'
			cred, err := storage.FindWebAuthnByCredentialID([]byte("second"))
			require.NoError(t, err)
			require.Equal(t, retained, cred.ID)
		})
	}
}

func checkPasswordRotation(t *testing.T, s Store) {
	t.Helper()
	account := &User{Username: "rotation", Email: "rotation@example.org", MustChangePassword: true, IsActive: true}
	require.NoError(t, account.HashPassword("Before1!"))
	require.NoError(t, s.CreateUser(account))
	current, err := s.GetUserByID(account.ID)
	require.NoError(t, err)
	stale := *current
	for _, id := range []string{"one", "two"} {
		require.NoError(t, s.CreateUserSession(&UserSession{SessionID: id, UserID: account.ID, IsActive: true}))
	}
	require.NoError(t, current.HashPassword("After2!"))
	count, err := s.ChangePasswordAndRevokeSessions(current)
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	after, err := s.GetUserByUsername(account.Username)
	require.NoError(t, err)
	require.False(t, after.MustChangePassword)
	require.Equal(t, current.PasswordHash, after.PasswordHash)
	require.NoError(t, s.CreateUserSession(&UserSession{SessionID: "new", UserID: account.ID, IsActive: true}))
	_, err = s.ChangePasswordAndRevokeSessions(&stale)
	require.Error(t, err)
	sessions, err := s.GetUserSessions(account.ID)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	require.Equal(t, "new", sessions[0].SessionID)
}

func TestPasswordRotationRevokesOnlyExistingSessions(t *testing.T) {
	for name, storage := range map[string]Store{"sqlite": identitySQLite(t), "memory": NewMemoryStore()} {
		t.Run(name, func(t *testing.T) { checkPasswordRotation(t, storage) })
	}
}

func TestPasswordRotationRollsBackWhenRevocationFails(t *testing.T) {
	db := identitySQLite(t)
	account := &User{Username: "test", Email: "test@example.org", MustChangePassword: true, IsActive: true}
	require.NoError(t, account.HashPassword("Before1!"))
	require.NoError(t, db.CreateUser(account))
	require.NoError(t, db.CreateUserSession(&UserSession{SessionID: "one", UserID: account.ID, IsActive: true}))
	require.NoError(t, db.db.Exec(`CREATE TRIGGER simulate_failure BEFORE DELETE ON user_sessions
		BEGIN SELECT RAISE(ABORT, 'simulated storage error'); END;`).Error)
	next := *account
	require.NoError(t, next.HashPassword("After2!"))
	revoked, err := db.ChangePasswordAndRevokeSessions(&next)
	require.Error(t, err)
	require.Zero(t, revoked)
	after, err := db.GetUserByUsername(account.Username)
	require.NoError(t, err)
	require.True(t, after.MustChangePassword)
	require.Equal(t, account.PasswordHash, after.PasswordHash)
	require.True(t, after.UpdatedAt.Equal(account.UpdatedAt))
	_, err = db.GetUserSession("one")
	require.NoError(t, err)
}

func TestLegacySystemGrantMigration(t *testing.T) {
	s := identitySQLite(t)
	require.NoError(t, s.Initialize())
	var initial UserRole
	require.NoError(t, s.db.First(&initial).Error)
	// A legacy build populated assigned_by with zero even on system grants.
	require.NoError(t, s.db.Exec("UPDATE user_roles SET assigned_by=0 WHERE id=?", initial.ID).Error)
	var role Role
	require.NoError(t, s.db.Where("name=?", "viewer").First(&role).Error)
	manual := UserRole{UserID: initial.UserID, RoleID: role.ID, AssignedBy: &initial.UserID}
	require.NoError(t, s.db.Create(&manual).Error)
	for range 2 {
		require.NoError(t, s.Initialize())
		var grants []UserRole
		require.NoError(t, s.db.Order("id").Find(&grants).Error)
		require.Len(t, grants, 2)
		require.Nil(t, grants[0].AssignedBy)
		require.Equal(t, initial.RoleID, grants[0].RoleID)
		require.Equal(t, manual.AssignedBy, grants[1].AssignedBy)
		var violations int
		require.NoError(t, s.db.Raw("SELECT count(*) FROM pragma_foreign_key_check").Scan(&violations).Error)
		require.Zero(t, violations)
	}
}
