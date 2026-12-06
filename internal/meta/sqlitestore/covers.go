package sqlitestore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aaaicu/withalbum/internal/meta"
)

// Album covers (M102): folder_covers holds the choice of the owner or a
// manager; folderAccessQuery reads it for every folder view.

// SetCoverAsset implements meta.AlbumCovers.
func (s *Store) SetCoverAsset(ctx context.Context, c meta.AlbumChange, assetID string) (meta.FolderAccess, error) {
	var out meta.FolderAccess
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		var hidden bool
		err := tx.QueryRowContext(ctx, "SELECT hidden_at IS NOT NULL FROM folder_assets WHERE folder_id = ? AND asset_id = ? AND removed_at IS NULL",
			c.FolderID, assetID).Scan(&hidden)
		if errors.Is(err, sql.ErrNoRows) {
			return meta.ErrAssetNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO folder_covers (folder_id, asset_id, set_by_user_id, set_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(folder_id) DO UPDATE SET asset_id = excluded.asset_id, image = NULL, image_type = NULL, image_sha256 = NULL,
				set_by_user_id = excluded.set_by_user_id, set_at = excluded.set_at`,
			c.FolderID, assetID, nullable(c.ActorID), now()); err != nil {
			return err
		}
		out = fa
		out.Folder.CoverAssetID, out.Folder.CoverHidden, out.Folder.CoverImageSHA = assetID, hidden, ""
		return recordAlbum(ctx, tx, c.ActorID, "folder.cover_set", "folder", c.FolderID, map[string]any{"kind": "photo", "asset_id": assetID})
	})
	if err != nil {
		return meta.FolderAccess{}, err
	}
	return out, nil
}

// SetCoverImage implements meta.AlbumCovers.
func (s *Store) SetCoverImage(ctx context.Context, c meta.AlbumChange, image []byte, mimeType, sha string) (meta.FolderAccess, error) {
	var out meta.FolderAccess
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO folder_covers (folder_id, image, image_type, image_sha256, set_by_user_id, set_at) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(folder_id) DO UPDATE SET asset_id = NULL, image = excluded.image, image_type = excluded.image_type,
				image_sha256 = excluded.image_sha256, set_by_user_id = excluded.set_by_user_id, set_at = excluded.set_at`,
			c.FolderID, image, mimeType, sha, nullable(c.ActorID), now()); err != nil {
			return err
		}
		out = fa
		out.Folder.CoverAssetID, out.Folder.CoverHidden, out.Folder.CoverImageSHA = "", false, sha
		return recordAlbum(ctx, tx, c.ActorID, "folder.cover_set", "folder", c.FolderID,
			map[string]any{"kind": "image", "bytes": len(image), "type": mimeType})
	})
	if err != nil {
		return meta.FolderAccess{}, err
	}
	return out, nil
}

// ClearCover implements meta.AlbumCovers.
func (s *Store) ClearCover(ctx context.Context, c meta.AlbumChange) (meta.FolderAccess, error) {
	var out meta.FolderAccess
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		out = fa
		out.Folder.CoverAssetID, out.Folder.CoverHidden, out.Folder.CoverImageSHA = "", false, ""
		res, err := tx.ExecContext(ctx, "DELETE FROM folder_covers WHERE folder_id = ?", c.FolderID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err // nothing to clear: nothing written
		}
		return recordAlbum(ctx, tx, c.ActorID, "folder.cover_clear", "folder", c.FolderID, nil)
	})
	if err != nil {
		return meta.FolderAccess{}, err
	}
	return out, nil
}

// CoverImage implements meta.AlbumCovers.
func (s *Store) CoverImage(ctx context.Context, folderID string) ([]byte, string, string, error) {
	var img []byte
	var typ, sha string
	err := s.db.QueryRowContext(ctx, `SELECT fc.image, fc.image_type, fc.image_sha256 FROM folder_covers fc JOIN folders f ON f.folder_id = fc.folder_id
		WHERE fc.folder_id = ? AND fc.image IS NOT NULL AND f.deleted_at IS NULL AND f.archived_at IS NULL`, folderID).Scan(&img, &typ, &sha)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", meta.ErrCoverNotFound
	}
	if err != nil {
		return nil, "", "", classify(err)
	}
	return img, typ, sha, nil
}

// InviteeByEmail implements meta.InviteeFinder.
func (s *Store) InviteeByEmail(ctx context.Context, email string) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT u.user_id FROM users u
		WHERE `+activeUser+` AND (u.login_name = ?1 COLLATE NOCASE
			OR u.user_id IN (SELECT i.user_id FROM user_identities i WHERE i.email = ?1 COLLATE NOCASE))
		LIMIT 2`, email)
	if err != nil {
		return "", classify(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	switch len(ids) {
	case 0:
		return "", meta.ErrInviteeNotFound
	case 1:
		return ids[0], nil
	}
	return "", meta.ErrInviteeAmbiguous
}
