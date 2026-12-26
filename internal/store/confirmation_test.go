package store

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDatabaseConfirmationScopeExpiryAndRace(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Confirmation{}))
	now := time.Now()
	key, expires, err := IssueConfirmation(t.Context(), db, 7, "namespace", "expected", now)
	require.NoError(t, err)
	var wrong string
	for _, scope := range []struct {
		user uint
		name string
		at   time.Time
	}{{7, "other", now}, {8, "namespace", now}, {7, "namespace", expires}} {
		require.ErrorIs(t, ConsumeConfirmation(t.Context(), db, scope.user, scope.name, key, scope.at, &wrong), ErrStaleConfirmation)
	}
	require.Empty(t, wrong)
	var wg sync.WaitGroup
	var success atomic.Int64
	for range 24 {
		wg.Go(func() {
			var result string
			err := ConsumeConfirmation(t.Context(), db, 7, "namespace", key, now, &result)
			if err == nil && result == "expected" {
				success.Add(1)
			} else if result != "" {
				t.Error("losing race returned a plan")
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, success.Load())
	for range 32 {
		_, _, err = IssueConfirmation(t.Context(), db, 7, "namespace", "expected", now)
		require.NoError(t, err)
	}
	_, _, err = IssueConfirmation(t.Context(), db, 7, "namespace", "expected", now)
	require.ErrorIs(t, err, ErrConfirmationLimit)
	_, _, err = IssueConfirmation(t.Context(), db, 7, "namespace", "expected", expires)
	require.NoError(t, err)
}
