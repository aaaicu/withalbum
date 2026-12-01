-- Migration 0023: favorites (M73).
--
-- A person's own collection of photos. Unlike likes nobody else ever sees
-- them: they write no change event, no activity and no audit row. They are
-- shown only while the person can read the album and see the photo; they
-- go with the membership, the account and the final removal of the photo.
CREATE TABLE asset_favorites (
  user_id TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  folder_id TEXT NOT NULL REFERENCES folders(folder_id) ON DELETE CASCADE,
  asset_id TEXT NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
  created_at TEXT NOT NULL,
  PRIMARY KEY(user_id, folder_id, asset_id)
);
CREATE INDEX idx_favorites_recent ON asset_favorites(user_id, created_at);
CREATE INDEX idx_favorites_asset ON asset_favorites(folder_id, asset_id);
