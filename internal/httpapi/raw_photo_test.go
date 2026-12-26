package httpapi_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aaaicu/withalbum/internal/blobstore"
	"github.com/aaaicu/withalbum/internal/blobstore/rawtest"
	"github.com/aaaicu/withalbum/internal/storage"
)

func galaxyDNG() []byte {
	return rawtest.Photo{Width: 4000, Height: 3000, Orientation: 6, Preview: rawtest.JPEG(2400, 1800), PreviewW: 2400, PreviewH: 1800, Make: "samsung"}.Bytes()
}

// settlePreviews runs the preview worker until nothing is pending.
func settlePreviews(t *testing.T, e *aclEnv) {
	t.Helper()
	for {
		n, err := e.API.ProcessPreviews(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// TestRAWUpload (M134): a DNG becomes a picture with a preview, and its
// original comes back byte for byte under its own type.
func TestRAWUpload(t *testing.T) {
	e := newACLEnv(t)
	body := galaxyDNG()
	up := wantJSON(t, "upload", e.as(t, "owner", "POST", "/api/v1/folders/"+e.family+"/assets", body, map[string]string{"X-Filename": "a.dng"}), 201)
	id := up["asset_id"].(string)
	if up["preview_status"] != "pending" {
		t.Fatalf("upload: %v", up)
	}
	settlePreviews(t, e)
	processCaptures(t, e)
	a := e.snapshotAssets(t, "viewer")[id]
	if a["mime_type"] != blobstore.MIMEDNG || a["media_kind"] != "image" || a["preview_status"] != "ready" || a["width"] != 3000.0 || a["height"] != 4000.0 {
		t.Fatalf("asset %v", a)
	}
	at := "/api/v1/folders/" + e.family + "/assets/" + id
	if r := e.as(t, "viewer", "GET", at+"/preview", nil, nil); r.Status != 200 || r.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("preview %d", r.Status)
	}
	if r := e.as(t, "viewer", "GET", at+"/original", nil, nil); r.Status != 200 || shaHex(r.Body) != shaHex(body) || r.Header.Get("Content-Type") != blobstore.MIMEDNG {
		t.Fatalf("original %d %q", r.Status, r.Header.Get("Content-Type"))
	}
}

// TestRAWBackfill (M134): photos stored before as unknown files get their
// type, size and preview once; the folders hear about it; other unknown
// files and the originals stay as they are.
func TestRAWBackfill(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	dng, other := galaxyDNG(), []byte("\x01\x02\x03\x04 not a photo at all")
	id := wantJSON(t, "dng", e.as(t, "owner", "POST", f+"/assets", dng, nil), 201)["asset_id"].(string)
	otherID := wantJSON(t, "other", e.as(t, "owner", "POST", f+"/assets", other, nil), 201)["asset_id"].(string)
	settlePreviews(t, e)
	processCaptures(t, e)
	// As alpha.40 stored it.
	db := e.Meta.DB()
	for _, q := range []string{
		"UPDATE blobs SET mime_type = 'application/octet-stream', pixel_width = 852, pixel_height = 640 WHERE sha256 = '" + shaHex(dng) + "'",
		"UPDATE assets SET media_kind = 'other', preview_ready = 0, preview_state = 'unsupported' WHERE original_sha256 = '" + shaHex(dng) + "'",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(e.Blobs.PreviewPath(shaHex(dng))); err != nil {
		t.Fatal(err)
	}
	before := e.events(t, e.family)

	if n, err := e.API.RecognizeRAW(t.Context()); err != nil || n != 1 {
		t.Fatalf("recognised %d, %v", n, err)
	}
	settlePreviews(t, e)
	processCaptures(t, e)
	as := e.snapshotAssets(t, "viewer")
	a := as[id]
	if a["mime_type"] != blobstore.MIMEDNG || a["media_kind"] != "image" || a["preview_status"] != "ready" || a["width"] != 3000.0 || a["height"] != 4000.0 {
		t.Fatalf("asset %v", a)
	}
	if o := as[otherID]; o["mime_type"] != "application/octet-stream" || o["preview_status"] != "unsupported" {
		t.Fatalf("other %v", o)
	}
	if e.events(t, e.family) <= before {
		t.Fatal("the folder did not hear about it")
	}
	if r := e.as(t, "viewer", "GET", f+"/assets/"+id+"/original", nil, nil); shaHex(r.Body) != shaHex(dng) {
		t.Fatal("the original changed")
	}
	after := e.events(t, e.family)
	if n, err := e.API.RecognizeRAW(t.Context()); err != nil || n != 0 || e.events(t, e.family) != after {
		t.Fatalf("second run: %d, %v", n, err)
	}
	if n, err := e.Meta.SetPictureType(t.Context(), shaHex(dng), blobstore.MIMEDNG); err != nil || n != 0 {
		t.Fatalf("a known type was set again: %d, %v", n, err)
	}
	if _, err := e.Meta.SetPictureType(t.Context(), shaHex(other), "video/mp4"); err == nil {
		t.Fatal("not a picture type")
	}

	// Without the storage nothing is decided.
	if err := os.Remove(filepath.Join(e.Root, storage.MarkerName)); err != nil {
		t.Fatal(err)
	}
	if n, err := e.API.RecognizeRAW(t.Context()); err == nil || n != 0 {
		t.Fatalf("without storage: %d, %v", n, err)
	}
}
