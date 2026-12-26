package httpapi_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/aaaicu/withalbum/internal/httpapi"
)

// fakeClassifier answers /v1/classify with the tags of reply (by request
// count) and records how many images it got.
type fakeClassifier struct {
	mu     sync.Mutex
	got    int
	status int
	body   string
}

// model is what /healthz says: the model of the answers.
func (f *fakeClassifier) model() string {
	var m struct{ Model string }
	_ = json.Unmarshal([]byte(f.body), &m)
	return cmp.Or(m.Model, "test-siglip")
}

func (f *fakeClassifier) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == "GET" && r.URL.Path == "/healthz" {
		_, _ = fmt.Fprintf(w, `{"model":%q,"tags":["food"]}`, f.model())
		return
	}
	if r.URL.Path != "/v1/classify" || len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		w.WriteHeader(400)
		return
	}
	f.got++
	w.WriteHeader(f.status)
	_, _ = io.WriteString(w, f.body)
}

func (f *fakeClassifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got
}

func processClassify(t *testing.T, e *aclEnv) int {
	t.Helper()
	total := 0
	for {
		n, err := e.API.ProcessClassify(t.Context())
		if err != nil {
			t.Fatalf("ProcessClassify: %v", err)
		}
		total += n
		if n == 0 {
			return total
		}
	}
}

// TestClassify (M122): nothing is sent to the classifier before someone
// consents; then only the photos whose tags may be shown: the consenting
// account's own uploads, and others' photos once the owner allows it. The
// classifier's tags reach GET /me/tags; analysis reports what is left; a
// bad image is settled; a classifier error delays the photo.
func TestClassify(t *testing.T) {
	fc := &fakeClassifier{status: 200, body: `{"model":"test-siglip","tags":[{"tag":"food","confidence":0.8}]}`}
	srv := httptest.NewServer(fc)
	defer srv.Close()
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.ClassifierURL = srv.URL })
	f := "/api/v1/folders/" + e.family
	theirs := wantJSON(t, "contributor upload", e.as(t, "contributor", "POST", f+"/assets", gradientJPEG(t, 64, 48, true, 80), map[string]string{"X-Filename": "c.jpg"}), 201)["asset_id"].(string)

	// Nobody uses classification: nothing is sent.
	if n := processClassify(t, e); n != 0 || fc.count() != 0 {
		t.Fatalf("before consent: settled %d, sent %d", n, fc.count())
	}
	// The owner turns it on: only the owner's own photo is sent.
	wantJSON(t, "on", e.as(t, "owner", "PATCH", "/api/v1/me/settings", []byte(`{"ai_classify": true}`), jsonHdr), 200)
	tags := wantJSON(t, "tags", e.as(t, "owner", "GET", "/api/v1/me/tags", nil, nil), 200)
	if a := tags["analysis"].(map[string]any); a["available"] != true || a["pending"] != 1.0 {
		t.Fatalf("analysis before: %v", a)
	}
	if n := processClassify(t, e); n != 1 || fc.count() != 1 {
		t.Fatalf("owner's photo: settled %d, sent %d", n, fc.count())
	}
	if _, got := tagsOf(t, e, "owner"); !reflect.DeepEqual(got, map[string][]string{e.photo: {"food"}}) {
		t.Fatalf("owner tags %v", got)
	}
	tags = wantJSON(t, "tags", e.as(t, "owner", "GET", "/api/v1/me/tags", nil, nil), 200)
	if a := tags["analysis"].(map[string]any); a["pending"] != 0.0 {
		t.Fatalf("analysis after: %v", a)
	}

	// Others' photos only once the owner allows it; a classifier error
	// delays the photo (not sent again at once), a bad image settles it.
	wantJSON(t, "allow", e.as(t, "owner", "PATCH", f, []byte(`{"analyze_others": true}`), jsonHdr), 200)
	fc.mu.Lock()
	fc.status, fc.body = 503, `{"error":"busy"}`
	fc.mu.Unlock()
	if n := processClassify(t, e); n != 1 || fc.count() != 2 {
		t.Fatalf("busy: settled %d, sent %d", n, fc.count())
	}
	if n := processClassify(t, e); n != 0 || fc.count() != 2 {
		t.Fatalf("delayed photo sent again: settled %d, sent %d", n, fc.count())
	}
	if _, err := e.Meta.DB().Exec("UPDATE blobs SET ai_next_at = NULL"); err != nil {
		t.Fatal(err)
	}
	fc.mu.Lock()
	fc.status, fc.body = 422, `{"error":"unreadable_image"}`
	fc.mu.Unlock()
	if n := processClassify(t, e); n != 1 {
		t.Fatalf("bad image: settled %d", n)
	}
	var state string
	if err := e.Meta.DB().QueryRow("SELECT b.ai_state FROM blobs b JOIN assets a ON a.original_sha256 = b.sha256 WHERE a.asset_id = ?", theirs).Scan(&state); err != nil || state != "failed" {
		t.Fatalf("state %q %v", state, err)
	}
}

