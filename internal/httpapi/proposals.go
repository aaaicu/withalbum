package httpapi

import (
	"net/http"

	"github.com/aaaicu/withalbum/internal/authz"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Invitation proposals (M94): any member proposes a registered account by
// user_id; nothing is granted until the owner or a manager approves it,
// which creates an ordinary invitation from the proposer that the invitee
// still accepts. A proposal does not reveal an account's state any more
// than an invitation does (invitee_not_found for every account that cannot
// be invited).

type proposalJSON struct {
	ID           string  `json:"proposal_id"`
	FolderID     string  `json:"folder_id"`
	ProposerID   string  `json:"proposer_user_id"`
	ProposerName *string `json:"proposer_name"`
	InviteeID    string  `json:"invited_user_id"`
	InviteeName  *string `json:"invitee_name"`
	Role         string  `json:"role"`
	Status       string  `json:"status"`
	CreatedAt    string  `json:"created_at"`
	InvitationID *string `json:"invitation_id,omitempty"`
}

func proposalView(p meta.Proposal) proposalJSON {
	return proposalJSON{ID: p.ID, FolderID: p.FolderID, ProposerID: p.ProposerID, ProposerName: optString(p.ProposerName),
		InviteeID: p.InviteeID, InviteeName: optString(p.InviteeName), Role: string(p.Role), Status: p.Status,
		CreatedAt: p.CreatedAt, InvitationID: optString(p.InvitationID)}
}

func proposalsView(list []meta.Proposal) []proposalJSON {
	out := make([]proposalJSON, 0, len(list))
	for _, p := range list {
		out = append(out, proposalView(p))
	}
	return out
}

// proposeInvitation: {"invited_user_id": ..., "role": ...}.
func (s *Server) proposeInvitation(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		InviteeID    string `json:"invited_user_id"`
		InviteeEmail string `json:"invited_email"`
		Role         string `json:"role"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !s.resolveInvitee(w, r, &req.InviteeID, req.InviteeEmail) {
		return
	}
	if !s.storageReady(w) {
		return
	}
	c := s.change(a, authz.ProposeInvite, req.InviteeID)
	c.Role = authz.AlbumRole(req.Role)
	p, err := s.members.ProposeInvitation(r.Context(), c)
	if err != nil {
		membershipError(w, "propose invitation", err)
		return
	}
	jsonReply(w, 201, proposalView(p))
}

func (s *Server) listProposals(w http.ResponseWriter, r *http.Request, a albumRequest) {
	list, err := s.members.ListProposals(r.Context(), a.Folder.Folder.ID)
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	jsonReply(w, 200, map[string]any{"folder_id": a.Folder.Folder.ID, "proposals": proposalsView(list)})
}

// approveProposal: optional {"role": ...} overrides the proposed role.
// The reply is the proposal (approved, with invitation_id) and the
// invitation.
func (s *Server) approveProposal(w http.ResponseWriter, r *http.Request, a albumRequest) {
	var req struct {
		Role string `json:"role"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	if !s.storageReady(w) {
		return
	}
	c := s.change(a, authz.InviteMember, r.PathValue("proposalID"))
	c.Role = authz.AlbumRole(req.Role)
	p, err := s.members.DecideProposal(r.Context(), c, true)
	if err != nil {
		membershipError(w, "approve proposal", err)
		return
	}
	out := map[string]any{"proposal": proposalView(p)}
	if inv, err := s.members.ListFolderInvitations(r.Context(), a.Folder.Folder.ID); err == nil {
		for _, i := range inv {
			if i.ID == p.InvitationID {
				out["invitation"] = ownerInvitationView(i)
			}
		}
	}
	jsonReply(w, 200, out)
}

func (s *Server) rejectProposal(w http.ResponseWriter, r *http.Request, a albumRequest) {
	if !s.storageReady(w) {
		return
	}
	p, err := s.members.DecideProposal(r.Context(), s.change(a, authz.InviteMember, r.PathValue("proposalID")), false)
	if err != nil {
		membershipError(w, "reject proposal", err)
		return
	}
	jsonReply(w, 200, proposalView(p))
}
