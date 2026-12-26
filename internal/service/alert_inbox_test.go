package service

import (
	"testing"
	"time"
)

func TestCreateAlertDedupsSameType(t *testing.T) {
	m := NewMonitoringService(nil, nil, nil)
	m.createAlert(AlertLevelWarning, "high_failed_logins", "High", "first", nil)
	m.createAlert(AlertLevelWarning, "high_failed_logins", "High", "second", nil)
	m.createAlert(AlertLevelError, "security_violations", "Violations", "other", nil)
	got := m.ListAlerts("", 10)
	if len(got) != 2 {
		t.Fatalf("alerts = %d, want 2", len(got))
	}
}

func TestAdmitAlertAfterWindow(t *testing.T) {
	m := NewMonitoringService(nil, nil, nil)
	now := time.Now()
	if !m.admitAlert("x", now) {
		t.Fatal("first admit")
	}
	if m.admitAlert("x", now.Add(time.Minute)) {
		t.Fatal("duplicate inside the window")
	}
	if !m.admitAlert("x", now.Add(alertDedupWindow+time.Second)) {
		t.Fatal("expected a new alert after the window")
	}
}