// TestClassifyRejectsBadReplies: tags that are not short lower-case words
// or confidences outside 0..1 are not stored.
func TestClassifyRejectsBadReplies(t *testing.T) {
	fc := &fakeClassifier{status: 200, body: `{"model":"m","tags":[{"tag":"<script>","confidence":0.9}]}`}
	srv := httptest.NewServer(fc)
	defer srv.Close()
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.ClassifierURL = srv.URL })
	wantJSON(t, "on", e.as(t, "owner", "PATCH", "/api/v1/me/settings", []byte(`{"ai_classify": true}`), jsonHdr), 200)
	processClassify(t, e)
	var n int
	if err := e.Meta.DB().QueryRow("SELECT count(*) FROM ai_tags").Scan(&n); err != nil || n != 0 {
		t.Fatalf("stored %d tags %v", n, err)
	}
}

// TestClassifyPendingIgnoresPhotosWithoutPreview: a photo whose preview is
// not ready (or never will be) is not counted as waiting for the
// classifier, so apps do not show "analyzing" forever.
func TestClassifyPendingIgnoresPhotosWithoutPreview(t *testing.T) {
	fc := &fakeClassifier{status: 200, body: `{"model":"m","tags":[]}`}
	srv := httptest.NewServer(fc)
	defer srv.Close()
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.ClassifierURL = srv.URL })
	if _, err := e.Meta.DB().Exec("UPDATE assets SET preview_ready = 0, preview_state = 'unsupported'"); err != nil {
		t.Fatal(err)
	}
	wantJSON(t, "on", e.as(t, "owner", "PATCH", "/api/v1/me/settings", []byte(`{"ai_classify": true}`), jsonHdr), 200)
	tags := wantJSON(t, "tags", e.as(t, "owner", "GET", "/api/v1/me/tags", nil, nil), 200)
	if a := tags["analysis"].(map[string]any); a["pending"] != 0.0 {
		t.Fatalf("analysis %v", a)
	}
	if n := processClassify(t, e); n != 0 || fc.count() != 0 {
		t.Fatalf("settled %d, sent %d", n, fc.count())
	}
}

func (e *aclEnv) analysis(t *testing.T) map[string]any {
	t.Helper()
	return wantJSON(t, "tags", e.as(t, "owner", "GET", "/api/v1/me/tags", nil, nil), 200)["analysis"].(map[string]any)
}

