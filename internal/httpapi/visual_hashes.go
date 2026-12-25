package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/aaaicu/withalbum/internal/meta"
)

// The visual-hash worker (M119) makes the difference hash of each
// original's standard preview (blobstore.VisualHash) once the preview is
// ready, and records it for every asset of those bytes
// (meta.SetVisualHashes, which tells the apps with asset_updated). Apps
// group duplicates and similar photos by it to suggest tidying up; the
// server removes nothing by it. Pending originals are read from the
// database, so existing originals (the migration marks them pending),
// previews made later and work cut short by a restart are all picked up.

const (
	visualBatch  = 64
	visualRescan = time.Minute
	// visualPause separates full batches during a backfill so that the
	// worker leaves the disk and the database write lock to uploads.
	visualPause = 200 * time.Millisecond
)

// kickVisualHashes wakes the visual-hash worker without waiting.
func (s *Server) kickVisualHashes() {
	s.kickThumbs()
	select {
	case s.visualKick <- struct{}{}:
	default:
	}
}

// RunVisualHashes runs the visual-hash worker until ctx ends.
func (s *Server) RunVisualHashes(ctx context.Context) {
	t := time.NewTicker(visualRescan)
	defer t.Stop()
	for {
		for {
			n, err := s.ProcessVisualHashes(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("visual hashes: %v", err)
			}
			if err != nil || n < visualBatch {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(visualPause):
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.visualKick:
		case <-t.C:
		}
	}
}

// ProcessVisualHashes hashes one batch of pending originals and records
// the hashes in one transaction. It returns how many originals it settled.
// If the volume is unavailable it stops and leaves the rest pending.
func (s *Server) ProcessVisualHashes(ctx context.Context) (int, error) {
	shas, err := s.meta.PendingVisualHashes(ctx, visualBatch)
	if err != nil || len(shas) == 0 {
		return 0, err
	}
	results := make([]meta.VisualHashResult, 0, len(shas))
	var stop error
	for _, sha := range shas {
		if err := ctx.Err(); err != nil {
			stop = err
			break
		}
		if err := s.vol.Check(); err != nil {
			stop = err
			break
		}
		var h uint64
		err := s.blobs.EnsurePreview(ctx, sha)
		if err == nil {
			h, err = s.blobs.VisualHash(sha)
		}
		if ctx.Err() != nil {
			stop = ctx.Err()
			break
		}
		if err != nil {
			if s.vol.Check() != nil {
				stop = err
				break
			}
			// An unreadable preview: settled with no hash (made again when a
			// new preview is made).
			log.Printf("visual hashes: %s: %v", sha, err)
			results = append(results, meta.VisualHashResult{SHA256: sha})
			continue
		}
		results = append(results, meta.VisualHashResult{SHA256: sha, Hash: fmt.Sprintf("%016x", h)})
	}
	if len(results) > 0 {
		if _, err := s.meta.SetVisualHashes(context.WithoutCancel(ctx), results); err != nil {
			return 0, err
		}
	}
	return len(results), stop
}
