package httpapi_test

import (
	"strings"
	"testing"
)

func TestReports(t *testing.T) {
	e := newACLEnv(t)
	base := "/api/v1/folders/" + e.family
	up := uploadTo(t, e.Raw, e.family, []byte("report me"), map[string]string{"Authorization": "Bearer " + e.tokens["contributor"]})
	if up.Status != 201 {
		t.Fatalf("upload %d %s", up.Status, up.Body)
	}
	asset := wantJSON(t, "assets", e.as(t, "owner", "GET", base+"/assets", nil, nil), 200)["assets"].([]any)[0].(map[string]any)["id"].(string)
	cm := wantJSON(t, "comment", e.asJSON(t, "contributor", "POST", base+"/assets/"+asset+"/comments", `{"body":"나쁜 말"}`), 201)
	comment := cm["comment_id"]
	if comment == nil {
		comment = cm["id"]
	}

	body := `{"asset_id":"` + asset + `","comment_id":"` + comment.(string) + `","reason":"harassment","note":" 도와주세요 "}`
	for name, bad := range map[string]string{
		"reason": `{"asset_id":"` + asset + `","reason":"x"}`, "asset": `{"reason":"spam"}`,
		"note": `{"asset_id":"` + asset + `","reason":"spam","note":"` + strings.Repeat("가", 501) + `"}`,
	} {
		wantError(t, name, e.asJSON(t, "viewer", "POST", base+"/reports", bad), 400, "invalid_report")
	}
	wantError(t, "unknown asset", e.asJSON(t, "viewer", "POST", base+"/reports", `{"asset_id":"nope","reason":"spam"}`), 404, "asset_not_found")
	wantError(t, "unknown comment", e.asJSON(t, "viewer", "POST", base+"/reports", `{"asset_id":"`+asset+`","comment_id":"nope","reason":"spam"}`), 404, "comment_not_found")
	for range 2 { // the second changes nothing
		if r := e.asJSON(t, "viewer", "POST", base+"/reports", body); r.Status != 204 {
			t.Fatalf("report %d %s", r.Status, r.Body)
		}
	}
	if r := e.asJSON(t, "viewer", "POST", base+"/reports", `{"asset_id":"`+asset+`","reason":"privacy"}`); r.Status != 204 {
		t.Fatalf("photo report %d %s", r.Status, r.Body)
	}
	wantError(t, "uploader", e.asJSON(t, "uploader", "POST", base+"/reports", body), 403, "forbidden")
	wantError(t, "only the owner reads", e.as(t, "contributor", "GET", base+"/reports", nil, nil), 403, "forbidden")

	list := e.as(t, "owner", "GET", base+"/reports", nil, nil)
	items := wantJSON(t, "list", list, 200)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items %v", items)
	}
	first := items[0].(map[string]any)
	if first["reason"] != "harassment" || first["note"] != "도와주세요" || first["target_user_id"] != e.ids["contributor"] || first["comment_id"] != comment {
		t.Fatalf("report %v", first)
	}
	if strings.Contains(string(list.Body), e.ids["viewer"]) {
		t.Fatal("the reporter is shown to the owner")
	}
	if r := e.as(t, "owner", "POST", base+"/reports/"+first["report_id"].(string)+"/resolve", nil, nil); r.Status != 204 {
		t.Fatalf("resolve %d %s", r.Status, r.Body)
	}
	wantError(t, "resolved", e.as(t, "owner", "POST", base+"/reports/"+first["report_id"].(string)+"/resolve", nil, nil), 404, "report_not_found")
	if e.audits(t, "content.report") != 2 || e.audits(t, "content.report_resolve") != 1 {
		t.Fatal("audit rows")
	}
	// Deleting the photo takes its report off the list.
	if r := e.as(t, "owner", "DELETE", base+"/assets/"+asset, nil, nil); r.Status != 204 {
		t.Fatalf("delete %d", r.Status)
	}
	if n := len(wantJSON(t, "list", e.as(t, "owner", "GET", base+"/reports", nil, nil), 200)["items"].([]any)); n != 0 {
		t.Fatalf("%d reports after the photo went", n)
	}
}

func TestLeaveAlbum(t *testing.T) {
	e := newACLEnv(t)
	path := "/api/v1/folders/" + e.family + "/leave"
	wantError(t, "owner", e.asJSON(t, "owner", "POST", path, `{}`), 403, "forbidden")
	for _, login := range []string{"viewer", "uploader", "contributor"} {
		if r := e.as(t, login, "POST", path, nil, nil); r.Status != 415 {
			t.Fatalf("%s without a body: %d", login, r.Status)
		}
		if r := e.asJSON(t, login, "POST", path, `{}`); r.Status != 204 {
			t.Fatalf("%s leaves: %d %s", login, r.Status, r.Body)
		}
		wantError(t, "gone", e.asJSON(t, login, "POST", path, `{}`), 404, "folder_not_found")
	}
	if e.audits(t, "member.leave") != 3 {
		t.Fatal("audit rows")
	}
}
