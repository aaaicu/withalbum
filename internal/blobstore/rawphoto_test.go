package blobstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/aaaicu/withalbum/internal/blobstore/rawtest"
	"github.com/aaaicu/withalbum/internal/capturetime"
)

func stageRaw(t *testing.T, s *Store, b []byte) *StagedFile {
	t.Helper()
	f, err := s.Stage(bytes.NewReader(b), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Promote(f, f.SHA256); err != nil {
		t.Fatal(err)
	}
	return f
}

func readJPEG(t *testing.T, path string) image.Image {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestRAWPreview (M134): a DNG is known as a photo and its preview is the
// JPEG the phone put into it, upright, without any tool.
func TestRAWPreview(t *testing.T) {
	jpg := rawtest.JPEG(2400, 1800)
	mask := rawtest.JPEG(3000, 2250) // larger than the picture, not the picture
	for name, c := range map[string]struct {
		p    rawtest.Photo
		mime string
		w, h int
	}{
		"iphone": {rawtest.Photo{Big: true, Width: 4032, Height: 3024, Orientation: 6, Preview: jpg, PreviewW: 2400, PreviewH: 1800,
			PreviewInFirst: true, Mask: mask, Make: "Apple"}, MIMEDNG, 1536, 2048},
		"galaxy": {rawtest.Photo{Width: 8160, Height: 6120, Orientation: 1, Preview: jpg, PreviewW: 2400, PreviewH: 1800, Make: "samsung"}, MIMEDNG, 2048, 1536},
		"directory far into the file": {rawtest.Photo{Width: 4000, Height: 3000, Preview: jpg, PreviewW: 2400, PreviewH: 1800, Pad: 100_000},
			MIMEDNG, 2048, 1536},
		"nikon": {rawtest.Photo{Big: true, Width: 6000, Height: 4500, Preview: jpg, PreviewW: 2400, PreviewH: 1800, NotDNG: true, Make: "NIKON CORPORATION"},
			mimeNEF, 2048, 1536},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newTestStore(t)
			f := stageRaw(t, s, c.p.Bytes())
			if f.MimeType != c.mime || s.PreviewMode(f.MimeType) != PreviewExternal {
				t.Fatalf("type %q, mode %q", f.MimeType, s.PreviewMode(f.MimeType))
			}
			if err := s.MakeConvertedPreview(t.Context(), f.SHA256, f.MimeType); err != nil {
				t.Fatal(err)
			}
			img := readJPEG(t, s.PreviewPath(f.SHA256))
			if b := img.Bounds(); b.Dx() != c.w || b.Dy() != c.h {
				t.Fatalf("preview %v, want %dx%d", b, c.w, c.h)
			}
			if !isRed(img.At(20, 20)) || isRed(img.At(c.w-20, c.h-20)) {
				t.Fatal("the picture is turned the wrong way")
			}
			if p, err := s.LargePreview(t.Context(), f.SHA256, f.MimeType); err != nil {
				t.Fatal(err)
			} else if b := readJPEG(t, p).Bounds(); max(b.Dx(), b.Dy()) != 2400 {
				t.Fatalf("large preview %v", b)
			}
			// Lost previews (a restore) are made again the same way.
			if err := os.Remove(s.PreviewPath(f.SHA256)); err != nil {
				t.Fatal(err)
			}
			if err := s.EnsurePreview(t.Context(), f.SHA256); err != nil {
				t.Fatal(err)
			}
			// The size shown is the photo's, not the preview's.
			g, err := os.Open(s.PoolPath(f.SHA256))
			if err != nil {
				t.Fatal(err)
			}
			defer g.Close()
			fi, _ := g.Stat()
			m, _ := capturetime.ExtractMediaInfo(g, fi.Size())
			if max(m.Width, m.Height) != c.p.Width || min(m.Width, m.Height) != c.p.Height {
				t.Fatalf("size %dx%d, want %dx%d", m.Width, m.Height, c.p.Width, c.p.Height)
			}
		})
	}
}

