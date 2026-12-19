-- Migration 0038: automatic classification (M120, 2026-12-19).
--
-- ai_tags holds the tags an analyzer gave the bytes of an original (one row
-- per original and tag, with its confidence and the analyzer that made
-- it). Tags belong to the bytes, so a photo in several albums is analyzed
-- once. ai_tag_edits holds each account's own corrections ("not a cat",
-- "add: sea"), kept apart so that analyzing again never overwrites them.
--
-- Who sees which tags is decided when they are read, not when they are
-- made: an account with ai_classify on sees the tags of the photos it can
-- read and either uploaded itself or that sit in an album whose owner
-- allows the analysis of other members' photos (folders.analyze_others).
ALTER TABLE users ADD COLUMN ai_classify INTEGER NOT NULL DEFAULT 0 CHECK(ai_classify IN (0, 1));
ALTER TABLE folders ADD COLUMN analyze_others INTEGER NOT NULL DEFAULT 0 CHECK(analyze_others IN (0, 1));
CREATE TABLE ai_tags (
  sha256 TEXT NOT NULL REFERENCES blobs(sha256) ON DELETE CASCADE,
  tag TEXT NOT NULL CHECK(length(tag) BETWEEN 1 AND 64),
  confidence REAL NOT NULL CHECK(confidence >= 0 AND confidence <= 1),
  model TEXT NOT NULL CHECK(length(model) BETWEEN 1 AND 64),
  created_at TEXT NOT NULL,
  PRIMARY KEY (sha256, tag)
) WITHOUT ROWID;
CREATE TABLE ai_tag_edits (
  user_id TEXT NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
  sha256 TEXT NOT NULL REFERENCES blobs(sha256) ON DELETE CASCADE,
  tag TEXT NOT NULL CHECK(length(tag) BETWEEN 1 AND 64),
  added INTEGER NOT NULL CHECK(added IN (0, 1)),
  created_at TEXT NOT NULL,
  PRIMARY KEY (user_id, sha256, tag)
) WITHOUT ROWID;
