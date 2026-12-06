-- Migration 0031: album nicknames (M108).
--
-- Each person may use another name inside one album: the owner or a
-- member sets it for themselves only. Inside that album it replaces the
-- account's display name wherever people are named (comments, mentions,
-- likes, activity, members, uploader); elsewhere the account name stays.
-- No row = the account name. The row goes when the person leaves or is
-- removed from the album, and with the album or the account.
CREATE TABLE album_nicknames (
  folder_id TEXT NOT NULL REFERENCES folders(folder_id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  nickname TEXT NOT NULL CHECK (length(nickname) BETWEEN 1 AND 12),
  updated_at TEXT NOT NULL,
  PRIMARY KEY (folder_id, user_id)
);
