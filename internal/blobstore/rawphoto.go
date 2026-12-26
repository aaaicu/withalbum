package blobstore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"log"
	"os"
	"strings"
)

// RAW photos (M134, 2026-12-26). A DNG (iPhone ProRAW, Galaxy Expert RAW)
// and most camera RAW files are TIFF files, which http.DetectContentType
// does not know: they were stored as application/octet-stream, without a
// preview, and the apps showed an empty tile for a 70 MB photo.
//
// The preview is the JPEG the camera put into the file for that purpose
// (full size in a ProRAW or Expert RAW), so it looks as the phone showed
// it and needs no tool that develops RAW. A file without one, or with a
// small one only, is given to sips where there is one (macOS).
//
// Originals are untrusted input: directories, entries and bytes looked at
// are bounded, every offset is checked against the file size, and the
// JPEG goes through the same limits as an uploaded one.

const (
	mimeTIFF = "image/tiff"
	// MIMEDNG is the media type of a DNG (Android's own name for it, so a
	// gallery takes the file as a photo).
	MIMEDNG = "image/x-adobe-dng"
	mimeCR2 = "image/x-canon-cr2"
	mimeNEF = "image/x-nikon-nef"
	mimeARW = "image/x-sony-arw"
)

// tiffTypes are the types refineTIFF tells apart.
var tiffTypes = []string{mimeTIFF, MIMEDNG, mimeCR2, mimeNEF, mimeARW}

const (
	maxTIFFDirs    = 32   // directories looked at in one file
	maxTIFFEntries = 1024 // entries of one directory
	maxTIFFValues  = 16   // values of one entry (SubIFDs)
	// goodEmbeddedSide: an embedded JPEG at least this long is taken as it
	// is; a smaller one only when no tool makes a better picture.
	goodEmbeddedSide = 1024
	// minEmbeddedSide: less is an icon, not a preview.
	minEmbeddedSide = 160
)

const (
	tagNewSubfileType  = 0x00FE
	tagCompression     = 0x0103
	tagPhotometric     = 0x0106
	tagTIFFMake        = 0x010F
	tagStripOffsets    = 0x0111
	tagTIFFOrientation = 0x0112
	tagStripByteCounts = 0x0117
	tagSubIFDs         = 0x014A
	tagJPEGOffset      = 0x0201
	tagJPEGLength      = 0x0202
	tagDNGVersion      = 0xC612
)

func isTIFFHead(head []byte) bool {
	return bytes.HasPrefix(head, []byte("II*\x00")) || bytes.HasPrefix(head, []byte("MM\x00*"))
}

// tiffDir is one directory: the values of the tags this file reads.
type tiffDir map[uint16][]uint32

func (d tiffDir) one(tag uint16) (uint32, bool) {
	if v := d[tag]; len(v) == 1 {
		return v[0], true
	}
	return 0, false
}

type tiffFile struct {
	r    io.ReaderAt
	size int64
	bo   binary.ByteOrder
	make string // Make of the first directory
}

