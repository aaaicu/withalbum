package lookalike

import (
	"cmp"
	"math/bits"
	"slices"
	"time"
)

// Shot is one photo of an album, with what decides whether it can be a
// copy of another.
type Shot struct {
	SHA  string
	Hash uint64 // the visual hash of its preview (blobstore.VisualHash)
	// Taken is when it was taken; zero when unknown. Wall is the same as
	// the camera's clock showed it (without a zone), to recognise a copy
	// that lost its time zone.
	Taken time.Time
	Wall  string
	// Camera: the file names the camera, so it carries what the camera
	// wrote. A copy sent through a messenger usually does not.
	Camera string
	W, H   int
	Bytes  int64
	Mime   string
}

// Diff is what Compare measured for two photos.
type Diff struct {
	// Copy is CopyDiff; Different when it was not measured.
	Copy float64
	Alike
}

// Pair is two photos (indexes into the shots, A < B) worth comparing.
type Pair struct {
	A, B int
	// Copy: CopyDiff is needed, not only Likeness.
	Copy bool
}

const (
	// copyHash: copies of a photo are at most this many bits apart (99.8%
	// of the copies made for the tests).
	copyHash = 6
	// maxCopies bounds the pairs of one photo (hundreds of dark pictures
	// have the same hash).
	maxCopies = 40

	// Copies made on purpose (messenger sizes, strong compression, HEIC)
	// measured 0.2 to 3, sharpened ones up to 8; video frames a second
	// apart 7 and more.
	copyDiff = 5.0
	// sureDiff: for two files that nothing but the pixels tells apart.
	sureDiff = 3.0
	// exactDiff: only what is around the picture changed (a removed
	// location, say).
	exactDiff = 1.0

	// Window is how close in time two shots of the same moment are.
	Window = 30 * time.Second
	// neighbours: with how many of the shots before it one is compared.
	neighbours = 8

	// Checked by eye on 176 pairs of real camera rolls taken within
	// Window: 96% of what passes shows the same moment.
	alikeDetail = 0.5
	alikeColour = 0.6
	alikeLayout = 0.95 // the same frame in other colours (a filter)
)

// Similar reports whether two shots taken within Window show the same
// moment.
func (d Alike) Similar() bool {
	return d.Detail >= alikeDetail && (d.Colour >= alikeColour || d.Layout >= alikeLayout)
}

// otherShot reports whether the files themselves say that a and b are two
// shots: the camera wrote another time into each.
func otherShot(a, b *Shot) bool {
	return a.Camera != "" && b.Camera != "" && !a.Taken.IsZero() && !b.Taken.IsZero() &&
		a.Wall != b.Wall && !a.Taken.Equal(b.Taken)
}

func sameShape(a, b *Shot) bool {
	if a.W <= 0 || a.H <= 0 || b.W <= 0 || b.H <= 0 {
		return true // not known: the pixels decide
	}
	r := float64(a.W) * float64(b.H) / (float64(a.H) * float64(b.W))
	return r >= 1/1.015 && r <= 1.015
}

// isCopy reports whether a and b are one shot saved twice.
func isCopy(a, b *Shot, d Diff) bool {
	if otherShot(a, b) || !sameShape(a, b) {
		return false
	}
	switch {
	case d.Copy <= exactDiff:
		return true
	case a.W == b.W && a.H == b.H && a.Mime == b.Mime && (a.Camera == "") == (b.Camera == ""):
		// Nothing says which would be the copy: they may be two shots of a
		// burst within one second, or two pictures from a messenger, unless
		// one is clearly the more compressed.
		lo, hi := min(a.Bytes, b.Bytes), max(a.Bytes, b.Bytes)
		return d.Copy <= sureDiff && hi*20 >= lo*23
	default:
		return d.Copy <= copyDiff
	}
}

// Candidates returns the pairs of shots that must be compared to group
// them, in a fixed order.
func Candidates(shots []Shot) []Pair {
	type key struct{ a, b int }
	copies := map[key]bool{}
	type near struct{ j, bits int }
	var best []near
	for i := range shots {
		best = best[:0]
		h := shots[i].Hash
		for j := i + 1; j < len(shots); j++ {
			if n := bits.OnesCount64(h ^ shots[j].Hash); n <= copyHash {
				if sameShape(&shots[i], &shots[j]) && !otherShot(&shots[i], &shots[j]) && shots[i].SHA != shots[j].SHA {
					best = append(best, near{j, n})
				}
			}
		}
		if len(best) > maxCopies {
			slices.SortStableFunc(best, func(x, y near) int { return cmp.Compare(x.bits, y.bits) })
			best = best[:maxCopies]
		}
		for _, n := range best {
			copies[key{i, n.j}] = true
		}
	}
	pairs := make([]Pair, 0, len(copies))
	for k := range copies {
		pairs = append(pairs, Pair{k.a, k.b, true})
	}
	order := byTime(shots)
	for x, i := range order {
		for y := x + 1; y < len(order) && y <= x+neighbours; y++ {
			j := order[y]
			if shots[j].Taken.Sub(shots[i].Taken) > Window {
				break
			}
			a, b := min(i, j), max(i, j)
			if !copies[key{a, b}] && shots[i].SHA != shots[j].SHA && upright(&shots[i]) == upright(&shots[j]) {
				pairs = append(pairs, Pair{a, b, false})
			}
		}
	}
	slices.SortFunc(pairs, func(p, q Pair) int { return cmp.Or(cmp.Compare(p.A, q.A), cmp.Compare(p.B, q.B)) })
	return pairs
}

