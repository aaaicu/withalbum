package blobstore

import (
	"image"
	"image/jpeg"
	"os"
)

// VisualHash is the 64-bit difference hash (dHash) of the standard preview
// of sha (M119). The picture is averaged down to 9x8 grey cells; bit i is
// set when cell i is brighter than the cell to its right. Pictures that
// look alike — the same photo resized, re-compressed or re-saved, frames
// of a burst — have hashes a few bits apart (Hamming distance), different
// pictures about 32. The preview is already turned upright (EXIF
// orientation), so a turned copy of a photo matches it.
func (s *Store) VisualHash(sha string) (uint64, error) {
	f, err := os.Open(s.PreviewPath(sha))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return 0, err
	}
	return dHash(img), nil
}

// dHash computes the difference hash of img (see VisualHash).
func dHash(img image.Image) uint64 {
	const cw, ch = 9, 8
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var sum [ch][cw]uint64
	var cnt [ch][cw]uint64
	luma := func(x, y int) uint64 {
		switch m := img.(type) {
		case *image.YCbCr:
			return uint64(m.Y[m.YOffset(x, y)])
		case *image.Gray:
			return uint64(m.Pix[m.PixOffset(x, y)])
		default:
			r, g, bb, _ := img.At(x, y).RGBA()
			// ITU-R BT.601 luma, on 8 bits.
			return (299*uint64(r) + 587*uint64(g) + 114*uint64(bb)) / 1000 >> 8
		}
	}
	for y := 0; y < h; y++ {
		cy := y * ch / h
		for x := 0; x < w; x++ {
			cx := x * cw / w
			sum[cy][cx] += luma(b.Min.X+x, b.Min.Y+y)
			cnt[cy][cx]++
		}
	}
	var avg [ch][cw]uint64
	for y := range ch {
		for x := range cw {
			if cnt[y][x] > 0 {
				avg[y][x] = sum[y][x] * 1024 / cnt[y][x]
			}
		}
	}
	var hash uint64
	for y := range ch {
		for x := range cw - 1 {
			hash <<= 1
			if avg[y][x] > avg[y][x+1] {
				hash |= 1
			}
		}
	}
	return hash
}
