package httpapi_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aaaicu/withalbum/internal/blobstore"
)

// afterRestore leaves the library as a restore does (M133): no standard
// previews, the marker, thumbnails as they were in the backup.
func afterRestore(t *testing.T, e *aclEnv) (standard func(sha string) string) {
	t.Helper()
	standard = func(sha string) string {
		return filepath.Join(e.Root, filepath.FromSlash(blobstore.PreviewRelPath(sha)))
	}
	err := filepath.WalkDir(filepath.Join(e.Root, ".system", "previews"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return os.Remove(p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.Root, ".system", blobstore.PreviewRebuildMarker), []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return standard
}

// TestPreviewsAfterRestore (M133): a backup holds no standard previews.
// The grid's thumbnails serve at once; opening a photo, and a small
// original in the grid, make the standard preview on the spot; the worker
// makes the rest and then the marker is gone.
func TestPreviewsAfterRestore(t *testing.T) {
	e := newACLEnv(t)
	upload := func(name string, body []byte) (id, sha string) {
		return wantJSON(t, "upload "+name, e.as(t, "owner", "POST", "/api/v1/folders/"+e.family+"/assets", body, map[string]string{"X-Filename": name}), 201)["asset_id"].(string), shaHex(body)
	}
	seen, seenSHA := upload("seen.jpg", jpegBytes(t, 4000, 3000))
	trashed, trashedSHA := upload("trashed.jpg", jpegBytes(t, 3000, 2200))
	small, smallSHA := upload("small.jpg", jpegBytes(t, 320, 200))
	_, laterSHA := upload("later.jpg", jpegBytes(t, 2600, 2600))
	processThumbs(t, e)
	if r := e.as(t, "owner", "DELETE", "/api/v1/folders/"+e.family+"/assets/"+trashed, nil, nil); r.Status/100 != 2 {
		t.Fatalf("delete: %d", r.Status)
	}

	standard := afterRestore(t, e)
	has := func(sha string) bool { _, err := os.Stat(standard(sha)); return err == nil }
	at := func(id string) string { return "/api/v1/folders/" + e.family + "/assets/" + id + "/preview" }

	r := e.as(t, "viewer", "GET", at(seen)+"?size=thumb", nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "thumb" || has(seenSHA) {
		t.Fatalf("grid after a restore: %d %q, standard made: %v", r.Status, r.Header.Get("X-Preview-Size"), has(seenSHA))
	}
	// The large preview comes from the original and does not wait either.
	r = e.as(t, "viewer", "GET", at(seen)+"?size=large", nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "large" || has(seenSHA) {
		t.Fatalf("large after a restore: %d %q", r.Status, r.Header.Get("X-Preview-Size"))
	}
	r = e.as(t, "viewer", "GET", at(seen), nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "standard" || !has(seenSHA) {
		t.Fatalf("opening a photo after a restore: %d %q", r.Status, r.Header.Get("X-Preview-Size"))
	}
	r = e.as(t, "viewer", "GET", at(small)+"?size=thumb", nil, nil)
	if r.Status != 200 || r.Header.Get("X-Preview-Size") != "standard" || !has(smallSHA) {
		t.Fatalf("small original after a restore: %d %q", r.Status, r.Header.Get("X-Preview-Size"))
	}
	r = e.as(t, "owner", "GET", "/api/v1/folders/"+e.family+"/trash/"+trashed+"/preview", nil, nil)
	if r.Status != 200 || !has(trashedSHA) {
		t.Fatalf("trash after a restore: %d", r.Status)
	}
	if has(laterSHA) {
		t.Fatal("a preview nobody asked for was made")
	}

	if n := e.API.RebuildPreviews(t.Context()); n < 1 || !has(laterSHA) {
		t.Fatalf("the worker made %d, the last one there: %v", n, has(laterSHA))
	}
	if _, err := os.Lstat(filepath.Join(e.Root, ".system", blobstore.PreviewRebuildMarker)); !os.IsNotExist(err) {
		t.Fatalf("marker left: %v", err)
	}
	if err := os.Remove(standard(laterSHA)); err != nil {
		t.Fatal(err)
	}
	if n := e.API.RebuildPreviews(t.Context()); n != 0 {
		t.Fatalf("without a restore the worker made %d", n)
	}
	// An original that is gone too: the answer is the usual 404, no crash.
	if err := os.Remove(filepath.Join(e.Root, filepath.FromSlash(blobstore.PoolRelPath(seenSHA)))); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(standard(seenSHA)); err != nil {
		t.Fatal(err)
	}
	wantError(t, "lost original", e.as(t, "viewer", "GET", at(seen), nil, nil), 404, "preview_not_ready")
	wantError(t, "outsider", e.as(t, "outsider", "GET", at(seen), nil, nil), 404, "folder_not_found")
}

// TestVisualHashAfterRestore: a photo uploaded just before the backup has
// no visual hash yet; its missing preview must not settle it without one.
func TestVisualHashAfterRestore(t *testing.T) {
	e := newACLEnv(t)
	body := jpegBytes(t, 2400, 1800)
	id := wantJSON(t, "upload", e.as(t, "owner", "POST", "/api/v1/folders/"+e.family+"/assets", body, map[string]string{"X-Filename": "a.jpg"}), 201)["asset_id"].(string)
	afterRestore(t, e)
	processVisualHashes(t, e)
	a := e.snapshotAssets(t, "viewer")[id]
	if h, _ := a["visual_hash"].(string); len(h) != 16 {
		t.Fatalf("visual hash %v", a["visual_hash"])
	}
}
