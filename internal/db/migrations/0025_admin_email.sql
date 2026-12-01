-- Migration 0025: administrators sign in with an e-mail address (M77).
--
-- email_verified_at: the login name is an e-mail address whose owner typed
-- the code the server sent there. Only such an account can be reset by mail.
ALTER TABLE users ADD COLUMN email_verified_at TEXT;

-- The code of an address being verified (one per account).
CREATE TABLE email_codes (
  user_id TEXT PRIMARY KEY REFERENCES users(user_id) ON DELETE CASCADE,
  email TEXT NOT NULL,
  code_sha256 TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  failures INTEGER NOT NULL DEFAULT 0
);

-- A temporary password sent by mail (one per account). The account keeps its
-- password until somebody signs in with the temporary one.
CREATE TABLE password_resets (
  user_id TEXT PRIMARY KEY REFERENCES users(user_id) ON DELETE CASCADE,
  temp_sha256 TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL
);

-- A session opened with a temporary password can only set a new password.
ALTER TABLE auth_sessions ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0 CHECK(must_change_password IN (0,1));
