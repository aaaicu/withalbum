package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/aaaicu/withalbum/internal/meta"
)

// Folders inside an album (M95, migration 0028).

var _ meta.Subfolders = (*Store)(nil)

// ListSubfolders implements meta.Subfolders.
func (s *Store) ListSubfolders(ctx context.Context, folderID string) ([]meta.Subfolder, int64, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	var rev int64
	err = tx.QueryRowContext(ctx, "SELECT subfolders_rev FROM folders WHERE folder_id = ? AND archived_at IS NULL AND deleted_at IS NULL", folderID).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, meta.ErrFolderNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT subfolder_id, COALESCE(parent_id, ''), name, created_at FROM album_subfolders
		WHERE folder_id = ? AND removed_at IS NULL ORDER BY name, subfolder_id`, folderID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []meta.Subfolder{}
	for rows.Next() {
		var f meta.Subfolder
		if err := rows.Scan(&f.ID, &f.ParentID, &f.Name, &f.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, f)
	}
	return out, rev, rows.Err()
}

// liveSubfolder returns a live subfolder of folderID, or ErrSubfolderNotFound.
func liveSubfolder(ctx context.Context, q queryer, folderID, id string) (meta.Subfolder, error) {
	var f meta.Subfolder
	err := q.QueryRowContext(ctx, `SELECT subfolder_id, COALESCE(parent_id, ''), name, created_at FROM album_subfolders
		WHERE subfolder_id = ? AND folder_id = ? AND removed_at IS NULL`, id, folderID).Scan(&f.ID, &f.ParentID, &f.Name, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return meta.Subfolder{}, meta.ErrSubfolderNotFound
	}
	return f, err
}

// depthOf is how many levels below the top id sits (a top-level
// subfolder is 1; "" is 0).
func depthOf(ctx context.Context, q queryer, folderID, id string) (int, error) {
	d := 0
	for id != "" {
		f, err := liveSubfolder(ctx, q, folderID, id)
		if err != nil {
			return 0, err
		}
		d++
		if d > meta.MaxSubfolderDepth+1 {
			return 0, fmt.Errorf("subfolder %s: parent chain too long", id)
		}
		id = f.ParentID
	}
	return d, nil
}

// heightOf is how many levels id and its descendants span (a leaf is 1).
func heightOf(ctx context.Context, q *sql.Tx, folderID, id string) (int, error) {
	kids, err := queryStrings(ctx, q, "SELECT subfolder_id FROM album_subfolders WHERE folder_id = ? AND parent_id = ? AND removed_at IS NULL", folderID, id)
	if err != nil {
		return 0, err
	}
	h := 0
	for _, k := range kids {
		kh, err := heightOf(ctx, q, folderID, k)
		if err != nil {
			return 0, err
		}
		h = max(h, kh)
	}
	return h + 1, nil
}

// isUnder reports whether id is anc or below it.
func isUnder(ctx context.Context, q queryer, folderID, id, anc string) (bool, error) {
	for id != "" {
		if id == anc {
			return true, nil
		}
		f, err := liveSubfolder(ctx, q, folderID, id)
		if err != nil {
			return false, err
		}
		id = f.ParentID
	}
	return false, nil
}

func nameTaken(ctx context.Context, q queryer, folderID, parentID, name, except string) (bool, error) {
	var taken bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM album_subfolders WHERE folder_id = ? AND COALESCE(parent_id, '') = ?
		AND name = ? AND removed_at IS NULL AND subfolder_id <> ?)`, folderID, parentID, name, except).Scan(&taken)
	return taken, err
}

func bumpSubfolders(ctx context.Context, tx *sql.Tx, folderID string) error {
	_, err := tx.ExecContext(ctx, "UPDATE folders SET subfolders_rev = subfolders_rev + 1 WHERE folder_id = ?", folderID)
	return err
}

