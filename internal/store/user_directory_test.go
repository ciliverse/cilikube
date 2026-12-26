package store

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUserDirectorySearchesBeforePagination(t *testing.T) {
	for name, db := range map[string]Store{"memory": NewMemoryStore(), "sqlite": roleSQLite(t)} {
		t.Run(name, func(t *testing.T) {
			roles := []*Role{{Name: "viewer"}, {Name: "editor"}}
			for _, r := range roles {
				require.NoError(t, db.CreateRole(r))
			}
			ids := []uint{roles[0].ID, roles[1].ID}
			for i := 1; i <= 107; i++ {
				name := fmt.Sprintf("user-%03d", i)
				user := &User{Username: name, Email: name + "@test.example", IsActive: true}
				if i == 1 {
					user.DisplayName = "Support 100%!_"
				}
				require.NoError(t, db.CreateUserWithRoles(user, ids, 0))
				if i == 2 {
					user.IsActive = false
					require.NoError(t, db.UpdateUser(user))
				}
			}
			page, total, err := db.UserDirectory(UserQuery{Limit: 100, Offset: 100})
			require.NoError(t, err)
			require.EqualValues(t, 107, total)
			require.Len(t, page, 7)
			require.Equal(t, "user-007", page[0].Username)
			require.Equal(t, "user-001", page[6].Username)
			require.Equal(t, []string{"editor", "viewer"}, page[6].Roles)
			for _, term := range []string{"SUPPORT", "100%!_", "%", "_", "001@TEST", "USER-001"} {
				items, n, err := db.UserDirectory(UserQuery{Limit: 1, Search: term})
				require.NoError(t, err)
				require.EqualValues(t, 1, n, term)
				require.Len(t, items, 1)
				require.Equal(t, "user-001", items[0].Username)
			}
			active := false
			page, total, err = db.UserDirectory(UserQuery{Limit: 1, Active: &active, Search: "USER"})
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Len(t, page, 1)
			require.Equal(t, "user-002", page[0].Username)
			page, total, err = db.UserDirectory(UserQuery{Offset: 1, Limit: 1, Active: &active})
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Empty(t, page)
		})
	}
}
