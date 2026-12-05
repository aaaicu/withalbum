package httpapi_test

import (
	"fmt"
	"testing"
)

// M96: copy and move photos and folders into another album.
func TestAlbumTransfer(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	// A second album of the owner: contributor CONTRIBUTOR, viewer VIEWER,
	// uploader UPLOADER.
	other := wantJSON(t, "other", e.asJSON(t, "owner", "POST", "/api/v1/folders", `{"name":"아기 사진"}`), 201)["id"].(string)
	o := "/api/v1/folders/" + other
	for login, role := range map[string]string{"contributor": "CONTRIBUTOR", "viewer": "VIEWER", "uploader": "UPLOADER"} {
		id := wantJSON(t, "invite", e.asJSON(t, "owner", "POST", o+"/invitations", `{"invited_user_id":"`+e.ids[login]+`","role":"`+role+`"}`), 201)["id"].(string)
		wantJSON(t, "accept", e.as(t, login, "POST", "/api/v1/invitations/"+id+"/accept", nil, nil), 200)
	}
	second := wantJSON(t, "second", e.upload(t, "owner", e.family, jpegBytes(t, 12, 12), "t2"), 201)["asset_id"].(string)
	trip := wantJSON(t, "folder", e.asJSON(t, "owner", "POST", f+"/subfolders", `{"name":"제주"}`), 201)["id"].(string)
	sea := wantJSON(t, "sub", e.asJSON(t, "owner", "POST", f+"/subfolders", `{"name":"바다","parent_id":"`+trip+`"}`), 201)["id"].(string)
	wantJSON(t, "place", e.asJSON(t, "owner", "POST", f+"/move", `{"asset_ids":["`+second+`"],"to":"`+sea+`"}`), 200)

	body := func(mode, to string, assets, folders []string) string {
		q := func(xs []string) string {
			out := "["
			for i, x := range xs {
				if i > 0 {
					out += ","
				}
				out += `"` + x + `"`
			}
			return out + "]"
		}
		return fmt.Sprintf(`{"mode":"%s","to_folder_id":"%s","asset_ids":%s,"subfolder_ids":%s}`, mode, to, q(assets), q(folders))
	}

	// Who may: a reader copies, an uploader of the source cannot even read.
	wantError(t, "uploader source", e.asJSON(t, "uploader", "POST", f+"/transfer", body("copy", other, []string{e.photo}, nil)), 403, "forbidden")
	wantError(t, "viewer moves", e.asJSON(t, "viewer", "POST", f+"/transfer", body("move", other, []string{e.photo}, nil)), 403, "forbidden")
	wantError(t, "viewer into view-only", e.asJSON(t, "viewer", "POST", f+"/transfer", body("copy", other, []string{e.photo}, nil)), 403, "target_forbidden")
	wantError(t, "unknown target", e.asJSON(t, "contributor", "POST", f+"/transfer", body("copy", e.adminF, []string{e.photo}, nil)), 404, "target_not_found")
	wantError(t, "same album", e.asJSON(t, "contributor", "POST", f+"/transfer", body("copy", e.family, []string{e.photo}, nil)), 400, "same_album")

	// Copy a photo and the folder tree as the contributor (organizes both).
	r := wantJSON(t, "copy", e.asJSON(t, "contributor", "POST", f+"/transfer", body("copy", other, []string{e.photo}, []string{trip})), 200)
	if r["assets_copied"] != 2.0 || r["subfolders_copied"] != 2.0 || r["assets_moved"] != 0.0 {
		t.Fatalf("copy %v", r)
	}
	snap := e.snap(t, "owner", other)
	tree := wantJSON(t, "tree", e.as(t, "owner", "GET", o+"/subfolders", nil, nil), 200)["subfolders"].([]any)
	if len(snap) != 2 || len(tree) != 2 {
		t.Fatalf("target %v %v", snap, tree)
	}
	inSub := 0
	for _, a := range snap {
		if a["subfolder_id"] != nil {
			inSub++
		}
		if a["uploaded_by_name"] == nil {
			t.Fatalf("copy has no uploader %v", a)
		}
	}
	if inSub != 1 {
		t.Fatalf("folder copy lost its place %v", snap)
	}
	if len(e.snap(t, "owner", e.family)) != 2 {
		t.Fatal("copy changed the source")
	}
	// Again: present, folders reused.
	r = wantJSON(t, "again", e.asJSON(t, "contributor", "POST", f+"/transfer", body("copy", other, []string{e.photo}, []string{trip})), 200)
	if r["assets_copied"] != 0.0 || r["assets_present"] != 2.0 || r["subfolders_copied"] != 0.0 {
		t.Fatalf("again %v", r)
	}

	// An uploader of the target copies without learning anything; no move.
	third := wantJSON(t, "third", e.upload(t, "owner", e.family, jpegBytes(t, 13, 12), "t3"), 201)["asset_id"].(string)
	wantJSON(t, "demote", e.asJSON(t, "owner", "PATCH", o+"/members/"+e.ids["contributor"], `{"role":"UPLOADER"}`), 200)
	wantError(t, "move into upload-only", e.asJSON(t, "contributor", "POST", f+"/transfer", body("move", other, []string{third}, nil)), 403, "target_forbidden")
	if r := e.asJSON(t, "contributor", "POST", f+"/transfer", body("copy", other, []string{third}, nil)); r.Status != 202 || string(r.Body) != `{"status":"accepted"}`+"\n" {
		t.Fatalf("upload-only copy %d %s", r.Status, r.Body)
	}
	if len(e.snap(t, "owner", other)) != 3 {
		t.Fatal("upload-only copy missing")
	}

	// Move (owner organizes both): gone from the source into its trash.
	fourth := wantJSON(t, "fourth", e.upload(t, "owner", e.family, jpegBytes(t, 14, 12), "t4"), 201)["asset_id"].(string)
	r = wantJSON(t, "move", e.asJSON(t, "owner", "POST", f+"/transfer", body("move", other, []string{fourth}, []string{trip})), 200)
	if r["assets_copied"] != 1.0 || r["assets_moved"] != 2.0 {
		t.Fatalf("move %v", r)
	}
	if _, ok := e.snap(t, "owner", e.family)[fourth]; ok {
		t.Fatal("moved photo still in the source")
	}
	if l := wantJSON(t, "source tree", e.as(t, "owner", "GET", f+"/subfolders", nil, nil), 200)["subfolders"].([]any); len(l) != 0 {
		t.Fatalf("moved folder still in the source %v", l)
	}
	wantJSON(t, "restore moved", e.as(t, "owner", "POST", f+"/trash/"+fourth+"/restore", nil, nil), 200)
	if e.audits(t, "asset.transfer") != 4 || e.audits(t, "asset.transfer_in") != 4 {
		t.Fatalf("audits %d %d", e.audits(t, "asset.transfer"), e.audits(t, "asset.transfer_in"))
	}
}
