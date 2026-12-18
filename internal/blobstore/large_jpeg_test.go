package blobstore

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// TestMakePreviewLargeJPEG: a JPEG above the old 40 MP limit (a 50 MP
// phone photo) gets its preview (2026-12-16: 368 of 375 failed previews
// on a 25,000-photo library were 50-108 MP JPEGs).
func TestMakePreviewLargeJPEG(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a 50 MP JPEG")
	}
	const w, h = 8200, 6150 // 50.4 MP
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Y[y*img.YStride+x] = uint8(x * 255 / w)
		}
	}
	for i := range img.Cb {
		img.Cb[i], img.Cr[i] = 128, 128
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "big.jpg")
	f, err := os.Create(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 60}); err != nil {
		t.Fatal(err)
	}
	f.Close()
	dst := filepath.Join(dir, "p", "preview.jpg")
	if err := MakeJPEGPreview(src, dst); err != nil {
		t.Fatalf("50 MP JPEG: %v", err)
	}
	pf, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer pf.Close()
	out, err := jpeg.Decode(pf)
	if err != nil {
		t.Fatal(err)
	}
	if b := out.Bounds(); b.Dx() != PreviewMaxSide || b.Dy() != h*PreviewMaxSide/w {
		t.Fatalf("preview %v", b)
	}
	// The left-to-right ramp survives scaling.
	l, _, _, _ := out.At(10, 500).RGBA()
	r, _, _, _ := out.At(PreviewMaxSide-10, 500).RGBA()
	if l>>8 > 20 || r>>8 < 235 {
		t.Fatalf("ramp %d..%d", l>>8, r>>8)
	}
}

// TestDecodablePixels: JPEGs up to 120 MP, other built-in types up to 40 MP
// (a 16-bit PNG is 8 bytes a pixel), checked from the header before any
// decode.
func TestDecodablePixels(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		name string
		body []byte
		ok   bool
	}{
		{"png 41MP", pngHeader(6500, 6308), false},
		{"jpeg 121MP", jpegHeader(11000, 11000), false},
	} {
		src := filepath.Join(dir, c.name)
		if err := os.WriteFile(src, c.body, 0600); err != nil {
			t.Fatal(err)
		}
		err := MakeJPEGPreview(src, filepath.Join(dir, c.name+".out"))
		if err == nil || err.Error() != "unsupported dimensions" {
			t.Fatalf("%s: %v, want unsupported dimensions", c.name, err)
		}
	}
	for _, c := range []struct {
		cfg    image.Config
		format string
		ok     bool
	}{
		{image.Config{Width: 12000, Height: 9000}, "jpeg", true}, // 108 MP
		{image.Config{Width: 11000, Height: 11000}, "jpeg", false},
		{image.Config{Width: 6500, Height: 6000}, "png", true},
		{image.Config{Width: 6500, Height: 6308}, "png", false},
		{image.Config{Width: 6500, Height: 6308}, "gif", false},
	} {
		if got := decodablePixels(c.cfg, c.format); got != c.ok {
			t.Fatalf("%s %dx%d: %v", c.format, c.cfg.Width, c.cfg.Height, got)
		}
	}
}

// TestScaleImageMatchesFullCopy: scaling row by row gives the same pixels
// as laying the whole picture on white first (the old way), for opaque
// JPEG-like and transparent pictures.
func TestScaleImageMatchesFullCopy(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 301, 199), image.YCbCrSubsampleRatio420)
	for i := range ycc.Y {
		ycc.Y[i] = uint8(i * 7)
	}
	for i := range ycc.Cb {
		ycc.Cb[i], ycc.Cr[i] = uint8(i*3), uint8(255-i*5)
	}
	nrgba := image.NewNRGBA(image.Rect(5, 7, 306, 206)) // offset bounds
	for i := range nrgba.Pix {
		nrgba.Pix[i] = uint8(i * 13)
	}
	gray := image.NewGray(image.Rect(0, 0, 301, 199))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i)
	}
	for _, img := range []image.Image{ycc, nrgba, gray} {
		b := img.Bounds()
		full := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(full, full.Rect, image.White, image.Point{}, draw.Src)
		draw.Draw(full, full.Rect, img, b.Min, draw.Over)
		for _, size := range [][2]int{{100, 66}, {301, 199}} {
			want := boxScale(full, size[0], size[1])
			got := scaleImage(img, size[0], size[1])
			if !bytes.Equal(want.Pix, got.Pix) {
				t.Fatalf("%T to %v: pixels differ", img, size)
			}
		}
	}
	_ = color.White
}

// pngHeader is a PNG holding only its IHDR (enough for DecodeConfig).
func pngHeader(w, h uint32) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8-bit RGBA
	chunk := append([]byte("IHDR"), ihdr...)
	_ = binary.Write(&b, binary.BigEndian, uint32(len(ihdr)))
	b.Write(chunk)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

// jpegHeader is a small real JPEG whose SOF says w x h (enough for
// DecodeConfig; decoding it would fail).
func jpegHeader(w, h uint16) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		panic(err)
	}
	out := b.Bytes()
	i := bytes.Index(out, []byte{0xFF, 0xC0})
	binary.BigEndian.PutUint16(out[i+5:], h)
	binary.BigEndian.PutUint16(out[i+7:], w)
	return out
}
