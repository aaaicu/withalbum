-- Migration 0037: a visual fingerprint of each original (M119, 2026-12-19).
--
-- visual_hash is a 64-bit difference hash (dHash, 16 hex digits) of the
-- original's standard preview: pictures that look alike (the same photo
-- re-saved, resized or re-compressed; shots of a burst) have hashes a few
-- bits apart. Apps use it to suggest duplicates and similar photos to
-- tidy up; the server never removes anything by it. It is derived data,
-- made after the preview by a background worker. Every existing original
-- starts pending (the backfill); one whose preview never becomes ready
-- simply stays pending.
ALTER TABLE blobs ADD COLUMN visual_state TEXT NOT NULL DEFAULT 'pending' CHECK(visual_state IN ('pending','done'));
ALTER TABLE blobs ADD COLUMN visual_hash TEXT CHECK(visual_hash IS NULL OR (visual_state = 'done' AND length(visual_hash) = 16));
CREATE INDEX idx_blobs_visual_pending ON blobs(sha256) WHERE visual_state = 'pending';
