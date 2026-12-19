-- Migration 0040: grid thumbnails made ahead of time (M123, 2026-12-19).
--
-- thumb_state says whether the thumbnail worker has handled the
-- original: made its grid thumbnail (.system/thumbs, from the standard
-- preview) or found none to make. Every existing original starts pending
-- (the backfill); one whose preview never becomes ready stays pending. A
-- remade preview sets it pending again.
ALTER TABLE blobs ADD COLUMN thumb_state TEXT NOT NULL DEFAULT 'pending' CHECK(thumb_state IN ('pending','done'));
CREATE INDEX idx_blobs_thumb_pending ON blobs(sha256) WHERE thumb_state = 'pending';
