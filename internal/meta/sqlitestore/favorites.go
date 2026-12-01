package sqlitestore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aaaicu/withalbum/internal/meta"
)

// Favorites (meta.Favorites, migration 0023).

var _ meta.Favorites = (*Store)(nil)

// SetFavorite implements meta.Favorites.
func (s *Store) SetFavorite(ctx context.Context, c meta.AlbumChange, favorite bool) (string, bool, error) {
	var at string
	var changed bool
	err := s.changeTxView(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess, view meta.View) error {
		if err := assetInFolder(ctx, tx, c.FolderID, c.TargetID, view); err != nil {
			return err
		}
		var res sql.Result
		var err error
		if favorite {
			res, err = tx.ExecContext(ctx, "INSERT INTO asset_favorites (user_id, folder_id, asset_id, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
				c.ActorID, c.FolderID, c.TargetID, now())
		} else {
			res, err = tx.ExecContext(ctx, "DELETE FROM asset_favorites WHERE user_id = ? AND folder_id = ? AND asset_id = ?", c.ActorID, c.FolderID, c.TargetID)
		}
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		changed = n == 1
		err = tx.QueryRowContext(ctx, "SELECT created_at FROM asset_favorites WHERE user_id = ? AND folder_id = ? AND asset_id = ?",
			c.ActorID, c.FolderID, c.TargetID).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	return at, changed, err
}

// favoritesQuery: ?1 the account, (?2, ?3) the cursor (no bound when ?2 is
// ""), ?4 the limit; folders and assets as in activityQuery.
// #nosec G202 -- readerCond and managerCond are constant SQL over column names and ?1; values are arguments
var favoritesQuery = `WITH mine AS (
		SELECT f.folder_id, ` + managerCond("f.folder_id", "?1") + ` AS all_assets FROM folders f
		WHERE f.archived_at IS NULL AND f.deleted_at IS NULL AND ` + readerCond("f.folder_id", "?1") + `
	)
	SELECT v.created_at, v.folder_id, v.asset_id FROM asset_favorites v JOIN mine ON mine.folder_id = v.folder_id
	JOIN folder_assets fa ON fa.folder_id = v.folder_id AND fa.asset_id = v.asset_id AND fa.removed_at IS NULL AND (fa.hidden_at IS NULL OR mine.all_assets)
	WHERE v.user_id = ?1 AND (?2 = '' OR (v.created_at, v.folder_id || v.asset_id) < (?2, ?3))
	ORDER BY v.created_at DESC, v.folder_id || v.asset_id DESC LIMIT ?4`

// ListFavorites implements meta.Favorites.
func (s *Store) ListFavorites(ctx context.Context, userID string, before meta.SocialCursor, limit int) (meta.FavoritePage, error) {
	if limit <= 0 {
		return meta.FavoritePage{}, meta.ErrInvalidLimit
	}
	rows, err := s.db.QueryContext(ctx, favoritesQuery, userID, before.At, before.ID, limit+1)
	if err != nil {
		return meta.FavoritePage{}, classify(err)
	}
	defer rows.Close()
	page := meta.FavoritePage{Items: []meta.Favorite{}}
	for rows.Next() {
		var f meta.Favorite
		if err := rows.Scan(&f.At, &f.FolderID, &f.AssetID); err != nil {
			return meta.FavoritePage{}, classify(err)
		}
		if len(page.Items) == limit {
			page.HasMore = true
			break
		}
		page.Items = append(page.Items, f)
		page.Next = meta.SocialCursor{At: f.At, ID: f.FolderID + f.AssetID}
	}
	return page, classify(rows.Err())
}
