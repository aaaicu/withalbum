-- Migration 0041: how alike two photos are (M138, 2026-12-27).
--
-- The server compares the pictures of an album that may be copies of each
-- other (close visual hashes) or shots of one moment (taken within
-- seconds), and keeps what it measured (internal/lookalike): the numbers,
-- not a verdict, so that a better rule needs no new comparison. It is a
-- property of the two pictures, whatever album they are in. Derived data:
-- a worker fills it in the background and again when it is missing.
--
-- a, b are the SHA-256 of the two originals (32 bytes, a < b). The
-- numbers are thousandths: copy_diff NULL when the two were compared only
-- as shots of one moment. method is the version of the comparison
-- (lookalike.Method); rows of another version count as missing.
CREATE TABLE photo_pairs (
  a BLOB NOT NULL CHECK(length(a) = 32),
  b BLOB NOT NULL CHECK(length(b) = 32 AND a < b),
  method INTEGER NOT NULL,
  copy_diff INTEGER,
  layout INTEGER NOT NULL,
  detail INTEGER NOT NULL,
  colour INTEGER NOT NULL,
  PRIMARY KEY (a, b)
) WITHOUT ROWID;
