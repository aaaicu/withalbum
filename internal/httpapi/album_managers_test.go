package httpapi_test

import (
	"testing"
)

// M94: the owner makes a member a MANAGER, who renames the album, changes
// the roles of the other members (never the owner's or a manager's, never
// to MANAGER), invites named accounts and decides the proposals every
// member may make. Deleting, transferring, removing members and invite
// links stay the owner's.
func TestAlbumManagers(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family

	// Only the owner makes a manager.
	wantError(t, "contributor makes itself manager", e.asJSON(t, "contributor", "PATCH", f+"/members/"+e.ids["contributor"], `{"role":"MANAGER"}`), 403, "forbidden")
	m := wantJSON(t, "make manager", e.asJSON(t, "owner", "PATCH", f+"/members/"+e.ids["contributor"], `{"role":"MANAGER"}`), 200)
	// On the wire a manager is a CONTRIBUTOR with is_manager (older clients).
	if m["role"] != "CONTRIBUTOR" || m["is_manager"] != true {
		t.Fatalf("member %v", m)
	}
	if got := wantJSON(t, "manager's folder", e.as(t, "contributor", "GET", f, nil, nil), 200); got["role"] != "CONTRIBUTOR" || got["is_manager"] != true || got["can_upload"] != true || got["can_manage_assets"] != true {
		t.Fatalf("folder as manager %v", got)
	}

	// Rename: owner and manager; nobody else; hide_location stays the owner's.
	for _, login := range []string{"viewer", "uploader"} {
		wantError(t, "rename as "+login, e.asJSON(t, login, "PATCH", f, `{"name":"x"}`), 403, "forbidden")
	}
	wantError(t, "manager hides locations", e.asJSON(t, "contributor", "PATCH", f, `{"hide_location":true}`), 403, "forbidden")
	wantError(t, "manager renames and hides", e.asJSON(t, "contributor", "PATCH", f, `{"name":"x","hide_location":true}`), 403, "forbidden")
	wantError(t, "empty name", e.asJSON(t, "contributor", "PATCH", f, `{"name":"   "}`), 400, "invalid_folder_name")
	if got := wantJSON(t, "rename", e.asJSON(t, "contributor", "PATCH", f, `{"name":"  우리 가족 "}`), 200); got["name"] != "우리 가족" || got["is_manager"] != true {
		t.Fatalf("renamed %v", got)
	}
	if got := wantJSON(t, "viewer sees name", e.as(t, "viewer", "GET", f, nil, nil), 200); got["name"] != "우리 가족" || got["is_manager"] != nil {
		t.Fatalf("viewer %v", got)
	}
	wantJSON(t, "same name", e.asJSON(t, "owner", "PATCH", f, `{"name":"우리 가족"}`), 200)
	if n := e.audits(t, "folder.rename"); n != 1 {
		t.Fatalf("folder.rename audits %d", n)
	}

	// Roles: a manager changes the other members, not managers, not to MANAGER.
	if got := wantJSON(t, "manager changes viewer", e.asJSON(t, "contributor", "PATCH", f+"/members/"+e.ids["viewer"], `{"role":"CONTRIBUTOR"}`), 200); got["role"] != "CONTRIBUTOR" {
		t.Fatalf("viewer now %v", got)
	}
	wantError(t, "manager makes manager", e.asJSON(t, "contributor", "PATCH", f+"/members/"+e.ids["viewer"], `{"role":"MANAGER"}`), 403, "owner_only")
	wantError(t, "manager changes owner", e.asJSON(t, "contributor", "PATCH", f+"/members/"+e.ids["owner"], `{"role":"VIEWER"}`), 409, "target_is_owner")
	wantJSON(t, "second manager", e.asJSON(t, "owner", "PATCH", f+"/members/"+e.ids["viewer"], `{"role":"MANAGER"}`), 200)
	wantError(t, "manager changes manager", e.asJSON(t, "contributor", "PATCH", f+"/members/"+e.ids["viewer"], `{"role":"VIEWER"}`), 403, "owner_only")
	wantJSON(t, "owner unmakes", e.asJSON(t, "owner", "PATCH", f+"/members/"+e.ids["viewer"], `{"role":"VIEWER"}`), 200)

	// Owner-only operations stay the owner's.
	wantError(t, "manager removes", e.as(t, "contributor", "DELETE", f+"/members/"+e.ids["viewer"], nil, nil), 403, "forbidden")
	wantError(t, "manager deletes album", e.as(t, "contributor", "DELETE", f, nil, nil), 403, "forbidden")
	wantError(t, "manager invite links", e.as(t, "contributor", "GET", f+"/invite-links", nil, nil), 403, "forbidden")

	// Proposals: every member proposes; owner and managers decide.
	wantError(t, "bad role", e.asJSON(t, "viewer", "POST", f+"/invite-proposals", `{"invited_user_id":"`+e.ids["outsider"]+`","role":"MANAGER"}`), 400, "invalid_role")
	wantError(t, "propose member", e.asJSON(t, "viewer", "POST", f+"/invite-proposals", `{"invited_user_id":"`+e.ids["uploader"]+`","role":"VIEWER"}`), 409, "already_member")
	p := wantJSON(t, "propose", e.asJSON(t, "viewer", "POST", f+"/invite-proposals", `{"invited_user_id":"`+e.ids["outsider"]+`","role":"VIEWER"}`), 201)
	if p["status"] != "pending" || p["proposer_user_id"] != e.ids["viewer"] || p["role"] != "VIEWER" {
		t.Fatalf("proposal %v", p)
	}
	wantError(t, "propose twice", e.asJSON(t, "uploader", "POST", f+"/invite-proposals", `{"invited_user_id":"`+e.ids["outsider"]+`","role":"CONTRIBUTOR"}`), 409, "proposal_pending")
	for _, login := range []string{"viewer", "uploader"} {
		wantError(t, "list as "+login, e.as(t, login, "GET", f+"/invite-proposals", nil, nil), 403, "forbidden")
		wantError(t, "approve as "+login, e.as(t, login, "POST", f+"/invite-proposals/"+p["proposal_id"].(string)+"/approve", nil, nil), 403, "forbidden")
	}
	if l := wantJSON(t, "manager lists", e.as(t, "contributor", "GET", f+"/invite-proposals", nil, nil), 200)["proposals"].([]any); len(l) != 1 {
		t.Fatalf("proposals %v", l)
	}
	if mm := wantJSON(t, "members as manager", e.as(t, "contributor", "GET", f+"/members", nil, nil), 200); len(mm["proposals"].([]any)) != 1 || mm["invitations"] == nil {
		t.Fatalf("members as manager %v", mm)
	}
	if mm := wantJSON(t, "members as viewer", e.as(t, "viewer", "GET", f+"/members", nil, nil), 200); mm["proposals"] != nil || mm["invitations"] != nil {
		t.Fatalf("members as viewer %v", mm)
	}
	// Nothing granted before approval.
	wantError(t, "before approval", e.as(t, "outsider", "GET", f, nil, nil), 404, "folder_not_found")
	if l := wantJSON(t, "no invitation yet", e.as(t, "outsider", "GET", "/api/v1/invitations", nil, nil), 200)["invitations"].([]any); len(l) != 0 {
		t.Fatalf("invitations before approval %v", l)
	}
	a := wantJSON(t, "approve", e.asJSON(t, "contributor", "POST", f+"/invite-proposals/"+p["proposal_id"].(string)+"/approve", `{"role":"CONTRIBUTOR"}`), 200)
	if pr := a["proposal"].(map[string]any); pr["status"] != "approved" || pr["invitation_id"] == nil {
		t.Fatalf("approved %v", a)
	}
	wantError(t, "approve twice", e.as(t, "owner", "POST", f+"/invite-proposals/"+p["proposal_id"].(string)+"/approve", nil, nil), 404, "proposal_not_found")
	mine := wantJSON(t, "invitee sees it", e.as(t, "outsider", "GET", "/api/v1/invitations", nil, nil), 200)["invitations"].([]any)
	if len(mine) != 1 {
		t.Fatalf("invitations %v", mine)
	}
	inv := mine[0].(map[string]any)
	if inv["inviter_user_id"] != e.ids["viewer"] || inv["role"] != "CONTRIBUTOR" {
		t.Fatalf("invitation %v", inv)
	}
	if got := wantJSON(t, "accept", e.as(t, "outsider", "POST", "/api/v1/invitations/"+inv["id"].(string)+"/accept", nil, nil), 200); got["role"] != "CONTRIBUTOR" {
		t.Fatalf("accepted %v", got)
	}

	// A manager's own invitation is answerable like the owner's.
	id := wantJSON(t, "manager invites", e.asJSON(t, "contributor", "POST", f+"/invitations", `{"invited_user_id":"`+e.ids["root"]+`","role":"VIEWER"}`), 201)["id"].(string)
	if l := wantJSON(t, "root sees it", e.as(t, "root", "GET", "/api/v1/invitations", nil, nil), 200)["invitations"].([]any); len(l) != 1 {
		t.Fatalf("root invitations %v", l)
	}
	if r := e.as(t, "owner", "DELETE", f+"/invitations/"+id, nil, nil); r.Status != 204 {
		t.Fatalf("owner revokes manager's invitation: %d %s", r.Status, r.Body)
	}

	// Reject.
	q := wantJSON(t, "propose root", e.asJSON(t, "uploader", "POST", f+"/invite-proposals", `{"invited_user_id":"`+e.ids["root"]+`","role":"VIEWER"}`), 201)
	if got := wantJSON(t, "reject", e.as(t, "owner", "POST", f+"/invite-proposals/"+q["proposal_id"].(string)+"/reject", nil, nil), 200); got["status"] != "rejected" {
		t.Fatalf("rejected %v", got)
	}
	wantError(t, "reject twice", e.as(t, "contributor", "POST", f+"/invite-proposals/"+q["proposal_id"].(string)+"/reject", nil, nil), 404, "proposal_not_found")
	if n := e.audits(t, "invitation.propose"); n != 2 {
		t.Fatalf("invitation.propose audits %d", n)
	}
}
