package httpapi_test

import (
	"fmt"
	"strings"
	"testing"
)

func familyAsset(t *testing.T, e *aclEnv, login, content string) string {
	t.Helper()
	up := uploadTo(t, e.Raw, e.family, []byte(content), map[string]string{"Authorization": "Bearer " + e.tokens[login]})
	if up.Status != 201 {
		t.Fatalf("upload %d %s", up.Status, up.Body)
	}
	return wantJSON(t, "upload", up, 201)["asset_id"].(string)
}

func TestFavoritesArePrivate(t *testing.T) {
	e := newACLEnv(t)
	base := "/api/v1/folders/" + e.family
	a := familyAsset(t, e, "contributor", "first")
	b := familyAsset(t, e, "contributor", "second")
	before := string(e.as(t, "owner", "GET", base+"/assets", nil, nil).Body)
	fav := func(login, asset, method string) map[string]any {
		t.Helper()
		return wantJSON(t, method+" "+login, e.as(t, login, method, base+"/assets/"+asset+"/favorite", nil, nil), 200)
	}
	if m := fav("viewer", a, "PUT"); m["favorite"] != true || m["changed"] != true || m["favorited_at"] == nil {
		t.Fatalf("put %v", m)
	}
	if m := fav("viewer", a, "PUT"); m["changed"] != false {
		t.Fatalf("again %v", m)
	}
	fav("viewer", b, "PUT")
	fav("owner", a, "PUT")
	list := func(login, q string) (ids []string, m map[string]any) {
		t.Helper()
		m = wantJSON(t, "list", e.as(t, login, "GET", "/api/v1/me/favorites"+q, nil, nil), 200)
		for _, it := range m["items"].([]any) {
			ids = append(ids, it.(map[string]any)["asset_id"].(string))
		}
		return ids, m
	}
	if ids, _ := list("viewer", ""); fmt.Sprint(ids) != fmt.Sprint([]string{b, a}) {
		t.Fatalf("viewer %v", ids)
	}
	ids, m := list("viewer", "?limit=1")
	if len(ids) != 1 || ids[0] != b || m["has_more"] != true {
		t.Fatalf("page %v", m)
	}
	if ids, m := list("viewer", "?limit=1&cursor="+m["next_cursor"].(string)); len(ids) != 1 || ids[0] != a || m["has_more"] != false {
		t.Fatalf("page 2 %v", m)
	}
	if ids, _ := list("contributor", ""); len(ids) != 0 {
		t.Fatalf("somebody else's favorites %v", ids)
	}
	// Nobody else notices: no event, activity, audit row or asset change.
	if after := string(e.as(t, "owner", "GET", base+"/assets", nil, nil).Body); after != before {
		t.Fatalf("assets changed\n%s\n%s", before, after)
	}
	if n := len(wantJSON(t, "activity", e.as(t, "contributor", "GET", "/api/v1/me/activity", nil, nil), 200)["items"].([]any)); n != 0 {
		t.Fatalf("%d activity items", n)
	}
	if e.audits(t, "asset.favorite") != 0 {
		t.Fatal("audited")
	}
	wantError(t, "unknown", e.as(t, "viewer", "PUT", base+"/assets/nope/favorite", nil, nil), 404, "asset_not_found")
	wantError(t, "uploader", e.as(t, "uploader", "PUT", base+"/assets/"+a+"/favorite", nil, nil), 403, "forbidden")
	if m := fav("viewer", b, "DELETE"); m["favorite"] != false || m["favorited_at"] != nil || m["changed"] != true {
		t.Fatalf("delete %v", m)
	}
	if m := fav("viewer", b, "DELETE"); m["changed"] != false {
		t.Fatalf("delete again %v", m)
	}
	// Hidden from a viewer: not listed; shown again: back.
	wantJSON(t, "hide", e.asJSON(t, "owner", "PATCH", base+"/assets/"+a, `{"hidden":true}`), 200)
	if ids, _ := list("viewer", ""); len(ids) != 0 {
		t.Fatalf("hidden %v", ids)
	}
	if ids, _ := list("owner", ""); len(ids) != 1 {
		t.Fatalf("owner %v", ids)
	}
	wantJSON(t, "show", e.asJSON(t, "owner", "PATCH", base+"/assets/"+a, `{"hidden":false}`), 200)
	if ids, _ := list("viewer", ""); len(ids) != 1 {
		t.Fatalf("shown %v", ids)
	}
	// Leaving the album takes them along.
	if r := e.asJSON(t, "viewer", "POST", base+"/leave", `{}`); r.Status != 204 {
		t.Fatal(r.Status)
	}
	e.setMember(t, "viewer", "VIEWER")
	if ids, _ := list("viewer", ""); len(ids) != 0 {
		t.Fatalf("after rejoining %v", ids)
	}
}

