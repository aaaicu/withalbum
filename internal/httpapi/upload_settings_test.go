package httpapi_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestUploadSettings (2026-12-07): the administrator sets how many photos
// the apps send at once; GET /me tells every app; nobody else can change
// it; the value is saved in .system/uploads.json.
func TestUploadSettings(t *testing.T) {
	e := newACLEnv(t)
	me := wantJSON(t, "me", e.as(t, "contributor", "GET", "/api/v1/me", nil, nil), 200)
	if me["upload_parallel"] != 2.0 {
		t.Fatalf("default upload_parallel %v", me["upload_parallel"])
	}
	got := wantJSON(t, "get", e.as(t, "root", "GET", "/api/v1/admin/server/uploads", nil, nil), 200)
	if got["parallel"] != 2.0 || got["min"] != 1.0 || got["max"] != 6.0 || got["default"] != 2.0 {
		t.Fatalf("get %v", got)
	}
	for _, login := range []string{"owner", "contributor"} {
		wantError(t, login, e.as(t, login, "PUT", "/api/v1/admin/server/uploads", []byte(`{"parallel":4}`), jsonCT), 403, "forbidden")
	}
	for _, bad := range []string{`{"parallel":0}`, `{"parallel":7}`, `{"parallel":"3"}`, `{}`} {
		r := e.as(t, "root", "PUT", "/api/v1/admin/server/uploads", []byte(bad), jsonCT)
		if r.Status != 400 {
			t.Fatalf("%s: %d %s", bad, r.Status, r.Body)
		}
	}
	got = wantJSON(t, "put", e.as(t, "root", "PUT", "/api/v1/admin/server/uploads", []byte(`{"parallel":4}`), jsonCT), 200)
	if got["parallel"] != 4.0 {
		t.Fatalf("put %v", got)
	}
	me = wantJSON(t, "me", e.as(t, "contributor", "GET", "/api/v1/me", nil, nil), 200)
	if me["upload_parallel"] != 4.0 {
		t.Fatalf("upload_parallel after put %v", me["upload_parallel"])
	}
	b, err := os.ReadFile(filepath.Join(e.Root, ".system", "uploads.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct{ Parallel int }
	if json.Unmarshal(b, &saved) != nil || saved.Parallel != 4 {
		t.Fatalf("saved %s", b)
	}
}

var jsonCT = map[string]string{"Content-Type": "application/json"}
