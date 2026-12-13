-- Migration 0034: what the person has read in their activity feed (2026-12-14).
--
-- Until now each phone kept this itself, so a new install or another phone
-- showed every recent item as unread again. activity_seen is "read up to":
-- every item at or before seen_at is read. activity_read_items are items
-- read one by one after it; the server keeps them for 14 days (by the
-- item's time) and at most 500 per person. Both go with the account.
CREATE TABLE activity_seen (
  user_id TEXT PRIMARY KEY REFERENCES users(user_id) ON DELETE CASCADE,
  seen_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE activity_read_items (
  user_id TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  item_id TEXT NOT NULL CHECK (length(item_id) BETWEEN 1 AND 200),
  item_at TEXT NOT NULL,
  PRIMARY KEY (user_id, item_id)
);
CREATE INDEX idx_activity_read_items_at ON activity_read_items(user_id, item_at);
