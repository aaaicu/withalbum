//go:build darwin || linux

package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/blobstore"
)

// daily makes every new snapshot of the test a day younger than the one
// before, as in use; made within one second their order would be chance.
func daily(t *testing.T) {
	t.Helper()
	day := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	snapshotTime = func() time.Time { day = day.AddDate(0, 0, 1); return day }
	t.Cleanup(func() { snapshotTime = time.Now })
}

// bigPhoto is large enough to get a grid thumbnail.
func bigPhoto(t *testing.T, seed int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1200, 900))
	for y := range 900 {
		for x := range 1200 {
			img.Set(x, y, color.RGBA{uint8(x/5 + seed*40), uint8(y / 4), uint8((x ^ y) + seed), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// addBig adds a photo with its thumbnail and returns its hash.
func (l *library) addBig(t *testing.T, seed int) string {
	t.Helper()
	sha := l.add(t, bigPhoto(t, seed))
	if _, err := l.blobs.Thumb(sha); err != nil {
		t.Fatal(err)
	}
	return sha
}

func manifestOf(t *testing.T, r *Report) *Manifest {
	t.Helper()
	m, err := readManifest(filepath.Join(r.Path, ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestBackupHoldsThumbnailsNotPreviews (M133): the snapshot has the grid
// thumbnails, never the standard previews, and a second backup reads
// neither the thumbnails nor their copies again.
func TestBackupHoldsThumbnailsNotPreviews(t *testing.T) {
	daily(t)
	l := newLibrary(t, 0)
	shas := []string{l.addBig(t, 1), l.addBig(t, 2), l.addBig(t, 3)}
	l.add(t, photo(t, 9)) // no thumbnail: small itself
	target := newTarget(t)
	r := l.backup(t, target, Options{})
	if r.Thumbs != 3 || r.ThumbsCopied != 3 || r.ThumbsMissing != 1 {
		t.Fatalf("report %+v", r)
	}
	if _, err := os.Lstat(filepath.Join(target, "previews")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("standard previews are backed up: %v", err)
	}
	m := manifestOf(t, r)
	if m.Format != 2 || len(m.Previews) != 0 || len(m.Thumbs) != 3 || m.LibraryID == "" || m.LibraryID != l.store.BootstrapOwnerID() {
		t.Fatalf("manifest format %d, %d previews, %d thumbs, library %q", m.Format, len(m.Previews), len(m.Thumbs), m.LibraryID)
	}

	// Nothing changed: no thumbnail is read, on either side.
	for _, sha := range shas {
		for _, p := range []string{l.blobs.ThumbPath(sha), filepath.Join(target, "thumbs", sha[:2], sha+".jpg")} {
			if err := os.Chmod(p, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0600) })
		}
	}
	r2 := l.backup(t, target, Options{})
	if r2.Thumbs != 3 || r2.ThumbsCopied != 0 {
		t.Fatalf("second backup %+v", r2)
	}
	if a, b := m.Thumbs, manifestOf(t, r2).Thumbs; len(b) != 3 || a[0] != b[0] || a[1] != b[1] || a[2] != b[2] {
		t.Fatalf("entries changed: %+v %+v", a, b)
	}
	for _, sha := range shas {
		for _, p := range []string{l.blobs.ThumbPath(sha), filepath.Join(target, "thumbs", sha[:2], sha+".jpg")} {
			if err := os.Chmod(p, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}

	// One made again (another picture, another time) and one whose copy is
	// gone are copied; the rest is taken over.
	if err := os.WriteFile(l.blobs.ThumbPath(shas[0]), []byte("another picture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(target, "thumbs", shas[1][:2], shas[1]+".jpg")); err != nil {
		t.Fatal(err)
	}
	r3 := l.backup(t, target, Options{})
	if r3.Thumbs != 3 || r3.ThumbsCopied != 2 {
		t.Fatalf("after changes %+v", r3)
	}
	got, err := os.ReadFile(filepath.Join(target, "thumbs", shas[0][:2], shas[0]+".jpg"))
	if err != nil || string(got) != "another picture" {
		t.Fatalf("the new thumbnail was not copied: %q %v", got, err)
	}
	// The same size but another time is another picture as well.
	later := time.Now().Add(time.Hour)
	if err := os.WriteFile(l.blobs.ThumbPath(shas[0]), []byte("ANOTHER PICTURE"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(l.blobs.ThumbPath(shas[0]), later, later); err != nil {
		t.Fatal(err)
	}
	if r := l.backup(t, target, Options{}); r.ThumbsCopied != 1 {
		t.Fatalf("same size, another time: %+v", r)
	}

	// A copy damaged without changing its size is found by -rehash.
	p := filepath.Join(target, "thumbs", shas[2][:2], shas[2]+".jpg")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/2] ^= 0xff
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	if r := l.backup(t, target, Options{}); r.ThumbsCopied != 0 {
		t.Fatalf("a plain backup re-read thumbnails: %+v", r)
	}
	last := l.backup(t, target, Options{Rehash: true})
	if last.ThumbsCopied != 1 {
		t.Fatalf("rehash %+v", last)
	}
	cr, err := Restore(t.Context(), last.Path, "", RestoreOptions{CheckOnly: true})
	if err != nil || cr.Thumbs != 3 || cr.Previews != 0 || len(cr.PreviewsSkipped) != 0 {
		t.Fatalf("check %+v %v", cr, err)
	}
}

// TestRestoreBringsThumbnails: after a restore the thumbnails are there,
// the standard previews are not, their assets still say "ready" and the
// server finds the marker.
func TestRestoreBringsThumbnails(t *testing.T) {
	l := newLibrary(t, 0)
	sha := l.addBig(t, 4)
	target := newTarget(t)
	r := l.backup(t, target, Options{})
	root, rr := restoreAndCompare(t, l, r.Path)
	if rr.Thumbs != 1 || rr.Previews != 0 || len(rr.PreviewsSkipped) != 0 {
		t.Fatalf("restore %+v", rr)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(blobstore.PreviewRelPath(sha)))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a standard preview came from somewhere: %v", err)
	}
	// A damaged thumbnail is left out, the rest is restored.
	p := filepath.Join(target, "thumbs", sha[:2], sha+".jpg")
	if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	root2, _ := newVolume(t)
	rr, err := Restore(t.Context(), r.Path, root2, RestoreOptions{})
	if err != nil || rr.Thumbs != 0 || len(rr.PreviewsSkipped) != 1 || rr.Blobs != 1 {
		t.Fatalf("damaged thumbnail: %+v %v", rr, err)
	}
}

// TestBackupWithoutRoomForThumbnails: a backup disk that has room for the
// originals only still gets a complete snapshot of them.
func TestBackupWithoutRoomForThumbnails(t *testing.T) {
	daily(t)
	l := newLibrary(t, 0)
	l.addBig(t, 5)
	target := newTarget(t)
	thumbSpare = 1 << 62
	r := l.backup(t, target, Options{})
	thumbSpare = 256 << 20
	if r.Blobs != 1 || r.Copied != 1 || r.Thumbs != 0 || r.ThumbsMissing != 1 {
		t.Fatalf("report %+v", r)
	}
	if _, err := Restore(t.Context(), r.Path, "", RestoreOptions{CheckOnly: true}); err != nil {
		t.Fatal(err)
	}
	if r := l.backup(t, target, Options{}); r.Thumbs != 1 || r.ThumbsCopied != 1 {
		t.Fatalf("with room again: %+v", r)
	}
}

// oldFormat rewrites the snapshot r as a server before M133 wrote it: the
// standard previews in previews/ and the manifest, no thumbnails, no
// library id, format 1.
func oldFormat(t *testing.T, l *library, target string, r *Report) {
	t.Helper()
	m := manifestOf(t, r)
	m.Format, m.LibraryID, m.Thumbs = 1, "", nil
	for _, b := range m.Blobs {
		body, err := os.ReadFile(l.blobs.PreviewPath(b.SHA256))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(target, "previews", b.SHA256[:2], b.SHA256+".jpg")
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0600); err != nil {
			t.Fatal(err)
		}
		m.Previews = append(m.Previews, PreviewEntry{SHA256: b.SHA256, Bytes: int64(len(body)), FileSHA256: shaOf(body)})
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Path, ManifestName), data, 0600); err != nil {
		t.Fatal(err)
	}
}

// TestRestoreOldFormat: a snapshot made before M133 is still checked and
// restored with its standard previews.
func TestRestoreOldFormat(t *testing.T) {
	l := newLibrary(t, 2)
	l.addBig(t, 6)
	target := newTarget(t)
	r := l.backup(t, target, Options{})
	oldFormat(t, l, target, r)
	cr, err := Restore(t.Context(), r.Path, "", RestoreOptions{CheckOnly: true})
	if err != nil || cr.Previews != 3 || cr.Thumbs != 0 {
		t.Fatalf("check %+v %v", cr, err)
	}
	root, _ := newVolume(t)
	rr, err := Restore(t.Context(), r.Path, root, RestoreOptions{})
	if err != nil || rr.Previews != 3 || rr.Blobs != 3 {
		t.Fatalf("restore %+v %v", rr, err)
	}
	for sha := range l.files {
		a, _ := os.ReadFile(l.blobs.PreviewPath(sha))
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(blobstore.PreviewRelPath(sha))))
		if err != nil || !bytes.Equal(a, b) {
			t.Fatalf("preview of %s: %v", sha, err)
		}
	}
	// A format of the future is refused.
	m := manifestOf(t, r)
	m.Format = 3
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(r.Path, ManifestName), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(t.Context(), r.Path, "", RestoreOptions{CheckOnly: true}); !errors.Is(err, ErrBackupDamaged) {
		t.Fatalf("format 3: %v", err)
	}
}
