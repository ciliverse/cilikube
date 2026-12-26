package store

import (
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"
)

// SQLite's fractional-second rounding changed across releases. In particular,
// a julianday() expression index written at xx:xx:xx.9999 can fail an integrity
// check in another SQLite version. Normalize only whole seconds and the offset,
// then append the original digits padded to nanoseconds. The go-sqlite3 writer
// uses ±HH:MM, older rows can use Z or omit the offset (UTC).
const sqliteAuditTime = `(CASE
 WHEN substr(created_at,20,1) <> '.' THEN datetime(created_at) || '.000000000'
 WHEN substr(created_at,-6,1) IN ('+', '-') THEN
    datetime(substr(created_at,1,19) || substr(created_at,-6)) || '.' ||
    substr(substr(created_at,21,length(created_at)-26) || '000000000',1,9)
 ELSE
    datetime(substr(created_at,1,19)) || '.' ||
    substr(rtrim(substr(created_at,21),'Zz') || '000000000',1,9)
 END)`

func auditTimeColumn(db *gorm.DB) string {
	if db.Dialector.Name() == "sqlite" {
		return sqliteAuditTime
	}
	return "created_at"
}

func auditTimeValue(db *gorm.DB, t time.Time) any {
	if db.Dialector.Name() == "sqlite" {
		return t.UTC().Format("2006-01-02 15:04:05.000000000")
	}
	return t.UTC()
}

func (s *DatabaseStore) ensureAuditIndex() error {
	create := "CREATE INDEX IF NOT EXISTS idx_audit_time_id ON audit_logs (" + auditTimeColumn(s.db) + ", id)"
	if s.db.Dialector.Name() != "sqlite" {
		return s.db.Exec(create).Error
	}
	// Replace the old expression once, in the same transaction as its
	// replacement. Historical events and their original offsets stay intact.
	return s.db.Transaction(func(tx *gorm.DB) error {
		var previous string
		if err := tx.Raw("SELECT sql FROM sqlite_master WHERE type='index' AND tbl_name='audit_logs' AND name='idx_audit_time_id'").Scan(&previous).Error; err != nil {
			return err
		}
		if strings.Contains(strings.ToLower(previous), "julianday") {
			if err := tx.Exec("DROP INDEX idx_audit_time_id").Error; err != nil {
				return err
			}
		}
		return tx.Exec(create).Error
	})
}

func (q AuditLogQuery) filterAuditTime(db *gorm.DB) *gorm.DB {
	column := auditTimeColumn(db)
	if q.StartTime != nil {
		db = db.Where(column+" >= ?", auditTimeValue(db, *q.StartTime))
	}
	if q.EndTime != nil {
		db = db.Where(column+" <= ?", auditTimeValue(db, *q.EndTime))
	}
	return db
}

// A forbidden API request and a dedicated denial event have different
// action names. Count both without changing the action filter or returning
// legacy request payloads in summary queries.
func auditDeniedSQL(db *gorm.DB) string {
	status := "CASE WHEN json_valid(details) THEN CAST(json_extract(details, '$.status_code') AS TEXT) END"
	if db.Dialector.Name() == "postgres" {
		status = "details ->> 'status_code'"
	}
	return "(action = 'permission_denied' OR (action = 'api_request' AND COALESCE(" + status + ", '') = '403'))"
}

func (log *AuditLog) IsPermissionDenied() bool {
	if log.Denied || log.Action == "permission_denied" {
		return true
	}
	if log.Action != "api_request" || log.Details == "" {
		return false
	}
	var details struct {
		Status json.Number `json:"status_code"`
	}
	return json.Unmarshal([]byte(log.Details), &details) == nil && details.Status == "403"
}

// Only match top-level audit fields. Body fragments and URL parameters can
// contain similar keys and must not be mistaken for recorded correlation IDs.
func (q AuditLogQuery) matchesAuditIDs(details string) bool {
	if q.BatchID == "" && q.ApprovalID == "" && q.ClusterID == "" && q.Namespace == "" && q.ObjectUID == "" {
		return true
	}
	var ids struct {
		Cluster   string `json:"cluster_id"`
		Namespace string `json:"namespace"`
		UID       string `json:"object_uid"`
		Batch     string `json:"batch_id"`
		Approval  string `json:"approval_id"`
	}
	if json.Unmarshal([]byte(details), &ids) != nil {
		return false
	}
	return (q.BatchID == "" || ids.Batch == q.BatchID) &&
		(q.ApprovalID == "" || ids.Approval == q.ApprovalID) &&
		(q.ClusterID == "" || ids.Cluster == q.ClusterID) &&
		(q.Namespace == "" || ids.Namespace == q.Namespace) &&
		(q.ObjectUID == "" || ids.UID == q.ObjectUID)
}

func (q AuditLogQuery) filterAuditIDs(db *gorm.DB) *gorm.DB {
	filter := func(key, id string) {
		if id == "" {
			return
		}
		if db.Dialector.Name() == "postgres" {
			db = db.Where("details ->> CAST(? AS text) = ?", key, id)
		} else {
			db = db.Where("CASE WHEN json_valid(details) THEN json_extract(details, ?) END = ?", "$."+key, id)
		}
	}
	filter("cluster_id", q.ClusterID)
	filter("namespace", q.Namespace)
	filter("object_uid", q.ObjectUID)
	filter("approval_id", q.ApprovalID)
	filter("batch_id", q.BatchID)
	return db
}

// Both in-memory stores append under a lock. Scan backwards and copy only
// the requested page, even when an unfiltered feed has many matching rows.
func (q AuditLogQuery) memoryPage(logs []*AuditLog) ([]*AuditLog, int64, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	rows := make([]*AuditLog, 0, min(limit, len(logs)))
	total := 0
	for i := len(logs) - 1; i >= 0; i-- {
		row := logs[i]
		if q.StartTime != nil && row.CreatedAt.Before(*q.StartTime) {
			continue
		}
		if q.EndTime != nil && row.CreatedAt.After(*q.EndTime) {
			continue
		}
		if q.UserID != nil && (row.UserID == nil || *row.UserID != *q.UserID) {
			continue
		}
		if q.Action != "" && row.Action != q.Action {
			continue
		}
		if q.DenialsOnly && !row.IsPermissionDenied() {
			continue
		}
		if !q.matchesAuditIDs(row.Details) {
			continue
		}
		total++
		if total <= q.Offset || len(rows) >= limit {
			continue
		}
		item := *row
		if q.SummaryOnly {
			item = AuditLog{Denied: row.IsPermissionDenied(), ID: row.ID, UserID: row.UserID, Action: row.Action, IPAddress: row.IPAddress, CreatedAt: row.CreatedAt}
		}
		if row.UserID != nil {
			id := *row.UserID
			item.UserID = &id
		}
		rows = append(rows, &item)
	}
	return rows, int64(total), nil
}
