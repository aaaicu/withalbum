package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/aaaicu/withalbum/internal/meta"
)

var _ meta.AITags = (*Store)(nil)

// AIClassify implements meta.AITags.
func (s *Store) AIClassify(ctx context.Context, userID string) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, "SELECT ai_classify FROM users WHERE user_id = ?", userID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, meta.ErrUserNotFound
	}
	return on, classify(err)
}

// SetAIClassify implements meta.AITags.
func (s *Store) SetAIClassify(ctx context.Context, userID string, on bool) error {
	res, err := s.db.ExecContext(ctx, "UPDATE users SET ai_classify = ? WHERE user_id = ?", on, userID)
	if err != nil {
		return classify(err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return classify(err)
		}
		return meta.ErrUserNotFound
	}
	return nil
}

// SetAnalyzeOthers implements meta.AITags. Like the other album settings
// it re-checks the actor's permission inside the write transaction and
// records an audit entry; it appends no feed event (tags are read through
// GET /me/tags, not the feed).
func (s *Store) SetAnalyzeOthers(ctx context.Context, c meta.AlbumChange, on bool) (meta.FolderAccess, error) {
	var out meta.FolderAccess
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		out = fa
		if fa.Folder.AnalyzeOthers == on {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE folders SET analyze_others = ? WHERE folder_id = ? AND archived_at IS NULL", on, c.FolderID); err != nil {
			return err
		}
		out.Folder.AnalyzeOthers = on
		return recordAlbum(ctx, tx, c.ActorID, "folder.set_analyze_others", "folder", c.FolderID,
			map[string]any{"analyze_others": on})
	})
	if err != nil {
		return meta.FolderAccess{}, err
	}
	return out, nil
}

// visibleTagsQuery: ?1 the account. vis = the assets it can read now
// (readerCond; hidden ones only for managers, as in favoritesQuery) that it
// uploaded or that sit in a folder with analyze_others.
// #nosec G202 -- readerCond and managerCond are constant SQL over column names and ?1; values are arguments
var visibleAssetsCTE = `WITH mine AS (
		SELECT f.folder_id, f.analyze_others, ` + managerCond("f.folder_id", "?1") + ` AS all_assets FROM folders f
		WHERE f.archived_at IS NULL AND f.deleted_at IS NULL AND ` + readerCond("f.folder_id", "?1") + `
	), vis AS (
		SELECT fa.folder_id, fa.asset_id, a.original_sha256 AS sha FROM folder_assets fa
		JOIN mine ON mine.folder_id = fa.folder_id
		JOIN assets a ON a.asset_id = fa.asset_id
		WHERE fa.removed_at IS NULL AND (fa.hidden_at IS NULL OR mine.all_assets)
			AND (a.uploaded_by_user_id = ?1 OR mine.analyze_others = 1)
	)`

// #nosec G202 -- constant SQL
var visibleTagsQuery = visibleAssetsCTE + `
	SELECT vis.folder_id, vis.asset_id, t.tag FROM vis JOIN ai_tags t ON t.sha256 = vis.sha
		WHERE NOT EXISTS (SELECT 1 FROM ai_tag_edits e WHERE e.user_id = ?1 AND e.sha256 = vis.sha AND e.tag = t.tag AND e.added = 0)
	UNION
	SELECT vis.folder_id, vis.asset_id, e.tag FROM vis JOIN ai_tag_edits e ON e.sha256 = vis.sha AND e.user_id = ?1 AND e.added = 1
	ORDER BY 1, 2, 3`

// VisibleTags implements meta.AITags.
func (s *Store) VisibleTags(ctx context.Context, userID string) ([]meta.AssetTags, error) {
	rows, err := s.db.QueryContext(ctx, visibleTagsQuery, userID)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []meta.AssetTags{}
	for rows.Next() {
		var folder, asset, tag string
		if err := rows.Scan(&folder, &asset, &tag); err != nil {
			return nil, err
		}
		if n := len(out); n > 0 && out[n-1].FolderID == folder && out[n-1].AssetID == asset {
			out[n-1].Tags = append(out[n-1].Tags, tag)
			continue
		}
		out = append(out, meta.AssetTags{FolderID: folder, AssetID: asset, Tags: []string{tag}})
	}
	return out, classify(rows.Err())
}

