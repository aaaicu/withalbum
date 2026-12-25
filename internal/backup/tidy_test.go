//go:build darwin || linux

package backup

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaaicu/withalbum/internal/blobstore"
	"github.com/aaaicu/withalbum/internal/meta/sqlitestore"
	"github.com/aaaicu/withalbum/internal/storage"
)

// forget takes the original sha out of the library for good, as emptying
// the trash does (M99): its row stays, marked, and its files are gone.
func (l *library) forget(t *testing.T, sha string) {
	t.Helper()
	if _, err := l.store.DB().Exec("UPDATE blobs SET reclaimed_at = '2026-01-01T00:00:00Z' WHERE sha256 = ?", sha); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{l.poolPath(sha), l.blobs.PreviewPath(sha), l.blobs.ThumbPath(sha)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	delete(l.files, sha)
}

func there(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func poolCopy(target, sha string) string { return filepath.Join(target, "pool", sha[:2], sha) }
func thumbCopy(target, sha string) string {
	return filepath.Join(target, "thumbs", sha[:2], sha+".jpg")
}

func mustCheck(t *testing.T, r *Report) {
	t.Helper()
	if rr, err := Restore(t.Context(), r.Path, "", RestoreOptions{CheckOnly: true}); err != nil || len(rr.PreviewsSkipped) != 0 {
		t.Fatalf("snapshot %s: %v %+v", r.ID, err, rr)
	}
}

// TestDeletedPhotoLeavesTheBackup (M133, the user's decision of
// 2026-12-26): a photo deleted for good stays in the backup as long as a
// snapshot holds it and goes with the last one.
func TestDeletedPhotoLeavesTheBackup(t *testing.T) {
	daily(t)
	l := newLibrary(t, 2)
	gone := l.addBig(t, 1)
	stays := l.addBig(t, 2)
	size := int64(len(l.files[gone]))
	target := newTarget(t)
	keep := Options{Keep: 3}
	l.backup(t, target, keep)
	l.forget(t, gone)
	second := l.backup(t, target, keep)
	third := l.backup(t, target, keep)
	if third.Removed != 0 || !there(t, poolCopy(target, gone)) || !there(t, thumbCopy(target, gone)) {
		t.Fatalf("removed while a snapshot still holds it: %+v", third)
	}
	fourth := l.backup(t, target, keep) // the first snapshot goes
	if len(fourth.Pruned) != 1 || fourth.Removed != 1 || fourth.RemovedBytes != size || fourth.RemovedPictures != 1 || fourth.TidySkipped != "" {
		t.Fatalf("report %+v", fourth)
	}
	if there(t, poolCopy(target, gone)) || there(t, thumbCopy(target, gone)) {
		t.Fatal("the deleted photo is still in the backup")
	}
	if !there(t, poolCopy(target, stays)) || !there(t, thumbCopy(target, stays)) {
		t.Fatal("a photo that is still there was removed")
	}
	for _, r := range []*Report{second, third, fourth} {
		mustCheck(t, r)
	}
	if r := l.backup(t, target, keep); r.Removed != 0 || r.Copied != 0 {
		t.Fatalf("nothing left to do, but %+v", r)
	}
}

// TestTidyWithoutKeep: with every snapshot kept, every photo is kept; one
// whose snapshots were removed by hand goes.
func TestTidyWithoutKeep(t *testing.T) {
	daily(t)
	l := newLibrary(t, 1)
	gone := l.add(t, photo(t, 70))
	target := newTarget(t)
	first := l.backup(t, target, Options{})
	l.forget(t, gone)
	for range 3 {
		if r := l.backup(t, target, Options{}); r.Removed != 0 || len(r.Pruned) != 0 {
			t.Fatalf("report %+v", r)
		}
	}
	if err := os.RemoveAll(first.Path); err != nil {
		t.Fatal(err)
	}
	if r := l.backup(t, target, Options{}); r.Removed != 1 || there(t, poolCopy(target, gone)) {
		t.Fatalf("report %+v", r)
	}
}

// TestTidyKeepsWhatItCannotTell: as long as one snapshot cannot be read,
// nothing is removed, and a failed backup removes nothing either.
func TestTidyKeepsWhatItCannotTell(t *testing.T) {
	daily(t)
	l := newLibrary(t, 1)
	gone := l.add(t, photo(t, 71))
	target := newTarget(t)
	snaps := filepath.Join(target, SnapshotsDir)
	first := l.backup(t, target, Options{})
	l.forget(t, gone)
	second := l.backup(t, target, Options{})
	if err := os.RemoveAll(first.Path); err != nil {
		t.Fatal(err)
	}

	// A crash before the new snapshot is in place.
	if _, err := Backup(t.Context(), l.vol, l.store.DB(), target, Options{Keep: 1, hook: func(p string) error {
		if p == PointBeforeFinalize {
			return errors.New("crash")
		}
		return nil
	}}); err == nil || !there(t, poolCopy(target, gone)) {
		t.Fatalf("a failed backup tidied up (%v)", err)
	}

	untouched := func(what string, r *Report) {
		t.Helper()
		if r.TidySkipped == "" || r.Removed != 0 || !there(t, poolCopy(target, gone)) {
			t.Fatalf("%s: %+v", what, r)
		}
	}
	// A manifest that is damaged, one that cannot be opened, one that is
	// missing next to its database, and a link to a snapshot elsewhere.
	manifest := filepath.Join(second.Path, ManifestName)
	good, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, good[:len(good)/2], 0600); err != nil {
		t.Fatal(err)
	}
	untouched("damaged manifest", l.backup(t, target, Options{}))
	if err := os.Chmod(manifest, 0); err != nil {
		t.Fatal(err)
	}
	r := l.backup(t, target, Options{Keep: 1})
	untouched("unreadable manifest", r)
	if r.PruneError == "" || !there(t, second.Path) {
		t.Fatalf("an unreadable snapshot was removed for its age: %+v", r)
	}
	if err := os.Chmod(manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	untouched("missing manifest", l.backup(t, target, Options{}))
	if err := os.WriteFile(manifest, good, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(snaps, "20250101T000000Z-abcdef")
	if err := os.Symlink(second.Path, link); err != nil {
		t.Fatal(err)
	}
	untouched("link", l.backup(t, target, Options{}))
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	// Everything readable again.
	if r := l.backup(t, target, Options{}); r.TidySkipped != "" || r.Removed != 1 || there(t, poolCopy(target, gone)) {
		t.Fatalf("after the repair: %+v", r)
	}
}

// TestTidyLeavesOtherFiles: a snapshot under another name still protects
// its photos, and files the backup did not name are not touched.
func TestTidyLeavesOtherFiles(t *testing.T) {
	daily(t)
	l := newLibrary(t, 1)
	gone := l.addBig(t, 3)
	target := newTarget(t)
	first := l.backup(t, target, Options{Keep: 1})
	kept := filepath.Join(target, SnapshotsDir, "before the move")
	if err := os.Rename(first.Path, kept); err != nil {
		t.Fatal(err)
	}
	l.forget(t, gone)
	mine := []string{"pool/notes.txt", "pool/zz/readme", "pool/" + gone[:2] + "/" + gone + ".bak", "pool/" + gone[:2] + "/" + strings.ToUpper(gone),
		"thumbs/" + gone[:2] + "/cover.jpg", SnapshotsDir + "/notes/todo.txt"}
	for _, rel := range mine {
		p := filepath.Join(target, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(p); err == nil {
			continue // a file system that does not tell upper from lower case
		}
		if err := os.WriteFile(p, []byte("mine"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := l.backup(t, target, Options{Keep: 1})
	if r.Removed != 0 || r.TidySkipped != "" || !there(t, poolCopy(target, gone)) {
		t.Fatalf("a renamed snapshot no longer protects its photos: %+v", r)
	}
	if err := os.RemoveAll(kept); err != nil {
		t.Fatal(err)
	}
	if r := l.backup(t, target, Options{Keep: 1}); r.Removed != 1 || there(t, poolCopy(target, gone)) {
		t.Fatalf("report %+v", r)
	}
	for _, rel := range mine {
		if strings.HasSuffix(rel, strings.ToUpper(gone)) {
			continue
		}
		if !there(t, filepath.Join(target, filepath.FromSlash(rel))) {
			t.Fatalf("%s is gone", rel)
		}
	}
}

// TestDamagedCopiesGoWithTheirPhoto: damaged/ keeps the damaged copies of
// photos some snapshot still lists.
func TestDamagedCopiesGoWithTheirPhoto(t *testing.T) {
	daily(t)
	l := newLibrary(t, 0)
	stays, gone := l.add(t, photo(t, 72)), l.add(t, photo(t, 73))
	target := newTarget(t)
	l.backup(t, target, Options{Keep: 1})
	for _, sha := range []string{stays, gone} {
		p := poolCopy(target, sha)
		if err := os.Chmod(p, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("damaged"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if r := l.backup(t, target, Options{Keep: 1}); r.Replaced != 2 {
		t.Fatalf("report %+v", r)
	}
	l.forget(t, gone)
	l.backup(t, target, Options{Keep: 1})
	entries, err := os.ReadDir(filepath.Join(target, "damaged"))
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), stays) {
		t.Fatalf("damaged copies left: %v %v", entries, err)
	}
}

// TestOldPreviewsLeaveWithOldSnapshots: the standard previews in a target
// used before M133 stay as long as an old snapshot lists them, and then
// give their space back.
func TestOldPreviewsLeaveWithOldSnapshots(t *testing.T) {
	daily(t)
	l := newLibrary(t, 0)
	sha := l.addBig(t, 4)
	target := newTarget(t)
	old := l.backup(t, target, Options{Keep: 2})
	oldFormat(t, l, target, old)
	preview := filepath.Join(target, "previews", sha[:2], sha+".jpg")
	l.backup(t, target, Options{Keep: 2})
	if !there(t, preview) {
		t.Fatal("an old snapshot lost its previews")
	}
	mustCheck(t, old)
	r := l.backup(t, target, Options{Keep: 2})
	if len(r.Pruned) != 1 || r.Pruned[0] != old.ID || r.RemovedPictures != 1 || r.Removed != 0 {
		t.Fatalf("report %+v", r)
	}
	if there(t, filepath.Join(target, "previews")) {
		t.Fatal("previews/ is still there")
	}
}

// TestAnotherLibraryIsNeverRemoved: a server set up anew that backs up to
// the disk of the old one must not push the old library's snapshots out,
// nor its photos: they may be the only copy left.
func TestAnotherLibraryIsNeverRemoved(t *testing.T) {
	daily(t)
	target := newTarget(t)
	old := newLibrary(t, 2)
	oldPhoto := old.addBig(t, 5)
	a := old.backup(t, target, Options{Keep: 1})
	oldFormat(t, old, target, a) // a snapshot of an older server: no library id
	b := old.backup(t, target, Options{})

	anew := newLibrary(t, 1)
	for i := range 4 {
		r := anew.backup(t, target, Options{Keep: 1})
		if r.OtherSnapshots != 2 || len(r.Pruned) != min(i, 1) || r.Removed != 0 || r.TidySkipped != "" || r.PruneError != "" {
			t.Fatalf("backup %d of the new library: %+v", i, r)
		}
	}
	for _, r := range []*Report{a, b} {
		mustCheck(t, r)
	}
	if !there(t, poolCopy(target, oldPhoto)) {
		t.Fatal("the old library lost a photo")
	}

	// The same volume started anew (its .system deleted, the marker file
	// still there): the volume id says "the same", the library id does not.
	old.store.Close()
	if err := os.RemoveAll(filepath.Join(old.root, ".system")); err != nil {
		t.Fatal(err)
	}
	vol, err := storage.Open(old.root, storage.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := sqlitestore.Open(t.Context(), vol)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := blobstore.New(vol); err != nil {
		t.Fatal(err)
	}
	r, err := Backup(t.Context(), vol, st.DB(), target, Options{Keep: 1})
	if err != nil || r.OtherSnapshots != 3 || len(r.Pruned) != 0 || r.Removed != 0 {
		t.Fatalf("started anew on the same volume: %+v %v", r, err)
	}
	for _, r := range []*Report{a, b} {
		mustCheck(t, r)
	}
}

// TestRestoredLibraryGoesOn: restored to a new disk (another volume), the
// library is still the same one, so its old snapshots age as before.
func TestRestoredLibraryGoesOn(t *testing.T) {
	daily(t)
	l := newLibrary(t, 1)
	gone := l.addBig(t, 6)
	target := newTarget(t)
	first := l.backup(t, target, Options{Keep: 2})
	root, _ := newVolume(t)
	if _, err := Restore(t.Context(), first.Path, root, RestoreOptions{}); err != nil {
		t.Fatal(err)
	}
	vol, err := storage.Open(root, storage.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := sqlitestore.Open(t.Context(), vol)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bs, err := blobstore.New(vol)
	if err != nil {
		t.Fatal(err)
	}
	moved := &library{root: root, vol: vol, store: st, blobs: bs, folder: l.folder, files: map[string][]byte{gone: nil}}
	moved.forget(t, gone)
	moved.backup(t, target, Options{Keep: 2})
	r := moved.backup(t, target, Options{Keep: 2})
	if len(r.Pruned) != 1 || r.Pruned[0] != first.ID || r.Removed != 1 || r.OtherSnapshots != 0 || there(t, poolCopy(target, gone)) {
		t.Fatalf("report %+v", r)
	}
	mustCheck(t, r)
}
