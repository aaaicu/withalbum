package httpapi

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/backup"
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

// M100: a dashboard restore verifies the snapshot first; only a passing
// snapshot is requested, and then the server restarts. A failing check
// writes nothing and does not restart.
func TestBackupRestoreRequest(t *testing.T) {
	for _, pass := range []bool{true, false} {
		j := &backupJobs{now: time.Now, base: context.Background(), loaded: true}
		var requested []backup.RestoreRequest
		restarted := make(chan struct{}, 1)
		j.check = func(ctx context.Context, snapshot string, progress io.Writer) (*backup.RestoreReport, error) {
			if !pass {
				return &backup.RestoreReport{BackupID: "b1"}, backup.ErrBackupDamaged
			}
			return &backup.RestoreReport{BackupID: "b1", Blobs: 3}, nil
		}
		j.request = func(req backup.RestoreRequest) error {
			requested = append(requested, req)
			return nil
		}
		j.restart = func() error {
			restarted <- struct{}{}
			return nil
		}
		if _, err := j.startRestore("/backups/snapshots/20261206T000000Z-abcdef", "u1"); err != nil {
			t.Fatal(err)
		}
		select {
		case <-restarted:
			if !pass {
				t.Fatal("restarted after a failed check")
			}
		case <-time.After(2 * time.Second):
			if pass {
				t.Fatal("no restart")
			}
		}
		if pass && (len(requested) != 1 || requested[0].BackupID != "b1" || requested[0].By != "u1") {
			t.Fatalf("requested %v", requested)
		}
		if !pass {
			for range 100 {
				if st, run, _ := j.state(); run == nil && st.LastCheck != nil {
					if st.LastCheck.Error != "backup_damaged" || len(requested) != 0 {
						t.Fatalf("failed check %v requested %v", st.LastCheck, requested)
					}
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
	if _, err := (&backupJobs{loaded: true}).startRestore("/x", "u"); !errors.Is(err, errRestartUnavailable) {
		t.Fatalf("no restart hook: %v", err)
	}
}

// M133: until backups are set up the dashboard offers 14 snapshots; what an
// administrator chose, "keep all" included, stays.
func TestBackupKeepDefault(t *testing.T) {
	for stored, want := range map[string]int{
		"": defaultBackupKeep,
		`{"schedule":"off","keep":0,"last_verify":{"kind":"verify","ok":true}}`:                               defaultBackupKeep,
		`{"target":"/x","schedule":"daily","hour":3,"weekday":0,"keep":0,"saved_at":"2026-12-07T00:00:00Z"}`:  0,
		`{"target":"/x","schedule":"daily","hour":3,"weekday":0,"keep":30,"saved_at":"2026-12-07T00:00:00Z"}`: 30,
		`{"schedule":"off","hour":3,"weekday":0,"keep":0,"saved_at":"2026-12-07T00:00:00Z"}`:                  0,
	} {
		j := &backupJobs{now: time.Now, base: context.Background(), file: filepath.Join(t.TempDir(), backupSettingsFile)}
		if stored != "" {
			if err := os.WriteFile(j.file, []byte(stored), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if st, _, _ := j.state(); st.Keep != want {
			t.Errorf("%s: keep %d, want %d", stored, st.Keep, want)
		}
	}
}

// M133: the result says what left the backup folder for good.
func TestBackupReportsRemovedPhotos(t *testing.T) {
	j := &backupJobs{now: time.Now, base: context.Background(), loaded: true, settings: backupSettings{Target: "/x", Keep: 14}}
	j.run = func(ctx context.Context, target string, keep int, progress io.Writer) (*backup.Report, error) {
		if keep != 14 {
			t.Errorf("keep %d", keep)
		}
		return &backup.Report{ID: "20261226T000000Z-abcdef", Blobs: 5, Pruned: []string{"a"}, Removed: 2, RemovedBytes: 99, TidySkipped: "x"}, nil
	}
	if _, err := j.start("backup", "manual", ""); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if _, running, _ := j.state(); running == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st, _, _ := j.state()
	if st.Last == nil || !st.Last.OK || st.Last.Removed != 2 || st.Last.RemovedBytes != 99 || !st.Last.TidySkipped || st.Last.Pruned != 1 {
		t.Fatalf("last %+v", st.Last)
	}
}
