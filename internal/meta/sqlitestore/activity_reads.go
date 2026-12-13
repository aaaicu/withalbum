package sqlitestore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aaaicu/withalbum/internal/meta"
)

// ActivityRead implements meta.ActivityReads.
func (s *Store) ActivityRead(ctx context.Context, userID string) (meta.ActivityRead, error) {
	return activityRead(ctx, s.db, userID)
}

func activityRead(ctx context.Context, q readQueryer, userID string) (meta.ActivityRead, error) {
	out := meta.ActivityRead{Items: []meta.ActivityReadItem{}}
	err := q.QueryRowContext(ctx, "SELECT seen_at FROM activity_seen WHERE user_id = ?", userID).Scan(&out.SeenAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return meta.ActivityRead{}, classify(err)
	}
	rows, err := q.QueryContext(ctx, "SELECT item_id, item_at FROM activity_read_items WHERE user_id = ? ORDER BY item_at, item_id", userID)
	if err != nil {
		return meta.ActivityRead{}, classify(err)
	}
	defer rows.Close()
	for rows.Next() {
		var it meta.ActivityReadItem
		if err := rows.Scan(&it.ID, &it.At); err != nil {
			return meta.ActivityRead{}, classify(err)
		}
		out.Items = append(out.Items, it)
	}
	return out, classify(rows.Err())
}

// readQueryer is satisfied by *sql.DB and *sql.Tx.
type readQueryer interface {
	queryer
	rowsQueryer
}

// MarkActivityRead implements meta.ActivityReads.
func (s *Store) MarkActivityRead(ctx context.Context, userID string, seenAt string, items []meta.ActivityReadItem, keepAfter string, maxItems int) (meta.ActivityRead, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return meta.ActivityRead{}, classify(err)
	}
	defer func() { _ = tx.Rollback() }()
	ts := now()
	if seenAt != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO activity_seen (user_id, seen_at, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET seen_at = excluded.seen_at, updated_at = excluded.updated_at
			WHERE excluded.seen_at > activity_seen.seen_at`, userID, seenAt, ts); err != nil {
			return meta.ActivityRead{}, classify(err)
		}
	}
	for _, it := range items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO activity_read_items (user_id, item_id, item_at) VALUES (?, ?, ?)
			ON CONFLICT(user_id, item_id) DO NOTHING`, userID, it.ID, it.At); err != nil {
			return meta.ActivityRead{}, classify(err)
		}
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM activity_read_items WHERE user_id = ?1
			AND item_at <= COALESCE((SELECT seen_at FROM activity_seen WHERE user_id = ?1), '')`, []any{userID}},
		{"DELETE FROM activity_read_items WHERE user_id = ? AND item_at <= ?", []any{userID, keepAfter}},
		{`DELETE FROM activity_read_items WHERE user_id = ?1 AND item_id NOT IN (
			SELECT item_id FROM activity_read_items WHERE user_id = ?1 ORDER BY item_at DESC, item_id DESC LIMIT ?2)`, []any{userID, maxItems}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return meta.ActivityRead{}, classify(err)
		}
	}
	out, err := activityRead(ctx, tx, userID)
	if err != nil {
		return meta.ActivityRead{}, err
	}
	return out, classify(tx.Commit())
}
