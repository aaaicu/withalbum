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

func processThumbs(t *testing.T, e *aclEnv) int {
	t.Helper()
	total := 0
	for {
		n, err := e.API.ProcessThumbs(t.Context())
		if err != nil {
			t.Fatalf("ProcessThumbs: %v", err)
		}
		total += n
		if n == 0 {
			return total
		}
	}
}

// TestGridThumbs (M123): the worker makes the grid thumbnail of every
// original ahead of time (shorter side 512), ?size=thumb serves it, much
// lighter than the small preview; a second run does nothing; a remade
// standard preview is followed; a small original gets its standard
// preview; access is the preview route's.
func TestGridThumbs(t *testing.T) {
	e := newACLEnv(t)
	processThumbs(t, e)
	big := jpegBytes(t, 4000, 3000)
	id := wantJSON(t, "upload big", e.as(t, "owner", "POST", "/api/v1/folders/"+e.family+"/assets", big, map[string]string{"X-Filename": "big.jpg"}), 201)["asset_id"].(string)
	p := "/api/v1/folders/" + e.family + "/assets/" + id + "/preview"
	sha := shaHex(big)
	kept := filepath.Join(e.Root, filepath.FromSlash(blobstore.ThumbRelPath(sha)))
	if _, err := os.Stat(kept); err == nil {
		t.Fatal("thumbnail made before the worker")
	}
	if n := processThumbs(t, e); n < 1 {
		t.Fatalf("settled %d", n)
	}
	fi, err := os.Stat(kept)
	if err != nil {
		t.Fatalf("worker did not make the thumbnail: %v", err)
	}
	if n := processThumbs(t, e); n != 0 {
		t.Fatalf("second run settled %d", n)
	}

	r := e.as(t, "viewer", "GET", p+"?size=thumb", nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "thumb" || r.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb %d %q", r.Status, r.Header.Get("X-Preview-Size"))
	}
	if c, err := jpeg.DecodeConfig(bytes.NewReader(r.Body)); err != nil || c.Width != 683 || c.Height != blobstore.ThumbShortSide {
		t.Fatalf("thumb %+v %v", c, err)
	}
	if int64(len(r.Body)) != fi.Size() {
		t.Fatalf("served %d bytes, kept %d", len(r.Body), fi.Size())
	}
	small := e.as(t, "viewer", "GET", p+"?size=small", nil, nil)
	t.Logf("small %d bytes, thumb %d bytes", len(small.Body), len(r.Body))
	if len(r.Body)*2 > len(small.Body) {
		t.Fatalf("thumbnail %d bytes is not much lighter than small %d", len(r.Body), len(small.Body))
	}

	// The standard preview is remade: the thumbnail follows on request.
	stdPath := filepath.Join(e.Root, filepath.FromSlash(".system/previews/"+sha[:2]+"/"+sha+".jpg"))
	if err := os.WriteFile(stdPath, jpegBytes(t, 1536, 2048), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(stdPath, later, later); err != nil {
		t.Fatal(err)
	}
	r = e.as(t, "viewer", "GET", p+"?size=thumb", nil, nil)
	if c, err := jpeg.DecodeConfig(bytes.NewReader(r.Body)); err != nil || c.Width != blobstore.ThumbShortSide || c.Height != 683 {
		t.Fatalf("after remade standard: %+v %v", c, err)
	}

	// A small original: its standard preview is already thumbnail size.
	r = e.as(t, "viewer", "GET", "/api/v1/folders/"+e.family+"/assets/"+e.photo+"/preview?size=thumb", nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "standard" {
		t.Fatalf("small original %d %q", r.Status, r.Header.Get("X-Preview-Size"))
	}
	wantError(t, "uploader", e.as(t, "uploader", "GET", p+"?size=thumb", nil, nil), 403, "forbidden")
	wantError(t, "outsider", e.as(t, "outsider", "GET", p+"?size=thumb", nil, nil), 404, "folder_not_found")
}
