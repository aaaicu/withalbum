package httpapi_test

import (
	"fmt"
	"testing"
)

// 2026-12-07: what the feed (/me/activity) keeps when the photo moves. Inside
// the album (a folder) the notification stays and names the same photo;
// moved to another album (the source keeps it only in its trash) or deleted,
// it leaves the feed, and it never points at the other album.
func TestActivityFollowsPhotoMoves(t *testing.T) {
	e := newACLEnv(t)
	f := "/api/v1/folders/" + e.family
	pic := wantJSON(t, "upload", e.upload(t, "owner", e.family, jpegBytes(t, 14, 14), "feed"), 201)["asset_id"].(string)
	wantJSON(t, "comment", e.asJSON(t, "contributor", "POST", e.assetPath(pic)+"/comments", commentBody(t, "바다 예쁘다")), 201)
	feed := func(what string) []any {
		t.Helper()
		return wantJSON(t, what, e.as(t, "owner", "GET", "/api/v1/me/activity", nil, nil), 200)["items"].([]any)
	}
	mine := func(items []any) []map[string]any {
		var out []map[string]any
		for _, x := range items {
			if m := x.(map[string]any); m["asset_id"] == pic {
				out = append(out, m)
			}
		}
		return out
	}
	if got := mine(feed("before")); len(got) != 1 || got[0]["folder_id"] != e.family {
		t.Fatalf("before: %v", got)
	}

	// Into a folder of the same album: same photo, same album.
	sf := wantJSON(t, "folder", e.asJSON(t, "owner", "POST", f+"/subfolders", `{"name":"바닷가"}`), 201)["id"].(string)
	wantJSON(t, "place", e.asJSON(t, "owner", "POST", f+"/move", `{"asset_ids":["`+pic+`"],"to":"`+sf+`"}`), 200)
	if got := mine(feed("in folder")); len(got) != 1 || got[0]["folder_id"] != e.family {
		t.Fatalf("in a folder: %v", got)
	}

	// To another album: gone from the feed, and nothing names the other album.
	other := wantJSON(t, "other", e.asJSON(t, "owner", "POST", "/api/v1/folders", `{"name":"아기 사진"}`), 201)["id"].(string)
	wantJSON(t, "move", e.asJSON(t, "owner", "POST", f+"/transfer",
		fmt.Sprintf(`{"mode":"move","to_folder_id":"%s","asset_ids":["%s"],"subfolder_ids":[]}`, other, pic)), 200)
	for _, x := range feed("after move") {
		m := x.(map[string]any)
		if m["asset_id"] == pic || m["folder_id"] == other {
			t.Fatalf("feed follows the photo after a move: %v", m)
		}
	}
}
