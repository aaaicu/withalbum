package httpapi_test

import (
	"strings"
	"testing"

	"github.com/aaaicu/withalbum/internal/auth/password"
	"github.com/aaaicu/withalbum/internal/auth/ratelimit"
	"github.com/aaaicu/withalbum/internal/users"
)

// M66/M67: accounts without a password, and deleting one's own account.

func (e *authEnv) signUpMember(t *testing.T, sub, name, nonce, token string) string {
	t.Helper()
	r := e.signUp(t, token, nonce, name)
	wantStatus(t, "sign up "+sub, r, 201, "")
	return r.body["access_token"].(string)
}

func TestPasswordlessAccountKeepsItsLastSignIn(t *testing.T) {
	e, ti := newSignInEnv(t, true, ratelimit.Config{IPBurst: 1000, PairFailures: 100, AccountFailures: 100})
	_, link := e.inviteLink(t)
	n := e.nonce(t)
	access := e.signUpMember(t, "g-a", link, n, namedToken(ti, "g-a", "a@gmail.example", "가", n))
	me := e.call(t, "GET", "/api/v1/me", nil, bearer(access))
	if me.body["has_password"] != false {
		t.Fatalf("me %s", me.raw)
	}
	wantStatus(t, "unlink the only way in", e.call(t, "DELETE", "/api/v1/me/sign-ins/google", nil, bearer(access)), 409, "last_sign_in")
	wantStatus(t, "unlink what is not linked", e.call(t, "DELETE", "/api/v1/me/sign-ins/apple", nil, bearer(access)), 404, "not_found")
	// A member made by the administrator has a password and may unlink.
	m, _ := e.mustLogin(t, "member", userPassword)
	if me := e.call(t, "GET", "/api/v1/me", nil, bearer(m)); me.body["has_password"] != true {
		t.Fatalf("member %s", me.raw)
	}
	// An administrator's reset gives the account a password.
	id := me.body["user"].(map[string]any)["user_id"].(string)
	h := func() string { h, _ := password.Hash("another-long-password-9", fastParams); return h }()
	if err := e.users.SetPassword(t.Context(), id, h, users.Console); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.users.Get(t.Context(), id); !u.HasPassword {
		t.Fatal("has_password after a reset")
	}
}

