package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Folders inside an album (M95, "album_folders"). The tree is the album's
// own organization of its photos: readers see it, those who manage the
// album's photos (OWNER, MANAGER, CONTRIBUTOR) change it. Removing a
// subfolder sends its photos to the album's trash.

func (s *Server) subfolderRoutes(rt *router) {
	rt.handleAlbum("GET /api/v1/folders/{folderID}/subfolders", s.listSubfolders)
	rt.handleAlbum("POST /api/v1/folders/{folderID}/subfolders", s.createSubfolder)
	rt.handleAlbum("PATCH /api/v1/folders/{folderID}/subfolders/{subfolderID}", s.updateSubfolder)
	rt.handleAlbum("DELETE /api/v1/folders/{folderID}/subfolders/{subfolderID}", s.removeSubfolder)
	rt.handleAlbum("POST /api/v1/folders/{folderID}/move", s.moveItems)
	rt.handleAlbum("POST /api/v1/folders/{folderID}/transfer", s.transferItems)
}

type subfolderJSON struct {
	ID        string  `json:"id"`
	ParentID  *string `json:"parent_id"`
	Name      string  `json:"name"`
	CreatedAt string  `json:"created_at"`
}

func subfolderView(f meta.Subfolder) subfolderJSON {
	return subfolderJSON{ID: f.ID, ParentID: nonEmpty(f.ParentID), Name: f.Name, CreatedAt: f.CreatedAt}
}

// subfolderName validates a subfolder name like an album name.
func subfolderName(raw string) (string, bool) {
	n := strings.TrimSpace(raw)
	return n, len(n) > 0 && len([]rune(n)) <= 80 && plainLabel(n)
}

func subfolderError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, meta.ErrSubfolderNotFound):
		errorReply(w, 404, "subfolder_not_found")
	case errors.Is(err, meta.ErrAssetNotFound):
		errorReply(w, 404, "asset_not_found")
	case errors.Is(err, meta.ErrSubfolderExists):
		errorReply(w, 409, "subfolder_exists")
	case errors.Is(err, meta.ErrSubfolderCycle):
		errorReply(w, 409, "subfolder_cycle")
	case errors.Is(err, meta.ErrTooDeep):
		errorReply(w, 409, "subfolder_too_deep")
	case errors.Is(err, meta.ErrTooManySubfolders):
		errorReply(w, 409, "too_many_subfolders")
	default:
		membershipError(w, what, err)
	}
}

func (s *Server) listSubfolders(w http.ResponseWriter, r *http.Request, a albumRequest) {
	list, rev, err := s.subfolders.ListSubfolders(r.Context(), a.Folder.Folder.ID)
	if err != nil {
		if errors.Is(err, meta.ErrFolderNotFound) {
			errorReply(w, 404, "folder_not_found")
			return
		}
		metaReadFailed(w, err)
		return
	}
	out := make([]subfolderJSON, 0, len(list))
	for _, f := range list {
		out = append(out, subfolderView(f))
	}
	jsonReply(w, 200, map[string]any{"folder_id": a.Folder.Folder.ID, "subfolders_rev": rev, "subfolders": out})
}

