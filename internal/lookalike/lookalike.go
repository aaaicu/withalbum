// Package lookalike compares two photos by their pixels (M138,
// 2026-12-27). The 64-bit visual hash (M119) only says that two photos
// are laid out alike: two poses in front of the same background are often
// 0 to 4 bits apart, and the apps called them copies of each other. This
// package answers two different questions:
//
//   - CopyDiff: is one a copy of the other — the same shot saved again
//     smaller, more compressed or in another format? Every part of the
//     picture has to match.
//   - Likeness: do they show the same scene, as two shots taken within
//     seconds do? The camera and the people may have moved.
//
// It decides nothing: internal/httpapi (photo_groups.go) puts the numbers
// together with when and with what the photos were taken.
//
// The thresholds were chosen on public photos (docs/DEVELOPMENT.md):
// copies made on purpose, frames of videos a second or more apart, and 20
// real camera rolls.
package lookalike

import (
	"errors"
	"image"
	_ "image/jpeg" // thumbnails and previews are JPEG
	"io"
	"math"
)

// Method is the version of the comparison: what was measured by another
// one is measured again. Change it with CopyDiff or Likeness, not with the
// thresholds of groups.go.
const Method = 1

const (
	// graySide is the shorter side of the picture CopyDiff looks at.
	graySide = 256
	// maxAspect bounds the longer side (panoramas) to maxAspect*graySide.
	maxAspect = 4
	// scene is the side of the square picture Likeness looks at.
	scene = 40
	// maxShift is how far, in scene cells, Likeness moves one picture over
	// the other: an eighth of the frame.
	maxShift = 5
	// detailSide: what changes over more scene cells than this (sky above
	// land) is not detail.
	detailSide = 9
)

// Picture is what the comparisons need of a photo.
type Picture struct {
	w, h   int       // of gray
	gray   []float32 // luma 0..255, blurred a little
	aspect float64   // width / height of the photo

	luma, cb, cr [scene * scene]float32
	detail       [scene * scene]float32 // luma without its slow changes
	hist         [histBins]float32      // colours (hue, saturation, brightness), sums to 1
}

const histBins = 8 * 4 * 4

// ErrTooLarge: the picture is no thumbnail or preview.
var ErrTooLarge = errors.New("lookalike: picture too large")

// Load reads a thumbnail or preview.
func Load(r io.ReadSeeker) (*Picture, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return nil, err
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return nil, ErrTooLarge
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(r)
	if err != nil {
		return nil, err
	}
	return FromImage(img), nil
}

// FromImage prepares a decoded picture.
func FromImage(img image.Image) *Picture {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	p := &Picture{aspect: float64(w) / float64(h)}
	y, cb, cr := planes(img)

	short := min(w, h)
	p.w = max(1, min(maxAspect*graySide, int(math.Round(float64(w)*graySide/float64(short)))))
	p.h = max(1, min(maxAspect*graySide, int(math.Round(float64(h)*graySide/float64(short)))))
	p.gray = blur(resize(y, w, h, p.w, p.h), p.w, p.h)

	copy(p.luma[:], resize(y, w, h, scene, scene))
	copy(p.cb[:], resize(cb, w, h, scene, scene))
	copy(p.cr[:], resize(cr, w, h, scene, scene))
	for i, m := range boxMean(p.luma[:], scene, scene, detailSide) {
		p.detail[i] = p.luma[i] - m
	}
	p.fillHist(y, cb, cr, w, h)
	return p
}

// planes returns the picture as Y, Cb, Cr (0..255, 128 = no colour).
func planes(img image.Image) (y, cb, cr []float32) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	y, cb, cr = make([]float32, w*h), make([]float32, w*h), make([]float32, w*h)
	switch m := img.(type) {
	case *image.YCbCr:
		for j := range h {
			for i := range w {
				k := j*w + i
				yo, co := m.YOffset(b.Min.X+i, b.Min.Y+j), m.COffset(b.Min.X+i, b.Min.Y+j)
				y[k], cb[k], cr[k] = float32(m.Y[yo]), float32(m.Cb[co]), float32(m.Cr[co])
			}
		}
	case *image.Gray:
		for j := range h {
			for i := range w {
				k := j*w + i
				y[k], cb[k], cr[k] = float32(m.Pix[m.PixOffset(b.Min.X+i, b.Min.Y+j)]), 128, 128
			}
		}
	default:
		for j := range h {
			for i := range w {
				k := j*w + i
				r, g, bl, _ := img.At(b.Min.X+i, b.Min.Y+j).RGBA()
				rf, gf, bf := float32(r>>8), float32(g>>8), float32(bl>>8)
				y[k] = 0.299*rf + 0.587*gf + 0.114*bf
				cb[k] = 128 - 0.168736*rf - 0.331264*gf + 0.5*bf
				cr[k] = 128 + 0.5*rf - 0.418688*gf - 0.081312*bf
			}
		}
	}
	return y, cb, cr
}

