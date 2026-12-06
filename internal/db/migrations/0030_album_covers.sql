-- Migration 0030: album covers (M102).
--
-- An album shows its most recent photo as its cover unless the owner or a
-- manager chose one: a photo of the album (asset_id) or an image of its
-- own (image, at most 4 MB, JPEG or PNG). The image lives in the database
-- so that backups, restores and the purge of a deleted album carry it
-- along. asset_id is not a foreign key: the photo may later leave the
-- album (trash, purge); readers then see the default cover again.
CREATE TABLE folder_covers (
  folder_id TEXT PRIMARY KEY REFERENCES folders(folder_id) ON DELETE CASCADE,
  asset_id TEXT,
  image BLOB,
  image_type TEXT,
  image_sha256 TEXT,
  set_by_user_id TEXT REFERENCES users(user_id) ON DELETE SET NULL,
  set_at TEXT NOT NULL,
  CHECK ((asset_id IS NULL) <> (image IS NULL)),
  CHECK (image IS NULL OR (image_type IN ('image/jpeg', 'image/png') AND length(image_sha256) = 64 AND length(image) <= 4194304))
);
