package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/aaaicu/withalbum/internal/blobstore"
	"github.com/aaaicu/withalbum/internal/meta"
)

// The preview worker makes the previews an external converter handles
// (blobstore.Converter: HEIC and other stills with sips, videos with
// ffmpeg). Uploads of such types commit with preview status "pending" and
// wake the worker; the worker takes pending originals from the database
// (so nothing is lost by a restart or a crash), converts them one at a
// time, and records "ready", "failed" or "unsupported" for every asset of
// those bytes in one transaction that also appends an asset_updated event
// to each folder holding one, so syncing clients learn about it.

// previewBatch is how many pending originals one ProcessPreviews call takes.
const previewBatch = 16

// previewRescan is how often the worker looks for pending previews without
// being woken (pending rows left by a crash, or a busy database).
const previewRescan = time.Minute

// kickPreviews wakes the preview worker without waiting.
func (s *Server) kickPreviews() {
	select {
	case s.previewKick <- struct{}{}:
	default:
	}
}

// RunPreviews runs the preview worker until ctx ends.
func (s *Server) RunPreviews(ctx context.Context) {
	// 2026-12-08: previews of turned JPEGs (EXIF Orientation) were sideways;
	// make them again once, in the background.
	go func() {
		s.blobs.RemoveOldLargePreviews() // 2026-12-10: quality 82, made again on request
		if n, err := s.blobs.FixPreviewOrientation(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("previews: orientation fix: %v", err)
		} else if n > 0 {
			log.Printf("previews: made %d sideways previews again (EXIF orientation)", n)
		}
		// 2026-12-14: some HEIC previews were one grid tile (a corner).
		if n, err := s.blobs.FixHEIFPreviewShapes(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("previews: HEIF shape fix: %v", err)
		} else if n > 0 {
			log.Printf("previews: made %d HEIF previews again (wrong shape)", n)
		}
		// 2026-12-13: video previews took HDR frames as they were (washed out).
		if n, err := s.blobs.FixVideoPreviewColors(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("previews: video colour fix: %v", err)
		} else if n > 0 {
			log.Printf("previews: made %d video previews again (HDR colours)", n)
		}
	}()
	t := time.NewTicker(previewRescan)
	defer t.Stop()
	for {
		for {
			n, err := s.ProcessPreviews(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("previews: %v", err)
			}
			if err != nil || n < previewBatch {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.previewKick:
		case <-t.C:
		}
	}
}

// ProcessPreviews converts one batch of pending previews and returns how
// many originals it settled. A storage problem stops the batch and leaves
// the rest pending.
func (s *Server) ProcessPreviews(ctx context.Context) (int, error) {
	jobs, err := s.meta.PendingPreviews(ctx, previewBatch)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, j := range jobs {
		if err := ctx.Err(); err != nil {
			return done, err
		}
		if err := s.vol.Check(); err != nil {
			return done, err
		}
		status := meta.PreviewStatusReady
		var err error
		if s.blobs.PreviewMode(j.MimeType) == blobstore.PreviewBuiltin {
			// A JPEG/PNG/GIF put back in the queue (migration 0033: failed
			// previews are tried once more) is made in-process as at upload.
			err = s.blobs.MakePreview(j.SHA256)
			if err != nil && !errors.Is(err, blobstore.ErrConvert) {
				err = fmt.Errorf("%w: %w", blobstore.ErrConvert, err)
			}
		} else {
			err = s.blobs.MakeConvertedPreview(ctx, j.SHA256, j.MimeType)
		}
		switch {
		case err == nil:
		case errors.Is(err, blobstore.ErrNoConverter):
			status = meta.PreviewStatusUnsupported
		case ctx.Err() != nil:
			return done, ctx.Err()
		case s.vol.Check() != nil:
			// The volume went away: try again once it is back.
			return done, err
		default:
			// ErrConvert, or an unreadable original: the preview failed for
			// good (the original itself is kept as it is).
			log.Printf("previews: %s (%s): %v", j.SHA256, j.MimeType, err)
			status = meta.PreviewStatusFailed
		}
		if _, err := s.meta.SetPreviewStatus(ctx, j.SHA256, status); err != nil {
			return done, err
		}
		if status == meta.PreviewStatusReady {
			s.kickVisualHashes()
			s.kickClassify()
		}
		done++
	}
	return done, nil
}
