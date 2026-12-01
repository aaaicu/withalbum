package meta

import (
	"context"
	"errors"
)

// Report reasons (content_reports.reason).
var ReportReasons = []string{"harassment", "sexual", "violence", "privacy", "illegal", "spam", "other"}

// MaxReportNote bounds a report's note, in characters.
const MaxReportNote = 500

// ErrReportNotFound: no open report with this ID in the folder.
var ErrReportNotFound = errors.New("report not found")

// NewReport is a report of an asset (AlbumChange.TargetID) or, with
// CommentID, of a comment on it.
type NewReport struct {
	AlbumChange
	CommentID string
	Reason    string
	Note      string
}

// Report is an open report as the album's owner sees it: never who made it.
type Report struct {
	ID        string
	AssetID   string
	CommentID string // "" for the photo itself
	Reason    string
	Note      string
	CreatedAt string
	// TargetName is the display name of the comment's author or the
	// photo's uploader ("" when the account cannot log in any more).
	TargetName string
	TargetID   string // its user_id, "" as above
}

// Reports stores reports of album content (M69).
type Reports interface {
	// CreateReport records a report; reporting the same target again while
	// the first report is open changes nothing. ErrAssetNotFound,
	// ErrCommentNotFound.
	CreateReport(ctx context.Context, r NewReport) error
	// ListReports returns the folder's open reports, oldest first, up to 200.
	ListReports(ctx context.Context, folderID string) ([]Report, error)
	// ResolveReport closes report TargetID. ErrReportNotFound.
	ResolveReport(ctx context.Context, c AlbumChange) error
	// LeaveFolder removes the caller (ActorID) from the folder.
	// ErrTargetIsOwner, ErrMemberNotFound.
	LeaveFolder(ctx context.Context, c AlbumChange) error
}
