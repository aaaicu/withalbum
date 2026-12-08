package blobstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"
)

// turnedJPEG builds a w×h JPEG, left half red and right half blue, with an
// EXIF Orientation o (as a Galaxy stores a portrait photo sideways).
func jpegWithOrientation(t *testing.T, w, h, o int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{0, 0, 255, 255}
			if x < w/2 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	// APP1 Exif: little-endian TIFF, IFD0 with one SHORT Orientation entry.
	var tiff bytes.Buffer
	tiff.WriteString("II*\x00")
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(8))
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(1))
	_ = binary.Write(&tiff, binary.LittleEndian, []uint16{0x0112, 3})
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(1))
	_ = binary.Write(&tiff, binary.LittleEndian, []uint16{uint16(o), 0})
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(0))
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	b := buf.Bytes()
	out := append([]byte{}, b[:2]...)
	out = append(out, seg...)
	out = append(out, payload...)
	return append(out, b[2:]...)
}

func isRed(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r > 0xA000 && g < 0x6000 && b < 0x6000
}

// TestPreviewFollowsEXIFOrientation (2026-12-08): a JPEG stored sideways
// with Orientation 6 gets an upright preview (its width and height swap,
// the stored left side is on top), as its asset width/height say.
func TestPreviewFollowsEXIFOrientation(t *testing.T) {
	s, _ := newTestStore(t)
	sha := pooled(t, s, jpegWithOrientation(t, 80, 40, 6))
	if err := s.MakePreview(sha); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(s.PreviewPath(sha))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 40 || b.Dy() != 80 {
		t.Fatalf("preview %v, want 40x80", b)
	}
	if !isRed(img.At(20, 5)) || isRed(img.At(20, 75)) {
		t.Fatal("the stored left side (red) is not on top")
	}
}

// TestOrientAllEight: each EXIF orientation moves the stored top-left
// pixel where it belongs.
func TestOrientAllEight(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	src.Set(0, 0, color.RGBA{255, 0, 0, 255})
	want := map[int]image.Point{1: {0, 0}, 2: {2, 0}, 3: {2, 1}, 4: {0, 1}, 5: {0, 0}, 6: {1, 0}, 7: {1, 2}, 8: {0, 2}}
	for o, p := range want {
		out := orient(src, o)
		if !isRed(out.At(p.X, p.Y)) {
			t.Errorf("orientation %d: top-left not at %v (size %v)", o, p, out.Rect)
		}
		if (o >= 5) != (out.Rect.Dx() == 2) {
			t.Errorf("orientation %d: size %v", o, out.Rect)
		}
	}
}

// TestFixPreviewOrientation: previews made before are made again once for
// turned JPEGs only.
func TestFixPreviewOrientation(t *testing.T) {
	s, _ := newTestStore(t)
	turned := pooled(t, s, jpegWithOrientation(t, 80, 40, 6))
	plain := pooled(t, s, jpegWithOrientation(t, 80, 40, 1))
	for _, sha := range []string{turned, plain} {
		// As an older server wrote it: not turned.
		img := image.NewRGBA(image.Rect(0, 0, 80, 40))
		if err := writeJPEG(img, s.PreviewPath(sha), PreviewMaxSide, previewQuality); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.FixPreviewOrientation(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("fixed %d %v", n, err)
	}
	f, _ := os.Open(s.PreviewPath(turned))
	cfg, err := jpeg.DecodeConfig(f)
	f.Close()
	if err != nil || cfg.Width != 40 || cfg.Height != 80 {
		t.Fatalf("turned preview %+v %v", cfg, err)
	}
	if n, err := s.FixPreviewOrientation(context.Background()); n != 0 || err != nil {
		t.Fatalf("second run %d %v", n, err)
	}
}
