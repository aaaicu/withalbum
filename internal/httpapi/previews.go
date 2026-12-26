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
		if n, err := s.RecognizeRAW(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("previews: RAW photos: %v (tried again at the next start)", err)
		} else if n > 0 {
			log.Printf("previews: recognised %d originals as RAW photos; their previews follow", n)
		}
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
		s.RebuildPreviews(ctx)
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

// RecognizeRAW (M134, 2026-12-26) gives the originals stored without a
// known type that are RAW photos (DNG and others) their type and queues
// their previews. It reads the start of each such original at every start
// of the server: there are few, and a restore of an older backup brings
// them back. The originals are only read. It returns how many it changed.
func (s *Server) RecognizeRAW(ctx context.Context) (int, error) {
	shas, err := s.meta.UnknownOriginals(ctx)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, sha := range shas {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		if err := s.vol.Check(); err != nil {
			return changed, err
		}
		mime, err := s.blobs.UnknownType(sha)
		if err != nil {
			log.Printf("previews: type of %s: %v", sha[:12], err)
			continue
		}
		if mime == "" {
			continue
		}
		n, err := s.meta.SetPictureType(ctx, sha, mime)
		if err != nil {
			return changed, err
		}
		if n > 0 {
			changed++
		}
	}
	if changed > 0 {
		s.kickPreviews()
		s.kickCaptures()
	}
	return changed, nil
}

// rebuildLogEvery is how often RebuildPreviews says how far it is.
const rebuildLogEvery = 1000

// RebuildPreviews makes the standard previews a restore left out (M133:
// they are not in backups), latest taken photo first, and the thumbnails
// from them again, one at a time next to the other work. The marker the
// restore wrote stays until the end, so a restart goes on where it
// stopped. A preview someone asks for in the meantime is made at once
// (blobstore.EnsurePreview). It returns how many it made.
func (s *Server) RebuildPreviews(ctx context.Context) int {
	if !s.blobs.PreviewRebuildDue() {
		return 0
	}
	shas, err := s.meta.ReadyPreviews(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("previews: rebuild after a restore: %v (tried again at the next start)", err)
		}
		return 0
	}
	log.Printf("previews: making the previews of %d originals again after a restore, in the background", len(shas))
	made, failed := 0, 0
	for i, sha := range shas {
		if i > 0 && i%rebuildLogEvery == 0 {
			log.Printf("previews: rebuild after a restore: %d of %d", i, len(shas))
		}
		if s.blobs.HasPreview(sha) {
			continue
		}
		err := s.blobs.EnsurePreview(ctx, sha)
		if ctx.Err() != nil || s.vol.Check() != nil {
			return made // the marker stays: the next start goes on
		}
		if err != nil {
			failed++
			log.Printf("previews: %s could not be made again: %v", sha[:12], err)
			continue
		}
		made++
		if _, err := s.blobs.Thumb(sha); err != nil && !errors.Is(err, blobstore.ErrNoThumb) {
			log.Printf("thumbnails: %s: %v", sha[:12], err)
		}
	}
	if err := s.blobs.PreviewRebuildDone(); err != nil {
		log.Printf("previews: rebuild after a restore: %v", err)
	}
	log.Printf("previews: rebuild after a restore complete: %d made, %d could not be made", made, failed)
	return made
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
