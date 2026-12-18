package blobstore

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif" // register GIF for image.Decode
	"image/jpeg"
	_ "image/png" // register PNG for image.Decode
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/aaaicu/withalbum/internal/capturetime"
	"github.com/aaaicu/withalbum/internal/storage"
)

// previewSlots bounds concurrent preview decodes. A decoded image of the
// largest accepted size (40 megapixels) can take a few hundred MiB (16-bit
// PNG), so parallel uploads must not each decode one at the same time.
var previewSlots = make(chan struct{}, 1)

// PreviewMaxSide is the longest side of a preview in pixels. 2048 keeps a
// photo sharp full-screen on current phones (a 1179x2556 iPhone screen, a
// 2176x1812 Fold inner screen); the original is one tap away for zooming.
const PreviewMaxSide = 2048

// previewQuality is the JPEG quality of previews (and of the converter
// output they are made from).
const previewQuality = 86

// MakePreview writes the JPEG preview for the pooled original with the given
// hash. It returns an error for files that are not decodable images. A
// panic in an image decoder is returned as an error too: a preview is
// derived data and must never take the upload of the original down with it.
// Previews are made one at a time (previewSlots).
func (s *Store) MakePreview(sha string) (err error) {
	previewSlots <- struct{}{}
	defer func() { <-previewSlots }()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("preview: decoder panic: %v", r)
		}
	}()
	return MakeJPEGPreview(s.PoolPath(sha), s.PreviewPath(sha))
}

// previewTempPrefix is the name prefix of preview temp files.
const previewTempPrefix = "preview-"

// MakeJPEGPreview decodes a JPEG/PNG/GIF image at src and writes a JPEG whose
// longer side is at most PreviewMaxSide to dst (temp file, fsync, rename, directory
// fsync).
func MakeJPEGPreview(src, dst string) error {
	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()
	cfg, format, err := image.DecodeConfig(file)
	if err != nil {
		return err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || !decodablePixels(cfg, format) {
		return errors.New("unsupported dimensions")
	}
	if _, err := file.Seek(0, 0); err != nil {
		return err
	}
	original, _, err := image.Decode(file)
	if err != nil {
		return err
	}
	return writeJPEGOriented(original, dst, PreviewMaxSide, previewQuality, exifOrientation(file))
}

// maxDecodePixels bounds the canvas of a PNG or GIF the built-in decoders
// take: a 16-bit RGBA PNG is 8 bytes a pixel once decoded.
const maxDecodePixels = 40_000_000

// maxJPEGPixels bounds the canvas of a JPEG the built-in decoder takes. A
// decoded JPEG is 1.5 (4:2:0, phones) to 4 (CMYK) bytes a pixel, and the
// preview is scaled from it row by row (no full-size copy), so 120 MP
// stays under about 480 MiB. 50-108 MP phone photos (Galaxy 108 MP, 48 MP
// iPhone ProRAW JPEG exports, panoramas) were refused by the 40 MP limit
// and their preview stayed "failed" (2026-12-16: 368 of 375 failed
// previews on a 25,000-photo library).
const maxJPEGPixels = 120_000_000

// decodablePixels reports whether an image of cfg's size in format may be
// decoded by the built-in decoders.
func decodablePixels(cfg image.Config, format string) bool {
	limit := int64(maxDecodePixels)
	if format == "jpeg" {
		limit = maxJPEGPixels
	}
	return int64(cfg.Width)*int64(cfg.Height) <= limit
}

// exifOrientation is the EXIF Orientation of the image file f (1 when
// none or unknown). Go's decoders ignore it: a phone that stores a
// portrait photo sideways with Orientation 6 (Galaxy) gave a sideways
// preview while the asset's width and height were upright (2026-12-08).
func exifOrientation(f *os.File) int {
	fi, err := f.Stat()
	if err != nil {
		return 1
	}
	m, err := capturetime.ExtractMediaInfo(f, fi.Size())
	if err != nil || m.Orientation < 1 || m.Orientation > 8 {
		return 1
	}
	return m.Orientation
}

// writeJPEGPreview scales img so that its longer side is at most
// PreviewMaxSide, averaging the source pixels each preview pixel covers (a
// box filter: no jagged edges or moire as nearest-neighbor sampling had),
// and writes it as a JPEG to dst (temp file, fsync, rename, directory
// fsync). Transparent pixels are laid on white.
func writeJPEGPreview(original image.Image, dst string) error {
	return writeJPEG(original, dst, PreviewMaxSide, previewQuality)
}

// writeJPEG is writeJPEGPreview for any longest side and quality.
func writeJPEG(original image.Image, dst string, maxSide, quality int) error {
	return writeJPEGOriented(original, dst, maxSide, quality, 1)
}

// writeJPEGOriented is writeJPEG that also turns the (scaled) picture by
// the EXIF orientation o.
func writeJPEGOriented(original image.Image, dst string, maxSide, quality, o int) error {
	bounds := original.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return errors.New("empty image")
	}
	newW, newH := fitSize(w, h, maxSide)
	small := orient(scaleImage(original, newW, newH), o)
	if err := storage.MkdirIn(filepath.Dir(dst)); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(dst), previewTempPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	if err := jpeg.Encode(out, small, &jpeg.Options{Quality: quality}); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(out.Name(), dst); err != nil {
		return err
	}
	// preview_ready is committed after this; make the file's entry durable first.
	return storage.SyncDir(filepath.Dir(dst))
}