func TestDeleteAccount(t *testing.T) {
	e, ti := newSignInEnv(t, true, ratelimit.Config{IPBurst: 1000, PairFailures: 100, AccountFailures: 100})
	folder, link := e.inviteLink(t)
	n := e.nonce(t)
	access := e.signUpMember(t, "g-a", link, n, namedToken(ti, "g-a", "a@gmail.example", "지울 이름", n))
	me := e.call(t, "GET", "/api/v1/me", nil, bearer(access))
	id := me.body["user"].(map[string]any)["user_id"].(string)

	del := func(body map[string]any) resp {
		t.Helper()
		return e.call(t, "POST", "/api/v1/me/delete", body, bearer(access))
	}
	info := e.call(t, "GET", "/api/v1/me/delete", nil, bearer(access))
	wantStatus(t, "info", info, 200, "")
	if info.body["owned_albums"] != float64(0) || info.body["last_admin"] != false {
		t.Fatalf("info %s", info.raw)
	}
	wantStatus(t, "session only", del(map[string]any{}), 400, "invalid_request")
	wantStatus(t, "wrong-password", del(map[string]any{"current_password": "not it"}), 403, "invalid_credentials")
	n = e.nonce(t)
	wantStatus(t, "bad token", del(map[string]any{"provider": "google", "id_token": "x.y.z", "nonce": n}), 400, "invalid_identity_token")
	// A valid token of somebody else's Google account.
	n = e.nonce(t)
	wantStatus(t, "other identity", del(map[string]any{"provider": "google", "id_token": googleToken(ti, "g-b", n), "nonce": n}), 403, "identity_not_linked")

	// Owning an album: refused unless the albums go too, before the nonce is spent.
	if _, err := e.db.Exec("UPDATE users SET can_create_albums = 1 WHERE user_id = ?", id); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "own album", e.call(t, "POST", "/api/v1/folders", map[string]string{"name": "내 앨범"}, bearer(access)), 201, "")
	wantStatus(t, "archived album", e.call(t, "POST", "/api/v1/folders", map[string]string{"name": "보관"}, bearer(access)), 201, "")
	if _, err := e.db.Exec("UPDATE folders SET archived_at = created_at WHERE folder_name = '보관'"); err != nil {
		t.Fatal(err)
	}
	n = e.nonce(t)
	tok := googleToken(ti, "g-a", n)
	wantStatus(t, "owns albums", del(map[string]any{"provider": "google", "id_token": tok, "nonce": n}), 409, "owns_albums")

	// A comment, a like and a mention by others.
	seed := []string{
		"INSERT INTO blobs (sha256, bytes, mime_type, relative_path, verified_at) SELECT '" + strings.Repeat("a", 64) + "', 1, 'image/jpeg', 'x', 'x'",
		"INSERT INTO assets (asset_id, original_sha256, original_filename, media_kind, uploaded_by_user_id) VALUES ('as1', '" + strings.Repeat("a", 64) + "', 'a.jpg', 'image', '" + id + "')",
		"INSERT INTO folder_assets (folder_id, asset_id, added_by_user_id) VALUES ('" + folder + "', 'as1', '" + id + "')",
		"INSERT INTO asset_likes (folder_id, asset_id, user_id, created_at) VALUES ('" + folder + "', 'as1', '" + id + "', 'x')",
		"INSERT INTO asset_comments (comment_id, folder_id, asset_id, author_user_id, body, created_at) VALUES ('" + strings.Repeat("c", 32) + "', '" + folder + "', 'as1', '" + id + "', '댓글', 'x')",
		"INSERT INTO asset_comments (comment_id, folder_id, asset_id, author_user_id, body, created_at) VALUES ('" + strings.Repeat("d", 32) + "', '" + folder + "', 'as1', '" + e.admin.ID + "', '<@" + id + ">', 'x')",
		"INSERT INTO comment_mentions (comment_id, user_id, display_name) VALUES ('" + strings.Repeat("d", 32) + "', '" + id + "', '지울 이름')",
	}
	for _, q := range seed {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	wantStatus(t, "delete", del(map[string]any{"provider": "google", "id_token": tok, "nonce": n, "delete_albums": true, "delete_uploads": true}), 204, "")

	wantStatus(t, "session ended", e.call(t, "GET", "/api/v1/me", nil, bearer(access)), 401, "unauthorized")
	n = e.nonce(t)
	wantStatus(t, "sign in", e.signIn(t, "google", googleToken(ti, "g-a", n), n), 401, "identity_not_linked")
	count := func(q string, want int) {
		t.Helper()
		var got int
		if err := e.db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %d, %v; want %d", q, got, err, want)
		}
	}
	for _, q := range []string{
		"SELECT count(*) FROM user_identities WHERE user_id = '" + id + "'",
		"SELECT count(*) FROM folder_members WHERE user_id = '" + id + "'",
		"SELECT count(*) FROM asset_likes WHERE user_id = '" + id + "'",
		"SELECT count(*) FROM asset_comments WHERE author_user_id = '" + id + "'",
		"SELECT count(*) FROM comment_mentions WHERE display_name = '지울 이름'",
		"SELECT count(*) FROM users WHERE display_name = '지울 이름'",
		"SELECT count(*) FROM devices WHERE user_id = '" + id + "' AND device_name = 'Phone'",
		"SELECT count(*) FROM folders WHERE owner_user_id = '" + id + "' AND deleted_at IS NULL",
		"SELECT count(*) FROM folder_assets WHERE asset_id = 'as1' AND removed_at IS NULL",
	} {
		count(q, 0)
	}
	count("SELECT count(*) FROM folder_changes WHERE event_type = 'asset_removed' AND asset_id = 'as1'", 1)
	count("SELECT count(*) FROM audit_log WHERE action = 'account.delete' AND result = 'allowed'", 1)

	// It is gone for the administrator too and cannot come back.
	admin, _ := e.mustLogin(t, "root", adminPassword)
	wantStatus(t, "admin get", e.call(t, "GET", "/api/v1/admin/users/"+id, nil, bearer(admin)), 404, "")
	if l := e.call(t, "GET", "/api/v1/admin/users", nil, bearer(admin)); strings.Contains(l.raw, id) {
		t.Fatalf("list %s", l.raw)
	}
	if _, err := e.db.Exec("UPDATE users SET status = 'active' WHERE user_id = ?", id); err == nil {
		t.Fatal("a deleted account was enabled")
	}
	// The same Google account may sign up again, as a new account.
	_, link = e.inviteLink(t)
	n = e.nonce(t)
	again := e.signUp(t, googleToken(ti, "g-a", n), n, link)
	wantStatus(t, "sign up again", again, 201, "")
	if again.body["user"].(map[string]any)["user_id"] == id {
		t.Fatal("the deleted account came back")
	}
}

