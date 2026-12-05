package sqlitestore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Album managers' operations and invitation proposals (M94).

// RenameFolder implements meta.Memberships.
func (s *Store) RenameFolder(ctx context.Context, c meta.AlbumChange, name string) (meta.FolderAccess, error) {
	if name == "" {
		return meta.FolderAccess{}, meta.ErrInvalidFolderName
	}
	var out meta.FolderAccess
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		out = fa
		if fa.Folder.Name == name {
			return nil // unchanged: nothing written
		}
		if _, err := tx.ExecContext(ctx, "UPDATE folders SET folder_name = ? WHERE folder_id = ? AND archived_at IS NULL AND deleted_at IS NULL", name, c.FolderID); err != nil {
			return err
		}
		out.Folder.Name = name
		return recordAlbum(ctx, tx, c.ActorID, "folder.rename", "folder", c.FolderID,
			map[string]any{"from_name": fa.Folder.Name, "to_name": name})
	})
	if err != nil {
		return meta.FolderAccess{}, err
	}
	return out, nil
}

const proposalColumns = `p.proposal_id, p.folder_id, p.proposer_user_id, COALESCE(pu.display_name, ''), p.invited_user_id,
	COALESCE(iu.display_name, ''), p.role, p.status, p.created_at, COALESCE(p.invitation_id, '')
	FROM folder_invite_proposals p LEFT JOIN users pu ON pu.user_id = p.proposer_user_id LEFT JOIN users iu ON iu.user_id = p.invited_user_id`

func scanProposal(row scanner) (meta.Proposal, error) {
	var p meta.Proposal
	var role string
	err := row.Scan(&p.ID, &p.FolderID, &p.ProposerID, &p.ProposerName, &p.InviteeID, &p.InviteeName, &role, &p.Status, &p.CreatedAt, &p.InvitationID)
	p.Role = authz.AlbumRole(role)
	return p, err
}

func getProposal(ctx context.Context, q queryer, id string) (meta.Proposal, error) {
	p, err := scanProposal(q.QueryRowContext(ctx, "SELECT "+proposalColumns+" WHERE p.proposal_id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return meta.Proposal{}, meta.ErrProposalNotFound
	}
	return p, err
}

// ProposeInvitation implements meta.Memberships.
func (s *Store) ProposeInvitation(ctx context.Context, c meta.AlbumChange) (meta.Proposal, error) {
	if !validRole(c.Role) {
		return meta.Proposal{}, meta.ErrInvalidRole
	}
	id, err := newID()
	if err != nil {
		return meta.Proposal{}, err
	}
	var out meta.Proposal
	err = s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		if err := inviteeCheck(ctx, tx, fa, c.FolderID, c.TargetID); err != nil {
			return err
		}
		ts := time.Now().UTC()
		var expires string
		err := tx.QueryRowContext(ctx, "SELECT expires_at FROM folder_invitations WHERE folder_id = ? AND invited_user_id = ? AND status = 'pending'",
			c.FolderID, c.TargetID).Scan(&expires)
		if err == nil && !expiredAt(expires, ts) {
			return meta.ErrInvitationPending
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var open, same int
		if err := tx.QueryRowContext(ctx, `SELECT count(*), count(CASE WHEN invited_user_id = ? THEN 1 END)
			FROM folder_invite_proposals WHERE folder_id = ? AND status = 'pending'`, c.TargetID, c.FolderID).Scan(&open, &same); err != nil {
			return err
		}
		if same > 0 {
			return meta.ErrProposalPending
		}
		if open >= meta.MaxPendingProposals {
			return meta.ErrTooManyProposals
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO folder_invite_proposals
			(proposal_id, folder_id, proposer_user_id, invited_user_id, role, status, created_at)
			VALUES (?, ?, ?, ?, ?, 'pending', ?)`, id, c.FolderID, c.ActorID, c.TargetID, string(c.Role), ts.Format(timeLayout)); err != nil {
			return err
		}
		if err := recordAlbum(ctx, tx, c.ActorID, "invitation.propose", "invite_proposal", id,
			map[string]any{"folder_id": c.FolderID, "invitee_user_id": c.TargetID, "role": string(c.Role)}); err != nil {
			return err
		}
		out, err = getProposal(ctx, tx, id)
		return err
	})
	return out, err
}

// ListProposals implements meta.Memberships.
func (s *Store) ListProposals(ctx context.Context, folderID string) ([]meta.Proposal, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+proposalColumns+" WHERE p.folder_id = ? AND p.status = 'pending' ORDER BY p.created_at, p.proposal_id", folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []meta.Proposal{}
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// DecideProposal implements meta.Memberships. c.TargetID is the proposal.
func (s *Store) DecideProposal(ctx context.Context, c meta.AlbumChange, approve bool) (meta.Proposal, error) {
	if approve && c.Role != "" && !validRole(c.Role) {
		return meta.Proposal{}, meta.ErrInvalidRole
	}
	var out meta.Proposal
	err := s.changeTx(ctx, c, c.FolderID, func(tx *sql.Tx, fa meta.FolderAccess) error {
		p, err := getProposal(ctx, tx, c.TargetID)
		if err != nil {
			return err
		}
		if p.FolderID != c.FolderID || p.Status != "pending" {
			return meta.ErrProposalNotFound
		}
		ts := time.Now().UTC().Format(timeLayout)
		if !approve {
			if _, err := tx.ExecContext(ctx, "UPDATE folder_invite_proposals SET status = 'rejected', decided_at = ?, decided_by_user_id = ? WHERE proposal_id = ?",
				ts, c.ActorID, p.ID); err != nil {
				return err
			}
			if err := recordAlbum(ctx, tx, c.ActorID, "invitation.proposal_reject", "invite_proposal", p.ID,
				map[string]any{"folder_id": p.FolderID, "invitee_user_id": p.InviteeID, "proposer_user_id": p.ProposerID}); err != nil {
				return err
			}
			out, err = getProposal(ctx, tx, p.ID)
			return err
		}
		role := p.Role
		if c.Role != "" {
			role = c.Role
		}
		// The invitation comes from the proposer (the person the invitee
		// knows); the approver is audited.
		inv, err := createInvitationTx(ctx, tx, fa, p.FolderID, c.ActorID, p.ProposerID, p.InviteeID, role, false,
			map[string]any{"proposal_id": p.ID, "proposer_user_id": p.ProposerID})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE folder_invite_proposals SET status = 'approved', decided_at = ?, decided_by_user_id = ?, invitation_id = ? WHERE proposal_id = ?",
			ts, c.ActorID, inv.ID, p.ID); err != nil {
			return err
		}
		out, err = getProposal(ctx, tx, p.ID)
		return err
	})
	return out, err
}
