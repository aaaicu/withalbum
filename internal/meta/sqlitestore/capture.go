package sqlitestore

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aaaicu/withalbum/internal/capturetime"
	"github.com/aaaicu/withalbum/internal/meta"
)

// PendingCaptures implements meta.MetadataStore.
func (s *Store) PendingCaptures(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, meta.ErrInvalidLimit
	}
	// Partial indexes, one per state; UNION removes the duplicates.
	rows, err := s.db.QueryContext(ctx, `SELECT sha256 FROM blobs WHERE capture_state = 'pending' AND reclaimed_at IS NULL
		UNION SELECT sha256 FROM blobs WHERE duration_state = 'pending' AND reclaimed_at IS NULL
		UNION SELECT sha256 FROM blobs WHERE location_state = 'pending' AND reclaimed_at IS NULL
		UNION SELECT sha256 FROM blobs WHERE media_state = 'pending' AND reclaimed_at IS NULL ORDER BY sha256 LIMIT ?`, limit)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out = append(out, sha)
	}
	return out, classify(rows.Err())
}

// SetCaptureTimes implements meta.MetadataStore.
func (s *Store) SetCaptureTimes(ctx context.Context, results []meta.CaptureResult) (int, error) {
	n, err := s.setCaptureTimes(ctx, results)
	return n, classify(err)
}

