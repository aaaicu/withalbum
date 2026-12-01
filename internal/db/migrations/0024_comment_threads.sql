-- Migration 0024: replies to comments and likes of comments (M74).
--
-- A reply names the top-level comment of its thread (one level: a reply to
-- a reply joins the same thread). A comment with replies that is deleted
-- stays as an empty place ("deleted comment", deleted_at set, its text,
-- mentions and likes gone) until its last reply is gone.
ALTER TABLE asset_comments ADD COLUMN parent_id TEXT REFERENCES asset_comments(comment_id) ON DELETE SET NULL;
ALTER TABLE asset_comments ADD COLUMN deleted_at TEXT;
CREATE INDEX idx_asset_comments_parent ON asset_comments(parent_id) WHERE parent_id IS NOT NULL;

-- One like per account and comment.
CREATE TABLE comment_likes (
  comment_id TEXT NOT NULL REFERENCES asset_comments(comment_id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  PRIMARY KEY(comment_id, user_id)
);
CREATE INDEX idx_comment_likes_user ON comment_likes(user_id);