// TestRAWPreviewWithTool: a RAW with a small JPEG only is given to the
// tool; its picture is turned by the orientation the tool leaves in EXIF.
// When the tool fails the small JPEG serves.
func TestRAWPreviewWithTool(t *testing.T) {
	small := rawtest.Photo{Width: 4000, Height: 3000, Orientation: 6, Preview: rawtest.JPEG(640, 480), PreviewW: 640, PreviewH: 480}
	none := rawtest.Photo{Width: 4000, Height: 3000, Orientation: 6}
	dir := t.TempDir()
	toolOut := filepath.Join(dir, "developed.jpg")
	if err := os.WriteFile(toolOut, jpegWithOrientation(t, 2000, 1500, 6), 0o600); err != nil {
		t.Fatal(err)
	}
	tool := func(ok bool) Converter {
		script := "#!/bin/sh\nexit 1\n"
		if ok {
			script = "#!/bin/sh\ncp '" + toolOut + "' \"$2\"\n"
		}
		p := filepath.Join(dir, fmt.Sprint("tool-", ok))
		if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		return Converter{Name: "fake", Path: p, Types: tiffTypes,
			attempts: func(_ context.Context, src, out, _ string) ([][]string, error) { return [][]string{{src, out}}, nil }}
	}
	for name, c := range map[string]struct {
		p     rawtest.Photo
		tools []Converter
		w, h  int
		err   error
	}{
		"small, no tool":      {small, nil, 480, 640, nil},
		"small, tool":         {small, []Converter{tool(true)}, 1500, 2000, nil},
		"small, tool fails":   {small, []Converter{tool(false)}, 480, 640, nil},
		"nothing, tool":       {none, []Converter{tool(true)}, 1500, 2000, nil},
		"nothing, tool fails": {none, []Converter{tool(false)}, 0, 0, ErrConvert},
		"nothing, no tool":    {none, nil, 0, 0, ErrNoConverter},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newTestStore(t)
			s.SetConverters(c.tools)
			f := stageRaw(t, s, c.p.Bytes())
			err := s.MakeConvertedPreview(t.Context(), f.SHA256, f.MimeType)
			if !errors.Is(err, c.err) || (c.err == nil && err != nil) {
				t.Fatalf("%v, want %v", err, c.err)
			}
			if c.err != nil {
				return
			}
			img := readJPEG(t, s.PreviewPath(f.SHA256))
			if b := img.Bounds(); b.Dx() != c.w || b.Dy() != c.h || !isRed(img.At(20, 20)) || isRed(img.At(20, c.h-20)) {
				t.Fatalf("preview %v, want %dx%d with red on top", b, c.w, c.h)
			}
		})
	}
}

// TestSniffTIFF: other TIFF files stay TIFF, and broken ones do no harm.
func TestSniffTIFF(t *testing.T) {
	s, _ := newTestStore(t)
	for name, c := range map[string]struct {
		b    []byte
		mime string
	}{
		"plain":       {rawtest.Photo{Width: 100, Height: 100, NotDNG: true}.Bytes(), mimeTIFF},
		"header only": {[]byte("II*\x00\xff\xff\xff\xff"), mimeTIFF},
		"loop":        {[]byte("II*\x00\x08\x00\x00\x00\x01\x00\x4a\x01\x04\x00\x01\x00\x00\x00\x08\x00\x00\x00\x08\x00\x00\x00"), mimeTIFF},
		"text":        {[]byte("II* is not a photo"), "text/plain; charset=utf-8"},
	} {
		f := stageRaw(t, s, c.b)
		if f.MimeType != c.mime {
			t.Errorf("%s: %q, want %q", name, f.MimeType, c.mime)
		}
		if err := s.MakeConvertedPreview(t.Context(), f.SHA256, mimeTIFF); !errors.Is(err, ErrNoConverter) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzEmbeddedJPEG(f *testing.F) {
	j := rawtest.JPEG(200, 160)
	f.Add(rawtest.Photo{Big: true, Width: 4, Height: 3, Preview: j, PreviewW: 200, PreviewH: 160, PreviewInFirst: true, Mask: j, Make: "Apple"}.Bytes())
	f.Add(rawtest.Photo{Width: 4, Height: 3, Preview: j, PreviewW: 200, PreviewH: 160, NotDNG: true, Make: "SONY "}.Bytes())
	f.Fuzz(func(t *testing.T, b []byte) {
		r := bytes.NewReader(b)
		refineTIFF(r, int64(len(b)))
		sec, cfg, o, err := embeddedJPEG(r, int64(len(b)))
		if err != nil {
			return
		}
		if o < 1 || o > 8 || sec.Size() > int64(len(b)) || !decodablePixels(cfg, "jpeg") {
			t.Fatalf("orientation %d, %d bytes, %dx%d", o, sec.Size(), cfg.Width, cfg.Height)
		}
		if cfg.Width*cfg.Height < 1<<20 {
			_, _ = jpeg.Decode(sec)
		}
	})
}