func TestDeleteAccountLastAdminAndPassword(t *testing.T) {
	e, _ := newSignInEnv(t, true, ratelimit.Config{IPBurst: 1000, PairFailures: 100, AccountFailures: 100})
	admin, _ := e.mustLogin(t, "root", adminPassword)
	wantStatus(t, "last admin", e.call(t, "POST", "/api/v1/me/delete", map[string]any{"current_password": adminPassword}, bearer(admin)), 409, "last_admin")
	m, _ := e.mustLogin(t, "member", userPassword)
	wantStatus(t, "member", e.call(t, "POST", "/api/v1/me/delete", map[string]any{"current_password": userPassword}, bearer(m)), 204, "")
	wantStatus(t, "login", e.login(t, "member", userPassword, "ios"), 401, "invalid_credentials")
}

// TestAdminDeletesUser (M83): an administrator deletes another account with
// its own password; owned albums only when asked; never itself or the last
// administrator; a USER cannot.
func TestAdminDeletesUser(t *testing.T) {
	e, _ := newSignInEnv(t, true, ratelimit.Config{IPBurst: 1000, PairFailures: 100, AccountFailures: 100})
	admin, _ := e.mustLogin(t, "root", adminPassword)
	m, _ := e.mustLogin(t, "member", userPassword)
	me := e.call(t, "GET", "/api/v1/me", nil, bearer(m))
	id := me.body["user"].(map[string]any)["user_id"].(string)
	del := func(tok, uid string, body map[string]any) resp {
		t.Helper()
		return e.call(t, "POST", "/api/v1/admin/users/"+uid+"/delete", body, bearer(tok))
	}
	wantStatus(t, "by a user", del(m, e.admin.ID, map[string]any{"current_password": userPassword}), 403, "")
	wantStatus(t, "self", del(admin, e.admin.ID, map[string]any{"current_password": adminPassword}), 409, "cannot_delete_self")
	wantStatus(t, "unknown", del(admin, strings.Repeat("0", 32), map[string]any{"current_password": adminPassword}), 404, "")
	wantStatus(t, "no password", del(admin, id, map[string]any{}), 400, "invalid_request")

	if _, err := e.db.Exec("UPDATE users SET can_create_albums = 1 WHERE user_id = ?", id); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "own album", e.call(t, "POST", "/api/v1/folders", map[string]string{"name": "멤버 앨범"}, bearer(m)), 201, "")
	info := e.call(t, "GET", "/api/v1/admin/users/"+id+"/delete", nil, bearer(admin))
	wantStatus(t, "info", info, 200, "")
	if info.body["owned_albums"] != float64(1) || info.body["last_admin"] != false || info.body["self"] != false {
		t.Fatalf("info %s", info.raw)
	}
	wantStatus(t, "owns albums", del(admin, id, map[string]any{"current_password": adminPassword}), 409, "owns_albums")
	wantStatus(t, "wrong password", del(admin, id, map[string]any{"current_password": "not it", "delete_albums": true}), 403, "invalid_credentials")
	r := del(admin, id, map[string]any{"current_password": adminPassword, "delete_albums": true})
	if r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	wantStatus(t, "session ended", e.call(t, "GET", "/api/v1/me", nil, bearer(m)), 401, "unauthorized")
	wantStatus(t, "login", e.login(t, "member", userPassword, "ios"), 401, "invalid_credentials")
	wantStatus(t, "gone", e.call(t, "GET", "/api/v1/admin/users/"+id, nil, bearer(admin)), 404, "")
	wantStatus(t, "again", del(admin, id, map[string]any{"current_password": adminPassword}), 404, "")
	var n int
	if err := e.db.QueryRow("SELECT count(*) FROM folders WHERE owner_user_id = ? AND deleted_at IS NULL", id).Scan(&n); err != nil || n != 0 {
		t.Fatalf("albums %d %v", n, err)
	}
	if err := e.db.QueryRow("SELECT count(*) FROM audit_log WHERE action = 'account.delete_by_admin' AND actor_user_id = ?", e.admin.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit %d %v", n, err)
	}
	// The administrator still works.
	wantStatus(t, "admin still in", e.call(t, "GET", "/api/v1/me", nil, bearer(admin)), 200, "")
}

