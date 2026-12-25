package blobstore

import (
	"errors"
	"image"
	_ "image/jpeg" // the standard preview is a JPEG
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Grid thumbnails (M123, 2026-12-19): the small preview (1024 px) is made
// the first time the grid asks and kept in a bounded cache, so scrolling
// through an album of tens of thousands of photos showed mostly empty cells
// while the server made them two at a time. A thumbnail is lighter: its
// shorter side is ThumbShortSide (a square cell of a phone's three-column
// grid is about 400 device pixels), its longer side at most ThumbMaxSide
// (panoramas), at ThumbQuality: about 65 KB for a detailed photo, half the
// small preview. The thumbnail worker (httpapi) makes one for every original
// ahead of time, from the standard preview already turned upright; the
// grid's first request makes a missing one. They are kept in .system/thumbs,
// removed with the original and remade when the standard preview is newer
// (remade). Since M133 they are the one kind of derived picture a backup
// holds, so the grid is there right after a restore.

const (
	ThumbShortSide = 512
	ThumbMaxSide   = 1024
	ThumbQuality   = 76
	ThumbRelDir    = ".system/thumbs"
)

// ThumbCacheBytes bounds the thumbnails kept (oldest made go first; a
// variable for tests). At about 65 KB each, 8 GiB is some 130,000 photos.
var ThumbCacheBytes int64 = 8 << 30

const thumbPruneEvery = 1024

// thumbSlots bounds concurrent thumbnail making: the worker and the grid
// requests of several apps share it.
var thumbSlots = make(chan struct{}, 2)

// ErrNoThumb: the standard preview is already about thumbnail size (or too
// large to decode); serve it.
var ErrNoThumb = errors.New("no thumbnail for this original")

// ThumbRelPath is ThumbPath relative to the storage root.
func ThumbRelPath(sha string) string {
	return ThumbRelDir + "/" + sha[:2] + "/" + sha + ".jpg"
}

// ThumbPath is where the thumbnail of sha is kept.
func (s *Store) ThumbPath(sha string) string {
	return filepath.Join(s.root, filepath.FromSlash(ThumbRelPath(sha)))
}

// HasThumb reports whether a thumbnail of sha is kept and not older than
// the standard preview (if there is one: after a restore the thumbnail
// serves until the standard preview is made again).
func (s *Store) HasThumb(sha string) bool {
	if _, err := prefixOf(sha); err != nil {
		return false
	}
	return derivedFresh(s.ThumbPath(sha), s.PreviewPath(sha))
}

func derivedFresh(path, std string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return false
	}
	si, err := os.Stat(std)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	return err == nil && !fi.ModTime().Before(si.ModTime())
}

// Thumb returns the path of the thumbnail of the original with hash sha,
// making it from the standard preview first when it is missing or older
// than the standard preview. ErrNoThumb: serve the standard preview
// instead. The caller has checked the preview is ready and, unless HasThumb,
// that its file is there (EnsurePreview).
func (s *Store) Thumb(sha string) (string, error) {
	if _, err := prefixOf(sha); err != nil {
		return "", err
	}
	path, std := s.ThumbPath(sha), s.PreviewPath(sha)
	if derivedFresh(path, std) {
		return path, nil
	}
	unlock := s.thumb.lock(sha)
	defer unlock()
	if derivedFresh(path, std) {
		return path, nil
	}
	if err := s.vol.Check(); err != nil {
		return "", err
	}
	if err := makeThumb(std, path); err != nil {
		return "", err
	}
	s.thumb.mu.Lock()
	s.thumb.written++
	prune := s.thumb.written%thumbPruneEvery == 0
	s.thumb.mu.Unlock()
	if prune {
		s.pruneDerived(ThumbRelDir, ThumbCacheBytes, time.Time{}, "thumbnails")
	}
	return path, nil
}

// lock serializes making the derived file of one hash.
func (st *smallState) lock(sha string) func() {
	st.mu.Lock()
	if st.making == nil {
		st.making = map[string]*sync.Mutex{}
	}
	m := st.making[sha]
	if m == nil {
		m = &sync.Mutex{}
		st.making[sha] = m
	}
	st.mu.Unlock()
	m.Lock()
	return func() {
		m.Unlock()
		st.mu.Lock()
		delete(st.making, sha)
		st.mu.Unlock()
	}
}

// thumbSide is the longer side of the thumbnail of a w x h picture, or 0
// when the picture is already about thumbnail size.
func thumbSide(w, h int) int {
	short, long := min(w, h), max(w, h)
	if short <= ThumbShortSide*5/4 && long <= ThumbMaxSide {
		return 0
	}
	side := min(ThumbMaxSide, (long*ThumbShortSide+short-1)/short)
	if side >= long {
		return 0
	}
	return side
}

func makeThumb(std, path string) (err error) {
	thumbSlots <- struct{}{}
	defer func() { <-thumbSlots }()
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("thumbnail: decoder panic")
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
	side := thumbSide(cfg.Width, cfg.Height)
	if side == 0 || int64(cfg.Width)*int64(cfg.Height) > 40_000_000 {
		return ErrNoThumb
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}
	return writeJPEG(img, path, side, ThumbQuality)
}
