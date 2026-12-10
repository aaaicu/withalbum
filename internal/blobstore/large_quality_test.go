package blobstore

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRemoveOldLargePreviews (2026-12-10): large previews moved to quality
// 82 in .system/previews-large-3; the earlier caches are removed at start
// and their previews made again on request.
func TestRemoveOldLargePreviews(t *testing.T) {
	s, _ := newTestStore(t)
	for _, rel := range []string{".system/previews-large/ab/x.jpg", ".system/previews-large-2/ab/x.jpg", LargePreviewRelDir + "/ab/keep.jpg"} {
		p := filepath.Join(s.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.RemoveOldLargePreviews()
	for _, rel := range []string{".system/previews-large", ".system/previews-large-2"} {
		if _, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("%s still there: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(LargePreviewRelDir+"/ab/keep.jpg"))); err != nil {
		t.Fatalf("current cache removed: %v", err)
	}
	if largePreviewQuality != 82 || LargePreviewRelDir != ".system/previews-large-3" {
		t.Fatalf("quality %d dir %s", largePreviewQuality, LargePreviewRelDir)
	}
}
