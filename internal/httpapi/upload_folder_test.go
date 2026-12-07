package httpapi_test

import (
	"testing"
)

// 2026-12-07: X-Subfolder-ID puts a new photo into a folder of the album.
func TestUploadIntoFolder(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	sf := wantJSON(t, "folder", e.asJSON(t, "owner", "POST", f+"/subfolders", `{"name":"50일 촬영"}`), 201)["id"].(string)
	up := func(login, key, folder string, b byte) string {
		t.Helper()
		h := map[string]string{idemKey: key, "X-Filename": "p.jpg"}
		if folder != "" {
			h["X-Subfolder-ID"] = folder
		}
		r := e.as(t, login, "POST", f+"/assets", jpegBytes(t, int(b), int(b)), h)
		if r.Status != 201 && r.Status != 202 {
			t.Fatalf("%s upload: %d %s", login, r.Status, r.Body)
		}
		var id string
		if err := e.Meta.DB().QueryRow(`SELECT fa.asset_id FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id
			WHERE fa.folder_id = ? ORDER BY fa.added_at DESC, fa.rowid DESC LIMIT 1`, e.family).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	placed := func(id string) string {
		t.Helper()
		var s *string
		if err := e.Meta.DB().QueryRow("SELECT subfolder_id FROM folder_assets WHERE folder_id = ? AND asset_id = ?", e.family, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if s == nil {
			return ""
		}
		return *s
	}

	// A contributor puts it in the folder.
	if got := placed(up("contributor", "k1", sf, 21)); got != sf {
		t.Fatalf("contributor upload placed in %q, want %q", got, sf)
	}
	// No header, an unknown folder: the top of the album.
	if got := placed(up("owner", "k2", "", 22)); got != "" {
		t.Fatalf("no header placed in %q", got)
	}
	if got := placed(up("owner", "k3", "ffffffffffffffffffffffffffffffff", 23)); got != "" {
		t.Fatalf("unknown folder placed in %q", got)
	}
	// An upload-only member's header is ignored (it learns nothing of folders).
	if got := placed(up("uploader", "k4", sf, 24)); got != "" {
		t.Fatalf("uploader upload placed in %q", got)
	}
	// The photo shows its folder in the album listing.
	list := wantJSON(t, "list", e.as(t, "owner", "GET", f+"/assets", nil, nil), 200)["assets"].([]any)
	n := 0
	for _, x := range list {
		if x.(map[string]any)["subfolder_id"] == sf {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("photos in the folder per listing: %d", n)
	}
}
