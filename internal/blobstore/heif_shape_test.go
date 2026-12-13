package blobstore

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// fakeConverter("jpeg") writes a 2400x1200 picture (2:1).

// TestHEIFOutputMustHaveOriginalShape (2026-12-14): a converter output of
// another shape (one 512x512 grid tile of an iPhone HEIC) is refused.
func TestHEIFOutputMustHaveOriginalShape(t *testing.T) {
	s, _ := newTestStore(t)
	c := fakeConverter("jpeg")
	c.Types = heifTypes
	s.SetConverters([]Converter{c})
	wide := pooled(t, s, minimalHEIF(4000, 2000))
	if err := s.MakeConvertedPreview(context.Background(), wide, "image/heic"); err != nil {
		t.Fatalf("same shape: %v", err)
	}
	turned := pooled(t, s, append(minimalHEIF(2000, 4000), 0)) // a rotation tag may turn it
	if err := s.MakeConvertedPreview(context.Background(), turned, "image/heic"); err != nil {
		t.Fatalf("turned shape: %v", err)
	}
	tall := pooled(t, s, append(minimalHEIF(3024, 4032), 1))
	if err := s.MakeConvertedPreview(context.Background(), tall, "image/heic"); !errors.Is(err, ErrConvert) {
		t.Fatalf("other shape: %v", err)
	}
	if _, err := os.Stat(s.PreviewPath(tall)); err == nil {
		t.Fatal("wrong-shape preview written")
	}
}

func TestSameShape(t *testing.T) {
	for _, c := range []struct {
		w, h, ow, oh int
		want         bool
	}{
		{1536, 2048, 3024, 4032, true},
		{2048, 1536, 3024, 4032, true},
		{512, 512, 3024, 4032, false},
		{640, 896, 4284, 5712, false},
		{1024, 768, 4032, 3024, true},
		{0, 1, 1, 1, false},
	} {
		if got := sameShape(c.w, c.h, c.ow, c.oh); got != c.want {
			t.Errorf("%dx%d vs %dx%d: %v", c.w, c.h, c.ow, c.oh, got)
		}
	}
}

// TestFixHEIFPreviewShapes: once, HEIF previews of the wrong shape are made
// again (their small and large previews dropped); right ones and JPEGs are
// left alone; without a HEIF converter nothing happens and no marker.
func TestFixHEIFPreviewShapes(t *testing.T) {
	s, _ := newTestStore(t)
	bad := pooled(t, s, minimalHEIF(4000, 2000))
	good := pooled(t, s, append(minimalHEIF(4000, 2000), 2))
	photo := pooled(t, s, jpegWithOrientation(t, 80, 40, 1))
	write := func(sha string, w, h int) {
		t.Helper()
		if err := writeJPEG(image.NewRGBA(image.Rect(0, 0, w, h)), s.PreviewPath(sha), PreviewMaxSide, previewQuality); err != nil {
			t.Fatal(err)
		}
	}
	write(bad, 512, 512) // one grid tile, as an older server wrote it
	write(good, 2048, 1024)
	write(photo, 10, 10)
	for _, p := range []string{s.SmallPreviewPath(bad), s.LargePreviewPath(bad)} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(s.root, filepath.FromSlash(heifShapeMarker))

	s.SetConverters(nil)
	if n, err := s.FixHEIFPreviewShapes(context.Background()); n != 0 || err != nil {
		t.Fatalf("without converter: %d %v", n, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("marker written without converter")
	}

	c := fakeConverter("jpeg")
	c.Types = heifTypes
	s.SetConverters([]Converter{c})
	n, err := s.FixHEIFPreviewShapes(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("fixed %d %v", n, err)
	}
	if w, h, _ := jpegSize(s.PreviewPath(bad)); !sameShape(w, h, 4000, 2000) {
		t.Errorf("bad preview now %dx%d", w, h)
	}
	for _, p := range []string{s.SmallPreviewPath(bad), s.LargePreviewPath(bad)} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s kept", p)
		}
	}
	if w, _, _ := jpegSize(s.PreviewPath(photo)); w != 10 {
		t.Error("JPEG preview touched")
	}
	if n, err := s.FixHEIFPreviewShapes(context.Background()); n != 0 || err != nil {
		t.Fatalf("second run %d %v", n, err)
	}
}
