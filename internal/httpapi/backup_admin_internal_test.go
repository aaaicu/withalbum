package httpapi

import (
	"testing"
	"time"
)

// Scheduled slots: a slot runs once, only after the settings were saved and
// when no backup started since it.
func TestBackupScheduleDue(t *testing.T) {
	loc := time.Local
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, loc) } // 2026-12-05 is a Saturday
	daily := backupSettings{Target: "/x", Schedule: backupDaily, Hour: 3, SavedAt: at(4, 10, 0)}
	if daily.due(at(4, 23, 0)) {
		t.Fatal("before the first slot after saving")
	}
	if !daily.due(at(5, 3, 0)) || !daily.due(at(5, 9, 0)) {
		t.Fatal("the 03:00 slot is due")
	}
	daily.LastStart = at(5, 3, 1)
	if daily.due(at(5, 9, 0)) {
		t.Fatal("already started for this slot")
	}
	if !daily.due(at(6, 3, 0)) {
		t.Fatal("next day's slot")
	}
	if n, _ := daily.nextSlot(at(5, 9, 0)); !n.Equal(at(6, 3, 0)) {
		t.Fatalf("next %v", n)
	}
	weekly := backupSettings{Target: "/x", Schedule: backupWeekly, Hour: 4, Weekday: int(time.Monday), SavedAt: at(1, 0, 0)}
	// Monday 2026-11-30 04:00 is before saving; next is Monday 12-07.
	if weekly.due(at(5, 12, 0)) {
		t.Fatal("weekly not due on Saturday")
	}
	if !weekly.due(at(7, 4, 0)) {
		t.Fatal("weekly due Monday 04:00")
	}
	if n, _ := weekly.nextSlot(at(5, 12, 0)); !n.Equal(at(7, 4, 0)) {
		t.Fatalf("weekly next %v", n)
	}
	off := backupSettings{Target: "/x", Schedule: backupOff}
	if off.due(at(5, 3, 0)) {
		t.Fatal("off never due")
	}
	none := daily
	none.Target, none.LastStart = "", time.Time{}
	if none.due(at(6, 3, 0)) {
		t.Fatal("no target, never due")
	}
}
