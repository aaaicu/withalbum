package sqlitestore

import (
	"context"

	"github.com/aaaicu/withalbum/internal/meta"
)

// PendingThumbs implements meta.MetadataStore.
func (s *Store) PendingThumbs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, meta.ErrInvalidLimit
	}
	rows, err := s.db.QueryContext(ctx, `SELECT b.sha256 FROM blobs b WHERE b.thumb_state = 'pending' AND b.reclaimed_at IS NULL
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

// SetThumbsDone implements meta.MetadataStore.
func (s *Store) SetThumbsDone(ctx context.Context, shas []string) error {
	return classify(s.setThumbsDone(ctx, shas))
}

func (s *Store) setThumbsDone(ctx context.Context, shas []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, sha := range shas {
		if _, err := tx.ExecContext(ctx, "UPDATE blobs SET thumb_state = 'done' WHERE sha256 = ? AND thumb_state = 'pending'", sha); err != nil {
			return err
		}
	}
	return tx.Commit()
}