func (t *tiffFile) read(off, n int64) ([]byte, error) {
	if off < 0 || n < 0 || off > t.size || n > t.size-off {
		return nil, io.ErrUnexpectedEOF
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(io.NewSectionReader(t.r, off, n), b); err != nil {
		return nil, err
	}
	return b, nil
}

// dir reads the directory at off and the offset of the one after it.
func (t *tiffFile) dir(off int64) (tiffDir, int64, error) {
	b, err := t.read(off, 2)
	if err != nil {
		return nil, 0, err
	}
	n := int64(t.bo.Uint16(b))
	if n == 0 || n > maxTIFFEntries {
		return nil, 0, errors.New("tiff: unreasonable directory")
	}
	if b, err = t.read(off+2, n*12); err != nil {
		return nil, 0, err
	}
	d := tiffDir{}
	for i := range n {
		e := b[i*12 : i*12+12]
		tag, typ, count := t.bo.Uint16(e), t.bo.Uint16(e[2:]), int64(t.bo.Uint32(e[4:]))
		switch tag {
		case tagTIFFMake:
			if t.make == "" && typ == 2 && count > 4 && count <= 64 {
				if v, err := t.read(int64(t.bo.Uint32(e[8:])), count); err == nil {
					t.make = strings.ToUpper(string(bytes.TrimRight(v, "\x00 ")))
				}
			}
			continue
		case tagNewSubfileType, tagCompression, tagPhotometric, tagStripOffsets, tagTIFFOrientation,
			tagStripByteCounts, tagSubIFDs, tagJPEGOffset, tagJPEGLength, tagDNGVersion:
		default:
			continue
		}
		var width int64
		switch typ {
		case 1:
			width = 1
		case 3:
			width = 2
		case 4, 13: // LONG, IFD
			width = 4
		default:
			continue
		}
		if count < 1 || count > maxTIFFValues {
			continue // many strips: image data, not a preview
		}
		raw := e[8:12]
		if width*count > 4 {
			if raw, err = t.read(int64(t.bo.Uint32(raw)), width*count); err != nil {
				continue
			}
		}
		v := make([]uint32, count)
		for j := range v {
			switch width {
			case 1:
				v[j] = uint32(raw[j])
			case 2:
				v[j] = uint32(t.bo.Uint16(raw[j*2:]))
			case 4:
				v[j] = t.bo.Uint32(raw[j*4:])
			}
		}
		d[tag] = v
	}
	var next int64
	if b, err := t.read(off+2+n*12, 4); err == nil {
		next = int64(t.bo.Uint32(b))
	}
	return d, next, nil
}

// openTIFF reads the header and the first directory.
func openTIFF(r io.ReaderAt, size int64) (*tiffFile, tiffDir, int64, error) {
	t := &tiffFile{r: r, size: size}
	head, err := t.read(0, 8)
	if err != nil {
		return nil, nil, 0, err
	}
	if !isTIFFHead(head) {
		return nil, nil, 0, errors.New("not a TIFF file")
	}
	t.bo = binary.LittleEndian
	if head[0] == 'M' {
		t.bo = binary.BigEndian
	}
	first, next, err := t.dir(int64(t.bo.Uint32(head[4:])))
	if err != nil {
		return nil, nil, 0, err
	}
	return t, first, next, nil
}

// refineTIFF tells the RAW formats based on TIFF apart. Anything it does
// not know with certainty is image/tiff.
func refineTIFF(r io.ReaderAt, size int64) string {
	t, first, _, err := openTIFF(r, size)
	if err != nil {
		return mimeTIFF
	}
	if _, ok := first[tagDNGVersion]; ok {
		return MIMEDNG
	}
	if b, err := t.read(8, 2); err == nil && string(b) == "CR" {
		return mimeCR2
	}
	if len(first[tagSubIFDs]) > 0 { // a TIFF an editor wrote has none
		switch {
		case strings.HasPrefix(t.make, "NIKON"):
			return mimeNEF
		case strings.HasPrefix(t.make, "SONY"):
			return mimeARW
		}
	}
	return mimeTIFF
}

// SniffFile is SniffMIME for the file at path that starts with head; it
// also reads the first directory of a TIFF file, which may be anywhere in
// it, to tell a DNG.
func SniffFile(path string, head []byte) string {
	mime := SniffMIME(head)
	if mime != mimeTIFF {
		return mime
	}
	f, err := os.Open(path) // #nosec G304 -- a staged or pooled original
	if err != nil {
		return mime
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return mime
	}
	return refineTIFF(f, fi.Size())
}

// errNoEmbedded: the RAW file has no JPEG that can serve as a preview.
var errNoEmbedded = errors.New("no embedded JPEG preview")

// embeddedJPEG finds the largest JPEG picture in a TIFF-based file and the
// orientation the file gives (it holds for the embedded picture too).
func embeddedJPEG(r io.ReaderAt, size int64) (*io.SectionReader, image.Config, int, error) {
	var best *io.SectionReader
	var bestCfg image.Config
	t, first, next, err := openTIFF(r, size)
	if err != nil {
		return nil, bestCfg, 1, err
	}
	orientation := 1
	if o, ok := first.one(tagTIFFOrientation); ok && o >= 1 && o <= 8 {
		orientation = int(o)
	}
	look := func(d tiffDir) {
		// 0 is the image itself, 1 a reduced one; the others are masks and
		// depth maps (a ProRAW has some, as JPEG).
		if s, ok := d.one(tagNewSubfileType); ok && s > 1 {
			return
		}
		// RGB or YCbCr only: not sensor data (which may be JPEG too).
		if p, ok := d.one(tagPhotometric); ok && p != 2 && p != 6 {
			return
		}
		off, ok1 := d.one(tagJPEGOffset)
		n, ok2 := d.one(tagJPEGLength)
		if !ok1 || !ok2 {
			if c, ok := d.one(tagCompression); !ok || c != 6 && c != 7 {
				return
			}
			off, ok1 = d.one(tagStripOffsets)
			n, ok2 = d.one(tagStripByteCounts)
		}
		if !ok1 || !ok2 || n < 4 || int64(off) > size || int64(n) > size-int64(off) {
			return
		}
		sec := io.NewSectionReader(r, int64(off), int64(n))
		cfg, err := jpeg.DecodeConfig(sec) // refuses lossless JPEG (sensor data)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || !decodablePixels(cfg, "jpeg") {
			return
		}
		if best == nil || int64(cfg.Width)*int64(cfg.Height) > int64(bestCfg.Width)*int64(bestCfg.Height) {
			best, bestCfg = sec, cfg
		}
	}
	look(first)
	seen := map[int64]bool{}
	todo := []int64{}
	add := func(d tiffDir, next int64) {
		for _, o := range d[tagSubIFDs] {
			todo = append(todo, int64(o))
		}
		if next != 0 {
			todo = append(todo, next)
		}
	}
	add(first, next)
	for i := 0; i < len(todo) && len(seen) < maxTIFFDirs; i++ {
		if seen[todo[i]] {
			continue
		}
		seen[todo[i]] = true
		d, next, err := t.dir(todo[i])
		if err != nil {
			continue
		}
		look(d)
		add(d, next)
	}
	if best == nil || max(bestCfg.Width, bestCfg.Height) < minEmbeddedSide {
		return nil, bestCfg, 1, errNoEmbedded
	}
	return best, bestCfg, orientation, nil
}

