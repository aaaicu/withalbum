-- Migration 0029: originals no album holds any more are reclaimed (M99).
--
-- A photo removed from an album stays in its trash for 30 days; then the
-- removal is made final (folder_assets.purged_at). The asset row has to
-- stay (album events refer to it), and with it the blobs row (foreign
-- keys), but the original's file is no longer reachable from any album.
-- When every asset holding an original (as original, preview or paired
-- video) has only final removals, its pool file, preview and playback copy
-- are deleted and the row is marked reclaimed_at. The same bytes uploaded
-- again bring the file back and clear the mark. A reclaimed row has no
-- file: verify, backup and the startup check skip it.
ALTER TABLE blobs ADD COLUMN reclaimed_at TEXT;
CREATE INDEX idx_blobs_reclaimed ON blobs(reclaimed_at) WHERE reclaimed_at IS NOT NULL;
CREATE INDEX idx_asset_preview_blob ON assets(preview_sha256) WHERE preview_sha256 IS NOT NULL;
