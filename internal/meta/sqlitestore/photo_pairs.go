package sqlitestore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"

	"github.com/aaaicu/withalbum/internal/meta"
)

// AlbumPhotos implements meta.MetadataStore.
func (s *Store) AlbumPhotos(ctx context.Context, folderID string, view meta.View) ([]meta.AlbumPhoto, int, error) {
	// #nosec G202 -- visibleIn is constant SQL
	rows, err := s.db.QueryContext(ctx, `SELECT a.asset_id, a.original_sha256, b.visual_state, COALESCE(b.visual_hash, ''), COALESCE(b.captured_at, ''),
			COALESCE(b.camera_make, '') || COALESCE(b.camera_model, ''), COALESCE(b.pixel_width, 0), COALESCE(b.pixel_height, 0), b.bytes, b.mime_type,
			COALESCE(fa.subfolder_id, '')
		FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id JOIN blobs b ON b.sha256 = a.original_sha256
		WHERE fa.folder_id = ? AND fa.removed_at IS NULL AND a.preview_ready = 1 AND a.media_kind <> 'video' AND `+visibleIn(view)+`
		ORDER BY a.asset_id`, folderID)
	if err != nil {
		return nil, 0, classify(err)
	}
	defer rows.Close()
	var out []meta.AlbumPhoto
	waiting := 0
	for rows.Next() {
		var p meta.AlbumPhoto
		var state, hash string
		if err := rows.Scan(&p.AssetID, &p.SHA256, &state, &hash, &p.CapturedAt, &p.Camera, &p.Width, &p.Height, &p.Bytes, &p.MimeType, &p.SubfolderID); err != nil {
			return nil, 0, err
		}
		if state == "pending" {
			waiting++
		}
		if hash == "" {
			continue // not made yet, or the preview is unreadable
		}
		if p.VisualHash, err = strconv.ParseUint(hash, 16, 64); err != nil {
			return nil, 0, fmt.Errorf("sqlitestore: visual hash of %s: %w", p.SHA256, err)
		}
		out = append(out, p)
	}
	return out, waiting, classify(rows.Err())
}

// PhotoPairs implements meta.MetadataStore.
func (s *Store) PhotoPairs(ctx context.Context, folderID string, method int) (map[meta.PairKey]meta.PairDiff, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.a, p.b, p.copy_diff, p.layout, p.detail, p.colour
		FROM folder_assets fa JOIN assets a ON a.asset_id = fa.asset_id JOIN photo_pairs p ON p.a = unhex(a.original_sha256)
		WHERE fa.folder_id = ? AND fa.removed_at IS NULL AND p.method = ?`, folderID, method)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := map[meta.PairKey]meta.PairDiff{}
	for rows.Next() {
		var a, b []byte
		var diff sql.NullInt64
		var layout, detail, colour int64
		if err := rows.Scan(&a, &b, &diff, &layout, &detail, &colour); err != nil {
			return nil, err
		}
		d := meta.PairDiff{Copy: -1, Layout: float64(layout) / 1000, Detail: float64(detail) / 1000, Colour: float64(colour) / 1000}
		if diff.Valid {
			d.Copy = float64(diff.Int64) / 1000
		}
		out[meta.PairKey{A: hex.EncodeToString(a), B: hex.EncodeToString(b)}] = d
	}
	return out, classify(rows.Err())
}

// SetPhotoPairs implements meta.MetadataStore.
func (s *Store) SetPhotoPairs(ctx context.Context, method int, pairs map[meta.PairKey]meta.PairDiff) error {
	return classify(s.setPhotoPairs(ctx, method, pairs))
}

func (s *Store) setPhotoPairs(ctx context.Context, method int, pairs map[meta.PairKey]meta.PairDiff) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO photo_pairs (a, b, method, copy_diff, layout, detail, colour) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	milli := func(v float64) int64 { return int64(math.Round(v * 1000)) }
	for k, d := range pairs {
		a, err := hex.DecodeString(k.A)
		if err != nil {
			return err
		}
		b, err := hex.DecodeString(k.B)
		if err != nil {
			return err
		}
		if bytes.Compare(a, b) >= 0 {
			return fmt.Errorf("sqlitestore: photo pair out of order: %s, %s", k.A, k.B)
		}
		var diff any
		if d.Copy >= 0 {
			diff = milli(d.Copy)
		}
		if _, err := st.ExecContext(ctx, a, b, method, diff, milli(d.Layout), milli(d.Detail), milli(d.Colour)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FolderSeqs implements meta.MetadataStore.
func (s *Store) FolderSeqs(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.folder_id, s.last_seq FROM folders f JOIN folder_sequences s ON s.folder_id = f.folder_id
		WHERE f.archived_at IS NULL AND f.deleted_at IS NULL`)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var seq int64
		if err := rows.Scan(&id, &seq); err != nil {
			return nil, err
		}
		out[id] = seq
	}
	return out, classify(rows.Err())
}

// PrunePhotoPairs implements meta.MetadataStore.
func (s *Store) PrunePhotoPairs(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM photo_pairs WHERE
		NOT EXISTS (SELECT 1 FROM blobs b WHERE b.sha256 = lower(hex(photo_pairs.a)) AND b.reclaimed_at IS NULL)
		OR NOT EXISTS (SELECT 1 FROM blobs b WHERE b.sha256 = lower(hex(photo_pairs.b)) AND b.reclaimed_at IS NULL)`)
	if err != nil {
		return 0, classify(err)
	}
	return res.RowsAffected()
}
