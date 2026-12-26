package store

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAuditLinksMatchOnlyRecordedTopLevelFields(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sql.Close()
	if err := db.AutoMigrate(&AuditLog{}); err != nil {
		t.Fatal(err)
	}
	for name, storage := range map[string]AuditLogStore{"sqlite": &DatabaseStore{db: db}, "memory": NewMemoryStore(), "auth": NewMemoryAuthStore()} {
		t.Run(name, func(t *testing.T) {
			for _, detail := range []string{`{"batch_id": "xyz", "approval_id":"a","cluster_id":"c1","namespace":"default","object_uid":"obj1"}`, `{"request_body":{"batch_id":"xyz","approval_id":"a","cluster_id":"c1","namespace":"default","object_uid":"obj1"}}`, `{"batchXid":"xyz"}`, `{"batch_id":"other","approval_id":"a","cluster_id":"c2","namespace":"default","object_uid":"obj2"}`, "legacy"} {
				if err := storage.CreateAuditLog(&AuditLog{Action: "update", Details: detail}); err != nil {
					t.Fatal(err)
				}
			}
			for _, tt := range []struct {
				q    AuditLogQuery
				want int64
			}{
				{AuditLogQuery{ClusterID: "c1", Namespace: "default", ObjectUID: "obj1", BatchID: "xyz"}, 1},
				{AuditLogQuery{ClusterID: "c2", ObjectUID: "obj1"}, 0},
				{AuditLogQuery{Namespace: "default"}, 2}, {AuditLogQuery{ObjectUID: "obj2"}, 1},
				{AuditLogQuery{ClusterID: "c1", Namespace: "other"}, 0},
				{AuditLogQuery{BatchID: "xyz"}, 1}, {AuditLogQuery{ApprovalID: "a"}, 2},
				{AuditLogQuery{BatchID: "xyz", ApprovalID: "a"}, 1}, {AuditLogQuery{BatchID: "xyz", ApprovalID: "b"}, 0},
			} {
				rows, total, err := storage.QueryAuditLogs(tt.q)
				if err != nil || total != tt.want || int64(len(rows)) != tt.want {
					t.Fatalf("%+v: %d, %v", tt.q, total, err)
				}
			}
		})
	}
}

func TestSQLiteAuditWindowsUseInstantsAcrossOffsets(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sql, err := db.DB()
	require.NoError(t, err)
	defer sql.Close()
	require.NoError(t, db.AutoMigrate(&AuditLog{}))
	store := &DatabaseStore{db: db}
	require.NoError(t, store.ensureAuditIndex())
	require.NoError(t, store.ensureAuditIndex())
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	east, west := time.FixedZone("UTC+8", 8*3600), time.FixedZone("UTC-5", -5*3600)
	for _, stamp := range []time.Time{
		start.Add(-time.Millisecond).In(east), start.In(east), start.Add(time.Second).In(west),
		end.In(west), end.In(east), end.Add(time.Millisecond).In(west),
	} {
		require.NoError(t, store.CreateAuditLog(&AuditLog{CreatedAt: stamp, Details: `{"object_uid":"test"}`, Action: "api_request"}))
	}
	for _, zone := range []*time.Location{east, west, time.UTC} {
		from, to := start.In(zone), end.In(zone)
		rows, total, err := store.QueryAuditLogs(AuditLogQuery{StartTime: &from, EndTime: &to})
		require.NoError(t, err)
		require.EqualValues(t, 4, total)
		require.Len(t, rows, 4)
		require.Equal(t, []uint{5, 4, 3, 2}, []uint{rows[0].ID, rows[1].ID, rows[2].ID, rows[3].ID})
	}
	rows, total, err := store.QueryAuditLogs(AuditLogQuery{StartTime: &start, ObjectUID: "test", SummaryOnly: true, Limit: 1})
	require.NoError(t, err)
	require.EqualValues(t, 5, total)
	require.EqualValues(t, 6, rows[0].ID)
	require.Empty(t, rows[0].Details)
}

func TestMemoryAuditPagesUseUniqueIDsAndCopyOnlySelectedRows(t *testing.T) {
	for _, st := range []AuditLogStore{NewMemoryStore(), NewMemoryAuthStore()} {
		uid := uint(17)
		for range 4 {
			require.NoError(t, st.CreateAuditLog(&AuditLog{Action: "api_request", UserID: &uid, Details: `{"cluster_id":"a"}`}))
		}
		rows, total, err := st.QueryAuditLogs(AuditLogQuery{ClusterID: "a", Limit: 2, Offset: 1})
		require.NoError(t, err)
		require.EqualValues(t, 4, total)
		require.Len(t, rows, 2)
		require.EqualValues(t, 3, rows[0].ID)
		require.EqualValues(t, 2, rows[1].ID)
		*rows[0].UserID = 10
		view, _, err := st.QueryAuditLogs(AuditLogQuery{UserID: &uid, Limit: 1, Offset: 1, SummaryOnly: true})
		require.NoError(t, err)
		require.Len(t, view, 1)
		require.EqualValues(t, 3, view[0].ID)
		require.Empty(t, view[0].Details)
	}
}

