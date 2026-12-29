package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Copying and moving between albums (M96), and copying into another folder
// of the same album (M144).

var _ meta.Transfers = (*Store)(nil)

// TransferItems implements meta.Transfers.
func (s *Store) TransferItems(ctx context.Context, t meta.Transfer) (meta.TransferResult, error) {
	var res meta.TransferResult
	c := t.Source
	same := t.TargetFolderID == c.FolderID
	if same && t.Move { // MoveItems does that
		return res, meta.ErrSameAlbum
	}
	err := s.changeTxView(ctx, c, c.FolderID, func(tx *sql.Tx, src meta.FolderAccess, view meta.View) error {
		p, err := principalTx(ctx, tx, c.ActorID, c.SessionID)
		if err != nil {
			return err
		}
		dst, err := getFolderAccess(ctx, tx, t.TargetFolderID, c.ActorID)
		if errors.Is(err, meta.ErrFolderNotFound) {
			return meta.ErrTargetNotFound
		}
		if err != nil {
			return err
		}
		if !dst.Access.HasMembership && dst.Access.OwnerID != c.ActorID {
			return meta.ErrTargetNotFound
		}
		if err := t.TargetAuthorize(p, dst.Access); err != nil {
			return fmt.Errorf("%w: %v", meta.ErrTargetDenied, err)
		}
		organize := t.TargetOrganize != nil && t.TargetOrganize(p, dst.Access)
		res.TargetUploadOnly = dst.Access.OwnerID != c.ActorID && dst.Access.MemberRole == authz.Uploader
		if t.TargetSubfolder != "" {
			if !organize {
				return meta.ErrTargetDenied
			}
			if _, err := liveSubfolder(ctx, tx, t.TargetFolderID, t.TargetSubfolder); err != nil {
				return err
			}
		}
		tr := transferTx{ctx: ctx, tx: tx, src: c.FolderID, dst: t.TargetFolderID, actor: c.ActorID, ts: now(), view: view, organize: organize, same: same, res: &res}
		// Photos picked one by one go to the target folder.
		for _, aid := range t.AssetIDs {
			if err := tr.asset(aid, t.TargetSubfolder); err != nil {
				return err
			}
		}
		// Folders: recreated (organize) or flattened into the top.
		for _, sid := range t.SubfolderIDs {
			f, err := liveSubfolder(ctx, tx, c.FolderID, sid)
			if err != nil {
				return err
			}
			if same {
				// Into itself it would copy its own copies.
				if under, err := isUnder(ctx, tx, c.FolderID, t.TargetSubfolder, sid); err != nil {
					return err
				} else if under {
					return meta.ErrSubfolderCycle
				}
			}
			place := ""
			if organize {
				place = t.TargetSubfolder
			}
			if err := tr.folder(f, place); err != nil {
				return err
			}
		}
		if res.SubfoldersCopied > 0 {
			if err := bumpSubfolders(ctx, tx, t.TargetFolderID); err != nil {
				return err
			}
		}
		if t.Move {
			for _, aid := range tr.copied {
				if err := trashAssetTx(ctx, tx, c.FolderID, c.ActorID, aid, tr.ts); err != nil {
					return err
				}
				res.AssetsMoved++
			}
			for _, sid := range t.SubfolderIDs {
				n, _, err := trashSubtree(ctx, tx, c.FolderID, c.ActorID, sid, view)
				if err != nil {
					return err
				}
				res.AssetsMoved += n
			}
			if len(t.SubfolderIDs) > 0 {
				if err := bumpSubfolders(ctx, tx, c.FolderID); err != nil {
					return err
				}
			}
		}
		details := map[string]any{"from_folder_id": c.FolderID, "to_folder_id": t.TargetFolderID, "to_subfolder": t.TargetSubfolder,
			"move": t.Move, "assets_copied": res.AssetsCopied, "assets_present": res.AssetsPresent, "subfolders_copied": res.SubfoldersCopied}
		if same {
			return recordAlbum(ctx, tx, c.ActorID, "subfolder.copy_items", "folder", c.FolderID, details)
		}
		if err := recordAlbum(ctx, tx, c.ActorID, "asset.transfer", "folder", c.FolderID, details); err != nil {
			return err
		}
		return recordAlbum(ctx, tx, c.ActorID, "asset.transfer_in", "folder", t.TargetFolderID, details)
	})
	return res, err
}

type transferTx struct {
	ctx      context.Context
	tx       *sql.Tx
	src, dst string
	actor    string
	ts       string
	view     meta.View
	organize bool
	// same: src and dst are one album. A photo is then present only when
	// its original is in that very folder, and its copy keeps who added it
	// and when, and stays hidden or blurred (else a copy would show a
	// hidden photo to viewers).
	same bool
	res  *meta.TransferResult
	// copied: source photos picked one by one that were copied or present
	// (Move sends them to the source's trash; folders go with trashSubtree).
	copied []string
}

