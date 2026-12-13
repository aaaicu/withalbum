package sqlitestore

import (
	"context"
	"database/sql"

	"github.com/aaaicu/withalbum/internal/auth/password"
	"github.com/aaaicu/withalbum/internal/auth/session"
	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Account deletion (meta.Accounts, M67). What identifies the person goes in
// one transaction: names, linked identities, devices' names, sessions,
// memberships, likes, comments and the name in others' mentions. The row
// itself stays, empty and disabled (migration 0021), because uploads,
// answered invitations and deleted albums refer to it.

var _ meta.Accounts = (*Store)(nil)

// deletedName replaces the name where a row must keep one.
const deletedName = "탈퇴한 사용자"

// AccountHoldings implements meta.Accounts.
func (s *Store) AccountHoldings(ctx context.Context, userID string) (meta.OwnedAlbums, error) {
	h, err := accountHoldings(ctx, s.db, userID)
	if err != nil {
		return h, classify(err)
	}
	return h, classify(requireOtherAdmin(ctx, s.db, userID))
}

func accountHoldings(ctx context.Context, q queryer, userID string) (h meta.OwnedAlbums, err error) {
	err = q.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM folders WHERE owner_user_id = ?1 AND deleted_at IS NULL),
		(SELECT count(*) FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id JOIN folders f ON f.folder_id = fa.folder_id
			WHERE a.uploaded_by_user_id = ?1 AND fa.removed_at IS NULL AND f.owner_user_id <> ?1 AND f.deleted_at IS NULL)`, userID).
		Scan(&h.Albums, &h.Uploads)
	return h, err
}

// requireOtherAdmin: an administrator may go only while another one who can
// use the dashboard (active, with a password) remains.
func requireOtherAdmin(ctx context.Context, q queryer, userID string) error {
	var last bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE user_id = ?1 AND server_role = 'SERVER_ADMIN')
		AND NOT EXISTS(SELECT 1 FROM users WHERE user_id <> ?1 AND server_role = 'SERVER_ADMIN' AND status = 'active'
			AND has_password = 1 AND substr(password_hash, 1, 1) <> ?2)`, userID, password.LockedPrefix).Scan(&last); err != nil {
		return err
	}
	if last {
		return meta.ErrLastAdmin
	}
	return nil
}

// DeleteAccount implements meta.Accounts.
func (s *Store) DeleteAccount(ctx context.Context, d meta.AccountDeletion) error {
	return classify(s.deleteAccount(ctx, d))
}