func TestAuditDenialsIncludeHTTP403WithoutLoadingBodiesInSummaries(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, db.AutoMigrate(&AuditLog{}))
	require.False(t, db.Migrator().HasColumn(&AuditLog{}, "denied"))
	for name, s := range map[string]AuditLogStore{"sqlite": &DatabaseStore{db: db}, "memory": NewMemoryStore(), "auth": NewMemoryAuthStore()} {
		t.Run(name, func(t *testing.T) {
			for _, row := range []*AuditLog{
				{Action: "permission_denied", Details: `{"status_code":403}`},
				{Action: "api_request", Details: `{"status_code":403,"request_body":{"status_code":200}}`},
				{Action: "api_request", Details: `{"status_code":401}`},
				{Action: "api_request", Details: `{"request_body":{"status_code":403}}`},
				{Action: "api_request", Details: "legacy"},
				{Action: "login", Details: `{"status_code":403}`},
			} {
				require.NoError(t, s.CreateAuditLog(row))
			}
			for _, summary := range []bool{false, true} {
				rows, count, err := s.QueryAuditLogs(AuditLogQuery{SummaryOnly: summary})
				require.NoError(t, err)
				require.EqualValues(t, 6, count)
				var denied int
				for _, row := range rows {
					if summary {
						require.Empty(t, row.Details)
					}
					if row.IsPermissionDenied() {
						denied++
					}
				}
				require.Equal(t, 2, denied)
				rows, count, err = s.QueryAuditLogs(AuditLogQuery{DenialsOnly: true, Action: "api_request", SummaryOnly: summary})
				require.NoError(t, err)
				require.EqualValues(t, 1, count)
				require.Len(t, rows, 1)
				require.True(t, rows[0].IsPermissionDenied())
				require.EqualValues(t, 2, rows[0].ID)
			}
		})
	}
}

func TestSQLiteAuditIndexUpgradeAndExactCutoff(t *testing.T) {
	s := auditDB(t)
	db := s.db
	require.NoError(t, db.Exec("DROP INDEX idx_audit_time_id").Error)
	require.NoError(t, db.Exec("CREATE INDEX idx_audit_time_id ON audit_logs (julianday(created_at), id)").Error)
	// Insert out of time order, including a second boundary where SQLite
	// versions disagree on rounding. Retain the text for upgrade comparisons.
	stamps := []string{
		"2026-12-26 08:00:00+08:00",
		"2026-12-25T23:59:59.999999999Z",
		"2026-12-25 18:59:59.999923407-05:00",
		"2026-12-26 05:29:59.999923408+05:30",
		"2026-12-25 23:59:59.12",
		"2026-12-25 23:59:59.1Z",
		"2026-12-26 08:00:00.000000001+08:00",
	}
	for _, stamp := range stamps {
		require.NoError(t, db.Exec("INSERT INTO audit_logs (action, created_at, details) VALUES ('test', ?, '{}')", stamp).Error)
	}
	require.NoError(t, s.ensureAuditIndex())
	var schema int
	require.NoError(t, db.Raw("PRAGMA schema_version").Scan(&schema).Error)
	require.NoError(t, s.ensureAuditIndex())
	var same int
	require.NoError(t, db.Raw("PRAGMA schema_version").Scan(&same).Error)
	require.Equal(t, schema, same, "a second startup should not rebuild the index")
	var integrity string
	require.NoError(t, db.Raw("PRAGMA integrity_check").Scan(&integrity).Error)
	require.Equal(t, "ok", integrity)
	var stored []string
	require.NoError(t, db.Raw("SELECT CAST(created_at AS TEXT) FROM audit_logs ORDER BY id").Scan(&stored).Error)
	require.Equal(t, stamps, stored)

	next := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	start := next.Add(-76593 * time.Nanosecond).In(time.FixedZone("UTC-3", -3*3600))
	end := next.Add(-time.Nanosecond)
	rows, total, err := s.QueryAuditLogs(AuditLogQuery{StartTime: &start, EndTime: &end})
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, rows, 3)
	require.Equal(t, []uint{2, 4, 3}, []uint{rows[0].ID, rows[1].ID, rows[2].ID})
	var plan []struct{ Detail string }
	require.NoError(t, db.Raw("EXPLAIN QUERY PLAN SELECT id FROM audit_logs WHERE "+sqliteAuditTime+" < ? ORDER BY "+sqliteAuditTime+", id", auditTimeValue(db, end)).Scan(&plan).Error)
	require.NotEmpty(t, plan)
	require.Contains(t, plan[0].Detail, "idx_audit_time_id")
	n, err := s.PruneAuditBatch(t.Context(), end)
	require.NoError(t, err)
	require.EqualValues(t, 4, n)
	rows, total, err = s.QueryAuditLogs(AuditLogQuery{})
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	require.Len(t, rows, 3)
	require.Equal(t, []uint{7, 1, 2}, []uint{rows[0].ID, rows[1].ID, rows[2].ID})
}