// TestClassifierChanges (M139): with another model every photo is analyzed
// again, also those that had no tag or could not be read, and the old tags
// go; the account's own corrections stay. The first classifier's image is
// not used any more, and the apps hear that it is outdated.
func TestClassifierChanges(t *testing.T) {
	fc := &fakeClassifier{status: 200, body: `{"model":"one","tags":[{"tag":"food","confidence":0.8}]}`}
	set := func(status int, body string) {
		fc.mu.Lock()
		defer fc.mu.Unlock()
		fc.status, fc.body = status, body
	}
	srv := httptest.NewServer(fc)
	defer srv.Close()
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.ClassifierURL = srv.URL })
	f := "/api/v1/folders/" + e.family
	up := func(i int) string {
		return wantJSON(t, "upload", e.as(t, "owner", "POST", f+"/assets", gradientJPEG(t, 64+i, 48, true, 80), map[string]string{"X-Filename": "p.jpg"}), 201)["asset_id"].(string)
	}
	wantJSON(t, "on", e.as(t, "owner", "PATCH", "/api/v1/me/settings", []byte(`{"ai_classify": true}`), jsonHdr), 200)
	if a := e.analysis(t); a["available"] != true || a["outdated"] != false {
		t.Fatalf("not asked yet: %v", a)
	}
	processClassify(t, e)
	plain := up(1)
	set(200, `{"model":"one","tags":[]}`)
	processClassify(t, e)
	broken := up(2)
	set(422, `{"model":"one","error":"unreadable_image"}`)
	processClassify(t, e)
	wantStatusReply(t, "correct", e.as(t, "owner", "PUT", e.assetPath(plain)+"/tags", []byte(`{"add":["sea"]}`), jsonHdr), 204)
	if _, got := tagsOf(t, e, "owner"); !reflect.DeepEqual(got, map[string][]string{e.photo: {"food"}, plain: {"sea"}}) {
		t.Fatalf("model one: %v", got)
	}
	sent := fc.count()
	if n := processClassify(t, e); n != 0 || fc.count() != sent {
		t.Fatalf("same model: settled %d, sent %d", n, fc.count()-sent)
	}

	// Another model: seen by the worker by itself, while nothing is pending.
	set(200, `{"model":"two","tags":[{"tag":"dog","confidence":0.7}]}`)
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); e.API.RunClassify(ctx) }()
	want := map[string][]string{e.photo: {"dog"}, plain: {"dog", "sea"}, broken: {"dog"}}
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		if _, got := tagsOf(t, e, "owner"); reflect.DeepEqual(got, want) {
			break
		} else if time.Since(start) > 30*time.Second {
			t.Fatalf("model two: %v, want %v", got, want)
		}
	}
	stop()
	<-ended

	// The image of before M139 (kept by who updates the server only).
	e2 := newACLEnvWith(t, func(c *httpapi.Config) { c.ClassifierURL = srv.URL })
	set(200, `{"model":"siglip-base-p16-224-int8","tags":[{"tag":"cat","confidence":0.9}]}`)
	wantJSON(t, "on", e2.as(t, "owner", "PATCH", "/api/v1/me/settings", []byte(`{"ai_classify": true}`), jsonHdr), 200)
	sent = fc.count()
	if n, err := e2.API.ProcessClassify(t.Context()); err == nil || n != 0 || fc.count() != sent {
		t.Fatalf("old image: %d, %v, sent %d", n, err, fc.count()-sent)
	}
	if a := e2.analysis(t); a["available"] != true || a["outdated"] != true || a["pending"] != 1.0 {
		t.Fatalf("old image: %v", a)
	}
	// Rebuilt.
	set(200, `{"model":"two","tags":[]}`)
	if n := processClassify(t, e2); n != 1 {
		t.Fatalf("rebuilt: settled %d", n)
	}
	if a := e2.analysis(t); a["available"] != true || a["outdated"] != false || a["pending"] != 0.0 {
		t.Fatalf("rebuilt: %v", a)
	}
}

// A classifier that is configured but does not run (compose.yaml always
// names it) is not there: the apps must not say "analyzing" for ever.
func TestClassifierNotRunning(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	e := newACLEnvWith(t, func(c *httpapi.Config) { c.ClassifierURL = srv.URL })
	wantJSON(t, "on", e.as(t, "owner", "PATCH", "/api/v1/me/settings", []byte(`{"ai_classify": true}`), jsonHdr), 200)
	if _, err := e.API.ProcessClassify(t.Context()); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("ProcessClassify = %v", err)
	}
	if a := e.analysis(t); a["available"] != false || a["outdated"] != false {
		t.Fatalf("analysis %v", a)
	}
}
