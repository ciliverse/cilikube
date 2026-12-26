package service

import "testing"

func TestTimelineChangedSkipsUnchanged(t *testing.T) {
	prev := timelineCacheEntry{Status: "healthy", Reason: "1/1 Running"}
	if timelineChanged(prev, true, "healthy", "1/1 Running") {
		t.Fatal("unchanged status should not be stored")
	}
	if !timelineChanged(prev, true, "unhealthy", "CrashLoopBackOff") {
		t.Fatal("status change should be stored")
	}
	if !timelineChanged(prev, false, "healthy", "1/1 Running") {
		t.Fatal("first sight should be stored")
	}
}
