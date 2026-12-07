-- Migration 0032: blurred photos (2026-12-07, M112).
--
-- A photo of an album can be marked blurred: every member sees it blurred
-- in the album until they tap it open in the viewer (the apps do this;
-- the server only keeps the mark). It is for showing an album to friends
-- on one's phone without showing every photo at once; it is not access
-- control (the photo stays readable to everyone who may read the album).
-- Per folder link, like hidden_at; set by the OWNER, MANAGERs and
-- CONTRIBUTORs (the roles that may hide a photo).
ALTER TABLE folder_assets ADD COLUMN blurred_at TEXT;
ALTER TABLE folder_assets ADD COLUMN blurred_by_user_id TEXT REFERENCES users(user_id) ON DELETE SET NULL;
