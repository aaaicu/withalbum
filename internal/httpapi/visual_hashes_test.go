package httpapi_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/bits"
	"regexp"
	"strconv"
	"testing"
)

// gradientJPEG is a w×h JPEG of a diagonal gradient, darker when dark,
// with a bright square at (sq, sq) — the same picture at any size.
func gradientJPEG(t *testing.T, w, h int, dark bool, quality int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8((x*255/w + y*255/h) / 2)
			if dark {
				v = 255 - v
			}
			if x > w/4 && x < w/2 && y > h/4 && y < h/2 {
				v = 250
			}
			img.Set(x, y, color.RGBA{v, v, v, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func processVisualHashes(t *testing.T, e *aclEnv) int {
	t.Helper()
	total := 0
	for {
		n, err := e.API.ProcessVisualHashes(t.Context())
		if err != nil {
			t.Fatalf("ProcessVisualHashes: %v", err)
		}
		total += n
		if n == 0 {
			return total
		}
	}
}

func hamming(t *testing.T, a, b any) int {
	t.Helper()
	x, err1 := strconv.ParseUint(a.(string), 16, 64)
	y, err2 := strconv.ParseUint(b.(string), 16, 64)
	if err1 != nil || err2 != nil {
		t.Fatalf("hashes %v %v", a, b)
	}
	return bits.OnesCount64(x ^ y)
}

// TestVisualHash (M119): after the preview the worker records a visual
// hash (null before, asset_updated after); the same picture at another
// size and quality is a few bits from it, a different picture far; the
// UPLOADER's receipt carries nothing; a second run does nothing.
func TestVisualHash(t *testing.T) {
	e := newACLEnv(t)
	processVisualHashes(t, e)
	f := "/api/v1/folders/" + e.family
	up := func(login string, body []byte, name string) string {
		return wantJSON(t, "upload "+name, e.as(t, login, "POST", f+"/assets", body, map[string]string{"X-Filename": name}), 201)["asset_id"].(string)
	}
	big := up("owner", gradientJPEG(t, 1600, 1200, false, 90), "a.jpg")
	small := up("contributor", gradientJPEG(t, 400, 300, false, 50), "a-small.jpg")
	other := up("owner", gradientJPEG(t, 1600, 1200, true, 90), "b.jpg")
	r := e.as(t, "uploader", "POST", f+"/assets", gradientJPEG(t, 64, 48, false, 70), map[string]string{"X-Filename": "u.jpg"})
	wantKeys(t, "receipt", wantJSON(t, "uploader upload", r, 202), "result", "folder_id", "sha256", "bytes")

	if a := e.snapshotAssets(t, "viewer")[big]; a["visual_hash"] != nil {
		t.Fatalf("before the worker: %v", a["visual_hash"])
	}
	events := e.events(t, e.family)
	if n := processVisualHashes(t, e); n < 3 {
		t.Fatalf("settled %d", n)
	}
	if got := e.events(t, e.family); got < events+3 {
		t.Fatalf("events %d -> %d", events, got)
	}
	as := e.snapshotAssets(t, "viewer")
	hex := regexp.MustCompile(`^[0-9a-f]{16}$`)
	for _, id := range []string{big, small, other} {
		if s, _ := as[id]["visual_hash"].(string); !hex.MatchString(s) {
			t.Fatalf("%s visual_hash %v", id, as[id]["visual_hash"])
		}
	}
	if d := hamming(t, as[big]["visual_hash"], as[small]["visual_hash"]); d > 4 {
		t.Fatalf("same picture resized: %d bits apart", d)
	}
	if d := hamming(t, as[big]["visual_hash"], as[other]["visual_hash"]); d < 16 {
		t.Fatalf("different pictures: only %d bits apart", d)
	}
	if n := processVisualHashes(t, e); n != 0 {
		t.Fatalf("second run settled %d", n)
	}
}