// embeddedPreview decodes the embedded JPEG of the RAW original at path,
// scaled to at most maxSide and turned upright.
func embeddedPreview(path string, maxSide int) (image.Image, error) {
	f, err := os.Open(path) // #nosec G304 -- a pooled original
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	sec, _, orientation, err := embeddedJPEG(f, fi.Size())
	if err != nil {
		return nil, err
	}
	if _, err := sec.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, err := jpeg.Decode(sec)
	if err != nil {
		return nil, fmt.Errorf("embedded JPEG: %w", err)
	}
	b := img.Bounds()
	w, h := fitSize(b.Dx(), b.Dy(), maxSide)
	return orient(scaleImage(img, w, h), orientation), nil
}

func longSide(img image.Image) int { return max(img.Bounds().Dx(), img.Bounds().Dy()) }

// UnknownType reports the media type of a pooled original stored as
// application/octet-stream when this version recognises it as a picture,
// "" otherwise.
func (s *Store) UnknownType(sha string) (string, error) {
	mime, err := s.sniffPool(sha)
	if err != nil {
		return "", err
	}
	if !typeMatches(tiffTypes, mime) {
		return "", nil
	}
	return mime, nil
}

// uprightTool turns the JPEG a tool made from a TIFF-based original: sips
// keeps the pixels as stored and writes the orientation as EXIF.
func uprightTool(img image.Image, path string) image.Image {
	f, err := os.Open(path) // #nosec G304 -- the tool's output in the work directory
	if err != nil {
		return img
	}
	defer f.Close()
	o := exifOrientation(f)
	if o == 1 {
		return img
	}
	b := img.Bounds()
	return orient(scaleImage(img, b.Dx(), b.Dy()), o)
}

func logEmbedded(sha string, err error) {
	if err != nil && !errors.Is(err, errNoEmbedded) {
		log.Printf("previews: %s: %v", sha[:12], err)
	}
}
