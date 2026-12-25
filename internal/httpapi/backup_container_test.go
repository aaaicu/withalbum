package httpapi_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aaaicu/withalbum/internal/httpapi"
)

// TestContainerBackupDisks (M113): a server in Docker never sees a request
// from "this computer" (the forwarding container is in between), so with
// the host's disks mounted an administrator on the home network chooses
// the backup disk on the dashboard: only directories of the mount are
// listed (never the system disk's link to /), a typed path stays refused,
// and the state names the disk, not a path.
func TestContainerBackupDisks(t *testing.T) {
	host := t.TempDir()
	disk := filepath.Join(host, "Backup SSD")
	if err := os.Mkdir(disk, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/", filepath.Join(host, "Macintosh HD")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host, "note.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.Container, c.HostDisks = true, host })

	m := wantJSON(t, "state", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup", ""), 200)
	if m["disk_choice"] != true || m["container"] != true || m["host_disks"] != true || m["local"] != false {
		t.Fatalf("state %v", m)
	}
	dm := wantJSON(t, "disks", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup/disks", ""), 200)
	disks := dm["disks"].([]any)
	if notes := dm["notes"].([]any); len(notes) != 1 {
		t.Fatalf("notes (the system disk link) %v", notes)
	}
	if len(disks) != 1 || disks[0].(map[string]any)["name"] != "Backup SSD" {
		t.Fatalf("disks %v", disks)
	}
	// Other members never; a typed path stays local only.
	wantError(t, "owner", e.adminFrom(t, "owner", lanPC, "GET", "/api/v1/admin/backup/disks", ""), 403, "forbidden")
	wantError(t, "typed path", e.adminFrom(t, "root", lanPC, "PUT", "/api/v1/admin/backup/settings",
		`{"target":"`+disk+`","register":true,"schedule":"off","hour":3,"weekday":0,"keep":14}`), 403, "local_only")
	wantError(t, "not listed", e.adminFrom(t, "root", lanPC, "PUT", "/api/v1/admin/backup/settings",
		`{"disk":"`+filepath.Join(host, "Macintosh HD")+`","schedule":"daily","hour":3,"weekday":0,"keep":14}`), 404, "disk_not_found")

	path := disks[0].(map[string]any)["path"].(string)
	r := wantJSON(t, "choose", e.adminFrom(t, "root", lanPC, "PUT", "/api/v1/admin/backup/settings",
		`{"disk":"`+path+`","schedule":"daily","hour":3,"weekday":0,"keep":14}`), 200)
	if r["registered"] != true {
		t.Fatalf("choose %v", r)
	}
	if fi, err := os.Stat(filepath.Join(disk, httpapi.BackupFolderName)); err != nil || !fi.IsDir() {
		t.Fatalf("backup folder: %v", err)
	}
	m = wantJSON(t, "state after", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup", ""), 200)
	if m["configured"] != true || m["target_disk"] != "Backup SSD" || m["target"] != nil || m["schedule"] != "daily" {
		t.Fatalf("state after %v", m)
	}
	wantJSON(t, "run", e.adminFrom(t, "root", lanPC, "POST", "/api/v1/admin/backup/run", "{}"), 202)
	m = e.waitBackupIdle(t)
	if last, _ := m["last"].(map[string]any); last == nil || last["ok"] != true {
		t.Fatalf("backup %v", m["last"])
	}
}

// TestBackupDisksNotInContainer: without the container's host disks the
// rule stays: only this computer chooses.
func TestBackupDisksNotInContainer(t *testing.T) {
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.Container = true })
	m := wantJSON(t, "state", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup", ""), 200)
	if m["disk_choice"] != false || m["container"] != true || m["host_disks"] != false {
		t.Fatalf("state %v", m)
	}
	wantError(t, "disks", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup/disks", ""), 403, "local_only")
}

// TestContainerNoDisks: nothing to choose → an empty list, not null, so
// the dashboard says why.
func TestContainerNoDisks(t *testing.T) {
	host := t.TempDir()
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.Container, c.HostDisks = true, host })
	m := wantJSON(t, "disks", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup/disks", ""), 200)
	if d, ok := m["disks"].([]any); !ok || len(d) != 0 {
		t.Fatalf("disks %v", m)
	}
}

// TestContainerOneBackupDisk (M129): compose.yaml mounts only the backup
// disk. The dashboard shows its name on the host, never the mount path.
func TestContainerOneBackupDisk(t *testing.T) {
	empty, mount := t.TempDir(), t.TempDir()
	e := newACLEnvWith(t, func(c *httpapi.Config) {
		c.Container, c.HostDisks = true, empty
		c.BackupDisk = httpapi.MountedDisk{Name: "Backup SSD", Path: mount}
	})
	dm := wantJSON(t, "disks", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup/disks", ""), 200)
	disks := dm["disks"].([]any)
	if len(disks) != 1 || disks[0].(map[string]any)["name"] != "Backup SSD" {
		t.Fatalf("disks %v", disks)
	}
	path := disks[0].(map[string]any)["path"].(string)
	wantJSON(t, "choose", e.adminFrom(t, "root", lanPC, "PUT", "/api/v1/admin/backup/settings",
		`{"disk":"`+path+`","schedule":"daily","hour":3,"weekday":0,"keep":14}`), 200)
	wantJSON(t, "run", e.adminFrom(t, "root", lanPC, "POST", "/api/v1/admin/backup/run", "{}"), 202)
	m := e.waitBackupIdle(t)
	if last, _ := m["last"].(map[string]any); last == nil || last["ok"] != true {
		t.Fatalf("backup %v", m["last"])
	}
	m = wantJSON(t, "state after", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup", ""), 200)
	if m["target_disk"] != "Backup SSD" || m["target_state"] != "ok" || m["target"] != nil {
		t.Fatalf("state %v", m)
	}
	// The disk is gone: the dashboard is told, without a path.
	if err := os.RemoveAll(filepath.Join(mount, httpapi.BackupFolderName)); err != nil {
		t.Fatal(err)
	}
	m = wantJSON(t, "gone", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup", ""), 200)
	if m["target_state"] != "missing" || m["target_disk"] != "Backup SSD" {
		t.Fatalf("gone %v", m)
	}
}