// CreateSubfolder implements meta.Subfolders.
func (s *Store) CreateSubfolder(ctx context.Context, c meta.AlbumChange, parentID, name string) (meta.Subfolder, error) {
	id, err := newID()
	if err != nil {
		return meta.Subfolder{}, err
	}
	var out meta.Subfolder
	err = s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		d, err := depthOf(ctx, tx, c.FolderID, parentID)
		if err != nil {
			return err
		}
		if d+1 > meta.MaxSubfolderDepth {
			return meta.ErrTooDeep
		}
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM album_subfolders WHERE folder_id = ? AND removed_at IS NULL", c.FolderID).Scan(&n); err != nil {
			return err
		}
		if n >= meta.MaxSubfolders {
			return meta.ErrTooManySubfolders
		}
		if taken, err := nameTaken(ctx, tx, c.FolderID, parentID, name, ""); err != nil {
			return err
		} else if taken {
			return meta.ErrSubfolderExists
		}
		ts := now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO album_subfolders (subfolder_id, folder_id, parent_id, name, created_by_user_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`, id, c.FolderID, nullable(parentID), name, c.ActorID, ts); err != nil {
			return err
		}
		if err := bumpSubfolders(ctx, tx, c.FolderID); err != nil {
			return err
		}
		out = meta.Subfolder{ID: id, ParentID: parentID, Name: name, CreatedAt: ts}
		return recordAlbum(ctx, tx, c.ActorID, "subfolder.create", "subfolder", id,
			map[string]any{"folder_id": c.FolderID, "parent_id": parentID, "name": name})
	})
	return out, err
}

// moveSubfolder puts subfolder id under to inside tx after the checks.
func moveSubfolder(ctx context.Context, tx *sql.Tx, folderID string, f meta.Subfolder, to string) error {
	if under, err := isUnder(ctx, tx, folderID, to, f.ID); err != nil {
		return err
	} else if under {
		return meta.ErrSubfolderCycle
	}
	d, err := depthOf(ctx, tx, folderID, to)
	if err != nil {
		return err
	}
	h, err := heightOf(ctx, tx, folderID, f.ID)
	if err != nil {
		return err
	}
	if d+h > meta.MaxSubfolderDepth {
		return meta.ErrTooDeep
	}
	if taken, err := nameTaken(ctx, tx, folderID, to, f.Name, f.ID); err != nil {
		return err
	} else if taken {
		return meta.ErrSubfolderExists
	}
	_, err = tx.ExecContext(ctx, "UPDATE album_subfolders SET parent_id = ? WHERE subfolder_id = ?", nullable(to), f.ID)
	return err
}

// UpdateSubfolder implements meta.Subfolders.
func (s *Store) UpdateSubfolder(ctx context.Context, c meta.AlbumChange, name, parentID *string) (meta.Subfolder, error) {
	var out meta.Subfolder
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		f, err := liveSubfolder(ctx, tx, c.FolderID, c.TargetID)
		if err != nil {
			return err
		}
		details := map[string]any{"folder_id": c.FolderID}
		changed := false
		if name != nil && *name != f.Name {
			if taken, err := nameTaken(ctx, tx, c.FolderID, f.ParentID, *name, f.ID); err != nil {
				return err
			} else if taken {
				return meta.ErrSubfolderExists
			}
			if _, err := tx.ExecContext(ctx, "UPDATE album_subfolders SET name = ? WHERE subfolder_id = ?", *name, f.ID); err != nil {
				return err
			}
			details["from_name"], details["to_name"] = f.Name, *name
			f.Name, changed = *name, true
		}
		if parentID != nil && *parentID != f.ParentID {
			if err := moveSubfolder(ctx, tx, c.FolderID, f, *parentID); err != nil {
				return err
			}
			details["from_parent"], details["to_parent"] = f.ParentID, *parentID
			f.ParentID, changed = *parentID, true
		}
		out = f
		if !changed {
			return nil
		}
		if err := bumpSubfolders(ctx, tx, c.FolderID); err != nil {
			return err
		}
		return recordAlbum(ctx, tx, c.ActorID, "subfolder.update", "subfolder", f.ID, details)
	})
	return out, err
}

// subtree returns id and every live subfolder below it.
func subtree(ctx context.Context, q *sql.Tx, folderID, id string) ([]string, error) {
	out := []string{id}
	for i := 0; i < len(out); i++ {
		kids, err := queryStrings(ctx, q, "SELECT subfolder_id FROM album_subfolders WHERE folder_id = ? AND parent_id = ? AND removed_at IS NULL ORDER BY subfolder_id",
			folderID, out[i])
		if err != nil {
			return nil, err
		}
		out = append(out, kids...)
	}
	return out, nil
}

// RemoveSubfolder implements meta.Subfolders.
func (s *Store) RemoveSubfolder(ctx context.Context, c meta.AlbumChange) (int, error) {
	trashed := 0
	err := s.changeTxView(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess, view meta.View) error {
		if _, err := liveSubfolder(ctx, tx, c.FolderID, c.TargetID); err != nil {
			return err
		}
		n, subs, err := trashSubtree(ctx, tx, c.FolderID, c.ActorID, c.TargetID, view)
		if err != nil {
			return err
		}
		trashed = n
		if err := bumpSubfolders(ctx, tx, c.FolderID); err != nil {
			return err
		}
		return recordAlbum(ctx, tx, c.ActorID, "subfolder.remove", "subfolder", c.TargetID,
			map[string]any{"folder_id": c.FolderID, "subfolders": subs, "assets_to_trash": trashed})
	})
	return trashed, err
}

// trashAssetTx moves a live link of folderID to its trash and appends
// asset_removed (RemoveAsset without the audit row).
func trashAssetTx(ctx context.Context, tx *sql.Tx, folderID, actor, assetID, ts string) error {
	if _, err := tx.ExecContext(ctx, "UPDATE folder_assets SET removed_at = ?, removed_by_user_id = ? WHERE folder_id = ? AND asset_id = ? AND removed_at IS NULL",
		ts, actor, folderID, assetID); err != nil {
		return err
	}
	seq, err := nextSeq(ctx, tx, folderID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
		VALUES (?, ?, ?, ?, ?, NULL)`, folderID, seq, meta.EventAssetRemoved, assetID, ts)
	return err
}

