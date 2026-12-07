package httpapi_test

import (
	"testing"
)

// 2026-12-07: empty an album's trash now (OWNER, MANAGER).
func TestEmptyTrash(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	// Two photos only this album holds, plus a comment on one.
	a := wantJSON(t, "a", e.upload(t, "owner", e.family, jpegBytes(t, 15, 15), "ta"), 201)["asset_id"].(string)
	b := wantJSON(t, "b", e.upload(t, "contributor", e.family, jpegBytes(t, 16, 16), "tb"), 201)["asset_id"].(string)
	wantJSON(t, "comment", e.asJSON(t, "viewer", "POST", e.assetPath(a)+"/comments", commentBody(t, "곧 지워질 사진")), 201)
	for _, id := range []string{a, b} {
		if r := e.as(t, "contributor", "DELETE", f+"/assets/"+id, nil, nil); r.Status != 204 && r.Status != 200 {
			t.Fatalf("remove %s: %d %s", id, r.Status, r.Body)
		}
	}
	if n := len(wantJSON(t, "trash", e.as(t, "owner", "GET", f+"/trash", nil, nil), 200)["assets"].([]any)); n != 2 {
		t.Fatalf("trash before: %d", n)
	}

	// A contributor fills and restores the trash but does not empty it.
	for _, login := range []string{"contributor", "viewer", "uploader"} {
		wantError(t, login+" empties", e.as(t, login, "POST", f+"/trash/empty", nil, nil), 403, "forbidden")
	}

	r := wantJSON(t, "empty", e.as(t, "owner", "POST", f+"/trash/empty", nil, nil), 200)
	if r["purged"] != 2.0 || r["reclaimed_bytes"].(float64) <= 0 {
		t.Fatalf("empty: %v", r)
	}
	if n := len(wantJSON(t, "trash", e.as(t, "owner", "GET", f+"/trash", nil, nil), 200)["assets"].([]any)); n != 0 {
		t.Fatalf("trash after: %d", n)
	}
	wantError(t, "restore after empty", e.as(t, "owner", "POST", f+"/trash/"+a+"/restore", nil, nil), 404, "asset_not_found")
	if e.audits(t, "trash.empty") != 1 {
		t.Fatal("empty not audited")
	}
	// Nothing left: emptying again is fine and does nothing.
	if r := wantJSON(t, "again", e.as(t, "owner", "POST", f+"/trash/empty", nil, nil), 200); r["purged"] != 0.0 {
		t.Fatalf("again: %v", r)
	}
}
