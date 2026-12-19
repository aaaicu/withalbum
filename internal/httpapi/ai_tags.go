package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/aaaicu/withalbum/internal/authz"
)

// Automatic classification (M120, feature ai_tags). Tags belong to the
// bytes of an original; who sees them is decided when they are read
// (meta.AITags.VisibleTags): an account that turned classification on
// sees the tags of the photos it can read now and either uploaded itself
// or that sit in an album whose owner allows the analysis of other
// members' photos (analyze_others). Apps build the "auto classified"
// views from GET /me/tags; the asset JSON and the feed do not carry tags.

// tagEditLimit bounds tag corrections per account.
var tagEditLimit = limitClass{name: "tag_edit", burst: 60, every: time.Second}

// maxTagsPerEdit bounds one PUT .../tags.
const maxTagsPerEdit = 20

func (s *Server) aiTagRoutes(rt *router) {
	rt.handle("GET /api/v1/me/tags", s.myTags)
	rt.handle("POST /api/v1/me/tags/delete", s.deleteMyAIData)
	rt.handleAlbum("PUT /api/v1/folders/{folderID}/assets/{assetID}/tags", s.editTags)
}

type assetTagsJSON struct {
	FolderID string   `json:"folder_id"`
	AssetID  string   `json:"asset_id"`
	Tags     []string `json:"tags"`
}

// myTags: GET /me/tags, the tags the caller may see now, with an ETag
// (If-None-Match → 304). enabled false (and no items) while the caller's
// ai_classify setting is off.
func (s *Server) myTags(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	on, err := s.aiTags.AIClassify(r.Context(), id.UserID)
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	items := []assetTagsJSON{}
	// analysis (M122): whether a classifier is configured, and how many
	// of the caller's visible photos it has not looked at yet.
	analysis := map[string]any{"available": s.ClassifierEnabled(), "pending": 0}
	if on {
		pending, err := s.aiTags.AnalysisPending(r.Context(), id.UserID)
		if err != nil {
			metaReadFailed(w, err)
			return
		}
		analysis["pending"] = pending
		list, err := s.aiTags.VisibleTags(r.Context(), id.UserID)
		if err != nil {
			metaReadFailed(w, err)
			return
		}
		for _, a := range list {
			items = append(items, assetTagsJSON{FolderID: a.FolderID, AssetID: a.AssetID, Tags: a.Tags})
		}
	}
	body, err := json.Marshal(map[string]any{"enabled": on, "items": items, "analysis": analysis})
	if err != nil {
		writeFailed(w, "tags", err, "internal_error")
		return
	}
	sum := sha256.Sum256(body)
	tag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(body, '\n'))
}

// deleteMyAIData: POST /me/tags/delete, when the caller turns
// classification off and chooses to delete: its own corrections, and every
// analyzer tag when no other account uses classification.
func (s *Server) deleteMyAIData(w http.ResponseWriter, r *http.Request) {
	id, _ := IdentityFrom(r.Context())
	if !s.storageReady(w) {
		return
	}
	edits, tags, err := s.aiTags.DeleteAIData(r.Context(), id.UserID)
	if err != nil {
		writeFailed(w, "delete ai data", err, "metadata_write_failed")
		return
	}
	jsonReply(w, 200, map[string]any{"edits_deleted": edits, "tags_deleted": tags})
}

// validTag: 1-64 bytes, no control characters, trimmed.
func validTag(t string) bool {
	return t != "" && len(t) <= 64 && strings.TrimSpace(t) == t && plainLabel(t)
}

// editTags: PUT .../assets/{assetID}/tags {"add": [...], "remove": [...]},
// the caller's own corrections for the bytes of the asset (every album
// holding them), readers only. 204.
func (s *Server) editTags(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// An empty edit only checks the asset (204 or 404).
	if len(req.Add)+len(req.Remove) > maxTagsPerEdit {
		errorReply(w, 400, "invalid_tags")
		return
	}
	seen := map[string]bool{}
	for _, t := range append(append([]string{}, req.Add...), req.Remove...) {
		if !validTag(t) || seen[t] {
			errorReply(w, 400, "invalid_tags")
			return
		}
		seen[t] = true
	}
	if !s.rateOK(w, a.P.UserID, tagEditLimit) || !s.storageReady(w) {
		return
	}
	if err := s.aiTags.EditTags(r.Context(), s.change(a, authz.ListAlbumAssets, r.PathValue("assetID")), req.Add, req.Remove); err != nil {
		socialError(w, "edit tags", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