func TestCommentThreads(t *testing.T) {
	e := newACLEnv(t)
	a := familyAsset(t, e, "contributor", "thread")
	base := "/api/v1/folders/" + e.family + "/assets/" + a + "/comments"
	post := func(login, body, parent string) string {
		t.Helper()
		j := `{"body":"` + body + `"`
		if parent != "" {
			j += `,"parent_id":"` + parent + `"`
		}
		return wantJSON(t, body, e.asJSON(t, login, "POST", base, j+`}`), 201)["id"].(string)
	}
	list := func(login, q string) []map[string]any {
		t.Helper()
		var out []map[string]any
		for _, c := range wantJSON(t, "list", e.as(t, login, "GET", base+q, nil, nil), 200)["comments"].([]any) {
			out = append(out, c.(map[string]any))
		}
		return out
	}
	bodies := func(cs []map[string]any) string {
		var out []string
		for _, c := range cs {
			s := c["body"].(string)
			if c["parent_id"] != nil {
				s = ">" + s
			}
			if c["deleted"] == true {
				s += "(deleted)"
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	one := post("owner", "one", "")
	two := post("viewer", "two", "")
	r1 := post("viewer", "r1", one)
	r2 := post("owner", "r2", r1) // a reply to a reply joins the thread
	post("owner", "r3", two)
	if got := bodies(list("viewer", "")); got != "one >r1 >r2 two >r3" {
		t.Fatalf("thread order: %s", got)
	}
	for _, c := range list("viewer", "") {
		if c["body"] == "r2" && c["parent_id"] != one {
			t.Fatalf("parent %v", c["parent_id"])
		}
	}
	// Every page boundary.
	var paged []map[string]any
	q := "?limit=1"
	for range 9 {
		m := wantJSON(t, "page", e.as(t, "viewer", "GET", base+q, nil, nil), 200)
		for _, c := range m["comments"].([]any) {
			paged = append(paged, c.(map[string]any))
		}
		if m["has_more"] != true {
			break
		}
		q = "?limit=1&cursor=" + m["next_cursor"].(string)
	}
	if got := bodies(paged); got != "one >r1 >r2 two >r3" {
		t.Fatalf("paged: %s", got)
	}
	wantError(t, "unknown parent", e.asJSON(t, "viewer", "POST", base, `{"body":"x","parent_id":"`+strings.Repeat("0", 32)+`"}`), 404, "comment_not_found")
	other := familyAsset(t, e, "owner", "other photo")
	wantError(t, "parent on another photo", e.asJSON(t, "viewer", "POST", strings.Replace(base, a, other, 1), `{"body":"x","parent_id":"`+one+`"}`), 404, "comment_not_found")

	// Likes.
	like := func(login, id, method string) map[string]any {
		t.Helper()
		return wantJSON(t, "like", e.as(t, login, method, base+"/"+id+"/likes/me", nil, nil), 200)
	}
	if m := like("viewer", one, "PUT"); m["like_count"] != 1.0 || m["liked_by_me"] != true || m["changed"] != true {
		t.Fatalf("like %v", m)
	}
	like("viewer", one, "PUT")
	if m := like("contributor", one, "PUT"); m["like_count"] != 2.0 {
		t.Fatalf("second like %v", m)
	}
	if c := list("owner", "")[0]; c["like_count"] != 2.0 || c["liked_by_me"] != false {
		t.Fatalf("shown %v", c)
	}
	if m := wantJSON(t, "likers", e.as(t, "owner", "GET", base+"/"+one+"/likes", nil, nil), 200); len(m["likes"].([]any)) != 2 {
		t.Fatalf("likers %v", m)
	}
	wantError(t, "uploader", e.as(t, "uploader", "PUT", base+"/"+one+"/likes/me", nil, nil), 403, "forbidden")
	like("contributor", one, "DELETE")

	// Activity: owner's own comments got replies and a like; the viewer
	// commented on the contributor's photo.
	kinds := func(login string) string {
		t.Helper()
		var out []string
		for _, it := range wantJSON(t, "activity", e.as(t, login, "GET", "/api/v1/me/activity", nil, nil), 200)["items"].([]any) {
			m := it.(map[string]any)
			s := m["type"].(string)
			if m["reply_to_me"] == true {
				s += "!"
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	if got := kinds("owner"); got != "comment_like reply! thread" {
		t.Fatalf("owner's activity: %s", got)
	}
	if got := kinds("viewer"); got != "reply! thread" {
		t.Fatalf("viewer's activity: %s", got)
	}
	if got := kinds("contributor"); got != "comment comment comment comment comment" {
		t.Fatalf("contributor's activity: %s", got)
	}

	// Deleting a comment with replies leaves its place, without its text,
	// author and likes; the last reply takes it along.
	del := func(login, id string) {
		t.Helper()
		if r := e.as(t, login, "DELETE", base+"/"+id, nil, nil); r.Status != 204 {
			t.Fatalf("delete %d %s", r.Status, r.Body)
		}
	}
	del("owner", one)
	cs := list("viewer", "")
	if got := bodies(cs); got != "(deleted) >r1 >r2 two >r3" {
		t.Fatalf("after delete: %s", got)
	}
	if c := cs[0]; c["author"] != nil || c["like_count"] != 0.0 || c["can_delete"] != false || c["can_edit"] != false {
		t.Fatalf("place %v", c)
	}
	if n := wantJSON(t, "count", e.as(t, "viewer", "GET", base, nil, nil), 200)["comment_count"]; n != 4.0 {
		t.Fatalf("count %v", n)
	}
	wantError(t, "edit the place", e.asJSON(t, "owner", "PATCH", base+"/"+one, `{"body":"x"}`), 404, "comment_not_found")
	wantError(t, "like the place", e.as(t, "viewer", "PUT", base+"/"+one+"/likes/me", nil, nil), 404, "comment_not_found")
	wantError(t, "delete the place", e.as(t, "owner", "DELETE", base+"/"+one, nil, nil), 404, "comment_not_found")
	post("viewer", "r4", r2) // the thread goes on
	del("viewer", r1)
	del("owner", r2)
	if got := bodies(list("viewer", "")); got != "(deleted) >r4 two >r3" {
		t.Fatalf("thread without root: %s", got)
	}
	for _, c := range list("viewer", "") {
		if c["body"] == "r4" {
			del("viewer", c["id"].(string))
		}
	}
	if got := bodies(list("viewer", "")); got != "two >r3" {
		t.Fatalf("place is gone: %s", got)
	}
	if e.audits(t, "comment.like") != 2 || e.audits(t, "comment.unlike") != 1 {
		t.Fatal("audit rows")
	}
}

// Deleting an account takes its comments, likes and favorites; others'
// replies stay under the empty place.
func TestAccountDeletionKeepsReplies(t *testing.T) {
	e := newACLEnv(t)
	a := familyAsset(t, e, "owner", "account")
	base := "/api/v1/folders/" + e.family + "/assets/" + a
	post := func(login, body, parent string) string {
		t.Helper()
		return wantJSON(t, body, e.asJSON(t, login, "POST", base+"/comments", `{"body":"`+body+`","parent_id":"`+parent+`"}`), 201)["id"].(string)
	}
	mine := post("viewer", "gone", "")
	post("owner", "stays", mine)
	alone := post("viewer", "alone", "")
	post("viewer", "own reply", alone)
	wantJSON(t, "like", e.as(t, "viewer", "PUT", base+"/comments/"+mine+"/likes/me", nil, nil), 200)
	wantJSON(t, "favorite", e.as(t, "viewer", "PUT", base+"/favorite", nil, nil), 200)
	r := e.asJSON(t, "viewer", "POST", "/api/v1/me/delete", `{"current_password":"`+userPassword+`"}`)
	if r.Status/100 != 2 {
		t.Fatalf("delete account %d %s", r.Status, r.Body)
	}
	var got []string
	for _, c := range wantJSON(t, "list", e.as(t, "owner", "GET", base+"/comments", nil, nil), 200)["comments"].([]any) {
		m := c.(map[string]any)
		got = append(got, fmt.Sprintf("%v/%v/%v", m["body"], m["deleted"], m["author"] == nil))
	}
	if strings.Join(got, " ") != "/true/true stays/false/false" {
		t.Fatalf("%q", got)
	}
}
