package lookalike

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func shot(sha string, sec int, f func(*Shot)) Shot {
	s := Shot{SHA: sha, Camera: "Phone", W: 4032, H: 3024, Bytes: 4 << 20, Mime: "image/jpeg"}
	if sec >= 0 {
		s.Taken = noon.Add(time.Duration(sec) * time.Second)
		s.Wall = s.Taken.Format("2006-01-02T15:04:05")
	}
	if f != nil {
		f(&s)
	}
	return s
}

// messenger is what a messenger makes of a photo: small, and without what
// the camera wrote.
func messenger(s *Shot) { s.Camera, s.W, s.H, s.Bytes = "", 1440, 1080, 300<<10 }

const like, unlike = 0.9, 0.1

// group groups the shots with these measurements; pairs not named are
// different in every way.
func group(t *testing.T, shots []Shot, m map[string]Diff) Groups {
	t.Helper()
	pairs := Candidates(shots)
	return Group(shots, pairs, func(p Pair) (Diff, bool) {
		a, b := shots[p.A].SHA, shots[p.B].SHA
		if d, ok := m[a+b]; ok {
			return d, true
		}
		if d, ok := m[b+a]; ok {
			return d, true
		}
		return Diff{Copy: 90, Alike: Alike{Detail: unlike}}, true
	})
}

func names(shots []Shot, groups [][]int) []string {
	out := []string{}
	for _, g := range groups {
		s := ""
		for _, i := range g {
			s += shots[i].SHA
		}
		out = append(out, s)
	}
	return out
}

func check(t *testing.T, what string, shots []Shot, m map[string]Diff, same, similar []string) {
	t.Helper()
	g := group(t, shots, m)
	if got := names(shots, g.Same); !reflect.DeepEqual(got, same) {
		t.Errorf("%s: same %v, want %v", what, got, same)
	}
	if got := names(shots, g.Similar); !reflect.DeepEqual(got, similar) {
		t.Errorf("%s: similar %v, want %v", what, got, similar)
	}
}

func alike(copyDiff float64) Diff {
	return Diff{Copy: copyDiff, Alike: Alike{Layout: like, Detail: like, Colour: like}}
}

// Another pose is no copy, however close the hashes are and even when the
// pixels hardly differ: the camera wrote another time.
func TestAnotherShotIsNoCopy(t *testing.T) {
	shots := []Shot{shot("a", 0, nil), shot("b", 2, nil), shot("c", 90, nil)}
	check(t, "poses", shots, map[string]Diff{"ab": alike(2), "bc": alike(0.5), "ac": alike(0.5)}, []string{}, []string{"ab"})
}

func TestCopies(t *testing.T) {
	none := []string{}
	a := shot("a", 0, nil)
	check(t, "sent through a messenger, weeks later", []Shot{a, shot("b", 9e5, messenger)}, map[string]Diff{"ab": alike(3.5)}, []string{"ab"}, none)
	check(t, "saved without a time", []Shot{a, shot("b", -1, messenger)}, map[string]Diff{"ab": alike(3.5)}, []string{"ab"}, none)
	check(t, "too different", []Shot{a, shot("b", 9e5, messenger)}, map[string]Diff{"ab": alike(7)}, none, none)
	check(t, "another format, the time without its zone", []Shot{a, shot("b", 0, func(s *Shot) { s.Mime = "image/heic"; s.Taken = s.Taken.Add(9 * time.Hour) })},
		map[string]Diff{"ab": alike(1.5)}, []string{"ab"}, none)
	check(t, "another shape", []Shot{a, shot("b", 9e5, func(s *Shot) { messenger(s); s.H = 1440 })}, map[string]Diff{"ab": alike(1)}, none, none)

	// Two files in full size, taken in the same second.
	check(t, "a burst", []Shot{a, shot("b", 0, nil)}, map[string]Diff{"ab": alike(2)}, none, []string{"ab"})
	check(t, "one of them compressed again", []Shot{a, shot("b", 0, func(s *Shot) { s.Bytes /= 2 })}, map[string]Diff{"ab": alike(2)}, []string{"ab"}, none)
	check(t, "the same pixels", []Shot{a, shot("b", 0, nil)}, map[string]Diff{"ab": alike(0.4)}, []string{"ab"}, none)
	two := func(s *Shot) { messenger(s) }
	check(t, "two pictures of a messenger", []Shot{shot("a", 5, two), shot("b", 400, two)}, map[string]Diff{"ab": alike(4)}, none, none)
}

