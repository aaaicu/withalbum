package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Standard previews made again (M133, 2026-12-26). A backup holds the
// originals, the database and the grid thumbnails, not the standard
// previews: they were half a megabyte a photo that the server can make
// again. After a restore every asset still says its preview is ready while
// the file is missing, so whoever needs the file asks EnsurePreview first,
// and the preview worker (httpapi) makes all of them in the background
// while PreviewRebuildMarker is there.

// PreviewRebuildMarker is the file inside .system that a restore leaves:
// the standard previews are to be made again.
const PreviewRebuildMarker = "previews-rebuild"

// ensureRetry is how long a preview that could not be made again is left
// alone: every request for it would run the converter again.
const ensureRetry = 10 * time.Minute

// errPreviewFailedBefore wraps the reason of a recent failure.
var errPreviewFailedBefore = errors.New("preview could not be made again (tried before)")

type ensureState struct {
	making smallState // one maker per original
	mu     sync.Mutex
	failed map[string]ensureFailure
}

type ensureFailure struct {
	err error
	at  time.Time
}

// HasPreview reports whether the standard preview of sha is kept.
func (s *Store) HasPreview(sha string) bool {
	if _, err := prefixOf(sha); err != nil {
		return false
	}
	fi, err := os.Stat(s.PreviewPath(sha))
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

// EnsurePreview makes the standard preview of the original sha when its
// file is missing. The caller knows the original has one (its assets say
// the preview is ready). The media type is read from the original itself,
// as it was at the upload.
func (s *Store) EnsurePreview(ctx context.Context, sha string) error {
	if _, err := prefixOf(sha); err != nil {
		return err
	}
	if s.HasPreview(sha) {
		return nil
	}
	unlock := s.ensure.making.lock(sha)
	defer unlock()
	if s.HasPreview(sha) {
		return nil
	}
	if err := s.vol.Check(); err != nil {
		return err
	}
	s.ensure.mu.Lock()
	f, ok := s.ensure.failed[sha]
	s.ensure.mu.Unlock()
	if ok && time.Since(f.at) < ensureRetry {
		return fmt.Errorf("%w: %w", errPreviewFailedBefore, f.err)
	}
	err := s.remakePreview(ctx, sha)
	if ctx.Err() != nil || s.vol.Check() != nil {
		return err // not the original's fault: the next caller tries again
	}
	s.ensure.mu.Lock()
	defer s.ensure.mu.Unlock()
	if err == nil {
		delete(s.ensure.failed, sha)
		return nil
	}
	if s.ensure.failed == nil {
		s.ensure.failed = map[string]ensureFailure{}
	}
	s.ensure.failed[sha] = ensureFailure{err, time.Now()}
	return err
}

func (s *Store) remakePreview(ctx context.Context, sha string) error {
	mime, err := s.sniffPool(sha)
	if err != nil {
		return err
	}
	switch s.PreviewMode(mime) {
	case PreviewBuiltin:
		return s.MakePreview(sha)
	case PreviewExternal:
		return s.MakeConvertedPreview(ctx, sha, mime)
	}
	return fmt.Errorf("%w: %s", ErrNoConverter, mime)
}

// sniffPool is the media type of the original sha (SniffFile).
func (s *Store) sniffPool(sha string) (string, error) {
	f, err := os.Open(s.PoolPath(sha))
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	return SniffFile(s.PoolPath(sha), head[:n]), nil
}

func (s *Store) rebuildMarkerPath() string {
	return filepath.Join(s.root, ".system", PreviewRebuildMarker)
}

// PreviewRebuildDue reports whether a restore left the standard previews
// to be made again.
func (s *Store) PreviewRebuildDue() bool {
	fi, err := os.Lstat(s.rebuildMarkerPath())
	return err == nil && fi.Mode().IsRegular()
}

// PreviewRebuildDone removes the marker of PreviewRebuildDue.
func (s *Store) PreviewRebuildDone() error {
	err := os.Remove(s.rebuildMarkerPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
