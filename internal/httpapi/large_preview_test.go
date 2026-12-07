package httpapi_test

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/aaaicu/withalbum/internal/blobstore"
)

// TestLargePreview (2026-12-07): the viewer's ?size=large is a sharper
// preview (longer side up to 3072) made from the original on first request
// and cached; a small original and a caller without read access get what
// the standard preview route gives them.
func TestLargePreview(t *testing.T) {
	e := newACLEnv(t)
	big := jpegBytes(t, 4000, 3000)
	id := wantJSON(t, "upload big", e.as(t, "owner", "POST", "/api/v1/folders/"+e.family+"/assets", big, map[string]string{"X-Filename": "big.jpg"}), 201)["asset_id"].(string)
	p := "/api/v1/folders/" + e.family + "/assets/" + id + "/preview"

	std := e.as(t, "viewer", "GET", p, nil, nil)
	if std.Status != 200 || std.Header.Get("X-Preview-Size") != "standard" {
		t.Fatalf("standard %d %q", std.Status, std.Header.Get("X-Preview-Size"))
	}
	if c, _ := jpeg.DecodeConfig(bytes.NewReader(std.Body)); c.Width != blobstore.PreviewMaxSide {
		t.Fatalf("standard width %d", c.Width)
	}
	for i := 0; i < 2; i++ { // made, then served from the cache
		r := e.as(t, "viewer", "GET", p+"?size=large", nil, nil)
		if r.Status != 200 || r.Header.Get("X-Preview-Size") != "large" || r.Header.Get("Content-Type") != "image/jpeg" {
			t.Fatalf("large %d %q", r.Status, r.Header.Get("X-Preview-Size"))
		}
		c, err := jpeg.DecodeConfig(bytes.NewReader(r.Body))
		if err != nil || c.Width != blobstore.LargePreviewMaxSide || c.Height != 2304 {
			t.Fatalf("large %+v %v", c, err)
		}
	}
	sha := shaHex(big)
	if _, err := os.Stat(filepath.Join(e.Root, filepath.FromSlash(blobstore.LargePreviewRelPath(sha)))); err != nil {
		t.Fatalf("large preview not cached: %v", err)
	}

	// A small original: no large preview, the standard one answers.
	r := e.as(t, "viewer", "GET", "/api/v1/folders/"+e.family+"/assets/"+e.photo+"/preview?size=large", nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "standard" {
		t.Fatalf("small original %d %q", r.Status, r.Header.Get("X-Preview-Size"))
	}
	// Same access rules as the preview.
	wantError(t, "uploader", e.as(t, "uploader", "GET", p+"?size=large", nil, nil), 403, "forbidden")
	wantError(t, "outsider", e.as(t, "outsider", "GET", p+"?size=large", nil, nil), 404, "folder_not_found")
}
