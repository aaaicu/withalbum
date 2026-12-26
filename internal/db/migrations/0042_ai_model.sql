-- Migration 0042: which classifier looked at a photo (M139, 2026-12-27).
--
-- ai_tags names the model of each tag, but most photos get no tag, so
-- blobs.ai_model says which model looked at the bytes: with another one the
-- photo is analyzed again (meta.AITags.UseModel). The tags so far were made
-- by the first classifier, which always gave the closest of 44 names (four
-- in ten were wrong): they go, and every photo is analyzed again. The
-- corrections of the accounts (ai_tag_edits) stay.
ALTER TABLE blobs ADD COLUMN ai_model TEXT;
DELETE FROM ai_tags;
UPDATE blobs SET ai_state = 'pending', ai_next_at = NULL WHERE ai_state <> 'pending' OR ai_next_at IS NOT NULL;
