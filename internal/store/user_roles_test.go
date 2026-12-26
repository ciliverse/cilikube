package store

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func roleSQLite(t *testing.T) *DatabaseStore {
	t.Helper()
	s := identitySQLite(t)
	require.NoError(t, s.db.Exec("PRAGMA foreign_keys=ON").Error)
	require.NoError(t, s.db.AutoMigrate(&Role{}, &UserRole{}))
	return s
}

func seedRoleChange(t *testing.T, s Store) (RoleChange, uint) {
	t.Helper()
	actor := &User{Username: "manager", Email: "manager@example.org", IsActive: true}
	target := &User{Username: "worker", Email: "worker@example.org", DisplayName: "Before", IsActive: true}
	require.NoError(t, s.CreateUser(actor))
	require.NoError(t, s.CreateUser(target))
	read, edit, deploy := &Role{Name: "reader"}, &Role{Name: "writer"}, &Role{Name: "release"}
	for _, role := range []*Role{read, edit, deploy} {
		require.NoError(t, s.CreateRole(role))
	}
	change := RoleChange{UserID: target.ID, Actor: actor.ID, Before: []uint{read.ID}, After: []uint{edit.ID}}
	require.NoError(t, s.ChangeUserRoles(RoleChange{UserID: target.ID, Actor: actor.ID, After: change.Before}))
	for name, id := range map[string]uint{"tab-a": target.ID, "tab-b": target.ID, "manager": actor.ID} {
		require.NoError(t, s.CreateUserSession(&UserSession{
			UserID: id, SessionID: name, IsActive: true, ExpiresAt: time.Now().Add(time.Hour),
		}))
	}
	profile, err := s.GetUserByID(target.ID)
	require.NoError(t, err)
	profile.DisplayName = "After"
	change.Profile = profile
	return change, deploy.ID
}

func TestRoleChangeChecksSnapshotAndRevokesOnlyChangedUser(t *testing.T) {
	for name, s := range map[string]Store{"memory": NewMemoryStore(), "sqlite": roleSQLite(t)} {
		t.Run(name, func(t *testing.T) {
			change, alternate := seedRoleChange(t, s)
			invalid := change
			invalid.After = append([]uint{alternate}, 1000000)
			require.ErrorIs(t, s.ChangeUserRoles(invalid), ErrRoleConflict)
			profile, err := s.GetUserByID(change.UserID)
			require.NoError(t, err)
			require.Equal(t, "Before", profile.DisplayName)

			same := change
			same.After = same.Before
			require.NoError(t, s.ChangeUserRoles(same))
			profile, err = s.GetUserByID(change.UserID)
			require.NoError(t, err)
			require.Equal(t, "After", profile.DisplayName)
			require.ErrorIs(t, s.ChangeUserRoles(change), ErrRoleConflict, "stale profile")
			sessions, err := s.GetUserSessions(change.UserID)
			require.NoError(t, err)
			require.Len(t, sessions, 2)

			change.Profile = nil
			rival := change
			rival.After = []uint{alternate}
			start := make(chan struct{})
			results := make(chan error, 2)
			for _, edit := range []RoleChange{change, rival} {
				go func() {
					<-start
					results <- s.ChangeUserRoles(edit)
				}()
			}
			close(start)
			first, second := <-results, <-results
			if errors.Is(first, ErrRoleConflict) {
				first, second = second, first
			}
			require.NoError(t, first)
			require.ErrorIs(t, second, ErrRoleConflict)
			roles, err := s.GetUserRoles(change.UserID)
			require.NoError(t, err)
			require.Len(t, roles, 1)
			require.Contains(t, []uint{alternate, change.After[0]}, roles[0].ID)
			sessions, err = s.GetUserSessions(change.UserID)
			require.NoError(t, err)
			require.Empty(t, sessions)
			_, err = s.GetUserSession("manager")
			require.NoError(t, err)
		})
	}
}

func TestRoleChangeTransactionRollsBackOnInsertOrRevocationFailure(t *testing.T) {
	for _, failure := range []string{"INSERT ON user_roles", "DELETE ON user_sessions"} {
		t.Run(failure, func(t *testing.T) {
			s := roleSQLite(t)
			change, _ := seedRoleChange(t, s)
			require.NoError(t, s.db.Exec("CREATE TRIGGER injected BEFORE "+failure+
				" BEGIN SELECT RAISE(ABORT, 'test failure'); END").Error)
			require.ErrorContains(t, s.ChangeUserRoles(change), "test failure")
			user, err := s.GetUserByID(change.UserID)
			require.NoError(t, err)
			require.Equal(t, "Before", user.DisplayName)
			require.True(t, user.UpdatedAt.Equal(change.Profile.UpdatedAt))
			roles, err := s.GetUserRoles(change.UserID)
			require.NoError(t, err)
			require.Len(t, roles, 1)
			require.Equal(t, change.Before[0], roles[0].ID)
			sessions, err := s.GetUserSessions(change.UserID)
			require.NoError(t, err)
			require.Len(t, sessions, 2)
		})
	}
}