func (s *Store) deleteAccount(ctx context.Context, d meta.AccountDeletion) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	action, actor := "account.delete", d.UserID
	if d.ActorUserID != "" && d.ActorUserID != d.UserID {
		// An administrator deletes another account (M83): the
		// administrator's session must still be valid, the target may be
		// disabled.
		a, err := principalTx(ctx, tx, d.ActorUserID, d.SessionID)
		if err != nil {
			return err
		}
		if !a.Active || d.SessionID == "" || a.ServerRole != authz.ServerAdmin {
			return meta.ErrAccountGone
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE user_id = ? AND deleted_at IS NULL)", d.UserID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return meta.ErrNoAccount
		}
		action, actor = "account.delete_by_admin", d.ActorUserID
	} else {
		p, err := principalTx(ctx, tx, d.UserID, d.SessionID)
		if err != nil {
			return err
		}
		if !p.Active || d.SessionID == "" {
			return meta.ErrAccountGone
		}
	}
	if err := requireOtherAdmin(ctx, tx, d.UserID); err != nil {
		return err
	}
	h, err := accountHoldings(ctx, tx, d.UserID)
	if err != nil {
		return err
	}
	if h.Albums > 0 && !d.DeleteAlbums {
		return meta.ErrOwnsAlbums
	}
	ts := now()
	if err := deleteOwnedAlbums(ctx, tx, d.UserID, ts); err != nil {
		return err
	}
	if d.DeleteUploads {
		if err := trashUploads(ctx, tx, d.UserID, ts); err != nil {
			return err
		}
	}
	if err := dropAllSocial(ctx, tx, d.UserID, ts); err != nil {
		return err
	}
	// Every remaining row that names the person or lets them in.
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"DELETE FROM folder_members WHERE user_id = ?", []any{d.UserID}},
		{"DELETE FROM album_nicknames WHERE user_id = ?", []any{d.UserID}},
		{"UPDATE folder_invitations SET status = 'revoked', revoked_at = ?, revoke_reason = 'revoked_by_owner' WHERE status = 'pending' AND (invited_user_id = ? OR inviter_user_id = ?)", []any{ts, d.UserID, d.UserID}},
		{"UPDATE folder_invite_proposals SET status = 'rejected', decided_at = ? WHERE status = 'pending' AND (invited_user_id = ? OR proposer_user_id = ?)", []any{ts, d.UserID, d.UserID}},
		{"UPDATE invite_links SET revoked_at = ?, revoke_reason = 'revoked_by_owner' WHERE revoked_at IS NULL AND creator_user_id = ?", []any{ts, d.UserID}},
		{"DELETE FROM content_reports WHERE reporter_user_id = ?", []any{d.UserID}},
		{"DELETE FROM user_identities WHERE user_id = ?", []any{d.UserID}},
		{"DELETE FROM sign_up_requests WHERE user_id = ?", []any{d.UserID}},
		{"DELETE FROM email_codes WHERE user_id = ?", []any{d.UserID}},
		{"DELETE FROM password_resets WHERE user_id = ?", []any{d.UserID}},
		{"DELETE FROM totp_pending WHERE user_id = ?", []any{d.UserID}},
		{"DELETE FROM totp_recovery_codes WHERE user_id = ?", []any{d.UserID}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	if _, err := session.RevokeUserTx(ctx, tx, d.UserID, "", session.ReasonAccountDeleted); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE devices SET device_name = 'deleted' WHERE user_id = ?", d.UserID); err != nil {
		return err
	}
	// The user ID is random, so the freed login name says nothing.
	if _, err := tx.ExecContext(ctx, `UPDATE users SET login_name = ?, display_name = ?, password_hash = ?, has_password = 0, email_verified_at = NULL,
		totp_secret = NULL, totp_enabled_at = NULL,
		server_role = 'USER', can_create_albums = 0, status = 'disabled', deleted_at = ? WHERE user_id = ?`,
		"deleted-"+d.UserID[:min(24, len(d.UserID))], deletedName, password.LockedPrefix+"deleted", ts, d.UserID); err != nil {
		return err
	}
	if err := recordAlbum(ctx, tx, actor, action, "user", d.UserID, map[string]any{
		"albums_deleted": h.Albums, "uploads": h.Uploads, "uploads_to_trash": d.DeleteUploads}); err != nil {
		return err
	}
	if d.BeforeCommit != nil {
		if err := d.BeforeCommit(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// deleteOwnedAlbums puts every album the account owns, archived ones too,
// where DeleteFolder puts one: hidden now, purged after 30 days.
func deleteOwnedAlbums(ctx context.Context, tx *sql.Tx, userID, ts string) error {
	ids, err := queryStrings(ctx, tx, "SELECT folder_id FROM folders WHERE owner_user_id = ? AND deleted_at IS NULL ORDER BY folder_id", userID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, "UPDATE folders SET deleted_at = ? WHERE folder_id = ?", ts, id); err != nil {
			return err
		}
		n, nl, err := revokePending(ctx, tx, id, meta.ReasonAlbumDeleted)
		if err != nil {
			return err
		}
		if err := recordAlbum(ctx, tx, userID, "folder.delete", "folder", id, map[string]any{
			"invitations_revoked": n, "invite_links_revoked": nl, "account_deleted": true}); err != nil {
			return err
		}
	}
	return nil
}

// trashUploads moves the account's photos in other people's albums to those
// albums' trash, like RemoveAsset.
func trashUploads(ctx context.Context, tx *sql.Tx, userID, ts string) error {
	links, err := queryLinks(ctx, tx, `SELECT fa.folder_id, fa.asset_id, '' FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id
		WHERE a.uploaded_by_user_id = ? AND fa.removed_at IS NULL ORDER BY fa.folder_id, fa.asset_id`, userID)
	if err != nil {
		return err
	}
	for _, l := range links {
		if _, err := tx.ExecContext(ctx, "UPDATE folder_assets SET removed_at = ?, removed_by_user_id = ? WHERE folder_id = ? AND asset_id = ?",
			ts, userID, l.folder, l.asset); err != nil {
			return err
		}
		seq, err := nextSeq(ctx, tx, l.folder)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
			VALUES (?, ?, ?, ?, ?, NULL)`, l.folder, seq, meta.EventAssetRemoved, l.asset, ts); err != nil {
			return err
		}
	}
	return nil
}

// dropAllSocial deletes the account's likes and comments everywhere, with
// the events that tell other members, and its name in others' mentions.
func dropAllSocial(ctx context.Context, tx *sql.Tx, userID, ts string) error {
	folders, err := queryStrings(ctx, tx, "SELECT DISTINCT folder_id FROM asset_likes WHERE user_id = ? ORDER BY folder_id", userID)
	if err != nil {
		return err
	}
	for _, f := range folders {
		if _, err := dropLikes(ctx, tx, f, userID); err != nil {
			return err
		}
	}
	comments, err := queryLinks(ctx, tx, `SELECT c.folder_id, c.asset_id, c.comment_id FROM asset_comments c
		WHERE c.author_user_id = ? AND c.deleted_at IS NULL ORDER BY c.folder_id, c.created_at, c.comment_id`, userID)
	if err != nil {
		return err
	}
	for _, q := range []string{"DELETE FROM comment_likes WHERE user_id = ?", "DELETE FROM asset_favorites WHERE user_id = ?",
		"DELETE FROM activity_seen WHERE user_id = ?", "DELETE FROM activity_read_items WHERE user_id = ?",
		// The account's replies first: a comment they were the only replies to goes whole.
		"DELETE FROM asset_comments WHERE author_user_id = ? AND parent_id IS NOT NULL"} {
		if _, err := tx.ExecContext(ctx, q, userID); err != nil {
			return err
		}
	}
	for _, c := range comments {
		// Others' replies stay under the comment's empty place.
		if err := removeComment(ctx, tx, c.comment, ts); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM asset_comments WHERE deleted_at IS NOT NULL
		AND NOT EXISTS(SELECT 1 FROM asset_comments r WHERE r.parent_id = asset_comments.comment_id)`); err != nil {
		return err
	}
	for _, c := range comments {
		var in bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM folder_assets WHERE folder_id = ? AND asset_id = ? AND removed_at IS NULL)",
			c.folder, c.asset).Scan(&in); err != nil {
			return err
		}
		if !in {
			continue
		}
		if _, err := appendSocialEvent(ctx, tx, c.folder, meta.EventCommentRemoved, c.asset, c.comment, ts); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE comment_mentions SET display_name = ? WHERE user_id = ?", deletedName, userID)
	return err
}

type assetLink struct{ folder, asset, comment string }

func queryLinks(ctx context.Context, tx *sql.Tx, query, userID string) ([]assetLink, error) {
	rows, err := tx.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []assetLink
	for rows.Next() {
		var l assetLink
		if err := rows.Scan(&l.folder, &l.asset, &l.comment); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
