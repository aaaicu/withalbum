package sqlitestore

import (
	"context"
	"database/sql"
	"strings"

	"github.com/aaaicu/withalbum/internal/meta"
)

// nicknameOf selects the album nickname of account U in folder F (M108),
// NULL when it has none. F and U are SQL expressions.
func nicknameOf(f, u string) string {
	return `(SELECT an.nickname FROM album_nicknames an WHERE an.folder_id = ` + f + ` AND an.user_id = ` + u + `)`
}

// albumName is the name account U goes by in folder F: its nickname there,
// else name (an SQL expression, usually the account's display_name).
func albumName(f, u, name string) string {
	return `COALESCE(` + nicknameOf(f, u) + `, ` + name + `)`
}

// SetNickname implements meta.Memberships.
func (s *Store) SetNickname(ctx context.Context, c meta.AlbumChange, nickname string) (string, error) {
	var out string
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		if fa.Access.OwnerID != c.ActorID && !fa.Access.HasMembership {
			return meta.ErrMemberNotFound
		}
		var cur sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT nickname FROM album_nicknames WHERE folder_id = ? AND user_id = ?", c.FolderID, c.ActorID).Scan(&cur); err != nil && err != sql.ErrNoRows {
			return err
		}
		if cur.String == nickname {
			out = nickname
			return nil
		}
		if err := setNicknameTx(ctx, tx, c.FolderID, c.ActorID, nickname); err != nil {
			return err
		}
		// Clients keep each asset's uploader name: the assets this person
		// put in the album change for every reader.
		if err := touchUploads(ctx, tx, c.FolderID, c.ActorID); err != nil {
			return err
		}
		out = nickname
		return recordAlbum(ctx, tx, c.ActorID, "member.set_nickname", "folder", c.FolderID,
			map[string]any{"cleared": nickname == ""})
	})
	return out, err
}

// setNicknameTx sets (or, with "", clears) userID's nickname in folderID.
// A name another current member of the folder goes by there (nickname or
// account name, case and surrounding space ignored) is ErrNicknameTaken.
func setNicknameTx(ctx context.Context, tx *sql.Tx, folderID, userID, nickname string) error {
	if nickname == "" {
		_, err := tx.ExecContext(ctx, "DELETE FROM album_nicknames WHERE folder_id = ? AND user_id = ?", folderID, userID)
		return err
	}
	taken, err := nicknameTaken(ctx, tx, folderID, userID, nickname)
	if err != nil {
		return err
	}
	if taken {
		return meta.ErrNicknameTaken
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO album_nicknames (folder_id, user_id, nickname, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (folder_id, user_id) DO UPDATE SET nickname = excluded.nickname, updated_at = excluded.updated_at`, folderID, userID, nickname, now())
	return err
}

// nicknameTaken: another current member (owner included) of folderID goes by
// name there.
func nicknameTaken(ctx context.Context, q *sql.Tx, folderID, userID, name string) (bool, error) {
	// #nosec G202 -- albumName is constant SQL over column names; values are arguments
	rows, err := q.QueryContext(ctx, `SELECT `+albumName("?1", "u.user_id", "u.display_name")+` FROM users u
		WHERE u.user_id <> ?2 AND (u.user_id = (SELECT owner_user_id FROM folders WHERE folder_id = ?1)
			OR EXISTS(SELECT 1 FROM folder_members m WHERE m.folder_id = ?1 AND m.user_id = u.user_id))`, folderID, userID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	want := strings.ToLower(strings.TrimSpace(name))
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return false, err
		}
		if strings.ToLower(strings.TrimSpace(n)) == want {
			return true, nil
		}
	}
	return false, rows.Err()
}

// touchUploads appends asset_updated for every live asset userID uploaded
// to folderID, so that readers' clients fetch the new uploader name.
func touchUploads(ctx context.Context, tx *sql.Tx, folderID, userID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT fa.asset_id, fa.uploader_device_label FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id
		WHERE fa.folder_id = ? AND a.uploaded_by_user_id = ? AND fa.removed_at IS NULL ORDER BY fa.asset_id`, folderID, userID)
	if err != nil {
		return err
	}
	type link struct {
		asset  string
		device sql.NullString
	}
	var links []link
	for rows.Next() {
		var l link
		if err := rows.Scan(&l.asset, &l.device); err != nil {
			rows.Close()
			return err
		}
		links = append(links, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	ts := now()
	for _, l := range links {
		seq, err := nextSeq(ctx, tx, folderID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
			VALUES (?, ?, ?, ?, ?, ?)`, folderID, seq, meta.EventAssetUpdated, l.asset, ts, l.device); err != nil {
			return err
		}
	}
	return nil
}
