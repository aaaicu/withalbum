-- Migration 0039: automatic classification by the optional classifier
-- container (M122, 2026-12-19).
--
-- ai_state: whether the classifier has looked at the bytes ('pending',
-- 'done' or 'failed' for an image it could not read). Only originals some
-- account may be shown tags of are sent (meta.PendingAnalysis); the others
-- stay pending and cost nothing. ai_next_at delays a retry after the
-- classifier was unreachable or busy.
ALTER TABLE blobs ADD COLUMN ai_state TEXT NOT NULL DEFAULT 'pending' CHECK(ai_state IN ('pending','done','failed'));
ALTER TABLE blobs ADD COLUMN ai_next_at TEXT;
CREATE INDEX idx_blobs_ai_pending ON blobs(sha256) WHERE ai_state = 'pending';