// A copy that is close to two shots of a burst goes to the closer one; the
// two stay apart.
func TestCopyOfABurst(t *testing.T) {
	shots := []Shot{shot("a", 0, nil), shot("b", 1, nil), shot("c", -1, messenger)}
	check(t, "copy of b", shots, map[string]Diff{"ab": alike(4), "ac": alike(4.5), "bc": alike(1.2)}, []string{"bc"}, []string{"ab"})
	// Of a photo and its copy only the better file stands among the shots
	// of the moment.
	shots = []Shot{shot("a", 0, messenger), shot("b", 0, nil), shot("c", 3, nil)}
	check(t, "copy in the moment", shots, map[string]Diff{"ab": alike(1), "ac": alike(80), "bc": alike(80)}, []string{"ab"}, []string{"bc"})
}

func TestMoments(t *testing.T) {
	d := alike(80)
	// Each looks like the next only: no chain from the first to the last.
	chain := []Shot{shot("a", 0, nil), shot("b", 5, nil), shot("c", 10, nil), shot("d", 15, nil), shot("e", 20, nil)}
	check(t, "chain", chain, map[string]Diff{"ab": d, "bc": d, "cd": d, "de": d}, []string{}, []string{"abc", "de"})
	all := map[string]Diff{}
	for i := range chain {
		for j := i + 1; j < len(chain); j++ {
			all[chain[i].SHA+chain[j].SHA] = d
		}
	}
	check(t, "one moment", chain, all, []string{}, []string{"abcde"})
	// Two things photographed in turn.
	check(t, "in turn", chain, map[string]Diff{"ac": d, "ce": d, "ae": d, "bd": d}, []string{}, []string{"ace", "bd"})
	far := []Shot{shot("a", 0, nil), shot("b", 31, nil)}
	check(t, "too long after", far, map[string]Diff{"ab": d}, []string{}, []string{})
	check(t, "no time", []Shot{shot("a", -1, nil), shot("b", -1, nil)}, map[string]Diff{"ab": d}, []string{}, []string{})
	turned := []Shot{shot("a", 0, nil), shot("b", 5, func(s *Shot) { s.W, s.H = s.H, s.W })}
	check(t, "the phone turned", turned, map[string]Diff{"ab": d}, []string{}, []string{})
}

// A pair that is not compared yet counts as different.
func TestNotComparedYet(t *testing.T) {
	shots := []Shot{shot("a", 0, nil), shot("b", 2, nil), shot("c", -1, messenger)}
	g := Group(shots, Candidates(shots), func(Pair) (Diff, bool) { return Diff{}, false })
	if len(g.Same)+len(g.Similar) != 0 {
		t.Errorf("groups %+v", g)
	}
}

// The candidates of a large album, with hundreds of pictures that all have
// the same hash, stay few.
func TestCandidatesAreBounded(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	shots := make([]Shot, 25_000)
	for i := range shots {
		shots[i] = shot(fmt.Sprint(i), i*7, func(s *Shot) {
			s.Hash = r.Uint64()
			if i%50 == 0 {
				messenger(s)
				s.Hash = 0
			}
		})
	}
	start := time.Now()
	pairs := Candidates(shots)
	t.Logf("%d pairs in %v", len(pairs), time.Since(start))
	if most := len(shots)*4 + 500*maxCopies; len(pairs) > most {
		t.Errorf("%d pairs, want at most %d", len(pairs), most)
	}
	seen := map[[2]int]bool{}
	for _, p := range pairs {
		if p.A >= p.B || seen[[2]int{p.A, p.B}] {
			t.Fatalf("pair %+v twice or out of order", p)
		}
		seen[[2]int{p.A, p.B}] = true
	}
}