// previewSize is the preview size of a w x h image (aspect kept, longer side
// at most PreviewMaxSide, never enlarged).
func previewSize(w, h int) (int, int) { return fitSize(w, h, PreviewMaxSide) }

// fitSize keeps the aspect with the longer side at most maxSide, never
// enlarging.
func fitSize(w, h, maxSide int) (int, int) {
	switch {
	case w >= h && w > maxSide:
		return maxSide, max(1, h*maxSide/w)
	case h > w && h > maxSide:
		return max(1, w*maxSide/h), maxSide
	}
	return w, h
}

// boxScale shrinks src to newW x newH: each output pixel is the mean of the
// source block it covers. Same size returns src.
func boxScale(src *image.RGBA, newW, newH int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if newW == w && newH == h {
		return src
	}
	return boxScaleRows(w, h, newW, newH, func(sy int) []uint8 {
		return src.Pix[sy*src.Stride : sy*src.Stride+w*4]
	})
}

// scaleImage is boxScale of original laid on white, reading original one
// row at a time: no full-size RGBA copy (4 bytes a pixel — 432 MiB for a
// 108 MP photo) besides the decoded image itself.
func scaleImage(original image.Image, newW, newH int) *image.RGBA {
	b := original.Bounds()
	w, h := b.Dx(), b.Dy()
	line := image.NewRGBA(image.Rect(0, 0, w, 1))
	row := func(sy int) []uint8 {
		draw.Draw(line, line.Rect, image.White, image.Point{}, draw.Src)
		draw.Draw(line, line.Rect, original, image.Pt(b.Min.X, b.Min.Y+sy), draw.Over)
		return line.Pix[:w*4]
	}
	if newW == w && newH == h {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			copy(dst.Pix[y*dst.Stride:], row(y))
		}
		return dst
	}
	return boxScaleRows(w, h, newW, newH, row)
}

// boxScaleRows box-scales a w x h picture whose RGBA row sy row(sy)
// returns (valid until the next call) to newW x newH. Each source row is
// asked for once, in order.
func boxScaleRows(w, h, newW, newH int, row func(sy int) []uint8) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	// Column spans, computed once.
	x0 := make([]int, newW+1)
	for x := range x0 {
		x0[x] = x * w / newW
	}
	sums := make([]uint64, newW*4)
	for y := 0; y < newH; y++ {
		ya, yb := y*h/newH, (y+1)*h/newH
		if yb <= ya {
			yb = ya + 1
		}
		clear(sums)
		for sy := ya; sy < yb; sy++ {
			row := row(sy)
			for x := 0; x < newW; x++ {
				xa, xb := x0[x], max(x0[x+1], x0[x]+1)
				var r, g, b, a uint64
				for i := xa * 4; i < xb*4; i += 4 {
					r += uint64(row[i])
					g += uint64(row[i+1])
					b += uint64(row[i+2])
					a += uint64(row[i+3])
				}
				sums[x*4] += r
				sums[x*4+1] += g
				sums[x*4+2] += b
				sums[x*4+3] += a
			}
		}
		out := dst.Pix[y*dst.Stride:]
		for x := 0; x < newW; x++ {
			n := uint64((max(x0[x+1], x0[x]+1) - x0[x]) * (yb - ya))
			for c := 0; c < 4; c++ {
				out[x*4+c] = uint8((sums[x*4+c] + n/2) / n)
			}
		}
	}
	return dst
}

