-- Migration 0033: try failed previews again (2026-12-08).
--
-- Until alpha.24 a converter's output larger than 4096 px on a side was
-- refused, so the preview of every HEIC photo above 12 MP made with
-- heif-dec (Docker and Linux servers; 24 and 48 MP iPhone photos, live
-- photos included) was marked failed and never tried again. Put the
-- failed ones back in the queue once; the preview worker retries them and
-- tells the apps (asset_updated) when they are ready. A preview that fails
-- again is failed again, as before.
UPDATE assets SET preview_state = 'pending', preview_ready = 0 WHERE preview_state = 'failed';
