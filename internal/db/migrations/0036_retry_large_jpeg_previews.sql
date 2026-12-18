-- Migration 0036: try failed previews again (2026-12-18).
--
-- Until alpha.33 the built-in decoder refused every image above 40 MP, so
-- the preview of a 50-108 MP JPEG (Galaxy 108 MP photos, 48 MP iPhone
-- exports, panoramas) was marked failed and never tried again. JPEGs up
-- to 120 MP are now scaled row by row. Put the failed ones back in the
-- queue once (as 0033 did); the preview worker retries them, built-in
-- types included, and tells the apps (asset_updated) when they are ready.
-- A preview that fails again is failed again, as before.
UPDATE assets SET preview_state = 'pending', preview_ready = 0 WHERE preview_state = 'failed';
