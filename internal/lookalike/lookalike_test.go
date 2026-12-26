package lookalike

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"testing"
)

// scenery draws a made-up photo: a sky, hills, trees and a person whose
// arm and place can change.
type scenery struct {
	seed   uint64
	person float64 // place, 0..1 of the width
	arm    float64 // angle of the arm
	pan    float64 // how far the camera turned, in shares of the width
	grey   bool
	words  uint64 // a window with lines of text instead, when not 0
}

func (s scenery) draw(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(s.seed, 1))
	type blob struct {
		x, y, r float64
		c       [3]float64
	}
	var blobs []blob
	for range 45 {
		blobs = append(blobs, blob{r.Float64()*1.6 - 0.3, 0.35 + 0.65*r.Float64(), 0.02 + 0.05*r.Float64(), [3]float64{40 + 160*r.Float64(), 60 + 140*r.Float64(), 30 + 90*r.Float64()}})
	}
	hill := 0.35 + 0.2*r.Float64()
	phase := r.Float64() * 6
	words := rand.New(rand.NewPCG(s.words, 2))
	var ink [40][60]bool
	for i := range ink {
		for j := range ink[i] {
			ink[i][j] = words.Float64() < 0.45
		}
	}
	for py := range h {
		for px := range w {
			x, y := (float64(px)+0.5)/float64(w), (float64(py)+0.5)/float64(h)
			var c [3]float64
			if s.words != 0 {
				c = [3]float64{245, 245, 245}
				row, col := int(y*40), int(x*60)
				if inRow := y*40 - float64(row); row%2 == 1 && inRow < 0.7 && ink[row][col] {
					c = [3]float64{30, 30, 30}
				}
			} else {
				sx := x + s.pan
				c = [3]float64{150 + 60*y, 180 + 40*y, 235}
				if y > hill+0.08*math.Sin(4*sx+phase) {
					c = [3]float64{90 + 60*y, 130, 70}
				}
				for _, b := range blobs {
					if d := math.Hypot(sx-b.x, (y-b.y)*float64(h)/float64(w)); d < b.r {
						c = b.c
					}
				}
				ax, ay := x-s.person, (y-0.6)*float64(h)/float64(w)
				if math.Abs(ax) < 0.06 && math.Abs(ay) < 0.16 || math.Hypot(ax, ay+0.2) < 0.05 {
					c = [3]float64{200, 60, 60}
				}
				along := ax*math.Cos(s.arm) + (ay+0.1)*math.Sin(s.arm)
				if across := -ax*math.Sin(s.arm) + (ay+0.1)*math.Cos(s.arm); along > 0 && along < 0.2 && math.Abs(across) < 0.018 {
					c = [3]float64{235, 200, 170}
				}
			}
			if s.grey {
				g := 0.299*c[0] + 0.587*c[1] + 0.114*c[2]
				c = [3]float64{g, g, g}
			}
			img.SetRGBA(px, py, color.RGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255})
		}
	}
	return img
}

