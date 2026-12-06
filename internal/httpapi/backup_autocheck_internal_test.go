package httpapi

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/backup"
)

// TestAutoCheck (M104): with automatic backups on, the newest snapshot is
// verified once a week without anyone asking; never right after a backup,
// never twice in a week (also after a failed check), never with backups off.
func TestAutoCheck(t *testing.T) {
	target := t.TempDir()
	snap := filepath.Join(target, backup.SnapshotsDir, "20261207T030000Z-aaaaaa")
	if err := os.MkdirAll(snap, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snap, backup.ManifestName), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 3, 5, 0, 0, time.UTC)
	var checks atomic.Int32
	var checked atomic.Value
	j := &backupJobs{now: func() time.Time { return now }, base: context.Background()}
	j.check = func(_ context.Context, dir string, _ io.Writer) (*backup.RestoreReport, error) {
		checks.Add(1)
		checked.Store(dir)
		return &backup.RestoreReport{}, nil
	}
	j.loaded = true
	j.settings = backupSettings{Target: target, Schedule: backupDaily, Hour: 3,
		Last: &backupRun{Kind: "backup", OK: true, Snapshot: filepath.Base(snap), FinishedAt: now.Add(-3 * time.Minute)}}
	s := &Server{backups: j}
	wait := func() {
		for range 200 {
			if _, r, _ := j.state(); r == nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("check still running")
	}
	st, _, _ := j.state()
	s.autoCheck(st) // 3 minutes after the backup: not yet
	if checks.Load() != 0 {
		t.Fatal("checked right after the backup")
	}
	now = now.Add(time.Hour)
	st, _, _ = j.state()
	s.autoCheck(st)
	wait()
	if checks.Load() != 1 || checked.Load() != snap {
		t.Fatalf("checks %d %v", checks.Load(), checked.Load())
	}
	if st, _, _ := j.state(); st.LastCheck == nil || st.LastCheck.Trigger != "schedule" || !st.LastCheck.OK {
		t.Fatalf("last check %+v", st.LastCheck)
	}
	now = now.Add(6 * 24 * time.Hour) // within the week
	st, _, _ = j.state()
	s.autoCheck(st)
	if checks.Load() != 1 {
		t.Fatal("checked twice in a week")
	}
	now = now.Add(2 * 24 * time.Hour)
	st, _, _ = j.state()
	s.autoCheck(st)
	wait()
	if checks.Load() != 2 {
		t.Fatal("no check after a week")
	}
	now = now.Add(8 * 24 * time.Hour)
	j.mu.Lock()
	j.settings.Schedule = backupOff
	j.mu.Unlock()
	st, _, _ = j.state()
	s.autoCheck(st)
	if checks.Load() != 2 {
		t.Fatal("checked with automatic backups off")
	}
}
