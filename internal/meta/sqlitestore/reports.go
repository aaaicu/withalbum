package sqlitestore

import (
	"context"
	"database/sql"

	"github.com/aaaicu/withalbum/internal/meta"
)

// Reports of album content and leaving an album (meta.Reports, M69).

var _ meta.Reports = (*Store)(nil)

// CreateReport implements meta.Reports.
func (s *Store) CreateReport(ctx context.Context, r meta.NewReport) error {
	return s.changeTxView(ctx, r.AlbumChange, r.FolderID, func(tx *sql.Tx, fa meta.FolderAccess, view meta.View) error {
		if err := assetInFolder(ctx, tx, r.FolderID, r.TargetID, view); err != nil {
			return err
		}
		if r.CommentID != "" {
			if _, err := getComment(ctx, tx, r.FolderID, r.TargetID, r.CommentID); err != nil {
				return err
			}
		}
		id, err := newID()
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO content_reports (report_id, folder_id, asset_id, comment_id, reporter_user_id, reason, note, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			id, r.FolderID, r.TargetID, nullable(r.CommentID), r.ActorID, r.Reason, nullable(r.Note), now())
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return recordAlbum(ctx, tx, r.ActorID, "content.report", "asset", r.TargetID,
			map[string]any{"folder_id": r.FolderID, "report_id": id, "comment_id": r.CommentID, "reason": r.Reason})
	})
}

// ListReports implements meta.Reports.
func (s *Store) ListReports(ctx context.Context, folderID string) ([]meta.Report, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.report_id, r.asset_id, COALESCE(r.comment_id, ''), r.reason, COALESCE(r.note, ''), r.created_at,
			COALESCE(u.display_name, ''), COALESCE(u.user_id, '')
		FROM content_reports r JOIN assets a ON a.asset_id = r.asset_id
		JOIN folder_assets fa ON fa.folder_id = r.folder_id AND fa.asset_id = r.asset_id AND fa.removed_at IS NULL
		LEFT JOIN asset_comments c ON c.comment_id = r.comment_id
		LEFT JOIN users u ON u.user_id = CASE WHEN r.comment_id IS NULL THEN a.uploaded_by_user_id ELSE c.author_user_id END AND `+activeUser+`
		WHERE r.folder_id = ? AND r.resolved_at IS NULL ORDER BY r.created_at, r.report_id LIMIT 200`, folderID)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []meta.Report{}
	for rows.Next() {
		var r meta.Report
		if err := rows.Scan(&r.ID, &r.AssetID, &r.CommentID, &r.Reason, &r.Note, &r.CreatedAt, &r.TargetName, &r.TargetID); err != nil {
			return nil, classify(err)
		}
		out = append(out, r)
	}
	return out, classify(rows.Err())
}

// ResolveReport implements meta.Reports.
func (s *Store) ResolveReport(ctx context.Context, c meta.AlbumChange) error {
	return s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		res, err := tx.ExecContext(ctx, "UPDATE content_reports SET resolved_at = ? WHERE report_id = ? AND folder_id = ? AND resolved_at IS NULL",
			now(), c.TargetID, c.FolderID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return meta.ErrReportNotFound
		}
		return recordAlbum(ctx, tx, c.ActorID, "content.report_resolve", "report", c.TargetID, map[string]any{"folder_id": c.FolderID})
	})
}

// LeaveFolder implements meta.Reports. Like RemoveMember, by the member:
// its likes go, its comments stay without an author, its photos stay.
func (s *Store) LeaveFolder(ctx context.Context, c meta.AlbumChange) error {
	return s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		if c.ActorID == fa.Access.OwnerID {
			return meta.ErrTargetIsOwner
		}
		role, err := memberRole(ctx, tx, c.FolderID, c.ActorID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM folder_members WHERE folder_id = ? AND user_id = ?", c.FolderID, c.ActorID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM album_nicknames WHERE folder_id = ? AND user_id = ?", c.FolderID, c.ActorID); err != nil {
			return err
		}
		n, err := dropLikes(ctx, tx, c.FolderID, c.ActorID)
		if err != nil {
			return err
		}
		return recordAlbum(ctx, tx, c.ActorID, "member.leave", "folder", c.FolderID,
			map[string]any{"user_id": c.ActorID, "role": string(role), "likes_removed": n})
	})
}
