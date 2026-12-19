package sqlitestore

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"

	"github.com/aaaicu/withalbum/internal/meta"
)

var visualHashRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

// PendingVisualHashes implements meta.MetadataStore.
func (s *Store) PendingVisualHashes(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, meta.ErrInvalidLimit
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.sha256 FROM blobs b WHERE b.visual_state = 'pending' AND b.reclaimed_at IS NULL
		AND EXISTS (SELECT 1 FROM assets a WHERE a.original_sha256 = b.sha256 AND a.preview_ready = 1)
		ORDER BY b.sha256 LIMIT ?`, limit)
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

// SetVisualHashes implements meta.MetadataStore.
func (s *Store) SetVisualHashes(ctx context.Context, results []meta.VisualHashResult) (int, error) {
	for _, r := range results {
		if r.Hash != "" && !visualHashRE.MatchString(r.Hash) {
			return 0, fmt.Errorf("sqlitestore: visual hash %q of %s", r.Hash, r.SHA256)
		}
	}
	n, err := s.setVisualHashes(ctx, results)
	return n, classify(err)
}

func (s *Store) setVisualHashes(ctx context.Context, results []meta.VisualHashResult) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	ts := now()
	events := 0
	for _, r := range results {
		var hash any
		if r.Hash != "" {
			hash = r.Hash
		}
		res, err := tx.ExecContext(ctx, "UPDATE blobs SET visual_state = 'done', visual_hash = ? WHERE sha256 = ? AND visual_state = 'pending'", hash, r.SHA256)
		if err != nil {
			return 0, err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 || r.Hash == "" {
			if err != nil {
				return 0, err
			}
			continue
		}
		rows, err := tx.QueryContext(ctx, `SELECT fa.folder_id, fa.asset_id, fa.uploader_device_label FROM assets a JOIN folder_assets fa ON fa.asset_id = a.asset_id
			WHERE a.original_sha256 = ? AND fa.removed_at IS NULL ORDER BY fa.folder_id, fa.asset_id`, r.SHA256)
		if err != nil {
			return 0, err
		}
		type link struct {
			folder, asset string
			device        sql.NullString
		}
		var links []link
		for rows.Next() {
			var l link
			if err := rows.Scan(&l.folder, &l.asset, &l.device); err != nil {
				rows.Close()
				return 0, err
			}
			links = append(links, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
		for _, l := range links {
			seq, err := nextSeq(ctx, tx, l.folder)
			if err != nil {
				return 0, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
				VALUES (?, ?, ?, ?, ?, ?)`, l.folder, seq, meta.EventAssetUpdated, l.asset, ts, l.device); err != nil {
				return 0, err
			}
			events++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return events, nil
}
