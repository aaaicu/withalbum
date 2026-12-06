package httpapi_test

import "testing"

// TestInviteByEmail (2026-12-07): an invitation or a proposal may name the
// invitee by e-mail — the account's login name or the e-mail of its linked
// Google or Apple sign-in, exact and case-insensitive. Unknown addresses
// are the same 404 as unknown codes; an address two accounts answer to is
// refused.
func TestInviteByEmail(t *testing.T) {
	e := newACLEnv(t)
	db := e.Meta.DB()
	if _, err := db.Exec("INSERT INTO user_identities (provider, subject, user_id, email, linked_at) VALUES ('google', 'g-out', ?, 'Out.Sider@Gmail.com', 't')", e.ids["outsider"]); err != nil {
		t.Fatal(err)
	}
	f := "/api/v1/folders/" + e.family
	m := wantJSON(t, "invite by google e-mail", e.asJSON(t, "owner", "POST", f+"/invitations", `{"invited_email":" out.sider@gmail.com ","role":"VIEWER"}`), 201)
	if m["invitee_user_id"] != e.ids["outsider"] {
		t.Fatalf("invitation %v", m)
	}
	wantError(t, "unknown", e.asJSON(t, "owner", "POST", f+"/invitations", `{"invited_email":"nobody@example.com","role":"VIEWER"}`), 404, "invitee_not_found")
	wantError(t, "both", e.asJSON(t, "owner", "POST", f+"/invitations", `{"invited_email":"a@b.c","invited_user_id":"x","role":"VIEWER"}`), 400, "invalid_request")
	wantError(t, "not an address", e.asJSON(t, "owner", "POST", f+"/invitations", `{"invited_email":"hello","role":"VIEWER"}`), 400, "invalid_email")

	// The login name is an address too.
	if _, err := db.Exec("UPDATE users SET login_name = 'Uploader@Example.com' WHERE user_id = ?", e.ids["uploader"]); err != nil {
		t.Fatal(err)
	}
	wantError(t, "already member", e.asJSON(t, "owner", "POST", f+"/invitations", `{"invited_email":"uploader@example.com","role":"VIEWER"}`), 409, "already_member")
	// Two accounts answer to one address: refused.
	if _, err := db.Exec("UPDATE user_identities SET email = 'uploader@example.com' WHERE subject = 'g-out'"); err != nil {
		t.Fatal(err)
	}
	wantError(t, "ambiguous", e.asJSON(t, "owner", "POST", f+"/invitations", `{"invited_email":"uploader@example.com","role":"VIEWER"}`), 409, "invitee_ambiguous")
	// A disabled account cannot be invited by e-mail either.
	if _, err := db.Exec("UPDATE user_identities SET email = 'gone@example.com' WHERE subject = 'g-out'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE users SET status = 'disabled' WHERE user_id = ?", e.ids["outsider"]); err != nil {
		t.Fatal(err)
	}
	wantError(t, "disabled", e.asJSON(t, "owner", "POST", f+"/invitations", `{"invited_email":"gone@example.com","role":"VIEWER"}`), 404, "invitee_not_found")
	if _, err := db.Exec("UPDATE users SET status = 'active' WHERE user_id = ?", e.ids["outsider"]); err != nil {
		t.Fatal(err)
	}
	// A member proposes by e-mail (outsider's pending invitation was revoked first).
	wantStatusReply(t, "revoke", e.as(t, "owner", "DELETE", f+"/invitations/"+m["id"].(string), nil, nil), 204)
	p := wantJSON(t, "propose by e-mail", e.asJSON(t, "viewer", "POST", f+"/invite-proposals", `{"invited_email":"GONE@example.com","role":"VIEWER"}`), 201)
	if p["invited_user_id"] != e.ids["outsider"] {
		t.Fatalf("proposal %v", p)
	}
}
