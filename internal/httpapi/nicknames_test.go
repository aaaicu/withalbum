package httpapi_test

import (
	"strings"
	"testing"
)

// Album nicknames (M108) on the aclEnv folder "family".

func (e *aclEnv) nick(t *testing.T, login, name string) reply {
	t.Helper()
	return e.asJSON(t, login, "PUT", "/api/v1/folders/"+e.family+"/nickname", `{"nickname":`+mustJSON(t, name)+`}`)
}

func (e *aclEnv) myNickname(t *testing.T, login string) any {
	t.Helper()
	return wantJSON(t, "album", e.as(t, login, "GET", "/api/v1/folders/"+e.family, nil, nil), 200)["my_nickname"]
}

func (e *aclEnv) memberNames(t *testing.T, login string) map[string]string {
	t.Helper()
	out := map[string]string{}
	m := wantJSON(t, "members", e.as(t, login, "GET", "/api/v1/folders/"+e.family+"/members", nil, nil), 200)
	for _, x := range m["members"].([]any) {
		x := x.(map[string]any)
		out[x["user_id"].(string)] = x["display_name"].(string)
	}
	return out
}

func TestAlbumNickname(t *testing.T) {
	e := newACLEnv(t)
	// Every member and the owner may set their own; outsiders and the
	// administrator do not see the album.
	for login, want := range map[string]int{"owner": 200, "contributor": 200, "viewer": 200, "uploader": 200, "outsider": 404, "root": 404} {
		if r := e.nick(t, login, login[:min(len(login), 7)]+"-n"); r.Status != want {
			t.Errorf("%s: %d %s, want %d", login, r.Status, r.Body, want)
		}
	}
	if got := e.myNickname(t, "viewer"); got != "viewer-n" {
		t.Fatalf("my_nickname = %v", got)
	}
	// Validation: trimmed, at most 12 characters, no control characters.
	for _, bad := range []string{strings.Repeat("가", 13), "a\nb"} {
		wantStatusReply(t, "bad "+bad, e.nick(t, "viewer", bad), 400)
	}
	if got := wantJSON(t, "trim", e.nick(t, "viewer", "  하린 아빠  "), 200); got["nickname"] != "하린 아빠" {
		t.Fatalf("trimmed: %v", got)
	}
	wantStatusReply(t, "missing", e.asJSON(t, "viewer", "PUT", "/api/v1/folders/"+e.family+"/nickname", `{}`), 400)
	// Taken: another member's nickname or account name, case ignored.
	for _, taken := range []string{"Contrib-N", "owner-n"} {
		r := e.nick(t, "viewer", taken)
		if r.Status != 409 || !strings.Contains(string(r.Body), "nickname_taken") {
			t.Fatalf("%s: %d %s", taken, r.Status, r.Body)
		}
	}
	e.nick(t, "contributor", "")
	wantStatusReply(t, "account name of another", e.nick(t, "viewer", "contributor"), 409)
	// One's own account name is fine.
	wantJSON(t, "own account name", e.nick(t, "viewer", "viewer"), 200)
	wantJSON(t, "set", e.nick(t, "viewer", "하린 아빠"), 200)

	// Shown inside the album: members, comments, mentions, likes.
	names := e.memberNames(t, "owner")
	if names[e.ids["viewer"]] != "하린 아빠" || names[e.ids["contributor"]] != "contributor" || names[e.ids["owner"]] != "owner-n" {
		t.Fatalf("members: %v", names)
	}
	c := e.comment(t, "viewer", "hi "+e.mention("owner"), e.ids["owner"])
	if c["author"].(map[string]any)["display_name"] != "하린 아빠" {
		t.Fatalf("author: %v", c["author"])
	}
	if seg := c["segments"].([]any)[1].(map[string]any); seg["text"] != "@owner-n" {
		t.Fatalf("mention: %v", c["segments"])
	}
	wantStatusReply(t, "like", e.asJSON(t, "viewer", "PUT", e.assetPath(e.photo)+"/likes/me", `{}`), 200)
	likes := wantJSON(t, "likes", e.as(t, "owner", "GET", e.assetPath(e.photo)+"/likes", nil, nil), 200)
	if l := likes["likes"].([]any)[0].(map[string]any); l["display_name"] != "하린 아빠" {
		t.Fatalf("likes: %v", likes)
	}
	act := wantJSON(t, "activity", e.as(t, "owner", "GET", "/api/v1/me/activity", nil, nil), 200)
	for _, it := range act["items"].([]any) {
		if a, ok := it.(map[string]any)["actor"].(map[string]any); ok && a["user_id"] == e.ids["viewer"] && a["display_name"] != "하린 아빠" {
			t.Fatalf("activity actor: %v", a)
		}
	}

	// The uploader name of the owner's photo follows, with an event.
	_, before := e.feed(t, "viewer")
	if a := before[e.photo].(map[string]any); a["uploaded_by_name"] != "owner-n" {
		t.Fatalf("uploaded_by_name: %v", a["uploaded_by_name"])
	}
	n := e.rows(t, "SELECT count(*) FROM folder_changes WHERE folder_id = ? AND asset_id = ? AND event_type = 'asset_updated'", e.family, e.photo)
	wantJSON(t, "owner renames", e.nick(t, "owner", "엄마"), 200)
	if m := e.rows(t, "SELECT count(*) FROM folder_changes WHERE folder_id = ? AND asset_id = ? AND event_type = 'asset_updated'", e.family, e.photo); m != n+1 {
		t.Fatalf("asset_updated events %d -> %d", n, m)
	}
	// The same again changes nothing.
	wantJSON(t, "same", e.nick(t, "owner", "엄마"), 200)
	if m := e.rows(t, "SELECT count(*) FROM folder_changes WHERE folder_id = ? AND asset_id = ? AND event_type = 'asset_updated'", e.family, e.photo); m != n+1 {
		t.Fatalf("unchanged nickname appended events")
	}

	// Other albums keep the account name.
	other := wantJSON(t, "second album", e.as(t, "owner", "POST", "/api/v1/folders", []byte(`{"name":"second"}`), nil), 201)["id"].(string)
	if got := wantJSON(t, "second", e.as(t, "owner", "GET", "/api/v1/folders/"+other, nil, nil), 200)["my_nickname"]; got != nil {
		t.Fatalf("other album my_nickname = %v", got)
	}

	// Clearing goes back to the account name.
	if got := wantJSON(t, "clear", e.nick(t, "viewer", ""), 200); got["nickname"] != "" {
		t.Fatalf("clear: %v", got)
	}
	if got := e.myNickname(t, "viewer"); got != nil {
		t.Fatalf("cleared my_nickname = %v", got)
	}
	if names := e.memberNames(t, "owner"); names[e.ids["viewer"]] != "viewer" {
		t.Fatalf("after clear: %v", names)
	}

	// Leaving or being removed drops the nickname.
	wantJSON(t, "set again", e.nick(t, "viewer", "잠깐"), 200)
	wantStatusReply(t, "remove", e.as(t, "owner", "DELETE", "/api/v1/folders/"+e.family+"/members/"+e.ids["viewer"], nil, nil), 204)
	if n := e.rows(t, "SELECT count(*) FROM album_nicknames WHERE folder_id = ? AND user_id = ?", e.family, e.ids["viewer"]); n != 0 {
		t.Fatalf("nickname kept after removal")
	}
	wantStatusReply(t, "leave", e.asJSON(t, "contributor", "POST", "/api/v1/folders/"+e.family+"/leave", `{}`), 204)
	if n := e.rows(t, "SELECT count(*) FROM album_nicknames WHERE folder_id = ? AND user_id = ?", e.family, e.ids["contributor"]); n != 0 {
		t.Fatalf("nickname kept after leaving")
	}
}