// orient turns or mirrors img as EXIF Orientation o says (2..8); 1 and
// anything else return img.
func orient(img *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return img
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			si := sy*img.Stride + sx*4
			di := y*out.Stride + x*4
			copy(out.Pix[di:di+4], img.Pix[si:si+4])
		}
	}
	return out
}

// previewOrientationMarker records that FixPreviewOrientation has run.
const previewOrientationMarker = ".system/preview-orientation-1"

// FixPreviewOrientation (2026-12-08) makes again, once, the preview of
// every JPEG original that carries an EXIF Orientation other than 1:
// previews made before were not turned by it (a Galaxy portrait photo had
// a sideways preview). It reads only the headers of the others, and drops
// the large previews made before (they were not turned either). Returns
// how many it made again.
func (s *Store) FixPreviewOrientation(ctx context.Context) (int, error) {
	marker := filepath.Join(s.root, filepath.FromSlash(previewOrientationMarker))
	if _, err := os.Stat(marker); err == nil {
		return 0, nil
	}
	if err := s.vol.Check(); err != nil {
		return 0, err
	}
	_ = os.RemoveAll(filepath.Join(s.root, filepath.FromSlash(oldLargePreviewDir)))
	root := filepath.Join(s.root, ".system", "previews")
	tops, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	fixed := 0
	for _, top := range tops {
		if !top.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, top.Name()))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return fixed, err
			}
			sha, ok := strings.CutSuffix(e.Name(), ".jpg")
			if !ok || len(sha) != 64 {
				continue
			}
			if _, err := prefixOf(sha); err != nil {
				continue
			}
			if !turnedJPEG(s.PoolPath(sha)) {
				continue
			}
			if err := s.MakePreview(sha); err != nil {
				log.Printf("previews: orientation of %s: %v", sha[:12], err)
				continue
			}
			fixed++
		}
	}
	if err := os.WriteFile(marker, []byte("1\n"), 0o600); err != nil {
		return fixed, err
	}
	return fixed, nil
}

// turnedJPEG reports whether the file is a JPEG with an EXIF Orientation
// other than 1.
func turnedJPEG(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [2]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || head[0] != 0xFF || head[1] != 0xD8 {
		return false
	}
	return exifOrientation(f) != 1
}

// videoPreviewColorsMarker records that FixVideoPreviewColors has run.
const videoPreviewColorsMarker = ".system/preview-video-hdr-1"

// FixVideoPreviewColors (2026-12-13) makes again, once, the preview of
// every video original, when this server's video converter tone maps HDR
// (Converter.ToneMap): previews made before took the HDR frame as it was
// and looked washed out. The small previews follow (they are remade when
// older than the standard preview); videos have no large preview. Without
// a tone-mapping converter it does nothing and leaves no marker, so a
// later ffmpeg with zscale still fixes them. Returns how many it made.
func (s *Store) FixVideoPreviewColors(ctx context.Context) (int, error) {
	toneMaps := false
	for _, c := range s.converters {
		if c.ToneMap && typeMatches(c.Types, "video/mp4") {
			toneMaps = true
		}
	}
	if !toneMaps {
		return 0, nil
	}
	marker := filepath.Join(s.root, filepath.FromSlash(videoPreviewColorsMarker))
	if _, err := os.Stat(marker); err == nil {
		return 0, nil
	}
	if err := s.vol.Check(); err != nil {
		return 0, err
	}
	root := filepath.Join(s.root, ".system", "previews")
	tops, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	fixed := 0
	for _, top := range tops {
		if !top.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, top.Name()))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return fixed, err
			}
			sha, ok := strings.CutSuffix(e.Name(), ".jpg")
			if !ok || len(sha) != 64 {
				continue
			}
			if _, err := prefixOf(sha); err != nil {
				continue
			}
			if !looksLikeVideo(s.PoolPath(sha)) {
				continue
			}
			if err := s.MakeConvertedPreview(ctx, sha, "video/mp4"); err != nil {
				if ctx.Err() != nil {
					return fixed, ctx.Err()
				}
				log.Printf("previews: video colours of %s: %v", sha[:12], err)
				continue
			}
			fixed++
		}
	}
	if err := os.WriteFile(marker, []byte("1\n"), 0o600); err != nil {
		return fixed, err
	}
	return fixed, nil
}

