-- Migration 0035: the capture time a phone's photo library knows (2026-12-15).
--
-- Many originals carry no capture time of their own: photos saved from
-- messengers and other apps, screenshots, edited or exported videos. The
-- album showed them at their upload time, while the phone's photo library
-- shows when they were taken (it keeps that date outside the file). An app
-- may now send that date as a hint. The hint is used only when the
-- original has no capture time; the original's own always wins. The first
-- hint for some bytes is kept (it is a property of the bytes, like the
-- capture time itself). captured_hint has the same text form as
-- captured_at, captured_hint_utc the same as captured_utc.
ALTER TABLE blobs ADD COLUMN captured_hint TEXT;
ALTER TABLE blobs ADD COLUMN captured_hint_utc TEXT;
