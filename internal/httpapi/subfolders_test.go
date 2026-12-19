package httpapi_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/aaaicu/withalbum/internal/meta"
)

// M95: folders inside an album. Readers see the tree and where each photo
// is; OWNER, MANAGER and CONTRIBUTOR organize; removing a folder sends its
// photos (and its subfolders' photos) to the trash, and a restored photo
// comes back at the top.
func TestAlbumSubfolders(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	second := wantJSON(t, "second", e.upload(t, "owner", e.family, jpegBytes(t, 12, 12), "s2"), 201)["asset_id"].(string)
	third := wantJSON(t, "third", e.upload(t, "owner", e.family, jpegBytes(t, 13, 12), "s3"), 201)["asset_id"].(string)

	rev := func(login string) float64 {
		t.Helper()
		return wantJSON(t, "folder", e.as(t, login, "GET", f, nil, nil), 200)["subfolders_rev"].(float64)
	}
	tree := func(login string) map[string]map[string]any {
		t.Helper()
		m := wantJSON(t, "tree", e.as(t, login, "GET", f+"/subfolders", nil, nil), 200)
		out := map[string]map[string]any{}
		for _, x := range m["subfolders"].([]any) {
			xm := x.(map[string]any)
			out[xm["name"].(string)] = xm
		}
		return out
	}
	if len(tree("viewer")) != 0 || rev("viewer") != 0 {
		t.Fatal("new album has folders")
	}
	wantError(t, "uploader reads tree", e.as(t, "uploader", "GET", f+"/subfolders", nil, nil), 403, "forbidden")
	if m := wantJSON(t, "uploader folder", e.as(t, "uploader", "GET", f, nil, nil), 200); m["subfolders_rev"] != nil {
		t.Fatalf("uploader sees subfolders_rev %v", m)
	}

	// Make: contributor yes, viewer no; names checked.
	wantError(t, "viewer makes", e.asJSON(t, "viewer", "POST", f+"/subfolders", `{"name":"x"}`), 403, "forbidden")
	wantError(t, "empty name", e.asJSON(t, "contributor", "POST", f+"/subfolders", `{"name":"  "}`), 400, "invalid_subfolder_name")
	jeju := wantJSON(t, "make", e.asJSON(t, "contributor", "POST", f+"/subfolders", `{"name":" 제주 2026 "}`), 201)
	if jeju["name"] != "제주 2026" || jeju["parent_id"] != nil {
		t.Fatalf("made %v", jeju)
	}
	jid := jeju["id"].(string)
	wantError(t, "same name", e.asJSON(t, "owner", "POST", f+"/subfolders", `{"name":"제주 2026"}`), 409, "subfolder_exists")
	day := wantJSON(t, "child", e.asJSON(t, "owner", "POST", f+"/subfolders", `{"name":"첫째 날","parent_id":"`+jid+`"}`), 201)
	did := day["id"].(string)
	wantError(t, "unknown parent", e.asJSON(t, "owner", "POST", f+"/subfolders", `{"name":"x","parent_id":"nope"}`), 404, "subfolder_not_found")
	if rev("viewer") != 2 || tree("viewer")["첫째 날"]["parent_id"] != jid {
		t.Fatalf("tree %v", tree("viewer"))
	}

	// Move photos: asset_updated with subfolder_id, viewer sees it.
	before := e.events(t, e.family)
	moved := wantJSON(t, "move", e.asJSON(t, "contributor", "POST", f+"/move",
		fmt.Sprintf(`{"asset_ids":["%s","%s"],"to":"%s"}`, e.photo, second, did)), 200)
	if moved["assets_moved"] != 2.0 || e.events(t, e.family) != before+2 {
		t.Fatalf("moved %v, events %d -> %d", moved, before, e.events(t, e.family))
	}
	snap := e.snap(t, "viewer", e.family)
	if snap[e.photo]["subfolder_id"] != did || snap[second]["subfolder_id"] != did || snap[third]["subfolder_id"] != nil {
		t.Fatalf("snapshot %v", snap)
	}
	wantError(t, "viewer moves", e.asJSON(t, "viewer", "POST", f+"/move", `{"asset_ids":["`+third+`"],"to":null}`), 403, "forbidden")
	wantError(t, "unknown asset", e.asJSON(t, "owner", "POST", f+"/move", `{"asset_ids":["nope"],"to":null}`), 404, "asset_not_found")
	wantError(t, "nothing", e.asJSON(t, "owner", "POST", f+"/move", `{"to":null}`), 400, "invalid_request")
	// M124: a move of up to MaxMoveItems photos fits the body (about 230
	// IDs filled the old 8 KiB and were refused as invalid_json).
	many := func(n int) string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = `"` + third + `"`
		}
		return `{"asset_ids":[` + strings.Join(ids, ",") + `],"to":null}`
	}
	if body := many(meta.MaxMoveItems); len(body) <= 8<<10 {
		t.Fatalf("body %d bytes does not test the old limit", len(body))
	}
	wantJSON(t, "move 500", e.asJSON(t, "owner", "POST", f+"/move", many(meta.MaxMoveItems)), 200)
	wantError(t, "move 501", e.asJSON(t, "owner", "POST", f+"/move", many(meta.MaxMoveItems+1)), 400, "invalid_request")
	// A folder into itself or below.
	wantError(t, "cycle", e.asJSON(t, "owner", "POST", f+"/move", `{"subfolder_ids":["`+jid+`"],"to":"`+did+`"}`), 409, "subfolder_cycle")
	wantError(t, "cycle patch", e.asJSON(t, "owner", "PATCH", f+"/subfolders/"+jid, `{"parent_id":"`+jid+`"}`), 409, "subfolder_cycle")

	// Rename and move a folder to the top.
	if got := wantJSON(t, "rename", e.asJSON(t, "contributor", "PATCH", f+"/subfolders/"+did, `{"name":"바다"}`), 200); got["name"] != "바다" {
		t.Fatalf("renamed %v", got)
	}
	if got := wantJSON(t, "to top", e.asJSON(t, "contributor", "PATCH", f+"/subfolders/"+did, `{"parent_id":null}`), 200); got["parent_id"] != nil {
		t.Fatalf("moved %v", got)
	}
	wantJSON(t, "back", e.asJSON(t, "contributor", "POST", f+"/move", `{"subfolder_ids":["`+did+`"],"to":"`+jid+`"}`), 200)

	// Remove the outer folder: both photos to the trash, folders gone.
	r := wantJSON(t, "remove", e.as(t, "owner", "DELETE", f+"/subfolders/"+jid, nil, nil), 200)
	if r["assets_to_trash"] != 2.0 || len(tree("viewer")) != 0 {
		t.Fatalf("removed %v, tree %v", r, tree("viewer"))
	}
	snap = e.snap(t, "contributor", e.family)
	if _, ok := snap[e.photo]; ok || len(snap) != 1 {
		t.Fatalf("after remove %v", snap)
	}
	// Restored: at the top.
	got := wantJSON(t, "restore", e.as(t, "owner", "POST", f+"/trash/"+e.photo+"/restore", nil, nil), 200)
	if got["subfolder_id"] != nil {
		t.Fatalf("restored %v", got)
	}
	for _, a := range []string{"subfolder.create", "subfolder.update", "subfolder.move_items", "subfolder.remove"} {
		if e.audits(t, a) == 0 {
			t.Fatalf("no %s audit", a)
		}
	}
}
