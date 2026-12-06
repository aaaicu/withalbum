package httpapi_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/meta"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	img.Set(0, 0, color.RGBA{1, 2, 3, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestAlbumCovers (M102): the owner or a manager chooses a photo of the
// album or an image of its own as the cover, and goes back to the default.
// Readers see it; a photo cover in the trash, or hidden from a viewer, is
// the default again; upload-only members see no cover.
func TestAlbumCovers(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	cover := func(login string) any {
		t.Helper()
		m := wantJSON(t, "folder", e.as(t, login, "GET", f, nil, nil), 200)
		return m["cover"]
	}
	if cover("owner") != nil {
		t.Fatal("cover before any choice")
	}
	if m := wantJSON(t, "folder", e.as(t, "owner", "GET", f, nil, nil), 200); m["can_set_cover"] != true {
		t.Fatalf("owner can_set_cover %v", m["can_set_cover"])
	}
	if m := wantJSON(t, "folder", e.as(t, "contributor", "GET", f, nil, nil), 200); m["can_set_cover"] != false {
		t.Fatalf("contributor can_set_cover %v", m["can_set_cover"])
	}

	// A photo of the album.
	wantError(t, "contributor", e.asJSON(t, "contributor", "PUT", f+"/cover", `{"asset_id":"`+e.photo+`"}`), 403, "forbidden")
	wantError(t, "viewer", e.asJSON(t, "viewer", "PUT", f+"/cover", `{"asset_id":"`+e.photo+`"}`), 403, "forbidden")
	wantError(t, "unknown asset", e.asJSON(t, "owner", "PUT", f+"/cover", `{"asset_id":"nope"}`), 404, "asset_not_found")
	m := wantJSON(t, "set", e.asJSON(t, "owner", "PUT", f+"/cover", `{"asset_id":"`+e.photo+`"}`), 200)
	if c, _ := m["cover"].(map[string]any); c["asset_id"] != e.photo {
		t.Fatalf("cover %v", m["cover"])
	}
	for _, login := range []string{"owner", "contributor", "viewer"} {
		if c, _ := cover(login).(map[string]any); c["asset_id"] != e.photo {
			t.Fatalf("%s sees cover %v", login, cover(login))
		}
	}
	if m := wantJSON(t, "uploader", e.as(t, "uploader", "GET", f, nil, nil), 200); m["cover"] != nil || m["can_set_cover"] != nil {
		t.Fatalf("uploader sees %v", m)
	}
	// Hidden from viewers: the default for them.
	wantJSON(t, "hide", e.asJSON(t, "owner", "PATCH", e.assetPath(e.photo), `{"hidden":true}`), 200)
	if cover("viewer") != nil || cover("contributor") == nil {
		t.Fatalf("hidden cover: viewer %v contributor %v", cover("viewer"), cover("contributor"))
	}
	wantJSON(t, "unhide", e.asJSON(t, "owner", "PATCH", e.assetPath(e.photo), `{"hidden":false}`), 200)
	// In the trash: the default for everyone; restored: back.
	wantStatusReply(t, "trash", e.as(t, "owner", "DELETE", e.assetPath(e.photo), nil, nil), 204)
	if cover("owner") != nil {
		t.Fatalf("trashed cover %v", cover("owner"))
	}
	wantError(t, "trashed asset", e.asJSON(t, "owner", "PUT", f+"/cover", `{"asset_id":"`+e.photo+`"}`), 404, "asset_not_found")

	// A manager may choose too: an image of its own.
	if _, err := e.Meta.DB().Exec("UPDATE folder_members SET manager = 1 WHERE folder_id = ? AND user_id = ?", e.family, e.ids["contributor"]); err != nil {
		t.Fatal(err)
	}
	img := pngBytes(t, 64, 48)
	sum := sha256.Sum256(img)
	sha := hex.EncodeToString(sum[:])
	png := map[string]string{"Content-Type": "image/png"}
	wantError(t, "viewer image", e.as(t, "viewer", "PUT", f+"/cover/image", img, png), 403, "forbidden")
	wantError(t, "wrong type", e.as(t, "contributor", "PUT", f+"/cover/image", img, map[string]string{"Content-Type": "image/jpeg"}), 400, "invalid_cover_image")
	wantError(t, "gif", e.as(t, "contributor", "PUT", f+"/cover/image", img, map[string]string{"Content-Type": "image/gif"}), 415, "unsupported_cover_type")
	wantError(t, "not an image", e.as(t, "contributor", "PUT", f+"/cover/image", []byte("hello"), png), 400, "invalid_cover_image")
	wantError(t, "too large", e.as(t, "contributor", "PUT", f+"/cover/image", make([]byte, 4<<20+1), png), 413, "cover_too_large")
	m = wantJSON(t, "image", e.as(t, "contributor", "PUT", f+"/cover/image", img, png), 200)
	if c, _ := m["cover"].(map[string]any); c["image_sha256"] != sha {
		t.Fatalf("image cover %v", m["cover"])
	}
	r := e.as(t, "viewer", "GET", f+"/cover/image", nil, nil)
	if r.Status != 200 || !bytes.Equal(r.Body, img) || r.Header.Get("ETag") != `"`+sha+`"` || r.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("image %d %v", r.Status, r.Header)
	}
	if r := e.as(t, "viewer", "GET", f+"/cover/image", nil, map[string]string{"If-None-Match": `"` + sha + `"`}); r.Status != 304 {
		t.Fatalf("If-None-Match %d", r.Status)
	}
	if r := e.as(t, "uploader", "GET", f+"/cover/image", nil, nil); r.Status != 403 {
		t.Fatalf("uploader image %d", r.Status)
	}

	// Back to the default.
	m = wantJSON(t, "clear", e.as(t, "owner", "DELETE", f+"/cover", nil, nil), 200)
	if m["cover"] != nil {
		t.Fatalf("cleared %v", m["cover"])
	}
	wantError(t, "image gone", e.as(t, "viewer", "GET", f+"/cover/image", nil, nil), 404, "cover_not_found")
	if e.audits(t, "folder.cover_set") != 2 || e.audits(t, "folder.cover_clear") != 1 {
		t.Fatal("covers not audited")
	}
	wantJSON(t, "clear again", e.as(t, "owner", "DELETE", f+"/cover", nil, nil), 200)
	if e.audits(t, "folder.cover_clear") != 1 {
		t.Fatal("clearing nothing audited")
	}

	// A deleted album with a cover is purged cleanly.
	wantJSON(t, "image again", e.as(t, "owner", "PUT", f+"/cover/image", img, png), 200)
	wantStatusReply(t, "delete", e.as(t, "owner", "DELETE", f, nil, nil), 204)
	p, err := e.API.PurgeExpired(t.Context(), time.Now().Add(meta.TrashRetention+time.Minute))
	if err != nil || p.FoldersPurged != 1 {
		t.Fatalf("purge %+v %v", p, err)
	}
	var n int
	if err := e.Meta.DB().QueryRow("SELECT count(*) FROM folder_covers").Scan(&n); err != nil || n != 0 {
		t.Fatalf("covers left %d %v", n, err)
	}
}