// looksLikeVideo reports whether the file starts like a QuickTime/MP4,
// Matroska/WebM or AVI container (the video types previews are made for).
func looksLikeVideo(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [12]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return false
	}
	switch string(head[4:8]) {
	case "ftyp", "moov", "mdat", "wide", "free", "skip":
		return true
	}
	if head[0] == 0x1A && head[1] == 0x45 && head[2] == 0xDF && head[3] == 0xA3 {
		return true
	}
	return string(head[0:4]) == "RIFF" && string(head[8:12]) == "AVI "
}

// heifShapeMarker records that FixHEIFPreviewShapes has run.
const heifShapeMarker = ".system/preview-heif-shape-1"

// FixHEIFPreviewShapes (2026-12-14) makes again, once, the preview of
// every HEIF original whose preview does not have the original's shape:
// some iPhone HEIC previews were a single 512x512 grid tile (a corner of
// the photo). Their small and large previews are dropped (made again on
// request). Without a HEIF converter it does nothing and leaves no marker.
// Returns how many it made.
func (s *Store) FixHEIFPreviewShapes(ctx context.Context) (int, error) {
	can := false
	for _, c := range s.converters {
		if typeMatches(c.Types, "image/heic") {
			can = true
		}
	}
	if !can {
		return 0, nil
	}
	marker := filepath.Join(s.root, filepath.FromSlash(heifShapeMarker))
	if _, err := os.Stat(marker); err == nil {
		return 0, nil
	}
	if err := s.vol.Check(); err != nil {
		return 0, err
	}
	root := filepath.Join(s.root, ".system", "previews")
	tops, err := os.ReadDir(root)
	if err != nil {
		return 0, err
	}
	fixed := 0
	for _, top := range tops {
		if !top.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, top.Name()))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if err := ctx.Err(); err != nil {
				return fixed, err
			}
			sha, ok := strings.CutSuffix(e.Name(), ".jpg")
			if !ok || len(sha) != 64 {
				continue
			}
			if _, err := prefixOf(sha); err != nil {
				continue
			}
			src := s.PoolPath(sha)
			if !looksLikeHEIF(src) {
				continue
			}
			w, h, err := heifSize(src)
			if err != nil {
				continue
			}
			pw, ph, err := jpegSize(s.PreviewPath(sha))
			if err == nil && sameShape(pw, ph, w, h) {
				continue
			}
			if err := s.MakeConvertedPreview(ctx, sha, "image/heic"); err != nil {
				if ctx.Err() != nil {
					return fixed, ctx.Err()
				}
				log.Printf("previews: HEIF preview shape of %s: %v", sha[:12], err)
				continue
			}
			_ = os.Remove(s.SmallPreviewPath(sha))
			_ = os.Remove(s.LargePreviewPath(sha))
			fixed++
		}
	}
	if err := os.WriteFile(marker, []byte("1\n"), 0o600); err != nil {
		return fixed, err
	}
	return fixed, nil
}

// jpegSize is the size of the JPEG at path (header only).
func jpegSize(path string) (int, int, error) {
	f, err := os.Open(path) // #nosec G304 -- a preview under the storage root
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, err := jpeg.DecodeConfig(f)
	if err != nil {
		return 0, 0, err
	}
	return cfg.Width, cfg.Height, nil
}

// looksLikeHEIF reports whether the file starts like a HEIF/AVIF still
// (an ISO BMFF "ftyp" box with an image brand).
func looksLikeHEIF(path string) bool {
	f, err := os.Open(path) // #nosec G304 -- a pooled original
	if err != nil {
		return false
	}
	defer f.Close()
	var head [12]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || string(head[4:8]) != "ftyp" {
		return false
	}
	switch string(head[8:12]) {
	case "heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "msf1", "avif", "avis":
		return true
	}
	return false
}