func TestAcceptInvitationWithNickname(t *testing.T) {
	e := newACLEnv(t)
	wantJSON(t, "owner", e.nick(t, "owner", "엄마"), 200)
	inv := e.invite(t, "outsider", "VIEWER")
	accept := func(body string) reply {
		return e.asJSON(t, "outsider", "POST", "/api/v1/invitations/"+inv+"/accept", body)
	}
	// Taken refuses the whole acceptance; nothing changes.
	r := accept(`{"nickname":"엄마"}`)
	if r.Status != 409 || !strings.Contains(string(r.Body), "nickname_taken") {
		t.Fatalf("taken: %d %s", r.Status, r.Body)
	}
	if n := e.rows(t, "SELECT count(*) FROM folder_members WHERE folder_id = ? AND user_id = ?", e.family, e.ids["outsider"]); n != 0 {
		t.Fatalf("member after refused acceptance")
	}
	wantStatusReply(t, "too long", accept(`{"nickname":"`+strings.Repeat("x", 13)+`"}`), 400)
	got := wantJSON(t, "accept", accept(`{"nickname":" 큰아들 지우 "}`), 200)
	if got["my_nickname"] != "큰아들 지우" {
		t.Fatalf("accept reply: %v", got)
	}
	if names := e.memberNames(t, "owner"); names[e.ids["outsider"]] != "큰아들 지우" {
		t.Fatalf("members: %v", names)
	}
}
