-- Migration 0027: album managers and invitation proposals (M94).
--
-- A manager is a CONTRIBUTOR the owner trusts with the album: rename it,
-- change the other members' roles (never the owner's or another
-- manager's), invite and approve proposals. The role column keeps
-- CONTRIBUTOR so that every SQL check of what a contributor may read or
-- do still holds; the flag only adds management. Only the owner sets it.
ALTER TABLE folder_members ADD COLUMN manager INTEGER NOT NULL DEFAULT 0
  CHECK(manager IN (0, 1) AND (manager = 0 OR role = 'CONTRIBUTOR'));

-- An invitation stays answerable while the album keeps the owner it had
-- when it was written. Until now the inviter was always that owner; a
-- manager, or a member whose proposal was approved, may now be the
-- inviter, so the owner is recorded (NULL on older rows: the inviter).
ALTER TABLE folder_invitations ADD COLUMN owner_user_id TEXT REFERENCES users(user_id);

-- Any member may propose someone (a registered account) for the album.
-- Nothing is granted until the owner or a manager approves: approval
-- creates an ordinary invitation, which the invitee still accepts.
CREATE TABLE folder_invite_proposals (
  proposal_id TEXT PRIMARY KEY,
  folder_id TEXT NOT NULL REFERENCES folders(folder_id) ON DELETE CASCADE,
  proposer_user_id TEXT NOT NULL REFERENCES users(user_id),
  invited_user_id TEXT NOT NULL REFERENCES users(user_id),
  role TEXT NOT NULL CHECK(role IN ('CONTRIBUTOR','VIEWER','UPLOADER')),
  status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected')),
  created_at TEXT NOT NULL,
  decided_at TEXT,
  decided_by_user_id TEXT REFERENCES users(user_id),
  invitation_id TEXT REFERENCES folder_invitations(invitation_id),
  CHECK((status = 'pending') = (decided_at IS NULL)),
  CHECK(status <> 'approved' OR invitation_id IS NOT NULL)
);
-- One open proposal per person per album.
CREATE UNIQUE INDEX idx_invite_proposals_pending ON folder_invite_proposals(folder_id, invited_user_id) WHERE status = 'pending';
CREATE INDEX idx_invite_proposals_folder ON folder_invite_proposals(folder_id, status, created_at);
