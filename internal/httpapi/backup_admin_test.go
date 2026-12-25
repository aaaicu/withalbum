package httpapi_test

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/storage"
)

// adminFrom sends a request as login from addr ("127.0.0.1:…" = this Mac).
func (e *aclEnv) adminFrom(t *testing.T, login, addr, method, path, body string) reply {
	t.Helper()
	var rd *bytes.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = addr
	req.Header.Set("Authorization", "Bearer "+e.tokens[login])
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.Raw.ServeHTTP(w, req)
	return reply{Status: w.Code, Header: w.Header(), Body: w.Body.Bytes()}
}

const (
	thisMac = "127.0.0.1:50000"
	lanPC   = "192.168.0.20:50000"
)

// waitBackupIdle polls until no backup or check is running.
func (e *aclEnv) waitBackupIdle(t *testing.T) map[string]any {
	t.Helper()
	for range 500 {
		m := wantJSON(t, "backup state", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup", ""), 200)
		if m["running"] == nil {
			return m
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("backup still running")
	return nil
}

// The dashboard backs up to a folder chosen on this Mac, shows the result
// and the snapshots, and checks a snapshot; the LAN dashboard can run it but
// never sees or sets a path (M89).
func TestDashboardBackup(t *testing.T) {
	e := newACLEnv(t)
	target := t.TempDir()

	// Only server administrators.
	for _, login := range []string{"owner", "viewer"} {
		wantError(t, login, e.adminFrom(t, login, thisMac, "GET", "/api/v1/admin/backup", ""), 403, "forbidden")
		wantError(t, login, e.adminFrom(t, login, thisMac, "POST", "/api/v1/admin/backup/run", "{}"), 403, "forbidden")
	}

	// Nothing set yet.
	m := wantJSON(t, "initial", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup", ""), 200)
	if m["local"] != true || m["configured"] != false || m["target_state"] != "unset" || m["schedule"] != "off" || m["keep"] != 14.0 {
		t.Fatalf("initial %v", m)
	}
	wantError(t, "run unset", e.adminFrom(t, "root", thisMac, "POST", "/api/v1/admin/backup/run", "{}"), 409, "target_unset")

	// The folder is chosen on this Mac only.
	body := `{"target":"` + target + `","register":true,"schedule":"daily","hour":3,"weekday":0,"keep":7}`
	wantError(t, "from LAN", e.adminFrom(t, "root", lanPC, "PUT", "/api/v1/admin/backup/settings", body), 403, "local_only")
	wantError(t, "relative", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"target":"backups","schedule":"off"}`), 400, "target_not_absolute")
	wantError(t, "missing", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"target":"`+filepath.Join(target, "nope")+`","schedule":"off"}`), 400, "target_missing")
	wantError(t, "inside storage", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"target":"`+e.Root+`","register":true,"schedule":"off"}`), 400, "target_overlaps_storage")
	wantError(t, "schedule needs target", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"schedule":"daily","hour":3}`), 409, "target_unset")
	wantError(t, "bad hour", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"target":"`+target+`","register":true,"schedule":"daily","hour":24}`), 400, "invalid_request")
	// Not registered: asks first, then registers (0700).
	wantError(t, "not registered", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"target":"`+target+`","schedule":"off"}`), 409, "target_not_registered")
	if _, err := os.Stat(filepath.Join(target, storage.BackupMarkerName)); !os.IsNotExist(err) {
		t.Fatalf("registered without asking: %v", err)
	}
	s := wantJSON(t, "set", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings", body), 200)
	if s["registered"] != true || s["target_state"] != "ok" {
		t.Fatalf("set %v", s)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("target mode %v %v", fi.Mode(), err)
	}

	if m := wantJSON(t, "keep", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup", ""), 200); m["keep"] != 7.0 {
		t.Fatalf("keep %v", m["keep"])
	}
	// A request that does not name it leaves it alone; 0 is a choice.
	wantJSON(t, "no keep", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings", `{"schedule":"daily","hour":3,"weekday":0}`), 200)
	if m := wantJSON(t, "keep", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup", ""), 200); m["keep"] != 7.0 {
		t.Fatalf("a request without keep changed it to %v", m["keep"])
	}
	wantJSON(t, "all", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings", `{"schedule":"daily","hour":3,"weekday":0,"keep":0}`), 200)
	if m := wantJSON(t, "keep", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup", ""), 200); m["keep"] != 0.0 {
		t.Fatalf("keep %v, chosen 0", m["keep"])
	}

	// The LAN dashboard sees the schedule and results, never the path.
	lan := e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup", "")
	lm := wantJSON(t, "lan view", lan, 200)
	if lm["local"] != false || lm["configured"] != true || lm["schedule"] != "daily" || lm["next_run"] == nil {
		t.Fatalf("lan view %v", lm)
	}
	if strings.Contains(string(lan.Body), target) || lm["snapshots"] != nil || lm["target"] != nil {
		t.Fatalf("lan view leaks the path: %s", lan.Body)
	}

	// Run now (from the LAN too): a real snapshot.
	r := wantJSON(t, "run", e.adminFrom(t, "root", lanPC, "POST", "/api/v1/admin/backup/run", "{}"), 202)
	if r["kind"] != "backup" {
		t.Fatalf("run %v", r)
	}
	m = e.waitBackupIdle(t)
	last, _ := m["last"].(map[string]any)
	if last == nil || last["ok"] != true || last["trigger"] != "manual" || last["originals"].(float64) < 2 || last["snapshot"] == "" {
		t.Fatalf("last %v", m["last"])
	}
	snaps, _ := m["snapshots"].([]any)
	if len(snaps) != 1 || snaps[0].(map[string]any)["id"] != last["snapshot"] {
		t.Fatalf("snapshots %v", m["snapshots"])
	}
	if _, err := os.Stat(filepath.Join(target, "snapshots", last["snapshot"].(string), "manifest.json")); err != nil {
		t.Fatal(err)
	}

	// Check that snapshot.
	wantError(t, "bad id", e.adminFrom(t, "root", thisMac, "POST", "/api/v1/admin/backup/check", `{"snapshot":"../x"}`), 400, "invalid_request")
	wantError(t, "unknown", e.adminFrom(t, "root", thisMac, "POST", "/api/v1/admin/backup/check", `{"snapshot":"20200101T000000Z-abcdef"}`), 404, "snapshot_not_found")
	wantJSON(t, "check", e.adminFrom(t, "root", thisMac, "POST", "/api/v1/admin/backup/check", `{"snapshot":"`+last["snapshot"].(string)+`"}`), 202)
	m = e.waitBackupIdle(t)
	lc, _ := m["last_check"].(map[string]any)
	if lc == nil || lc["ok"] != true || lc["kind"] != "check" || lc["originals"] != last["originals"] {
		t.Fatalf("last_check %v", m["last_check"])
	}

	// A damaged copy fails the check.
	var pool string
	_ = filepath.WalkDir(filepath.Join(target, "pool"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && pool == "" {
			pool = p
		}
		return nil
	})
	if pool == "" {
		t.Fatal("no pool file")
	}
	if err := os.Chmod(pool, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pool, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, "check damaged", e.adminFrom(t, "root", thisMac, "POST", "/api/v1/admin/backup/check", `{"snapshot":"`+last["snapshot"].(string)+`"}`), 202)
	m = e.waitBackupIdle(t)
	lc, _ = m["last_check"].(map[string]any)
	if lc == nil || lc["ok"] != false || lc["error"] != "backup_damaged" {
		t.Fatalf("damaged check %v", m["last_check"])
	}

	// Settings persist (a new server over the same storage reads them).
	if b, err := os.ReadFile(filepath.Join(e.Root, ".system", "backup.json")); err != nil || !strings.Contains(string(b), `"schedule": "daily"`) {
		t.Fatalf("backup.json %s %v", b, err)
	}

	// Audit trail.
	var n int
	if err := e.Meta.DB().QueryRow("SELECT count(*) FROM audit_log WHERE action IN ('server.backup_settings','server.backup_run','server.backup_check')").Scan(&n); err != nil || n != 6 {
		t.Fatalf("audit rows %d %v", n, err)
	}

	// M100: the library check from the dashboard (read-only, any admin).
	wantError(t, "verify as owner", e.adminFrom(t, "owner", thisMac, "POST", "/api/v1/admin/backup/verify", `{}`), 403, "forbidden")
	wantJSON(t, "verify", e.adminFrom(t, "root", lanPC, "POST", "/api/v1/admin/backup/verify", `{"hash":true}`), 202)
	m = e.waitBackupIdle(t)
	lv, _ := m["last_verify"].(map[string]any)
	if lv == nil || lv["ok"] != true || lv["hashed"] != true || lv["originals"].(float64) < 2 {
		t.Fatalf("last_verify %v", m["last_verify"])
	}
	// Restore: this Mac only, confirmed; this test server cannot restart.
	if m["can_restore"] != false {
		t.Fatalf("can_restore without restart %v", m["can_restore"])
	}
	snap := last["snapshot"].(string)
	wantError(t, "restore from LAN", e.adminFrom(t, "root", lanPC, "POST", "/api/v1/admin/backup/restore", `{"snapshot":"`+snap+`","confirm":"복원"}`), 403, "local_only")
	wantError(t, "restore unconfirmed", e.adminFrom(t, "root", thisMac, "POST", "/api/v1/admin/backup/restore", `{"snapshot":"`+snap+`","confirm":"yes"}`), 400, "invalid_request")
	wantError(t, "restore no restart", e.adminFrom(t, "root", thisMac, "POST", "/api/v1/admin/backup/restore", `{"snapshot":"`+snap+`","confirm":"복원"}`), 409, "restart_unavailable")
}

// TestBackupDisks (M104): this Mac lists where a backup could go (the home
// folder of the system disk here, the photo library's disk marked), and
// choosing a disk creates "WithAlbum Backup" on it, registers it and uses
// it; the LAN dashboard sees no paths; an unknown disk is refused.
func TestBackupDisks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	e := newACLEnv(t)
	wantError(t, "lan", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup/disks", ""), 403, "local_only")
	wantError(t, "user", e.adminFrom(t, "owner", thisMac, "GET", "/api/v1/admin/backup/disks", ""), 403, "forbidden")
	m := wantJSON(t, "disks", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup/disks", ""), 200)
	disks, _ := m["disks"].([]any)
	if len(disks) == 0 || m["folder_name"] != "WithAlbum Backup" {
		t.Fatalf("disks %v", m)
	}
	sys := disks[0].(map[string]any)
	if sys["system"] != true || sys["path"] != home || sys["has_folder"] != false {
		t.Fatalf("system disk %v", sys)
	}
	wantError(t, "unknown disk", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"disk":"/nowhere","schedule":"daily","hour":3,"weekday":0,"keep":14}`), 404, "disk_not_found")
	r := wantJSON(t, "choose", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"disk":`+jsonString(home)+`,"schedule":"daily","hour":3,"weekday":0,"keep":14}`), 200)
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(real, "WithAlbum Backup")
	if r["target"] != folder || r["registered"] != true || r["target_state"] != "ok" {
		t.Fatalf("choose %v", r)
	}
	if fi, err := os.Stat(folder); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder %v %v", fi, err)
	}
	b := wantJSON(t, "state", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup", ""), 200)
	if _, ok := b["same_disk"].(bool); !ok {
		t.Errorf("no same_disk: %v", b)
	}
	if _, ok := b["target_free_bytes"].(float64); !ok {
		t.Errorf("no target_free_bytes: %v", b)
	}
	lan := wantJSON(t, "lan state", e.adminFrom(t, "root", lanPC, "GET", "/api/v1/admin/backup", ""), 200)
	if _, ok := lan["target"]; ok {
		t.Errorf("LAN sees the path: %v", lan)
	}
	// Choosing the same disk again reuses the folder.
	r = wantJSON(t, "again", e.adminFrom(t, "root", thisMac, "PUT", "/api/v1/admin/backup/settings",
		`{"disk":`+jsonString(home)+`,"schedule":"weekly","hour":4,"weekday":0,"keep":14}`), 200)
	if r["target"] != folder {
		t.Fatalf("again %v", r)
	}
	m = wantJSON(t, "disks again", e.adminFrom(t, "root", thisMac, "GET", "/api/v1/admin/backup/disks", ""), 200)
	if d := m["disks"].([]any)[0].(map[string]any); d["has_folder"] != true || d["registered"] != true {
		t.Fatalf("disk after %v", d)
	}
}

func jsonString(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}
