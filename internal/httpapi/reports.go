package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Reports of photos and comments to the album's owner, and leaving an
// album (M69). Both are what a person needs when they meet something
// unwelcome: tell the one who can remove it, and get out.

var reportLimit = limitClass{name: "report", burst: 10, every: 30 * time.Second}

func (s *Server) reportRoutes(rt *router) {
	rt.handleAlbum("POST /api/v1/folders/{folderID}/reports", s.createReport)
	rt.handleAlbum("GET /api/v1/folders/{folderID}/reports", s.listReports)
	rt.handleAlbum("POST /api/v1/folders/{folderID}/reports/{reportID}/resolve", s.resolveReport)
	rt.handleAlbum("POST /api/v1/folders/{folderID}/leave", s.leaveFolder)
}

func reportError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, meta.ErrAssetNotFound):
		errorReply(w, 404, "asset_not_found")
	case errors.Is(err, meta.ErrCommentNotFound):
		errorReply(w, 404, "comment_not_found")
	case errors.Is(err, meta.ErrReportNotFound):
		errorReply(w, 404, "report_not_found")
	default:
		membershipError(w, what, err)
	}
}

func (s *Server) createReport(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		AssetID   string `json:"asset_id"`
		CommentID string `json:"comment_id"`
		Reason    string `json:"reason"`
		Note      string `json:"note"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Note = strings.TrimSpace(req.Note)
	if req.AssetID == "" || !slices.Contains(meta.ReportReasons, req.Reason) ||
		!utf8.ValidString(req.Note) || utf8.RuneCountInString(req.Note) > meta.MaxReportNote {
		errorReply(w, 400, "invalid_report")
		return
	}
	if !s.rateOK(w, a.P.UserID, reportLimit) || !s.storageReady(w) {
		return
	}
	err := s.reports.CreateReport(r.Context(), meta.NewReport{AlbumChange: s.change(a, authz.ReportContent, req.AssetID),
		CommentID: req.CommentID, Reason: req.Reason, Note: req.Note})
	if err != nil {
		reportError(w, "report content", err)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request, a albumRequest) {
	list, err := s.reports.ListReports(r.Context(), a.Folder.Folder.ID)
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, q := range list {
		items = append(items, map[string]any{"report_id": q.ID, "asset_id": q.AssetID, "comment_id": optString(q.CommentID),
			"reason": q.Reason, "note": optString(q.Note), "created_at": q.CreatedAt,
			"target_display_name": optString(q.TargetName), "target_user_id": optString(q.TargetID)})
	}
	jsonReply(w, 200, map[string]any{"folder_id": a.Folder.Folder.ID, "items": items})
}

func (s *Server) resolveReport(w http.ResponseWriter, r *http.Request, a albumRequest) {
	if !s.storageReady(w) {
		return
	}
	if err := s.reports.ResolveReport(r.Context(), s.change(a, authz.ReviewReports, r.PathValue("reportID"))); err != nil {
		reportError(w, "resolve report", err)
		return
	}
	w.WriteHeader(204)
}

// leaveFolder: POST /folders/{id}/leave {} ends the caller's membership.
// The body is required, so that a stray POST does nothing.
func (s *Server) leaveFolder(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct{}
	if !decodeJSON(w, r, &req) || !s.storageReady(w) {
		return
	}
	if err := s.reports.LeaveFolder(r.Context(), s.change(a, authz.LeaveAlbum, a.P.UserID)); err != nil {
		reportError(w, "leave album", err)
		return
	}
	w.WriteHeader(204)
}