// saved is img written as a JPEG of this quality and read again.
func saved(t testing.TB, img image.Image, quality int) *Picture {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	p, err := Load(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func brighter(img *image.RGBA, by float64) *image.RGBA {
	out := image.NewRGBA(img.Rect)
	for i, v := range img.Pix {
		out.Pix[i] = uint8(min(255, float64(v)*by))
		if i%4 == 3 {
			out.Pix[i] = 255
		}
	}
	return out
}

func TestCopyDiff(t *testing.T) {
	for seed := range uint64(3) {
		s := scenery{seed: seed, person: 0.45, arm: 0.4}
		photo := saved(t, s.draw(512, 384), 80)
		moved := func(f func(*scenery)) scenery { v := s; f(&v); return v }
		for name, c := range map[string]*Picture{
			"smaller":          saved(t, s.draw(384, 288), 60),
			"very small":       saved(t, s.draw(280, 210), 70),
			"more compressed":  saved(t, s.draw(512, 384), 25),
			"a little bigger":  saved(t, s.draw(600, 450), 80),
			"brighter by 4%":   saved(t, brighter(s.draw(512, 384), 1.04), 80),
			"odd size rounded": saved(t, s.draw(399, 299), 75),
		} {
			if d := CopyDiff(photo, c); d > copyDiff {
				t.Errorf("seed %d, %s: %.1f, want a copy (at most %.0f)", seed, name, d, copyDiff)
			}
		}
		for name, c := range map[string]*Picture{
			"the arm moved":       saved(t, moved(func(v *scenery) { v.arm = 1.2 }).draw(512, 384), 80),
			"a step to the right": saved(t, moved(func(v *scenery) { v.person = 0.48 }).draw(512, 384), 80),
			"the camera moved":    saved(t, moved(func(v *scenery) { v.pan = 0.02 }).draw(512, 384), 80),
			"another place":       saved(t, scenery{seed: seed + 100, person: 0.45, arm: 0.4}.draw(512, 384), 80),
			"black and white":     saved(t, moved(func(v *scenery) { v.grey = true }).draw(512, 384), 80),
			"another shape":       saved(t, s.draw(512, 350), 80),
		} {
			if d := CopyDiff(photo, c); d <= copyDiff {
				t.Errorf("seed %d, %s: %.1f, want more than %.0f", seed, name, d, copyDiff)
			}
		}
	}
	// The same window with other words in it, as in screenshots.
	a := saved(t, scenery{words: 1}.draw(360, 780), 80)
	if d := CopyDiff(a, saved(t, scenery{words: 1}.draw(300, 650), 70)); d > copyDiff {
		t.Errorf("a smaller screenshot: %.1f", d)
	}
	if d := CopyDiff(a, saved(t, scenery{words: 2}.draw(360, 780), 80)); d <= 2*copyDiff {
		t.Errorf("other words: %.1f", d)
	}
}

func TestLikeness(t *testing.T) {
	for seed := range uint64(4) {
		s := scenery{seed: seed, person: 0.45, arm: 0.4}
		photo := saved(t, s.draw(512, 384), 80)
		same := scenery{seed: seed, person: 0.5, arm: 1.3, pan: 0.03}
		if a := Likeness(photo, saved(t, same.draw(512, 384), 80)); !a.Similar() {
			t.Errorf("seed %d: another shot of the moment: %+v", seed, a)
		}
		if a := Likeness(photo, saved(t, scenery{seed: seed + 50, person: 0.45, arm: 0.4}.draw(512, 384), 80)); a.Similar() {
			t.Errorf("seed %d: another place: %+v", seed, a)
		}
		s.grey = true
		if a := Likeness(photo, saved(t, s.draw(512, 384), 80)); !a.Similar() {
			t.Errorf("seed %d: the same frame without colour: %+v", seed, a)
		}
	}
}

// Plain, tiny and very long pictures give an answer, not a crash or NaN.
func TestOddPictures(t *testing.T) {
	plain := func(w, h int, c color.Color) *Picture {
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.Set(x, y, c)
			}
		}
		return FromImage(img)
	}
	pics := []*Picture{
		plain(1, 1, color.Black), plain(1, 1000, color.White), plain(3000, 7, color.Gray{120}),
		plain(300, 200, color.Black), plain(300, 200, color.White), FromImage(image.NewGray(image.Rect(5, 5, 200, 100))),
		FromImage(scenery{seed: 1}.draw(300, 200)),
	}
	for i, a := range pics {
		for j, b := range pics {
			d, l := CopyDiff(a, b), Likeness(a, b)
			for _, v := range []float64{d, l.Layout, l.Detail, l.Colour} {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatalf("%d, %d: %v %+v", i, j, d, l)
				}
			}
			if i == j && (d > 0.5 || !l.Similar()) {
				t.Errorf("%d with itself: %v %+v", i, d, l)
			}
		}
	}
	if d := CopyDiff(pics[3], pics[6]); d <= copyDiff {
		t.Errorf("a black picture is a copy of a photo: %v", d)
	}
	if _, err := Load(bytes.NewReader([]byte("no picture"))); err == nil {
		t.Error("read what is no picture")
	}
}

func BenchmarkLoadAndCompare(b *testing.B) {
	var x, y bytes.Buffer
	_ = jpeg.Encode(&x, scenery{seed: 1, person: 0.4}.draw(683, 512), nil)
	_ = jpeg.Encode(&y, scenery{seed: 1, person: 0.5}.draw(683, 512), nil)
	for b.Loop() {
		p, _ := Load(bytes.NewReader(x.Bytes()))
		q, _ := Load(bytes.NewReader(y.Bytes()))
		Compare(Pair{Copy: true}, p, q)
	}
}