// axis says, for each output cell, which input cells it averages and how
// much of each (area average when shrinking, linear when growing).
type axisCell struct {
	from int
	w    []float32
}

func axis(in, out int) []axisCell {
	cells := make([]axisCell, out)
	scale := float64(in) / float64(out)
	for o := range out {
		var c axisCell
		if scale <= 1 {
			x := (float64(o)+0.5)*scale - 0.5
			i := int(math.Floor(x))
			f := float32(x - float64(i))
			lo, hi := max(0, i), min(in-1, i+1)
			if lo == hi {
				c = axisCell{lo, []float32{1}}
			} else {
				c = axisCell{lo, []float32{1 - f, f}}
			}
		} else {
			a, b := float64(o)*scale, float64(o+1)*scale
			lo, hi := int(math.Floor(a)), min(in, int(math.Ceil(b)))
			c.from = lo
			for i := lo; i < hi; i++ {
				part := math.Min(b, float64(i+1)) - math.Max(a, float64(i))
				c.w = append(c.w, float32(part/scale))
			}
		}
		cells[o] = c
	}
	return cells
}

func resize(in []float32, w, h, ow, oh int) []float32 {
	xs, ys := axis(w, ow), axis(h, oh)
	mid := make([]float32, ow*h)
	for j := range h {
		row := in[j*w : (j+1)*w]
		for o, c := range xs {
			var s float32
			for k, f := range c.w {
				s += f * row[c.from+k]
			}
			mid[j*ow+o] = s
		}
	}
	out := make([]float32, ow*oh)
	for o, c := range ys {
		dst := out[o*ow : (o+1)*ow]
		for k, f := range c.w {
			src := mid[(c.from+k)*ow : (c.from+k+1)*ow]
			for i, v := range src {
				dst[i] += f * v
			}
		}
	}
	return out
}

// blurKernel is a Gaussian of 1.5 cells: it evens out how sharp a copy
// was saved.
var blurKernel = func() []float32 {
	const sigma, r = 1.5, 5
	k := make([]float32, 2*r+1)
	var sum float64
	for i := range k {
		v := math.Exp(-float64((i-r)*(i-r)) / (2 * sigma * sigma))
		k[i] = float32(v)
		sum += v
	}
	for i := range k {
		k[i] /= float32(sum)
	}
	return k
}()

func blur(in []float32, w, h int) []float32 {
	r := len(blurKernel) / 2
	mid := make([]float32, w*h)
	for j := range h {
		for i := range w {
			var s float32
			for k, f := range blurKernel {
				s += f * in[j*w+min(w-1, max(0, i+k-r))]
			}
			mid[j*w+i] = s
		}
	}
	out := make([]float32, w*h)
	for j := range h {
		dst := out[j*w : (j+1)*w]
		for k, f := range blurKernel {
			src := mid[min(h-1, max(0, j+k-r))*w:]
			for i := range dst {
				dst[i] += f * src[i]
			}
		}
	}
	return out
}

func (p *Picture) fillHist(y, cb, cr []float32, w, h int) {
	const side = 64
	ys, us, vs := resize(y, w, h, side, side), resize(cb, w, h, side, side), resize(cr, w, h, side, side)
	for i := range ys {
		u, v := us[i]-128, vs[i]-128
		r := clamp(ys[i] + 1.402*v)
		g := clamp(ys[i] - 0.344136*u - 0.714136*v)
		b := clamp(ys[i] + 1.772*u)
		hue, sat, val := hsv(r, g, b)
		p.hist[int(hue*8)%8*16+min(3, int(sat*4))*4+min(3, int(val*4))] += 1.0 / (side * side)
	}
}