func (s *Store) setCaptureTimes(ctx context.Context, results []meta.CaptureResult) (int, error) {
	if len(results) == 0 {
		return 0, nil
	}
	for _, r := range results {
		if r.CapturedAt == "" && r.CapturedUTC != "" {
			return 0, errors.New("sqlitestore: a capture instant without a capture time")
		}
		if r.DurationMS < 0 {
			return 0, errors.New("sqlitestore: a negative duration")
		}
		if l := r.Location; l != nil && (!capturetime.ValidPosition(l.Lat, l.Lon) || l.AccuracyM < 0 || l.AccuracyM > capturetime.MaxAccuracyM) {
			return 0, errors.New("sqlitestore: an invalid location")
		}
		if err := validMedia(r.Media); err != nil {
			return 0, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	events := 0
	ts := now()
	for _, r := range results {
		// The original's own capture time, else the hint an app sent
		// (SetCaptureHints, 2026-12-15).
		res, err := tx.ExecContext(ctx, `UPDATE blobs SET capture_state = 'done', captured_at = COALESCE(?1, captured_hint),
			captured_utc = CASE WHEN ?1 IS NULL THEN captured_hint_utc ELSE ?2 END WHERE sha256 = ?3 AND capture_state = 'pending'`,
			nullable(r.CapturedAt), nullable(r.CapturedUTC), r.SHA256)
		if err != nil {
			return 0, err
		}
		captured, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		hinted := false
		if captured > 0 && r.CapturedAt == "" {
			if err := tx.QueryRowContext(ctx, "SELECT captured_at IS NOT NULL FROM blobs WHERE sha256 = ?", r.SHA256).Scan(&hinted); err != nil {
				return 0, err
			}
		}
		var dur any
		if r.DurationMS > 0 {
			dur = r.DurationMS
		}
		res, err = tx.ExecContext(ctx, "UPDATE blobs SET duration_state = 'done', duration_ms = ? WHERE sha256 = ? AND duration_state = 'pending'", dur, r.SHA256)
		if err != nil {
			return 0, err
		}
		timed, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		var lat, lon, acc any
		if l := r.Location; l != nil {
			lat, lon = l.Lat, l.Lon
			if l.AccuracyM > 0 {
				acc = l.AccuracyM
			}
		}
		res, err = tx.ExecContext(ctx, `UPDATE blobs SET location_state = 'done', location_lat = ?, location_lon = ?, location_accuracy_m = ?
			WHERE sha256 = ? AND location_state = 'pending'`, lat, lon, acc, r.SHA256)
		if err != nil {
			return 0, err
		}
		located, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		mk, mo, le, fo, w, h := mediaArgs(r.Media)
		res, err = tx.ExecContext(ctx, `UPDATE blobs SET media_state = 'done', camera_make = ?, camera_model = ?, camera_lens = ?, camera_focal_35mm = ?,
			pixel_width = ?, pixel_height = ? WHERE sha256 = ? AND media_state = 'pending'`, mk, mo, le, fo, w, h, r.SHA256)
		if err != nil {
			return 0, err
		}
		described, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		newMedia := described > 0 && (r.Media.Camera != nil || r.Media.Width > 0)
		newTime, newDuration, newLocation := captured > 0 && (r.CapturedAt != "" || hinted), timed > 0 && r.DurationMS > 0, located > 0 && r.Location != nil
		if !newTime && !newDuration && !newLocation && !newMedia {
			continue // settled already, or nothing a client sees changed
		}
		// Every folder link of an asset of these bytes. The event carries
		// the uploader label of the link, like its asset_added event.
		// A duration or a location is also shown on the component it
		// belongs to (the paired video of a Live Photo; its location is
		// the asset's when the still has none), so its assets change too.
		rows, err := tx.QueryContext(ctx, `SELECT fa.folder_id, fa.asset_id, fa.uploader_device_label FROM assets a JOIN folder_assets fa ON fa.asset_id = a.asset_id
			WHERE fa.removed_at IS NULL AND (a.original_sha256 = ? OR (? AND a.asset_id IN (SELECT asset_id FROM asset_components WHERE sha256 = ?)))
			ORDER BY fa.folder_id, fa.asset_id`, r.SHA256, newDuration || newLocation, r.SHA256)
		if err != nil {
			return 0, err
		}
		type link struct {
			folder, asset string
			device        sql.NullString
		}
		var links []link
		for rows.Next() {
			var l link
			if err := rows.Scan(&l.folder, &l.asset, &l.device); err != nil {
				rows.Close()
				return 0, err
			}
			links = append(links, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
		for _, l := range links {
			seq, err := nextSeq(ctx, tx, l.folder)
			if err != nil {
				return 0, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO folder_changes (folder_id, seq, event_type, asset_id, occurred_at, uploader_device_label)
				VALUES (?, ?, ?, ?, ?, ?)`, l.folder, seq, meta.EventAssetUpdated, l.asset, ts, l.device); err != nil {
				return 0, err
			}
			events++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return events, nil
}

// validMedia rejects what ExtractMediaInfo never reports (the columns'
// CHECK constraints would too, with a less useful error).
func validMedia(m meta.MediaInfo) error {
	if (m.Width == 0) != (m.Height == 0) || m.Width < 0 || m.Height < 0 || m.Width > capturetime.MaxDimension || m.Height > capturetime.MaxDimension {
		return errors.New("sqlitestore: an invalid pixel size")
	}
	if c := m.Camera; c != nil {
		if c.Focal35mm < 0 || c.Focal35mm > capturetime.MaxFocal35mm || len(c.Make) > 64 || len(c.Model) > 64 || len(c.Lens) > 64 {
			return errors.New("sqlitestore: an invalid camera")
		}
	}
	return nil
}

// mediaArgs are the column values of m (NULL for what is not recorded).
func mediaArgs(m meta.MediaInfo) (mk, mo, le, fo, w, h any) {
	if c := m.Camera; c != nil {
		mk, mo, le = nullable(c.Make), nullable(c.Model), nullable(c.Lens)
		if c.Focal35mm > 0 {
			fo = c.Focal35mm
		}
	}
	if m.Width > 0 {
		w, h = m.Width, m.Height
	}
	return
}

// SetCaptureHints implements meta.MetadataStore.
func (s *Store) SetCaptureHints(ctx context.Context, folderID string, hints []meta.CaptureHint) (int, error) {
	n, err := s.setCaptureHints(ctx, folderID, hints)
	return n, classify(err)
}

func (s *Store) setCaptureHints(ctx context.Context, folderID string, hints []meta.CaptureHint) (int, error) {
	if len(hints) == 0 {
		return 0, nil
	}
	for _, h := range hints {
		if h.CapturedAt == "" || h.CapturedUTC == "" {
			return 0, errors.New("sqlitestore: a capture hint without a time")
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, h := range hints {
		// Only bytes this folder holds (an asset's own original), never a
		// hint for bytes the caller cannot see. An original read without a
		// capture time is read again, so the worker records the hint.
		res, err := tx.ExecContext(ctx, `UPDATE blobs SET captured_hint = ?, captured_hint_utc = ?,
			capture_state = CASE WHEN capture_state = 'done' AND captured_at IS NULL THEN 'pending' ELSE capture_state END
			WHERE sha256 = ? AND captured_hint IS NULL AND reclaimed_at IS NULL
			AND EXISTS (SELECT 1 FROM assets a JOIN folder_assets fa ON fa.asset_id = a.asset_id
				WHERE fa.folder_id = ? AND fa.removed_at IS NULL AND a.original_sha256 = blobs.sha256)`,
			h.CapturedAt, h.CapturedUTC, h.SHA256, folderID)
		if err != nil {
			return 0, err
		}
		c, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		n += int(c)
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
