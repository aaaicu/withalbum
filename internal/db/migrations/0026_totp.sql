-- Migration 0026: two-step sign-in with an authenticator app (TOTP, M80).
--
-- totp_secret: the shared secret (base32) once the account confirmed a code;
-- NULL when two-step sign-in is off. totp_last_step: the last time step
-- accepted, so a code is never accepted twice.
ALTER TABLE users ADD COLUMN totp_secret TEXT;
ALTER TABLE users ADD COLUMN totp_enabled_at TEXT;
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

-- A secret shown as a QR code and not yet confirmed (one per account).
CREATE TABLE totp_pending (
  user_id TEXT PRIMARY KEY REFERENCES users(user_id) ON DELETE CASCADE,
  secret TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  failures INTEGER NOT NULL DEFAULT 0
);

-- One-time recovery codes, SHA-256 only.
CREATE TABLE totp_recovery_codes (
  user_id TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  code_sha256 TEXT NOT NULL,
  used_at TEXT,
  PRIMARY KEY (user_id, code_sha256)
);