func clamp(v float32) float32 { return max(0, min(255, v)) }

// hsv returns hue, saturation and value, each 0..1.
func hsv(r, g, b float32) (float32, float32, float32) {
	hi, lo := max(r, g, b), min(r, g, b)
	d := hi - lo
	if hi == 0 || d == 0 {
		return 0, 0, hi / 255
	}
	var h float32
	switch hi {
	case r:
		h = (g - b) / d
	case g:
		h = 2 + (b-r)/d
	default:
		h = 4 + (r-g)/d
	}
	h /= 6
	if h < 0 {
		h++
	}
	return h, d / hi, hi / 255
}

// Alike is Likeness's answer.
type Alike struct {
	// Layout: how well the two pictures match where they overlap best
	// (correlation of brightness, 1 = the same picture).
	Layout float64
	// Detail: the same for what stands out from its surroundings. Two
	// landscapes with sky above land have the same layout, not the same
	// detail.
	Detail float64
	// Colour: the share of the colours both have (0..1).
	Colour float64
}

// Likeness compares the scenes, one moved over the other by up to an
// eighth of the frame.
func Likeness(a, b *Picture) Alike {
	layout, detail := -1.0, -1.0
	for dy := -maxShift; dy <= maxShift; dy++ {
		for dx := -maxShift; dx <= maxShift; dx++ {
			layout = max(layout, overlap(&a.luma, &b.luma, dx, dy))
			detail = max(detail, overlap(&a.detail, &b.detail, dx, dy))
		}
	}
	var c float32
	for i := range a.hist {
		c += min(a.hist[i], b.hist[i])
	}
	return Alike{Layout: layout, Detail: detail, Colour: float64(c)}
}

func overlap(a, b *[scene * scene]float32, dx, dy int) float64 {
	x0, x1 := max(0, dx), scene+min(0, dx)
	y0, y1 := max(0, dy), scene+min(0, dy)
	var n, sa, sb, saa, sbb, sab float64
	for y := y0; y < y1; y++ {
		ra := a[y*scene+x0 : y*scene+x1]
		rb := b[(y-dy)*scene+x0-dx:]
		for i, v := range ra {
			p, q := float64(v), float64(rb[i])
			sa, sb = sa+p, sb+q
			saa, sbb, sab = saa+p*p, sbb+q*q, sab+p*q
		}
		n += float64(len(ra))
	}
	va, vb := saa-sa*sa/n, sbb-sb*sb/n
	if va < n || vb < n { // no more than noise in the overlap: nothing to match
		if va < n && vb < n && math.Abs(sa-sb) < 8*n {
			return 1
		}
		return 0
	}
	return (sab - sa*sb/n) / math.Sqrt(va*vb)
}

// Different is CopyDiff's answer for pictures of another shape.
const Different = 255.0

// CopyDiff says how much the part of the picture that differs most
// differs, on a scale of brightness steps (0..255), after making up for
// size, sharpness, compression and a change of brightness or contrast of
// the whole picture. A copy stays under about 6 (small copies and
// screenshots under 8); another pose, or other words in the same window,
// is far above. Different when the shapes do not match, and for a change
// of colours (a black-and-white copy is not the same photo).
func CopyDiff(a, b *Picture) float64 {
	if r := a.aspect / b.aspect; r < 1/1.015 || r > 1.015 {
		return Different
	}
	g := b.gray
	if a.w != b.w || a.h != b.h {
		g = resize(b.gray, b.w, b.h, a.w, a.h)
	}
	return max(partDiff(a.gray, g, a.w, a.h), colourDiff(a, b))
}

// colourWeight puts colourDiff on CopyDiff's scale.
const colourWeight = 0.5

func colourDiff(a, b *Picture) float64 {
	d := make([]float32, scene*scene)
	worst := 0.0
	for _, pl := range [][2]*[scene * scene]float32{{&a.cb, &b.cb}, {&a.cr, &b.cr}} {
		for i := range d {
			d[i] = pl[0][i] - pl[1][i]
		}
		for _, v := range boxMean(d, scene, scene, 5) {
			worst = max(worst, math.Abs(float64(v)))
		}
	}
	return worst * colourWeight
}

