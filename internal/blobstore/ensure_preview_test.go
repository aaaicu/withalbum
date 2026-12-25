package blobstore

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func ensureJPEG(t *testing.T, w, h, seed int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y += 3 {
		for x := 0; x < w; x += 3 {
			img.Set(x, y, color.RGBA{uint8(x + seed), uint8(y), uint8(seed * 31), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// heicHead is the start of a HEIC file, enough for SniffMIME.
func heicHead(seed byte) []byte {
	b := append([]byte{0, 0, 0, 24}, []byte("ftypheic\x00\x00\x00\x00mif1heic")...)
	return append(b, bytes.Repeat([]byte{seed}, 600)...)
}

// TestEnsurePreviewMakesAMissingOneAgain: a restore leaves no standard
// previews; the first one asking gets it made from the original, and the
// file is the same as the upload made.
func TestEnsurePreviewMakesAMissingOneAgain(t *testing.T) {
	s, _ := newTestStore(t)
	sha := pooled(t, s, ensureJPEG(t, 3000, 2000, 1))
	if err := s.MakePreview(sha); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(s.PreviewPath(sha))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.PreviewPath(sha)); err != nil {
		t.Fatal(err)
	}
	if s.HasPreview(sha) {
		t.Fatal("HasPreview says a removed file is there")
	}
	if err := s.EnsurePreview(t.Context(), sha); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(s.PreviewPath(sha))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("the preview made again differs (%d and %d bytes, %v)", len(got), len(want), err)
	}
	// An existing file is left alone.
	before, _ := os.Stat(s.PreviewPath(sha))
	if err := s.EnsurePreview(t.Context(), sha); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Stat(s.PreviewPath(sha)); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("an existing preview was made again")
	}
	if err := s.EnsurePreview(t.Context(), "../../etc/passwd"); err == nil {
		t.Fatal("a hash that is none was accepted")
	}
}

// TestEnsurePreviewConvertsOnce: a type an external tool converts goes
// through it, once, however many ask at the same time.
func TestEnsurePreviewConvertsOnce(t *testing.T) {
	s, _ := newTestStore(t)
	var runs atomic.Int32
	c := fakeConverter("jpeg")
	args := c.attempts
	c.attempts = func(ctx context.Context, src, out, work string) ([][]string, error) {
		runs.Add(1)
		return args(ctx, src, out, work)
	}
	s.SetConverters([]Converter{c})
	sha := pooled(t, s, heicHead(1))
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if err := s.EnsurePreview(t.Context(), sha); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := runs.Load(); n != 1 || !s.HasPreview(sha) {
		t.Fatalf("converted %d times, preview there: %v", n, s.HasPreview(sha))
	}
}

// TestEnsurePreviewRemembersFailures: an original the tool cannot convert
// does not run the tool for every request, and one without a tool says so.
func TestEnsurePreviewRemembersFailures(t *testing.T) {
	s, _ := newTestStore(t)
	var runs atomic.Int32
	c := fakeConverter("fail")
	args := c.attempts
	c.attempts = func(ctx context.Context, src, out, work string) ([][]string, error) {
		runs.Add(1)
		return args(ctx, src, out, work)
	}
	s.SetConverters([]Converter{c})
	sha := pooled(t, s, heicHead(2))
	for range 3 {
		if err := s.EnsurePreview(t.Context(), sha); !errors.Is(err, ErrConvert) {
			t.Fatalf("err %v", err)
		}
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("the tool ran %d times for one broken original", n)
	}
	// After a while it is tried again (the tool may have been replaced).
	s.ensure.failed[sha] = ensureFailure{errors.New("old"), time.Now().Add(-2 * ensureRetry)}
	s.SetConverters([]Converter{fakeConverter("jpeg")})
	if err := s.EnsurePreview(t.Context(), sha); err != nil || !s.HasPreview(sha) {
		t.Fatalf("not tried again: %v", err)
	}
	if len(s.ensure.failed) != 0 {
		t.Fatal("a preview that was made is still remembered as failed")
	}

	s.SetConverters(nil)
	other := pooled(t, s, heicHead(3))
	if err := s.EnsurePreview(t.Context(), other); !errors.Is(err, ErrNoConverter) {
		t.Fatalf("without a tool: %v", err)
	}
	// A canceled request is not the original's failure.
	s.SetConverters([]Converter{fakeConverter("sleep")})
	third := pooled(t, s, heicHead(4))
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := s.EnsurePreview(ctx, third); err == nil {
		t.Fatal("no error from a canceled conversion")
	}
	s.SetConverters([]Converter{fakeConverter("jpeg")})
	if err := s.EnsurePreview(t.Context(), third); err != nil {
		t.Fatalf("a canceled request was remembered as a failure: %v", err)
	}
}

// TestThumbWithoutStandardPreview: the thumbnail of a restored library
// serves while its standard preview is missing, and is made again once the
// new standard preview is there (it may be made differently by then).
func TestThumbWithoutStandardPreview(t *testing.T) {
	s, _ := newTestStore(t)
	sha := pooled(t, s, ensureJPEG(t, 3000, 2000, 5))
	if err := s.MakePreview(sha); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Thumb(sha); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.PreviewPath(sha)); err != nil {
		t.Fatal(err)
	}
	if !s.HasThumb(sha) {
		t.Fatal("the thumbnail does not serve without the standard preview")
	}
	if p, err := s.Thumb(sha); err != nil || p != s.ThumbPath(sha) {
		t.Fatalf("Thumb without the standard preview: %q %v", p, err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(s.ThumbPath(sha), old, old); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsurePreview(t.Context(), sha); err != nil {
		t.Fatal(err)
	}
	if s.HasThumb(sha) {
		t.Fatal("a thumbnail older than the new standard preview counts as fresh")
	}
	if _, err := s.Thumb(sha); err != nil || !s.HasThumb(sha) {
		t.Fatalf("not made again: %v", err)
	}
}

func TestPreviewRebuildMarker(t *testing.T) {
	s, _ := newTestStore(t)
	if s.PreviewRebuildDue() {
		t.Fatal("due without a restore")
	}
	if err := s.PreviewRebuildDone(); err != nil {
		t.Fatalf("done without a marker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.root, ".system", PreviewRebuildMarker), []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !s.PreviewRebuildDue() {
		t.Fatal("the marker of a restore is not seen")
	}
	if err := s.PreviewRebuildDone(); err != nil || s.PreviewRebuildDue() {
		t.Fatalf("still due: %v", err)
	}
}
