-- Migration 0021: Google/Apple accounts without a password (M66) and
-- account deletion (M67).
--
-- has_password = 0: the account was made by signing up with Google or
-- Apple and its stored hash is of a password nobody knows, so its linked
-- identity is the only way in (and the last one cannot be unlinked).
-- Accounts made that way before this migration are found by their audit
-- row, unless somebody set a password for them since.
ALTER TABLE users ADD COLUMN has_password INTEGER NOT NULL DEFAULT 1 CHECK(has_password IN (0,1));
UPDATE users SET has_password = 0
WHERE user_id IN (SELECT target_id FROM audit_log WHERE action = 'account.sign_up' AND result = 'allowed' AND target_id IS NOT NULL)
  AND user_id NOT IN (SELECT target_id FROM audit_log WHERE action IN ('account.password_reset','account.password_change')
    AND result = 'allowed' AND target_id IS NOT NULL);

-- Failed and refused requests are pruned (internal/audit, M41).
CREATE INDEX idx_audit_denied ON audit_log(occurred_at) WHERE result = 'denied';

-- A deleted account keeps an empty row (no name, no e-mail, no password,
-- disabled) because uploads, invitations and deleted albums refer to it.
-- It is never enabled again.
ALTER TABLE users ADD COLUMN deleted_at TEXT;
CREATE TRIGGER deleted_account_final BEFORE UPDATE OF status, deleted_at ON users
WHEN OLD.deleted_at IS NOT NULL AND (NEW.status != 'disabled' OR NEW.deleted_at IS NOT OLD.deleted_at)
BEGIN SELECT RAISE(ABORT,'a deleted account is final'); END;