func TestRoleChangePreservesAttribution(t *testing.T) {
	s := roleSQLite(t)
	change, _ := seedRoleChange(t, s)
	var initial UserRole
	require.NoError(t, s.db.First(&initial).Error)
	require.Equal(t, &change.Actor, initial.AssignedBy)
	change.After = append(change.After, change.Before...)
	change.Actor = 0
	require.NoError(t, s.ChangeUserRoles(change))
	var memberships []UserRole
	require.NoError(t, s.db.Order("id").Find(&memberships).Error)
	require.Len(t, memberships, 2)
	require.Equal(t, initial, memberships[0])
	require.Nil(t, memberships[1].AssignedBy)
}

func TestCreateUserWithRolesRollback(t *testing.T) {
	s := roleSQLite(t)
	actor := &User{Username: "operator", Email: "ops@example.org"}
	require.NoError(t, s.CreateUser(actor))
	first, second := &Role{Name: "custom"}, &Role{Name: "observer"}
	require.NoError(t, s.CreateRole(first))
	require.NoError(t, s.CreateRole(second))
	target := &User{Username: "new", Email: "new@example.org"}
	ids := []uint{first.ID, second.ID}
	require.NoError(t, s.db.Exec("CREATE TRIGGER fail_second BEFORE INSERT ON user_roles WHEN EXISTS (SELECT 1 FROM user_roles) BEGIN SELECT RAISE(ABORT, 'second assignment'); END").Error)
	require.ErrorContains(t, s.CreateUserWithRoles(target, ids, actor.ID), "second assignment")
	require.Zero(t, target.ID)
	var count int64
	require.NoError(t, s.db.Model(&UserRole{}).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, s.db.Exec("DROP TRIGGER fail_second").Error)
	require.NoError(t, s.CreateUserWithRoles(target, ids, actor.ID))
	var rows []UserRole
	require.NoError(t, s.db.Where("user_id = ?", target.ID).Find(&rows).Error)
	require.Len(t, rows, 2)
	for _, row := range rows {
		require.Equal(t, &actor.ID, row.AssignedBy)
	}
}

func TestAssignedRoleCannotBeDeleted(t *testing.T) {
	for name, s := range map[string]Store{"memory": NewMemoryStore(), "sqlite": roleSQLite(t)} {
		t.Run(name, func(t *testing.T) {
			change, spare := seedRoleChange(t, s)
			require.ErrorIs(t, s.DeleteRole(change.Before[0]), ErrRoleConflict)
			require.NoError(t, s.DeleteRole(spare))
			require.NoError(t, s.SetUserActive(change.Profile, false))
			require.ErrorIs(t, s.SetUserActive(change.Profile, true), ErrRoleConflict)
			disabled, err := s.GetUserByID(change.UserID)
			require.NoError(t, err)
			require.False(t, disabled.IsActive)
			require.Equal(t, "Before", disabled.DisplayName)
			require.NoError(t, s.SetUserActive(disabled, true))
			sessions, err := s.GetUserSessions(change.UserID)
			require.NoError(t, err)
			require.Empty(t, sessions)
		})
	}
}

func TestDisableRollsBackOnRevocationFailure(t *testing.T) {
	s := roleSQLite(t)
	change, _ := seedRoleChange(t, s)
	require.NoError(t, s.db.Exec("CREATE TRIGGER injected BEFORE DELETE ON user_sessions BEGIN SELECT RAISE(ABORT, 'test failure'); END").Error)
	require.ErrorContains(t, s.SetUserActive(change.Profile, false), "test failure")
	unchanged, err := s.GetUserByID(change.UserID)
	require.NoError(t, err)
	require.True(t, unchanged.IsActive)
	require.True(t, unchanged.UpdatedAt.Equal(change.Profile.UpdatedAt))
	sessions, err := s.GetUserSessions(change.UserID)
	require.NoError(t, err)
	require.Len(t, sessions, 2)
}