// EditTags implements meta.AITags.
func (s *Store) EditTags(ctx context.Context, c meta.AlbumChange, add, remove []string) error {
	return s.changeTxView(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess, view meta.View) error {
		if err := assetInFolder(ctx, tx, c.FolderID, c.TargetID, view); err != nil {
			return err
		}
		var sha string
		if err := tx.QueryRowContext(ctx, "SELECT original_sha256 FROM assets WHERE asset_id = ?", c.TargetID).Scan(&sha); err != nil {
			return err
		}
		ts := now()
		for _, e := range []struct {
			tags  []string
			added bool
		}{{add, true}, {remove, false}} {
			for _, tag := range e.tags {
				if _, err := tx.ExecContext(ctx, `INSERT INTO ai_tag_edits (user_id, sha256, tag, added, created_at) VALUES (?, ?, ?, ?, ?)
					ON CONFLICT (user_id, sha256, tag) DO UPDATE SET added = excluded.added, created_at = excluded.created_at`,
					c.ActorID, sha, tag, e.added, ts); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// DeleteAIData implements meta.AITags.
func (s *Store) DeleteAIData(ctx context.Context, userID string) (int, int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, classify(err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "DELETE FROM ai_tag_edits WHERE user_id = ?", userID)
	if err != nil {
		return 0, 0, classify(err)
	}
	edits, _ := res.RowsAffected()
	var anyOn bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users u WHERE u.ai_classify = 1 AND u.user_id <> ? AND "+activeUser+")", userID).Scan(&anyOn); err != nil {
		return 0, 0, classify(err)
	}
	var tags int64
	if !anyOn {
		res, err := tx.ExecContext(ctx, "DELETE FROM ai_tags")
		if err != nil {
			return 0, 0, classify(err)
		}
		tags, _ = res.RowsAffected()
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, classify(err)
	}
	return int(edits), int(tags), nil
}

// SetAITags implements meta.AITags.
func (s *Store) SetAITags(ctx context.Context, sha, model string, tags []meta.AITag) error {
	for _, t := range tags {
		if t.Tag == "" || len(t.Tag) > 64 || t.Confidence < 0 || t.Confidence > 1 {
			return fmt.Errorf("sqlitestore: tag %q (%v)", t.Tag, t.Confidence)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM ai_tags WHERE sha256 = ?", sha); err != nil {
		return classify(err)
	}
	ts := now()
	for _, t := range tags {
		if _, err := tx.ExecContext(ctx, "INSERT INTO ai_tags (sha256, tag, confidence, model, created_at) VALUES (?, ?, ?, ?, ?)",
			sha, t.Tag, t.Confidence, model, ts); err != nil {
			return classify(err)
		}
	}
	return classify(tx.Commit())
}

// consentCond is true when the tags of asset a in folder f may be shown to
// someone now: its uploader uses classification, or the folder allows the
// analysis of others' photos and one of its readers uses it.
const consentCond = `(EXISTS(SELECT 1 FROM users u WHERE u.user_id = a.uploaded_by_user_id AND u.ai_classify = 1 AND ` + activeUser + `)
	OR (f.analyze_others = 1 AND (EXISTS(SELECT 1 FROM users u WHERE u.user_id = f.owner_user_id AND u.ai_classify = 1 AND ` + activeUser + `)
		OR EXISTS(SELECT 1 FROM folder_members m JOIN users u ON u.user_id = m.user_id
			WHERE m.folder_id = f.folder_id AND m.role IN ('CONTRIBUTOR','VIEWER') AND u.ai_classify = 1 AND ` + activeUser + `))))`

// PendingAnalysis implements meta.AITags.
func (s *Store) PendingAnalysis(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, meta.ErrInvalidLimit
	}
	// #nosec G202 -- consentCond is constant SQL
	rows, err := s.db.QueryContext(ctx, `SELECT b.sha256 FROM blobs b
		WHERE b.ai_state = 'pending' AND b.reclaimed_at IS NULL AND (b.ai_next_at IS NULL OR b.ai_next_at <= ?)
		AND EXISTS (SELECT 1 FROM assets a JOIN folder_assets fa ON fa.asset_id = a.asset_id JOIN folders f ON f.folder_id = fa.folder_id
			WHERE a.original_sha256 = b.sha256 AND a.preview_ready = 1 AND fa.removed_at IS NULL
			AND f.archived_at IS NULL AND f.deleted_at IS NULL AND `+consentCond+`)
		ORDER BY b.sha256 LIMIT ?`, now(), limit)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out = append(out, sha)
	}
	return out, classify(rows.Err())
}

// SetAnalysis implements meta.AITags.
func (s *Store) SetAnalysis(ctx context.Context, sha, model string, tags []meta.AITag, failed bool) error {
	for _, t := range tags {
		if t.Tag == "" || len(t.Tag) > 64 || t.Confidence < 0 || t.Confidence > 1 {
			return fmt.Errorf("sqlitestore: tag %q (%v)", t.Tag, t.Confidence)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	defer tx.Rollback()
	state := "done"
	if failed {
		state = "failed"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE blobs SET ai_state = ?, ai_model = ?, ai_next_at = NULL WHERE sha256 = ?", state, nullable(model), sha); err != nil {
		return classify(err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM ai_tags WHERE sha256 = ?", sha); err != nil {
		return classify(err)
	}
	ts := now()
	for _, t := range tags {
		if _, err := tx.ExecContext(ctx, "INSERT INTO ai_tags (sha256, tag, confidence, model, created_at) VALUES (?, ?, ?, ?, ?)",
			sha, t.Tag, t.Confidence, model, ts); err != nil {
			return classify(err)
		}
	}
	return classify(tx.Commit())
}

// UseModel implements meta.AITags.
func (s *Store) UseModel(ctx context.Context, model string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, classify(err)
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE blobs SET ai_state = 'pending', ai_next_at = NULL WHERE ai_state <> 'pending' AND COALESCE(ai_model, '') <> ?", model)
	if err != nil {
		return 0, classify(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM ai_tags WHERE model <> ?", model); err != nil {
		return 0, classify(err)
	}
	return int(n), classify(tx.Commit())
}

// DelayAnalysis implements meta.AITags.
func (s *Store) DelayAnalysis(ctx context.Context, sha string, until time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE blobs SET ai_next_at = ? WHERE sha256 = ? AND ai_state = 'pending'",
		until.UTC().Format("2006-01-02T15:04:05.000000000Z"), sha)
	return classify(err)
}

// AnalysisPending implements meta.AITags.
func (s *Store) AnalysisPending(ctx context.Context, userID string) (int, error) {
	var n int
	// #nosec G202 -- constant SQL
	err := s.db.QueryRowContext(ctx, visibleAssetsCTE+`
		SELECT count(*) FROM vis JOIN blobs b ON b.sha256 = vis.sha
		JOIN assets pa ON pa.asset_id = vis.asset_id AND pa.preview_ready = 1
		WHERE b.ai_state = 'pending'`, userID).Scan(&n)
	return n, classify(err)
}
