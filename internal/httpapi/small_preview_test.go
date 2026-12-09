package httpapi_test

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/blobstore"
)

// TestSmallPreview (2026-12-09): the gallery grid's ?size=small is a lighter
// preview (longer side up to 1024) made from the standard preview and
// cached; it is remade when the standard preview is newer, a small original
// gets the standard preview, and access is the preview route's.
func TestSmallPreview(t *testing.T) {
	e := newACLEnv(t)
	big := jpegBytes(t, 4000, 3000)
	id := wantJSON(t, "upload big", e.as(t, "owner", "POST", "/api/v1/folders/"+e.family+"/assets", big, map[string]string{"X-Filename": "big.jpg"}), 201)["asset_id"].(string)
	p := "/api/v1/folders/" + e.family + "/assets/" + id + "/preview"

	std := e.as(t, "viewer", "GET", p, nil, nil)
	if std.Status != 200 || std.Header.Get("X-Preview-Size") != "standard" {
		t.Fatalf("standard %d %q", std.Status, std.Header.Get("X-Preview-Size"))
	}
	var small []byte
	for i := 0; i < 2; i++ { // made, then served from the cache
		r := e.as(t, "viewer", "GET", p+"?size=small", nil, nil)
		if r.Status != 200 || r.Header.Get("X-Preview-Size") != "small" || r.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("small %d %q", r.Status, r.Header.Get("X-Preview-Size"))
		}
		c, err := jpeg.DecodeConfig(bytes.NewReader(r.Body))
		if err != nil || c.Width != blobstore.SmallPreviewMaxSide || c.Height != 768 {
			t.Fatalf("small %+v %v", c, err)
		}
		small = r.Body
	}
	t.Logf("standard %d bytes, small %d bytes", len(std.Body), len(small))
	if len(small)*2 > len(std.Body) {
		t.Fatalf("small preview %d bytes is not much lighter than standard %d", len(small), len(std.Body))
	}
	sha := shaHex(big)
	cached := filepath.Join(e.Root, filepath.FromSlash(blobstore.SmallPreviewRelPath(sha)))
	if _, err := os.Stat(cached); err != nil {
		t.Fatalf("small preview not cached: %v", err)
	}

	// The standard preview is remade (turned, retried): the small one follows.
	stdPath := filepath.Join(e.Root, filepath.FromSlash(".system/previews/"+sha[:2]+"/"+sha+".jpg"))
	if _, err := os.Stat(stdPath); err != nil {
		t.Fatalf("standard preview path: %v", err)
	}
	if err := os.WriteFile(stdPath, jpegBytes(t, 1536, 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(stdPath, later, later); err != nil {
		t.Fatal(err)
	}
	r := e.as(t, "viewer", "GET", p+"?size=small", nil, nil)
	if c, err := jpeg.DecodeConfig(bytes.NewReader(r.Body)); err != nil || c.Width != 768 || c.Height != 1024 {
		t.Fatalf("after remade standard: %+v %v", c, err)
	}

	// A small original: its standard preview is already small.
	r = e.as(t, "viewer", "GET", "/api/v1/folders/"+e.family+"/assets/"+e.photo+"/preview?size=small", nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "standard" {
		t.Fatalf("small original %d %q", r.Status, r.Header.Get("X-Preview-Size"))
	}
	wantError(t, "uploader", e.as(t, "uploader", "GET", p+"?size=small", nil, nil), 403, "forbidden")
	wantError(t, "outsider", e.as(t, "outsider", "GET", p+"?size=small", nil, nil), 404, "folder_not_found")
}
