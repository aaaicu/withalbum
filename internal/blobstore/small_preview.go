package blobstore

import (
	"errors"
	"image"
	_ "image/jpeg" // the standard preview is a JPEG
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Small previews (2026-12-09): the gallery grid asks for a lighter preview
// than the standard one. Since 2026-12-07 the standard preview is 2048 px at
// quality 86 for sharp full-screen viewing, and the viewer now has its own
// large preview, so the grid was downloading far more than a cell can
// show and albums opened slowly. A small preview has a longer side of up to
// SmallPreviewMaxSide (a 4:3 photo is 768 px on its short side, enough for a
// square cell of an unfolded Galaxy Fold's three-column grid). It is made
// from the standard preview, already turned upright, the first time the
// grid asks, and kept in .system/previews-small, a cache of derived data: not
// backed up, bounded by SmallPreviewCacheBytes (oldest made go first) and
// rebuilt on demand, also when the standard preview is newer (remade).

const (
	SmallPreviewMaxSide = 1024
	smallPreviewQuality = 80
	SmallPreviewRelDir  = ".system/previews-small"
	smallPruneEvery     = 256
)

// SmallPreviewCacheBytes bounds the small preview cache (a variable for
// tests).
var SmallPreviewCacheBytes int64 = 2 << 30

// smallSlots bounds concurrent small preview making (decoding a 2048 px JPEG
// is cheap, but a grid asks for many at once).
var smallSlots = make(chan struct{}, 2)

// ErrNoSmallPreview: the standard preview is already small; serve it.
var ErrNoSmallPreview = errors.New("no small preview for this original")

// SmallPreviewRelPath is SmallPreviewPath relative to the storage root.
func SmallPreviewRelPath(sha string) string {
	return SmallPreviewRelDir + "/" + sha[:2] + "/" + sha + ".jpg"
}

// SmallPreviewPath is where the small preview of sha is cached.
func (s *Store) SmallPreviewPath(sha string) string {
	return filepath.Join(s.root, filepath.FromSlash(SmallPreviewRelPath(sha)))
}

type smallState struct {
	mu      sync.Mutex
	making  map[string]*sync.Mutex
	written int
}

// SmallPreview returns the path of the small preview of the original with
// hash sha, making it from the standard preview first when it is not
// cached or older than the standard preview. ErrNoSmallPreview: serve the
// standard preview instead. The caller has checked the preview is ready.
func (s *Store) SmallPreview(sha string) (string, error) {
	if _, err := prefixOf(sha); err != nil {
		return "", err
	}
	path, std := s.SmallPreviewPath(sha), s.PreviewPath(sha)
	fresh := func() bool {
		fi, err := os.Stat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return false
		}
		si, err := os.Stat(std)
		return err == nil && !fi.ModTime().Before(si.ModTime())
	}
	if fresh() {
		return path, nil
	}
	s.small.mu.Lock()
	if s.small.making == nil {
		s.small.making = map[string]*sync.Mutex{}
	}
	m := s.small.making[sha]
	if m == nil {
		m = &sync.Mutex{}
		s.small.making[sha] = m
	}
	s.small.mu.Unlock()
	m.Lock()
	defer func() {
		m.Unlock()
		s.small.mu.Lock()
		delete(s.small.making, sha)
		s.small.mu.Unlock()
	}()
	if fresh() {
		return path, nil
	}
	if err := s.vol.Check(); err != nil {
		return "", err
	}
	if err := s.makeSmall(std, path); err != nil {
		return "", err
	}
	s.small.mu.Lock()
	s.small.written++
	prune := s.small.written%smallPruneEvery == 0
	s.small.mu.Unlock()
	if prune {
		s.PruneSmallPreviews(SmallPreviewCacheBytes)
	}
	return path, nil
}

func (s *Store) makeSmall(std, path string) (err error) {
	smallSlots <- struct{}{}
	defer func() { <-smallSlots }()
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("small preview: decoder panic")
		}
	}()
	f, err := os.Open(std)
	if err != nil {
		return err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return err
	}
	if max(cfg.Width, cfg.Height) <= SmallPreviewMaxSide {
		return ErrNoSmallPreview
	}
	if int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return ErrNoSmallPreview
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}
	return writeJPEG(img, path, SmallPreviewMaxSide, smallPreviewQuality)
}

// PruneSmallPreviews deletes the oldest made small previews until the cache
// holds at most limit bytes, and leftover temp files.
func (s *Store) PruneSmallPreviews(limit int64) {
	s.pruneDerived(SmallPreviewRelDir, limit, time.Time{}, "small previews")
}