// asset copies source photo aid into the target at place ("" = top).
func (t *transferTx) asset(aid, place string) error {
	if t.res.AssetsCopied+t.res.AssetsPresent >= meta.MaxTransferAssets {
		return meta.ErrTooManyItems
	}
	var sha, filename, kind string
	var previewReady bool
	var previewState, pairing, previewSHA sql.NullString
	// #nosec G202 -- visibleIn is constant SQL
	err := t.tx.QueryRowContext(t.ctx, `SELECT a.original_sha256, a.original_filename, a.media_kind, a.preview_ready, a.preview_state,
			a.pairing_state, a.preview_sha256
		FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id
		WHERE fa.folder_id = ? AND fa.asset_id = ? AND fa.removed_at IS NULL AND `+visibleIn(t.view), t.src, aid).
		Scan(&sha, &filename, &kind, &previewReady, &previewState, &pairing, &previewSHA)
	if errors.Is(err, sql.ErrNoRows) {
		return meta.ErrAssetNotFound
	}
	if err != nil {
		return err
	}
	t.copied = append(t.copied, aid)
	var present bool
	if err := t.tx.QueryRowContext(t.ctx, `SELECT EXISTS(SELECT 1 FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id
		WHERE fa.folder_id = ?1 AND fa.removed_at IS NULL AND a.original_sha256 = ?2 AND (NOT ?3 OR COALESCE(fa.subfolder_id, '') = ?4))`,
		t.dst, sha, t.same, place).Scan(&present); err != nil {
		return err
	}
	if present {
		t.res.AssetsPresent++
		return nil
	}
	id, err := newID()
	if err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(t.ctx, `INSERT INTO assets (asset_id, original_sha256, original_filename, media_kind, preview_sha256, preview_ready,
			preview_state, pairing_state, uploaded_by_user_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, sha, filename, kind, previewSHA, previewReady, previewState, pairing, t.actor, t.ts); err != nil {
		return fmt.Errorf("copy asset: %w", err)
	}
	if _, err := t.tx.ExecContext(t.ctx, `INSERT INTO asset_components (asset_id, role, sha256, filename, pairing_id, added_at)
		SELECT ?, role, sha256, filename, pairing_id, ? FROM asset_components WHERE asset_id = ?`, id, t.ts, aid); err != nil {
		return fmt.Errorf("copy components: %w", err)
	}
	if t.same {
		if _, err := t.tx.ExecContext(t.ctx, `UPDATE assets SET (uploaded_by_user_id, created_at) =
			(SELECT o.uploaded_by_user_id, o.created_at FROM assets o WHERE o.asset_id = ?) WHERE asset_id = ?`, aid, id); err != nil {
			return fmt.Errorf("copy uploader: %w", err)
		}
		if _, err := t.tx.ExecContext(t.ctx, `INSERT INTO folder_assets (folder_id, asset_id, added_by_user_id, added_at, uploader_device_label,
				hidden_at, hidden_by_user_id, blurred_at, blurred_by_user_id, subfolder_id)
			SELECT folder_id, ?, added_by_user_id, added_at, uploader_device_label, hidden_at, hidden_by_user_id, blurred_at, blurred_by_user_id, ?
			FROM folder_assets WHERE folder_id = ? AND asset_id = ?`, id, nullable(place), t.src, aid); err != nil {
			return fmt.Errorf("link copy: %w", err)
		}
	} else if _, err := t.tx.ExecContext(t.ctx, `INSERT INTO folder_assets (folder_id, asset_id, added_by_user_id, added_at, subfolder_id)
		VALUES (?, ?, ?, ?, ?)`, t.dst, id, t.actor, t.ts, nullable(place)); err != nil {
		return fmt.Errorf("link copy: %w", err)
	}
	seq, err := nextSeq(t.ctx, t.tx, t.dst)
	if err != nil {
		return err
	}
	if _, err := t.tx.ExecContext(t.ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
		VALUES (?, ?, ?, ?, ?, NULL)`, t.dst, seq, meta.EventAssetAdded, id, t.ts); err != nil {
		return err
	}
	t.res.AssetsCopied++
	return nil
}

// folder copies source subfolder f (with everything inside) into the
// target: recreated under parent when organizing, else its photos go to
// the target's top.
func (t *transferTx) folder(f meta.Subfolder, parent string) error {
	place := ""
	if t.organize {
		var existing string
		err := t.tx.QueryRowContext(t.ctx, `SELECT subfolder_id FROM album_subfolders WHERE folder_id = ? AND COALESCE(parent_id, '') = ?
			AND name = ? AND removed_at IS NULL`, t.dst, parent, f.Name).Scan(&existing)
		switch {
		case err == nil:
			place = existing
		case errors.Is(err, sql.ErrNoRows):
			d, err := depthOf(t.ctx, t.tx, t.dst, parent)
			if err != nil {
				return err
			}
			if d+1 > meta.MaxSubfolderDepth {
				return meta.ErrTooDeep
			}
			id, err := newID()
			if err != nil {
				return err
			}
			if _, err := t.tx.ExecContext(t.ctx, `INSERT INTO album_subfolders (subfolder_id, folder_id, parent_id, name, created_by_user_id, created_at)
				VALUES (?, ?, ?, ?, ?, ?)`, id, t.dst, nullable(parent), f.Name, t.actor, t.ts); err != nil {
				return err
			}
			place = id
			t.res.SubfoldersCopied++
		default:
			return err
		}
	}
	// #nosec G202 -- visibleIn is constant SQL
	assets, err := queryStrings(t.ctx, t.tx, `SELECT fa.asset_id FROM folder_assets fa WHERE fa.folder_id = ? AND fa.subfolder_id = ?
		AND fa.removed_at IS NULL AND `+visibleIn(t.view)+` ORDER BY fa.added_at, fa.asset_id`, t.src, f.ID)
	if err != nil {
		return err
	}
	for _, aid := range assets {
		if err := t.asset(aid, place); err != nil {
			return err
		}
	}
	// Photos of a folder go with the folder (trashSubtree), not one by one.
	t.copied = t.copied[:len(t.copied)-len(assets)]
	kids, err := queryStrings(t.ctx, t.tx, "SELECT subfolder_id FROM album_subfolders WHERE folder_id = ? AND parent_id = ? AND removed_at IS NULL ORDER BY name, subfolder_id",
		t.src, f.ID)
	if err != nil {
		return err
	}
	for _, k := range kids {
		kf, err := liveSubfolder(t.ctx, t.tx, t.src, k)
		if err != nil {
			return err
		}
		if err := t.folder(kf, place); err != nil {
			return err
		}
	}
	return nil
}
