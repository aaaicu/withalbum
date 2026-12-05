-- Migration 0028: folders inside an album (M95).
--
-- An album (folders row) holds a tree of subfolders; each photo of the
-- album sits in one of them or at the top (folder_assets.subfolder_id
-- NULL). Organizing is the album's own view of its photos: it changes
-- nothing about the originals, their access or the trash. Names are unique
-- among a subfolder's live siblings. A removed subfolder (removed_at) is
-- gone for everyone; the photos it held went to the album's trash and come
-- back at the top when restored.
CREATE TABLE album_subfolders (
  subfolder_id TEXT PRIMARY KEY,
  folder_id TEXT NOT NULL REFERENCES folders(folder_id) ON DELETE CASCADE,
  parent_id TEXT REFERENCES album_subfolders(subfolder_id),
  name TEXT NOT NULL CHECK(length(name) > 0),
  created_by_user_id TEXT REFERENCES users(user_id) ON DELETE SET NULL,
  created_at TEXT NOT NULL,
  removed_at TEXT
);
CREATE UNIQUE INDEX idx_subfolders_name ON album_subfolders(folder_id, COALESCE(parent_id, ''), name) WHERE removed_at IS NULL;
CREATE INDEX idx_subfolders_folder ON album_subfolders(folder_id, removed_at);

ALTER TABLE folder_assets ADD COLUMN subfolder_id TEXT REFERENCES album_subfolders(subfolder_id);
CREATE INDEX idx_folder_assets_subfolder ON folder_assets(folder_id, subfolder_id) WHERE subfolder_id IS NOT NULL;

-- Bumped by every change of the album's subfolder tree, so that clients see
-- it in the folder (and the albums_tag of GET /sync/state) and fetch the
-- tree again. Moving photos changes their asset_updated events instead.
ALTER TABLE folders ADD COLUMN subfolders_rev INTEGER NOT NULL DEFAULT 0;