// One administrator may delete another while one remains; the deleted
// administrator's sessions end.
func TestAdminDeletesAdmin(t *testing.T) {
	e, _ := newSignInEnv(t, true, ratelimit.Config{IPBurst: 1000, PairFailures: 100, AccountFailures: 100})
	admin, _ := e.mustLogin(t, "root", adminPassword)
	m, _ := e.mustLogin(t, "member", userPassword)
	me := e.call(t, "GET", "/api/v1/me", nil, bearer(m))
	id := me.body["user"].(map[string]any)["user_id"].(string)
	if _, err := e.db.Exec("UPDATE users SET server_role = 'SERVER_ADMIN' WHERE user_id = ?", id); err != nil {
		t.Fatal(err)
	}
	m, _ = e.mustLogin(t, "member", userPassword)
	wantStatus(t, "other admin", e.call(t, "POST", "/api/v1/admin/users/"+e.admin.ID+"/delete", map[string]any{"current_password": userPassword}, bearer(m)), 204, "")
	wantStatus(t, "deleted admin's session", e.call(t, "GET", "/api/v1/me", nil, bearer(admin)), 401, "unauthorized")
}

// M145: an account without a password sets its first one with a fresh ID
// token of its own linked identity, and nothing else.
func TestFirstPassword(t *testing.T) {
	e, ti := newSignInEnv(t, true, ratelimit.Config{IPBurst: 1000, PairFailures: 100, AccountFailures: 100})
	_, link := e.inviteLink(t)
	n := e.nonce(t)
	access := e.signUpMember(t, "g-a", link, n, namedToken(ti, "g-a", "a@gmail.example", "가", n))
	n = e.nonce(t)
	other := e.signIn(t, "google", googleToken(ti, "g-a", n), n).body["access_token"].(string)
	me := e.call(t, "GET", "/api/v1/me", nil, bearer(access))
	login := me.body["user"].(map[string]any)["login_name"].(string)
	const first = "first password-1"
	set := func(tok string, body map[string]any) resp {
		t.Helper()
		return e.call(t, "POST", "/api/v1/me/password", body, bearer(tok))
	}
	proof := func(sub, pw string) map[string]any {
		n := e.nonce(t)
		return map[string]any{"new_password": pw, "provider": "google", "id_token": googleToken(ti, sub, n), "nonce": n}
	}

	wantStatus(t, "session only", set(access, map[string]any{"new_password": first}), 403, "invalid_credentials")
	wantStatus(t, "weak", set(access, proof("g-a", "short")), 400, "invalid_password")
	wantStatus(t, "bad token", set(access, map[string]any{"new_password": first, "provider": "google", "id_token": "x.y.z", "nonce": e.nonce(t)}), 400, "invalid_identity_token")
	wantStatus(t, "another person's Google", set(access, proof("g-b", first)), 403, "identity_not_linked")
	both := proof("g-a", first)
	both["current_password"] = "x"
	wantStatus(t, "both proofs", set(access, both), 400, "invalid_request")
	if r := e.login(t, login, first, "ios"); r.status == 200 {
		t.Fatal("a refused request set the password")
	}

	ok := proof("g-a", first)
	wantStatus(t, "set", set(access, ok), 204, "")
	if me := e.call(t, "GET", "/api/v1/me", nil, bearer(access)); me.body["has_password"] != true {
		t.Fatalf("me %s", me.raw)
	}
	wantStatus(t, "the other device stays signed in", e.call(t, "GET", "/api/v1/me", nil, bearer(other)), 200, "")
	e.mustLogin(t, login, first)
	n = e.nonce(t)
	wantStatus(t, "Google still signs in", e.signIn(t, "google", googleToken(ti, "g-a", n), n), 200, "")
	if e.auditRows(t, "account.password_set", "allowed") != 1 {
		t.Fatal("not audited")
	}

	// Once there is a password, only the current one changes it.
	wantStatus(t, "again", set(access, proof("g-a", "second password-2")), 409, "password_exists")
	m, _ := e.mustLogin(t, "member", userPassword)
	wantStatus(t, "an account with a password", set(m, proof("g-a", "second password-2")), 409, "password_exists")
	e.mustLogin(t, login, first)
	wantStatus(t, "change", set(access, map[string]any{"current_password": first, "new_password": "second password-2"}), 204, "")
}
