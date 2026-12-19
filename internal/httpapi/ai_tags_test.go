package httpapi_test

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/aaaicu/withalbum/internal/meta"
)

// tagsOf is GET /me/tags of login as asset id → tags (enabled reported).
func tagsOf(t *testing.T, e *aclEnv, login string) (bool, map[string][]string) {
	t.Helper()
	r := wantJSON(t, "tags "+login, e.as(t, login, "GET", "/api/v1/me/tags", nil, nil), 200)
	out := map[string][]string{}
	for _, it := range r["items"].([]any) {
		m := it.(map[string]any)
		var tags []string
		for _, x := range m["tags"].([]any) {
			tags = append(tags, x.(string))
		}
		sort.Strings(tags)
		out[m["asset_id"].(string)] = tags
	}
	return r["enabled"].(bool), out
}

func shaOf(t *testing.T, e *aclEnv, assetID string) string {
	t.Helper()
	var sha string
	if err := e.Meta.DB().QueryRow("SELECT original_sha256 FROM assets WHERE asset_id = ?", assetID).Scan(&sha); err != nil {
		t.Fatal(err)
	}
	return sha
}

// TestAITags (M120): tags are shown only to accounts that turned
// classification on, only for photos they can read and either uploaded or
// that sit in an album allowing the analysis of others' photos (the
// owner's setting); corrections are per account; deleting removes one's
// corrections and, when nobody uses classification, the analyzer's tags.
func TestAITags(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	mine := e.photo // uploaded by the owner
	theirs := wantJSON(t, "contributor upload", e.as(t, "contributor", "POST", f+"/assets", gradientJPEG(t, 64, 48, true, 80), map[string]string{"X-Filename": "c.jpg"}), 201)["asset_id"].(string)
	for id, tags := range map[string][]meta.AITag{mine: {{Tag: "food", Confidence: 0.9}, {Tag: "sea", Confidence: 0.7}}, theirs: {{Tag: "dog", Confidence: 0.8}}} {
		if err := e.Meta.SetAITags(t.Context(), shaOf(t, e, id), "test-model", tags); err != nil {
			t.Fatal(err)
		}
	}

	// Off by default: nothing, even for one's own photo.
	if on, got := tagsOf(t, e, "owner"); on || len(got) != 0 {
		t.Fatalf("off: %v %v", on, got)
	}
	settings := func(login string, body string) map[string]any {
		return wantJSON(t, "settings", e.as(t, login, "PATCH", "/api/v1/me/settings", []byte(body), jsonHdr), 200)
	}
	if s := settings("owner", `{"ai_classify": true}`); s["ai_classify"] != true || s["hide_my_location"] != false {
		t.Fatalf("settings %v", s)
	}
	settings("viewer", `{"ai_classify": true}`)
	settings("contributor", `{"ai_classify": true}`)

	// Only one's own photos while the album does not allow others'.
	if _, got := tagsOf(t, e, "owner"); !reflect.DeepEqual(got, map[string][]string{mine: {"food", "sea"}}) {
		t.Fatalf("owner, album not allowing others: %v", got)
	}
	if _, got := tagsOf(t, e, "viewer"); len(got) != 0 {
		t.Fatalf("viewer, album not allowing others: %v", got)
	}

	// The owner allows it: readers see every photo's tags; the folder says so.
	if r := e.as(t, "contributor", "PATCH", f, []byte(`{"analyze_others": true}`), jsonHdr); r.Status != 403 {
		t.Fatalf("contributor sets analyze_others: %d", r.Status)
	}
	if fo := wantJSON(t, "allow", e.as(t, "owner", "PATCH", f, []byte(`{"analyze_others": true}`), jsonHdr), 200); fo["analyze_others"] != true {
		t.Fatalf("folder %v", fo)
	}
	if _, got := tagsOf(t, e, "viewer"); !reflect.DeepEqual(got, map[string][]string{mine: {"food", "sea"}, theirs: {"dog"}}) {
		t.Fatalf("viewer, album allowing others: %v", got)
	}

	// Corrections are the viewer's own.
	put := func(login, asset, body string) reply {
		return e.as(t, login, "PUT", f+"/assets/"+asset+"/tags", []byte(body), jsonHdr)
	}
	if r := put("viewer", theirs, `{"add":["cat"],"remove":["dog"]}`); r.Status != 204 {
		t.Fatalf("edit: %d %s", r.Status, r.Body)
	}
	if _, got := tagsOf(t, e, "viewer"); !reflect.DeepEqual(got[theirs], []string{"cat"}) {
		t.Fatalf("viewer after edit: %v", got)
	}
	if _, got := tagsOf(t, e, "owner"); !reflect.DeepEqual(got[theirs], []string{"dog"}) {
		t.Fatalf("owner sees the viewer's edit: %v", got)
	}
	for _, bad := range []string{`{"add":[""]}`, `{"add":["a","a"]}`, `{"add":[" sea"]}`, `{"add":["x"],"remove":["x"]}`} {
		if r := put("viewer", theirs, bad); r.Status != 400 {
			t.Fatalf("%s: %d", bad, r.Status)
		}
	}
	if r := put("uploader", theirs, `{"add":["cat"]}`); r.Status != 403 {
		t.Fatalf("uploader edit: %d", r.Status)
	}
	if r := put("outsider", theirs, `{"add":["cat"]}`); r.Status != 404 {
		t.Fatalf("outsider edit: %d", r.Status)
	}

	// ETag.
	r := e.as(t, "viewer", "GET", "/api/v1/me/tags", nil, nil)
	if r2 := e.as(t, "viewer", "GET", "/api/v1/me/tags", nil, map[string]string{"If-None-Match": r.Header.Get("ETag")}); r2.Status != 304 {
		t.Fatalf("If-None-Match: %d", r2.Status)
	}

	// A photo in the trash disappears.
	if r := e.as(t, "owner", "DELETE", f+"/assets/"+theirs, nil, nil); r.Status/100 != 2 {
		t.Fatalf("remove: %d", r.Status)
	}
	if _, got := tagsOf(t, e, "viewer"); got[theirs] != nil {
		t.Fatalf("trashed photo still tagged: %v", got)
	}

	// Deleting: the viewer's corrections go; others still use it, so the
	// analyzer's tags stay. When the last one deletes, they go too.
	del := func(login string) map[string]any {
		return wantJSON(t, "delete "+login, e.as(t, login, "POST", "/api/v1/me/tags/delete", nil, nil), 200)
	}
	settings("viewer", `{"ai_classify": false}`)
	if d := del("viewer"); d["edits_deleted"] != 2.0 || d["tags_deleted"] != 0.0 {
		t.Fatalf("viewer delete %v", d)
	}
	settings("contributor", `{"ai_classify": false}`)
	settings("owner", `{"ai_classify": false}`)
	if d := del("owner"); d["tags_deleted"] != 3.0 {
		t.Fatalf("last delete %v", d)
	}
	var n int
	if err := e.Meta.DB().QueryRow("SELECT count(*) FROM ai_tags").Scan(&n); err != nil || n != 0 {
		t.Fatalf("ai_tags left %d %v", n, err)
	}
	_ = json.Valid
}
