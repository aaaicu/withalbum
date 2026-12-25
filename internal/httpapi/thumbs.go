package httpapi

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/aaaicu/withalbum/internal/blobstore"
)

// The thumbnail worker (M123) makes the grid thumbnail of each original
// (blobstore.Thumb) once its standard preview is ready, so that scrolling
// through a large album finds them made instead of waiting for the server
// to make them one request at a time. Pending originals are read from the
// database: existing originals (the migration marks them pending), previews
// made later and work cut short by a restart are all picked up. The grid
// still makes a missing thumbnail on its first request.

const (
	thumbBatch  = 64
	thumbRescan = time.Minute
	// thumbPause separates full batches during a backfill so that the
	// worker leaves the disk and the thumbnail slots to the grid.
	thumbPause = 100 * time.Millisecond
)

// kickThumbs wakes the thumbnail worker without waiting.
func (s *Server) kickThumbs() {
	select {
	case s.thumbKick <- struct{}{}:
	default:
	}
}

// RunThumbs runs the thumbnail worker until ctx ends.
func (s *Server) RunThumbs(ctx context.Context) {
	t := time.NewTicker(thumbRescan)
	defer t.Stop()
	for {
		for {
			n, err := s.ProcessThumbs(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("thumbnails: %v", err)
			}
			if err != nil || n < thumbBatch {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(thumbPause):
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.thumbKick:
		case <-t.C:
		}
	}
}

// ProcessThumbs makes the thumbnails of one batch of pending originals and
// settles them in one transaction. It returns how many it settled. If the
// volume is unavailable it stops and leaves the rest pending.
func (s *Server) ProcessThumbs(ctx context.Context) (int, error) {
	shas, err := s.meta.PendingThumbs(ctx, thumbBatch)
	if err != nil || len(shas) == 0 {
		return 0, err
	}
	done := make([]string, 0, len(shas))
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
		err := s.blobs.EnsurePreview(ctx, sha)
		if err == nil {
			_, err = s.blobs.Thumb(sha)
		}
		if ctx.Err() != nil {
			stop = ctx.Err()
			break
		}
		if err != nil && !errors.Is(err, blobstore.ErrNoThumb) {
			if s.vol.Check() != nil {
				stop = err
				break
			}
			// An unreadable preview: settled (the grid falls back to the
			// standard preview; a remade preview makes it pending again).
			log.Printf("thumbnails: %s: %v", sha[:12], err)
		}
		done = append(done, sha)
	}
	if len(done) > 0 {
		if err := s.meta.SetThumbsDone(context.WithoutCancel(ctx), done); err != nil {
			return 0, err
		}
	}
	return len(done), stop
}