const (
	// part is the side of the parts compared, in cells of the gray picture:
	// a thirty-second of its shorter side.
	part = 8
	// texture: where a part is as busy as this, twice the difference is
	// allowed (sharpening and compression change busy parts most).
	texture = 20
)

func partDiff(a, b []float32, w, h int) float64 {
	t := matchTone(a, b)
	d := make([]float32, len(a))
	for i := range d {
		d[i] = b[i] - t[i]
	}
	m := boxMean(d, w, h, part)
	sa, sb := deviation(t, w, h, part+4), deviation(b, w, h, part+4)
	worst := 0.0
	for i, v := range m {
		worst = max(worst, math.Abs(float64(v))/(1+float64(min(sa[i], sb[i]))/texture))
	}
	return worst
}

// matchTone returns a with its brightness curve changed to b's: a cubic,
// fitted again twice with the cells that do not fit counting less, so that
// something that moved does not bend it.
func matchTone(a, b []float32) []float32 {
	weight := make([]float64, len(a))
	for i := range weight {
		weight[i] = 1
	}
	out := make([]float32, len(a))
	for range 3 {
		var m [4][5]float64
		for i, v := range a {
			x := float64(v) / 255
			p := [4]float64{1, x, x * x, x * x * x}
			y := float64(b[i])
			for r := range 4 {
				wr := weight[i] * p[r]
				for c := range 4 {
					m[r][c] += wr * p[c]
				}
				m[r][4] += wr * y
			}
		}
		for r := range 4 { // a flat picture leaves the higher terms open
			m[r][r] += 1e-3 * float64(len(a)) * 1e-3
		}
		c := solve(m)
		for i, v := range a {
			x := float64(v) / 255
			y := c[0] + x*(c[1]+x*(c[2]+x*c[3]))
			out[i] = float32(y)
			e := (float64(b[i]) - y) / 6
			weight[i] = 1 / ((1 + e*e) * (1 + e*e))
		}
	}
	return out
}

func solve(m [4][5]float64) [4]float64 {
	for i := range 4 {
		p := i
		for r := i + 1; r < 4; r++ {
			if math.Abs(m[r][i]) > math.Abs(m[p][i]) {
				p = r
			}
		}
		m[i], m[p] = m[p], m[i]
		if m[i][i] == 0 {
			continue
		}
		for r := range 4 {
			if r == i {
				continue
			}
			f := m[r][i] / m[i][i]
			for c := i; c < 5; c++ {
				m[r][c] -= f * m[i][c]
			}
		}
	}
	var out [4]float64
	for i := range 4 {
		if m[i][i] != 0 {
			out[i] = m[i][4] / m[i][i]
		}
	}
	return out
}

// boxMean is the mean of the k x k cells around each cell (fewer at the
// edges).
func boxMean(in []float32, w, h, k int) []float32 {
	sum := make([]float64, (w+1)*(h+1))
	for y := range h {
		var row float64
		for x := range w {
			row += float64(in[y*w+x])
			sum[(y+1)*(w+1)+x+1] = sum[y*(w+1)+x+1] + row
		}
	}
	out := make([]float32, w*h)
	lo, hi := k/2, k-k/2
	for y := range h {
		y0, y1 := max(0, y-lo), min(h, y+hi)
		for x := range w {
			x0, x1 := max(0, x-lo), min(w, x+hi)
			s := sum[y1*(w+1)+x1] - sum[y0*(w+1)+x1] - sum[y1*(w+1)+x0] + sum[y0*(w+1)+x0]
			out[y*w+x] = float32(s / float64((y1-y0)*(x1-x0)))
		}
	}
	return out
}

// deviation is the standard deviation of the k x k cells around each cell.
func deviation(in []float32, w, h, k int) []float32 {
	sq := make([]float32, len(in))
	for i, v := range in {
		sq[i] = v * v
	}
	m, m2 := boxMean(in, w, h, k), boxMean(sq, w, h, k)
	for i := range m {
		m[i] = float32(math.Sqrt(math.Max(0, float64(m2[i])-float64(m[i])*float64(m[i]))))
	}
	return m
}
