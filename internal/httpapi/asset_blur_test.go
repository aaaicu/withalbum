package httpapi_test

import (
	"testing"
)

// TestAssetBlur (M112): the OWNER, MANAGERs and CONTRIBUTORs mark a photo
// blurred; every member who reads the album sees "blurred" (snapshot,
// feed), others cannot change it, and the mark is display only (the
// VIEWER still reads the preview).
func TestAssetBlur(t *testing.T) {
	e := newACLEnv(t)
	viewerCursor, _ := e.apply(t, "viewer", e.family, "", local{})

	for login, want := range map[string]int{"viewer": 403, "uploader": 403, "outsider": 404, "root": 404} {
		if r := e.asJSON(t, login, "PATCH", e.assetPath(e.photo), `{"blurred":true}`); r.Status != want {
			t.Fatalf("blur as %s: %d %s", login, r.Status, r.Body)
		}
	}
	wantError(t, "empty patch", e.asJSON(t, "owner", "PATCH", e.assetPath(e.photo), `{}`), 400, "invalid_request")

	m := wantJSON(t, "blur", e.asJSON(t, "contributor", "PATCH", e.assetPath(e.photo), `{"blurred":true}`), 200)
	if m["blurred"] != true || m["hidden"] != false {
		t.Fatalf("blur reply %v", m)
	}
	// Idempotent.
	wantJSON(t, "blur again", e.asJSON(t, "owner", "PATCH", e.assetPath(e.photo), `{"blurred":true}`), 200)

	// The VIEWER sees the mark in the snapshot and gets it through its feed.
	snap := local{}
	e.apply(t, "viewer", e.family, "", snap)
	if snap[e.photo] == nil || snap[e.photo]["blurred"] != true {
		t.Fatalf("viewer snapshot %v", snap[e.photo])
	}
	idx := local{}
	_, pages := e.apply(t, "viewer", e.family, viewerCursor, idx)
	if idx[e.photo] == nil || idx[e.photo]["blurred"] != true {
		t.Fatalf("viewer feed %v (%v)", idx[e.photo], pages)
	}
	// Display only: the VIEWER still reads it.
	if r := e.as(t, "viewer", "GET", e.assetPath(e.photo)+"/preview", nil, nil); r.Status != 200 {
		t.Fatalf("viewer preview of a blurred photo: %d", r.Status)
	}
	// Blurring and hiding in one request; unblurring.
	m = wantJSON(t, "both", e.asJSON(t, "owner", "PATCH", e.assetPath(e.photo), `{"blurred":false,"hidden":true}`), 200)
	if m["blurred"] != false || m["hidden"] != true {
		t.Fatalf("both reply %v", m)
	}
}