// trashSubtree removes subfolder root and everything below it: the photos
// view sees go to the trash, the others (hidden ones for a reader who
// cannot see them) move to the top. It returns how many went to the trash
// and how many subfolders were removed. The caller bumps subfolders_rev.
func trashSubtree(ctx context.Context, tx *sql.Tx, folderID, actor, root string, view meta.View) (int, int, error) {
	ids, err := subtree(ctx, tx, folderID, root)
	if err != nil {
		return 0, 0, err
	}
	ts := now()
	trashed := 0
	for _, sid := range ids {
		// #nosec G202 -- visibleIn is constant SQL
		assets, err := queryStrings(ctx, tx, `SELECT fa.asset_id FROM folder_assets fa WHERE fa.folder_id = ? AND fa.subfolder_id = ?
			AND fa.removed_at IS NULL AND `+visibleIn(view)+` ORDER BY fa.asset_id`, folderID, sid)
		if err != nil {
			return 0, 0, err
		}
		for _, aid := range assets {
			if err := trashAssetTx(ctx, tx, folderID, actor, aid, ts); err != nil {
				return 0, 0, err
			}
			trashed++
		}
		if _, err := tx.ExecContext(ctx, "UPDATE folder_assets SET subfolder_id = NULL WHERE folder_id = ? AND subfolder_id = ? AND removed_at IS NULL",
			folderID, sid); err != nil {
			return 0, 0, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE album_subfolders SET removed_at = ? WHERE subfolder_id = ?", ts, sid); err != nil {
			return 0, 0, err
		}
	}
	return trashed, len(ids), nil
}

// MoveItems implements meta.Subfolders.
func (s *Store) MoveItems(ctx context.Context, c meta.AlbumChange, assetIDs, subfolderIDs []string, to string) (int, error) {
	moved := 0
	err := s.changeTxView(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess, view meta.View) error {
		if to != "" {
			if _, err := liveSubfolder(ctx, tx, c.FolderID, to); err != nil {
				return err
			}
		}
		for _, sid := range subfolderIDs {
			f, err := liveSubfolder(ctx, tx, c.FolderID, sid)
			if err != nil {
				return err
			}
			if f.ParentID == to {
				continue
			}
			if err := moveSubfolder(ctx, tx, c.FolderID, f, to); err != nil {
				return err
			}
		}
		ts := now()
		for _, aid := range assetIDs {
			var cur sql.NullString
			var label sql.NullString
			// #nosec G202 -- visibleIn is constant SQL
			err := tx.QueryRowContext(ctx, `SELECT fa.subfolder_id, fa.uploader_device_label FROM folder_assets fa
				WHERE fa.folder_id = ? AND fa.asset_id = ? AND fa.removed_at IS NULL AND `+visibleIn(view), c.FolderID, aid).Scan(&cur, &label)
			if errors.Is(err, sql.ErrNoRows) {
				return meta.ErrAssetNotFound
			}
			if err != nil {
				return err
			}
			if cur.String == to {
				continue
			}
			if _, err := tx.ExecContext(ctx, "UPDATE folder_assets SET subfolder_id = ? WHERE folder_id = ? AND asset_id = ?", nullable(to), c.FolderID, aid); err != nil {
				return err
			}
			seq, err := nextSeq(ctx, tx, c.FolderID)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
				VALUES (?, ?, ?, ?, ?, ?)`, c.FolderID, seq, meta.EventAssetUpdated, aid, ts, label); err != nil {
				return err
			}
			moved++
		}
		if len(subfolderIDs) > 0 {
			if err := bumpSubfolders(ctx, tx, c.FolderID); err != nil {
				return err
			}
		}
		return recordAlbum(ctx, tx, c.ActorID, "subfolder.move_items", "folder", c.FolderID,
			map[string]any{"to": to, "assets": len(assetIDs), "assets_moved": moved, "subfolders": len(subfolderIDs)})
	})
	return moved, err
}