func upright(s *Shot) bool { return s.H > s.W }

// byTime returns the indexes of the shots whose time is known, earliest
// first.
func byTime(shots []Shot) []int {
	var out []int
	for i := range shots {
		if !shots[i].Taken.IsZero() {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(a, b int) int {
		return cmp.Or(shots[a].Taken.Compare(shots[b].Taken), cmp.Compare(shots[a].SHA, shots[b].SHA))
	})
	return out
}

// Compare measures a pair.
func Compare(p Pair, a, b *Picture) Diff {
	d := Diff{Copy: Different, Alike: Likeness(a, b)}
	if p.Copy {
		d.Copy = CopyDiff(a, b)
	}
	return d
}

// Groups are the photos of an album worth looking at together, as indexes
// into the shots.
type Groups struct {
	// Same: one shot saved more than once. Every two photos of a group are
	// copies of each other.
	Same [][]int
	// Similar: shots of one moment, earliest first. Of a group in Same only
	// its best file is here.
	Similar [][]int
}

// Group puts the shots together. diff returns what Compare found for a
// pair of Candidates, or false when it is not compared yet: such a pair
// counts as different.
func Group(shots []Shot, pairs []Pair, diff func(Pair) (Diff, bool)) Groups {
	type key struct{ a, b int }
	type link struct {
		key
		copy float64
	}
	isSame, isAlike := map[key]bool{}, map[key]bool{}
	var links []link
	for _, p := range pairs {
		d, ok := diff(p)
		if !ok {
			continue
		}
		if p.Copy && isCopy(&shots[p.A], &shots[p.B], d) {
			isSame[key{p.A, p.B}] = true
			links = append(links, link{key{p.A, p.B}, d.Copy})
		}
		if d.Similar() {
			isAlike[key{p.A, p.B}] = true
		}
	}
	has := func(m map[key]bool, a, b int) bool { return m[key{min(a, b), max(a, b)}] }

	// Copies: the closest first, two sets only when all of one are copies
	// of all of the other. A messenger copy that is close to two shots of a
	// burst goes to the closer one and does not join the two.
	slices.SortStableFunc(links, func(x, y link) int { return cmp.Compare(x.copy, y.copy) })
	set := map[int][]int{}
	of := func(i int) []int {
		if s, ok := set[i]; ok {
			return s
		}
		return []int{i}
	}
	for _, l := range links {
		a, b := of(l.a), of(l.b)
		if slices.Contains(a, l.b) {
			continue
		}
		all := true
		for _, i := range a {
			for _, j := range b {
				all = all && has(isSame, i, j)
			}
		}
		if !all {
			continue
		}
		joined := append(slices.Clone(a), b...)
		for _, i := range joined {
			set[i] = joined
		}
	}
	var out Groups
	hidden := map[int]bool{} // copies of a better file
	for i := range shots {
		s := set[i]
		if len(s) < 2 || slices.Min(s) != i {
			continue
		}
		s = slices.Clone(s)
		slices.Sort(s)
		out.Same = append(out.Same, s)
		best := s[0]
		for _, j := range s[1:] {
			if better(&shots[j], &shots[best]) {
				best = j
			}
		}
		for _, j := range s {
			hidden[j] = j != best
		}
	}

	// Moments: a shot joins the group of which it looks like at least half
	// of the last shots, not a chain in which each only looks like the one
	// before.
	var open [][]int
	for _, i := range byTime(shots) {
		if hidden[i] {
			continue
		}
		pick, most := -1, 0
		still := open[:0:0]
		for _, g := range open {
			if shots[i].Taken.Sub(shots[g[len(g)-1]].Taken) > Window {
				out.addSimilar(g)
			} else {
				still = append(still, g)
			}
		}
		open = still
		for k, g := range open {
			last := g[max(0, len(g)-neighbours):]
			like := 0
			for _, j := range last {
				if has(isAlike, i, j) {
					like++
				}
			}
			if like*2 >= len(last) && like > most {
				pick, most = k, like
			}
		}
		if pick < 0 {
			open = append(open, []int{i})
		} else {
			open[pick] = append(open[pick], i)
		}
	}
	for _, g := range open {
		out.addSimilar(g)
	}
	slices.SortFunc(out.Similar, func(a, b []int) int {
		return cmp.Or(shots[a[0]].Taken.Compare(shots[b[0]].Taken), cmp.Compare(a[0], b[0]))
	})
	return out
}

func (g *Groups) addSimilar(s []int) {
	if len(s) > 1 {
		g.Similar = append(g.Similar, s)
	}
}

// better reports whether a is the file to keep of two copies.
func better(a, b *Shot) bool {
	return cmp.Or(cmp.Compare(int64(a.W)*int64(a.H), int64(b.W)*int64(b.H)), cmp.Compare(a.Bytes, b.Bytes)) > 0
}
