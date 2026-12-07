package httpapi_test

import (
	"os"
	"testing"
)

// TestFailedPreviewsTriedAgain (2026-12-08, migration 0033): a preview
// marked failed and put back in the queue is made again by the worker —
// a JPEG in-process (not "unsupported" for want of a converter) — and the
// apps hear of it (asset_updated).
func TestFailedPreviewsTriedAgain(t *testing.T) {
	env := newContractEnv(t, openSQLiteStore)
	fid := createFolder(t, env.Handler, "p")["id"].(string)
	m := wantJSON(t, "jpeg", uploadTo(t, env.Handler, fid, jpegBytes(t, 40, 30), nil), 201)
	id := m["asset_id"].(string)
	// As a server before alpha.25 left it, then what 0033 does.
	db := env.Meta.DB()
	if _, err := db.Exec(`UPDATE assets SET preview_state = 'failed', preview_ready = 0 WHERE asset_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	sql, err := os.ReadFile("../db/migrations/0033_retry_failed_previews.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(sql)); err != nil {
		t.Fatal(err)
	}
	start := syncPage(t, env.Handler, fid, "")["next_cursor"].(string)
	if n, err := env.API.ProcessPreviews(t.Context()); err != nil || n != 1 {
		t.Fatalf("ProcessPreviews = %d %v", n, err)
	}
	page := syncPage(t, env.Handler, fid, start)
	a := page["assets"].(map[string]any)[id].(map[string]any)
	if a["preview_status"] != "ready" || a["preview_ready"] != true {
		t.Fatalf("after retry: %v", a)
	}
}
