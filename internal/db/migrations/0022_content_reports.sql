-- Migration 0022: reports of photos and comments (M69).
--
-- Anyone who can read an album may report a photo or a comment in it; the
-- album's owner sees the report (never who made it) and resolves it, after
-- deleting the content or removing the member if needed. One open report
-- per reporter and target.
CREATE TABLE content_reports (
  report_id TEXT PRIMARY KEY CHECK(length(report_id) = 32),
  folder_id TEXT NOT NULL REFERENCES folders(folder_id) ON DELETE CASCADE,
  asset_id TEXT NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
  comment_id TEXT REFERENCES asset_comments(comment_id) ON DELETE CASCADE,
  reporter_user_id TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  reason TEXT NOT NULL CHECK(reason IN ('harassment','sexual','violence','privacy','illegal','spam','other')),
  note TEXT CHECK(note IS NULL OR length(note) <= 500),
  created_at TEXT NOT NULL,
  resolved_at TEXT
);
CREATE UNIQUE INDEX idx_reports_open ON content_reports(folder_id, asset_id, COALESCE(comment_id, ''), reporter_user_id) WHERE resolved_at IS NULL;
CREATE INDEX idx_reports_folder ON content_reports(folder_id, created_at);
