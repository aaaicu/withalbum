package httpapi_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	geo "github.com/aaaicu/withalbum/internal/capturetime/geotest"
	"github.com/aaaicu/withalbum/internal/meta"
	"github.com/aaaicu/withalbum/internal/storage"
)

// familyPicture is a made-up photo: patches of colour that are the place
// (seed), and a figure standing at step.
func familyPicture(t *testing.T, w, h int, seed uint64, step, quality int) []byte {
	t.Helper()
	r := rand.New(rand.NewPCG(seed, 7))
	var patch [12][16]color.RGBA
	for y := range patch {
		for x := range patch[y] {
			patch[y][x] = color.RGBA{uint8(40 + r.IntN(180)), uint8(40 + r.IntN(180)), uint8(40 + r.IntN(180)), 255}
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := patch[y*12/h][x*16/w]
			if fx, fy := x*64/w, y*48/h; fx >= 20+step && fx < 26+step && fy > 20 && fy < 44 {
				c = color.RGBA{230, 30, 30, 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// takenBy adds what a camera writes: its name and the time.
func takenBy(jpg []byte, at string) []byte {
	tiff := geo.TIFFIFD0(binary.BigEndian, []geo.Entry{geo.ASCII(0x010F, "Phone"), geo.ASCII(0x0110, "One")},
		[]geo.Entry{geo.ASCII(0x9003, at), geo.ASCII(0x9011, "+09:00")})
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{0xFF, 0xD8, 0xFF, 0xE1}, binary.BigEndian.AppendUint16(nil, uint16(len(app1)+2))...)
	return append(append(out, app1...), jpg[2:]...)
}

func (e *aclEnv) photoGroups(t *testing.T, login string) (groups []string, pending int) {
	t.Helper()
	m := wantJSON(t, "photo groups", e.as(t, login, "GET", "/api/v1/folders/"+e.family+"/photo-groups", nil, nil), 200)
	wantKeys(t, "photo groups", m, "groups", "pending")
	groups = []string{}
	for _, g := range m["groups"].([]any) {
		v := g.(map[string]any)
		wantKeys(t, "group", v, "kind", "asset_ids")
		groups = append(groups, v["kind"].(string)+strings.ReplaceAll(fmt.Sprint(v["asset_ids"]), "[", " ["))
	}
	return groups, int(m["pending"].(float64))
}

// TestPhotoGroups (M138): a photo and what a messenger made of it are the
// same; another pose a second later is not, only similar; another place is
// neither. The numbers are kept, follow a removal and a remade preview,
// and a VIEWER hears nothing of a hidden photo.
func TestPhotoGroups(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	up := func(name string, body []byte) string {
		return wantJSON(t, "upload "+name, e.as(t, "owner", "POST", f+"/assets", body, map[string]string{"X-Filename": name}), 201)["asset_id"].(string)
	}
	photo := up("photo", takenBy(familyPicture(t, 1600, 1200, 1, 0, 90), "2026:12:24 10:00:00"))
	pose := up("pose", takenBy(familyPicture(t, 1600, 1200, 1, 2, 90), "2026:12:24 10:00:01"))
	place := up("place", takenBy(familyPicture(t, 1600, 1200, 2, 0, 90), "2026:12:24 10:00:03"))
	sent := up("sent", familyPicture(t, 800, 600, 1, 0, 60))
	up("later", takenBy(familyPicture(t, 1600, 1200, 1, 4, 90), "2026:12:24 11:00:00"))

	if g, pending := e.photoGroups(t, "viewer"); len(g) != 0 || pending < 5 {
		t.Fatalf("before the workers: %v, %d pending", g, pending)
	}
	processCaptures(t, e)
	processVisualHashes(t, e)
	if g, pending := e.photoGroups(t, "viewer"); len(g) != 0 || pending == 0 {
		t.Fatalf("before the comparison: %v, %d pending", g, pending)
	}
	n, err := e.API.ProcessPhotoPairs(t.Context(), e.family)
	if err != nil || n == 0 {
		t.Fatalf("ProcessPhotoPairs = %d, %v", n, err)
	}
	same := func(a, b string) string { return fmt.Sprintf("same [%s %s]", min(a, b), max(a, b)) }
	want := []string{same(photo, sent), fmt.Sprintf("similar [%s %s]", photo, pose)}
	for _, login := range []string{"owner", "contributor", "viewer"} {
		if g, pending := e.photoGroups(t, login); !reflect.DeepEqual(g, want) || pending != 0 {
			t.Fatalf("%s: %v, %d pending, want %v (place %s)", login, g, pending, want, place)
		}
	}
	wantError(t, "uploader", e.as(t, "uploader", "GET", f+"/photo-groups", nil, nil), 403, "forbidden")
	if n, err := e.API.ProcessPhotoPairs(t.Context(), e.family); err != nil || n != 0 {
		t.Fatalf("a second run compared %d, %v", n, err)
	}

	// Hidden from the viewer: no trace of it.
	e.hide(t, "owner", photo, true)
	if g, _ := e.photoGroups(t, "viewer"); len(g) != 0 {
		t.Fatalf("viewer hears of a hidden photo: %v", g)
	}
	if g, _ := e.photoGroups(t, "contributor"); !reflect.DeepEqual(g, want) {
		t.Fatalf("contributor: %v", g)
	}
	e.hide(t, "owner", photo, false)

	// Removed photos leave the groups; without the original the copy is
	// just a photo without a time.
	wantStatusReply(t, "remove", e.as(t, "owner", "DELETE", e.assetPath(photo), nil, nil), 204)
	if g, pending := e.photoGroups(t, "owner"); len(g) != 0 || pending != 0 {
		t.Fatalf("after the removal: %v, %d pending", g, pending)
	}
	wantJSON(t, "restore", e.as(t, "owner", "POST", f+"/trash/"+photo+"/restore", nil, nil), 200)
	if g, _ := e.photoGroups(t, "owner"); !reflect.DeepEqual(g, want) {
		t.Fatalf("after the restore: %v", g)
	}

	// Measured by an older method: compared again.
	if _, err := e.Meta.DB().Exec("UPDATE photo_pairs SET method = 0"); err != nil {
		t.Fatal(err)
	}
	if g, pending := e.photoGroups(t, "owner"); len(g) != 0 || pending == 0 {
		t.Fatalf("old numbers used: %v, %d pending", g, pending)
	}
	if n, err := e.API.ProcessPhotoPairs(t.Context(), e.family); err != nil || n == 0 {
		t.Fatalf("again: %d, %v", n, err)
	}
	if g, _ := e.photoGroups(t, "owner"); !reflect.DeepEqual(g, want) {
		t.Fatalf("again: %v", g)
	}

	// Pairs of originals that are gone are pruned.
	total := e.rows(t, "SELECT count(*) FROM photo_pairs")
	if n, err := e.Meta.PrunePhotoPairs(t.Context()); err != nil || n != 0 {
		t.Fatalf("pruned %d of %d, %v", n, total, err)
	}
	if _, err := e.Meta.DB().Exec("UPDATE blobs SET reclaimed_at = '2026-12-27T00:00:00Z' WHERE sha256 = (SELECT original_sha256 FROM assets WHERE asset_id = ?)", sent); err != nil {
		t.Fatal(err)
	}
	if n, err := e.Meta.PrunePhotoPairs(t.Context()); err != nil || n == 0 || int(n) >= total {
		t.Fatalf("pruned %d of %d, %v", n, total, err)
	}
}

// The worker finds the albums that changed by itself.
func TestRunPhotoPairs(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	for i := range 2 {
		wantJSON(t, "upload", e.as(t, "owner", "POST", f+"/assets", takenBy(familyPicture(t, 800, 600, 1, 2*i, 90), fmt.Sprintf("2026:12:24 10:00:0%d", i)), map[string]string{"X-Filename": "p.jpg"}), 201)
	}
	processCaptures(t, e)
	processVisualHashes(t, e)
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); e.API.RunPhotoPairs(ctx) }()
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		if g, pending := e.photoGroups(t, "viewer"); len(g) == 1 && pending == 0 {
			break
		} else if time.Since(start) > 30*time.Second {
			t.Fatalf("groups %v, %d pending", g, pending)
		}
	}
	stop()
	<-ended
}

// Without the storage nothing is recorded.
func TestPhotoPairsWithoutStorage(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	for i := range 2 {
		wantJSON(t, "upload", e.as(t, "owner", "POST", f+"/assets", takenBy(familyPicture(t, 800, 600, 1, i, 90), fmt.Sprintf("2026:12:24 10:00:0%d", i)), map[string]string{"X-Filename": "p.jpg"}), 201)
	}
	processCaptures(t, e)
	processVisualHashes(t, e)
	if err := os.Remove(filepath.Join(e.Root, storage.MarkerName)); err != nil {
		t.Fatal(err)
	}
	if n, err := e.API.ProcessPhotoPairs(t.Context(), e.family); err == nil || n != 0 || e.rows(t, "SELECT count(*) FROM photo_pairs") != 0 {
		t.Fatalf("without storage: %d, %v", n, err)
	}
}

// TestTrashManyAssets (M138): up to 500 photos go to the trash and come
// back in one request each; what is not there any more is skipped, each
// one is in the feed and the audit log.
func TestTrashManyAssets(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	var all []string
	for i := range 4 {
		all = append(all, wantJSON(t, "upload", e.upload(t, "owner", e.family, gradientJPEG(t, 100+i, 80, false, 80), fmt.Sprint("k", i)), 201)["asset_id"].(string))
	}
	body := func(ids ...string) string { return `{"asset_ids":["` + strings.Join(ids, `","`) + `"]}` }
	for login, want := range map[string]int{"viewer": 403, "uploader": 403, "outsider": 404, "root": 404} {
		for _, p := range []string{"/trash", "/trash/restore"} {
			if r := e.asJSON(t, login, "POST", f+p, body(all[0])); r.Status != want {
				t.Fatalf("%s as %s: %d", p, login, r.Status)
			}
		}
	}
	unknown := strings.Repeat("0", 32)
	events, removals := e.events(t, e.family), e.audits(t, "asset.remove")
	m := wantJSON(t, "remove", e.asJSON(t, "contributor", "POST", f+"/trash", body(all[0], all[1], all[1], unknown, e.other, all[2])), 200)
	if m["assets_to_trash"] != 3.0 {
		t.Fatalf("removed %v", m)
	}
	if n := e.events(t, e.family) - events; n != 3 {
		t.Fatalf("%d events", n)
	}
	if n := e.audits(t, "asset.remove") - removals; n != 3 {
		t.Fatalf("%d audit rows", n)
	}
	left := e.snap(t, "viewer", e.family)
	if left[all[0]] != nil || left[all[2]] != nil || left[all[3]] == nil {
		t.Fatalf("left %v", ids(left))
	}
	if n := e.rows(t, "SELECT count(*) FROM folder_assets WHERE asset_id = ? AND removed_at IS NULL", e.other); n != 1 {
		t.Fatal("a photo of another album was removed")
	}

	// One of them was uploaded again meanwhile: it stays in the trash.
	wantJSON(t, "again", e.upload(t, "owner", e.family, gradientJPEG(t, 101, 80, false, 80), "again"), 201)
	m = wantJSON(t, "restore", e.asJSON(t, "owner", "POST", f+"/trash/restore", body(all[0], all[1], all[2], all[3], unknown)), 200)
	if m["assets_restored"] != 2.0 {
		t.Fatalf("restored %v", m)
	}
	if left = e.snap(t, "viewer", e.family); left[all[0]] == nil || left[all[1]] != nil || left[all[2]] == nil {
		t.Fatalf("after the restore %v", ids(left))
	}

	// The limits hold.
	many := slices.Repeat([]string{unknown}, meta.MaxMoveItems+1)
	for _, p := range []string{"/trash", "/trash/restore"} {
		wantError(t, "none", e.asJSON(t, "owner", "POST", f+p, `{"asset_ids":[]}`), 400, "invalid_request")
		wantError(t, "too many", e.asJSON(t, "owner", "POST", f+p, body(many...)), 400, "invalid_request")
		wantJSON(t, "500", e.asJSON(t, "owner", "POST", f+p, body(many[1:]...)), 200)
	}
}