// createSubfolder: {"name": ..., "parent_id": null|id}.
func (s *Server) createSubfolder(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		Name     string  `json:"name"`
		ParentID *string `json:"parent_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := subfolderName(req.Name)
	if !ok {
		errorReply(w, 400, "invalid_subfolder_name")
		return
	}
	if !s.storageReady(w) {
		return
	}
	parent := ""
	if req.ParentID != nil {
		parent = *req.ParentID
	}
	f, err := s.subfolders.CreateSubfolder(r.Context(), s.change(a, authz.OrganizeAlbum, ""), parent, name)
	if err != nil {
		subfolderError(w, "create subfolder", err)
		return
	}
	jsonReply(w, 201, subfolderView(f))
}

// updateSubfolder: {"name"?: ..., "parent_id"?: null|id} — a parent_id of
// null moves it to the top; leaving the key out keeps the parent.
func (s *Server) updateSubfolder(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req map[string]json.RawMessage
	if !decodeJSON(w, r, &req) {
		return
	}
	var name, parent *string
	if raw, ok := req["name"]; ok {
		var v string
		if json.Unmarshal(raw, &v) != nil {
			errorReply(w, 400, "invalid_subfolder_name")
			return
		}
		n, ok := subfolderName(v)
		if !ok {
			errorReply(w, 400, "invalid_subfolder_name")
			return
		}
		name = &n
	}
	if raw, ok := req["parent_id"]; ok {
		var v *string
		if json.Unmarshal(raw, &v) != nil {
			errorReply(w, 400, "invalid_request")
			return
		}
		p := ""
		if v != nil {
			p = *v
		}
		parent = &p
	}
	if name == nil && parent == nil {
		errorReply(w, 400, "invalid_request")
		return
	}
	if !s.storageReady(w) {
		return
	}
	f, err := s.subfolders.UpdateSubfolder(r.Context(), s.change(a, authz.OrganizeAlbum, r.PathValue("subfolderID")), name, parent)
	if err != nil {
		subfolderError(w, "update subfolder", err)
		return
	}
	jsonReply(w, 200, subfolderView(f))
}

func (s *Server) removeSubfolder(w http.ResponseWriter, r *http.Request, a albumRequest) {
	if !s.storageReady(w) {
		return
	}
	n, err := s.subfolders.RemoveSubfolder(r.Context(), s.change(a, authz.OrganizeAlbum, r.PathValue("subfolderID")))
	if err != nil {
		subfolderError(w, "remove subfolder", err)
		return
	}
	jsonReply(w, 200, map[string]any{"assets_to_trash": n})
}

// maxMoveBody bounds a move or transfer body: meta.MaxMoveItems IDs of
// up to 64 bytes, quoted and separated, with room to spare.
const maxMoveBody = 64 << 10

// moveItems: {"asset_ids": [...], "subfolder_ids": [...], "to": null|id}.
func (s *Server) moveItems(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		AssetIDs     []string `json:"asset_ids"`
		SubfolderIDs []string `json:"subfolder_ids"`
		To           *string  `json:"to"`
	}
	if !decodeJSONMax(w, r, &req, maxMoveBody) {
		return
	}
	if n := len(req.AssetIDs) + len(req.SubfolderIDs); n == 0 || n > meta.MaxMoveItems {
		errorReply(w, 400, "invalid_request")
		return
	}
	if !s.storageReady(w) {
		return
	}
	to := ""
	if req.To != nil {
		to = *req.To
	}
	moved, err := s.subfolders.MoveItems(r.Context(), s.change(a, authz.OrganizeAlbum, ""), dedupe(req.AssetIDs), dedupe(req.SubfolderIDs), to)
	if err != nil {
		subfolderError(w, "move items", err)
		return
	}
	jsonReply(w, 200, map[string]any{"assets_moved": moved})
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// transferItems (M96): {"asset_ids", "subfolder_ids", "to_folder_id",
// "to_subfolder_id": null|id, "mode": "copy"|"move"}. Copy needs to read
// this album, move to organize it, as does a copy into another folder of
// this album (M144, feature "folder_copy"); the target takes photos from those who
// may upload there (never a move into an album where the caller only
// uploads). An upload-only caller gets 202 without counts: it must not
// learn what the target holds.
func (s *Server) transferItems(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		AssetIDs      []string `json:"asset_ids"`
		SubfolderIDs  []string `json:"subfolder_ids"`
		ToFolderID    string   `json:"to_folder_id"`
		ToSubfolderID *string  `json:"to_subfolder_id"`
		Mode          string   `json:"mode"`
	}
	if !decodeJSONMax(w, r, &req, maxMoveBody) {
		return
	}
	n := len(req.AssetIDs) + len(req.SubfolderIDs)
	if n == 0 || n > meta.MaxMoveItems || req.ToFolderID == "" || (req.Mode != "copy" && req.Mode != "move") {
		errorReply(w, 400, "invalid_request")
		return
	}
	move := req.Mode == "move"
	action := authz.ListAlbumAssets
	if move || req.ToFolderID == a.Folder.Folder.ID {
		action = authz.OrganizeAlbum
		if !a.allowed(action) {
			errorReply(w, 403, "forbidden")
			return
		}
	}
	if !s.storageReady(w) {
		return
	}
	sub := ""
	if req.ToSubfolderID != nil {
		sub = *req.ToSubfolderID
	}
	t := meta.Transfer{
		Source:          s.change(a, action, ""),
		TargetFolderID:  req.ToFolderID,
		TargetSubfolder: sub,
		TargetAuthorize: func(p authz.Principal, acc authz.AlbumAccess) error {
			if !authz.Allowed(p, authz.UploadAsset, &acc) {
				return errDenied
			}
			if move && acc.OwnerID != p.UserID && acc.MemberRole == authz.Uploader {
				return errDenied
			}
			return nil
		},
		TargetOrganize: func(p authz.Principal, acc authz.AlbumAccess) bool {
			return authz.Allowed(p, authz.OrganizeAlbum, &acc)
		},
		AssetIDs:     dedupe(req.AssetIDs),
		SubfolderIDs: dedupe(req.SubfolderIDs),
		Move:         move,
	}
	res, err := s.transfers.TransferItems(r.Context(), t)
	switch {
	case errors.Is(err, meta.ErrTargetNotFound):
		errorReply(w, 404, "target_not_found")
		return
	case errors.Is(err, meta.ErrTargetDenied):
		errorReply(w, 403, "target_forbidden")
		return
	case errors.Is(err, meta.ErrSameAlbum):
		errorReply(w, 400, "same_album")
		return
	case errors.Is(err, meta.ErrTooManyItems):
		errorReply(w, 409, "too_many_items")
		return
	case err != nil:
		subfolderError(w, "transfer items", err)
		return
	}
	if res.TargetUploadOnly {
		jsonReply(w, 202, map[string]any{"status": "accepted"})
		return
	}
	jsonReply(w, 200, map[string]any{"assets_copied": res.AssetsCopied, "assets_present": res.AssetsPresent,
		"subfolders_copied": res.SubfoldersCopied, "assets_moved": res.AssetsMoved})
}
