package store

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func auditDB(t *testing.T) *DatabaseStore {
	t.Helper()
	s := identitySQLite(t)
	require.NoError(t, s.db.AutoMigrate(&AuditLog{}, &AuditDelivery{}))
	require.NoError(t, s.ensureAuditIndex())
	return s
}

func TestAuditQueueAtomicAndNoBackfill(t *testing.T) {
	s := auditDB(t)
	log := &AuditLog{Action: "old", Details: "{}"}
	require.NoError(t, s.CreateAuditLog(log))
	s.ConfigureAuditDestination("one")
	job, _, err := s.ClaimAuditDelivery(t.Context(), time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.Nil(t, job)
	require.NoError(t, s.db.Migrator().DropTable(&AuditDelivery{}))
	require.Error(t, s.CreateAuditLog(&AuditLog{Action: "new", Details: "{}"}))
	var count int64
	require.NoError(t, s.db.Model(&AuditLog{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestAuditDeliveryLeaseRaceRetryAndExpiry(t *testing.T) {
	ctx := t.Context()
	s := auditDB(t)
	s.ConfigureAuditDestination("one")
	row := &AuditLog{Action: "api_request", Details: "{}", IPAddress: "private", ResourceID: "private"}
	require.NoError(t, s.CreateAuditLog(row))
	now := time.Now().UTC().Add(time.Minute)
	var wg sync.WaitGroup
	results := make(chan *AuditDelivery, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			job, log, err := s.ClaimAuditDelivery(ctx, now)
			if err != nil {
				t.Error(err)
			}
			if job != nil {
				results <- job
				if log.IPAddress != "" || log.ResourceID != "" {
					t.Error("unexpected delivery fields")
				}
			}
		}()
	}
	wg.Wait()
	close(results)
	require.Len(t, results, 1)
	first := <-results
	require.Equal(t, 1, first.Attempts)
	second, _, err := s.ClaimAuditDelivery(ctx, now.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, first.EventID, second.EventID)
	require.NotEqual(t, first.Lease, second.Lease)
	ok, err := s.FinishAuditDelivery(ctx, first, "", now, 0)
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = s.FinishAuditDelivery(ctx, second, "http5xx", now.Add(time.Minute), time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	delayed, _, err := s.ClaimAuditDelivery(ctx, now.Add(90*time.Second))
	require.NoError(t, err)
	require.Nil(t, delayed)
	for attempt := 3; attempt <= DeliveryAttemptLimit; attempt++ {
		job, _, err := s.ClaimAuditDelivery(ctx, now.Add(time.Duration(attempt)*time.Minute))
		require.NoError(t, err)
		require.Equal(t, attempt, job.Attempts)
	}
	expired, _, err := s.ClaimAuditDelivery(ctx, now.Add(10*time.Minute))
	require.NoError(t, err)
	require.Nil(t, expired)
	other := &DatabaseStore{db: s.db, auditDestination: "two"}
	status, err := other.AuditDeliveryStatus(ctx, time.Time{})
	require.NoError(t, err)
	require.EqualValues(t, 1, status.Failed)
	require.EqualValues(t, DeliveryAttemptLimit, status.Failures)
	require.EqualValues(t, 1, status.Paused)
	require.False(t, status.Recent[0].CanRetry)
	for _, repo := range []*DatabaseStore{other, {db: s.db}} {
		ok, err = repo.RetryAuditDelivery(ctx, row.ID, now)
		require.NoError(t, err)
		require.False(t, ok)
	}
	ok, err = s.RetryAuditDelivery(ctx, row.ID, now)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = s.RetryAuditDelivery(ctx, row.ID, now)
	require.NoError(t, err)
	require.False(t, ok)
	job, _, err := s.ClaimAuditDelivery(ctx, now)
	require.NoError(t, err)
	require.Equal(t, 1, job.Attempts)
	require.Equal(t, first.EventID, job.EventID)
	ok, err = s.FinishAuditDelivery(ctx, job, "", now, 0)
	require.NoError(t, err)
	require.True(t, ok)
	status, err = s.AuditDeliveryStatus(ctx, time.Time{})
	require.NoError(t, err)
	require.EqualValues(t, 1, status.Sent)
	require.EqualValues(t, DeliveryAttemptLimit, status.Failures)
	require.Empty(t, status.Recent)
}

func TestAuditRetentionBoundedStrictAndProtected(t *testing.T) {
	s := auditDB(t)
	ctx := t.Context()
	cutoff := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	older := cutoff.Add(-time.Second).In(time.FixedZone("east", 8*3600))
	for i := range 253 {
		at := older
		if i == 251 {
			at = cutoff.In(time.FixedZone("west", -5*3600))
		} else if i == 252 {
			at = cutoff.Add(time.Millisecond)
		}
		require.NoError(t, s.CreateAuditLog(&AuditLog{Action: "old", CreatedAt: at, Details: "{}"}))
	}
	s.ConfigureAuditDestination("one")
	for _, state := range []string{DeliverySent, DeliveryPending, DeliverySending, DeliveryFailed, DeliveryRetry} {
		row := &AuditLog{Action: "new", CreatedAt: older, Details: "{}"}
		require.NoError(t, s.CreateAuditLog(row))
		require.NoError(t, s.db.Model(&AuditDelivery{}).Where("audit_id = ?", row.ID).Update("state", state).Error)
	}
	stats, err := s.AuditDeliveryStatus(ctx, cutoff)
	require.NoError(t, err)
	require.EqualValues(t, 252, stats.Eligible)
	require.EqualValues(t, 4, stats.Protected)
	for _, size := range []int64{250, 2, 0} {
		n, err := s.PruneAuditBatch(ctx, cutoff)
		require.NoError(t, err)
		require.Equal(t, size, n)
	}
	stats, err = s.AuditDeliveryStatus(ctx, cutoff)
	require.NoError(t, err)
	require.Zero(t, stats.Sent)
	require.EqualValues(t, 4, stats.Protected)
	var count int64
	require.NoError(t, s.db.Model(&AuditLog{}).Count(&count).Error)
	require.EqualValues(t, 6, count)
}

func TestAuditDeliveryPrioritizesActiveDestination(t *testing.T) {
	s := auditDB(t)
	ctx := t.Context()
	for i := 0; i < 24; i++ {
		dest := "paused"
		if i < 2 {
			dest = "current"
		}
		s.ConfigureAuditDestination(dest)
		row := &AuditLog{Action: "api_request", Details: "{}"}
		require.NoError(t, s.CreateAuditLog(row))
		require.NoError(t, s.db.Model(&AuditDelivery{}).Where("audit_id = ?", row.ID).
			UpdateColumns(map[string]any{"state": DeliveryFailed, "updated_at": time.Unix(int64(i), 0).UTC()}).Error)
	}
	s.ConfigureAuditDestination("current")
	status, err := s.AuditDeliveryStatus(ctx, time.Time{})
	require.NoError(t, err)
	require.EqualValues(t, 24, status.Failed)
	require.EqualValues(t, 22, status.Paused)
	require.Len(t, status.Recent, 20)
	for i, entry := range status.Recent {
		require.Equal(t, i < 2, entry.CanRetry)
	}
	require.True(t, status.Recent[0].UpdatedAt.After(status.Recent[1].UpdatedAt))
	require.True(t, status.Recent[2].UpdatedAt.After(status.Recent[0].UpdatedAt))
	ok, err := s.RetryAuditDelivery(ctx, status.Recent[2].AuditID, time.Now())
	require.NoError(t, err)
	require.False(t, ok)
}
