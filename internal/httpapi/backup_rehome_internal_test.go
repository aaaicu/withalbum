package httpapi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aaaicu/withalbum/internal/storage"
)

// TestBackupRehome (M129): a backup folder chosen while every host disk was
// mounted (WITHALBUM_DISKS) keeps working once only that disk is
// (WITHALBUM_BACKUP_DISK), and no other disk is ever taken over.
func TestBackupRehome(t *testing.T) {
	registered := func(dir string) string {
		t.Helper()
		p := filepath.Join(dir, BackupFolderName)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := storage.InitBackupTarget(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	host, disk, empty := t.TempDir(), t.TempDir(), t.TempDir()
	moved := registered(disk)
	jobs := func(target string) *backupJobs {
		j := newBackupJobs(nil, nil, "test")
		j.file = filepath.Join(t.TempDir(), backupSettingsFile)
		j.load()
		j.settings.Target, j.settings.Schedule = target, backupDaily
		if err := j.save(); err != nil {
			t.Fatal(err)
		}
		return j
	}
	old := filepath.Join(host, "T7", BackupFolderName) // no longer mounted
	from := filepath.Join(host, "T7")

	j := jobs(old)
	j.rehome(from, disk)
	if j.settings.Target != moved || j.settings.Schedule != backupDaily {
		t.Fatalf("not moved: %+v", j.settings)
	}
	again := &backupJobs{file: j.file}
	again.load()
	if again.settings.Target != moved {
		t.Fatalf("not saved: %q", again.settings.Target)
	}

	for name, c := range map[string]struct{ target, from, to string }{
		"nothing chosen":           {"", from, disk},
		"another disk was chosen":  {filepath.Join(host, "Photos", BackupFolderName), from, disk},
		"the mount has no backups": {old, from, empty},
	} {
		j := jobs(c.target)
		j.rehome(c.from, c.to)
		if j.settings.Target != c.target {
			t.Errorf("%s: moved to %q", name, j.settings.Target)
		}
	}

	// Both places work (WITHALBUM_DISKS is still set): nothing changes.
	both := registered(from)
	j = jobs(both)
	j.rehome(from, disk)
	if j.settings.Target != both {
		t.Errorf("moved away from a working folder: %q", j.settings.Target)
	}
}
