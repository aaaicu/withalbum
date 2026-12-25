package blobstore

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Large previews (2026-12-07): the photo viewer asks for a sharper preview
// than the gallery grid needs. A large preview has a longer side of up to
// LargePreviewMaxSide, enough for an unfolded Galaxy Fold (about 2184 px
// wide) zoomed to 1.4x before it softens. It is made from the original
// the first time a viewer asks and kept in .system/previews-large, a cache
// of derived data: it is not backed up, bounded by LargePreviewCacheBytes
// (least recently served go first) and rebuilt on demand.
//
// Only still images get one (built-in JPEG/PNG/GIF, or a still-image
// converter such as sips or heif-dec). A video, or an original no larger
// than the standard preview, gets none: the standard preview already is
// as sharp as it can be.

const (
	LargePreviewMaxSide = 3072
	// largePreviewQuality: 82 since 2026-12-10 (was 88): about 30% smaller
	// (25-35% on sample pictures) for the phone's data and cache, a
	// difference hard to see even zoomed on an unfolded Fold.
	largePreviewQuality = 82
	// -2: turned by EXIF Orientation (2026-12-08); -3: quality 82 (2026-12-10).
	LargePreviewRelDir   = ".system/previews-large-3"
	oldLargePreviewDir   = ".system/previews-large"
	largePreviewTmp      = "large-"
	largePruneEvery      = 32
	maxLargeSourcePixels = 120_000_000
)

// oldLargePreviewDirs are earlier large preview caches, removed at start
// (RemoveOldLargePreviews): their previews are made again on request.
var oldLargePreviewDirs = []string{oldLargePreviewDir, ".system/previews-large-2"}

// RemoveOldLargePreviews deletes the earlier large preview caches.
func (s *Store) RemoveOldLargePreviews() {
	for _, rel := range oldLargePreviewDirs {
		p := filepath.Join(s.root, filepath.FromSlash(rel))
		if _, err := os.Stat(p); err == nil {
			_ = os.RemoveAll(p)
			log.Printf("large previews: removed the earlier cache %s", rel)
		}
	}
}

// LargePreviewCacheBytes bounds the large preview cache (a variable for
// tests).
var LargePreviewCacheBytes int64 = 4 << 30

// LargePreviewRelPath is LargePreviewPath relative to the storage root.
func LargePreviewRelPath(sha string) string {
	return LargePreviewRelDir + "/" + sha[:2] + "/" + sha + ".jpg"
}

// LargePreviewPath is where the large preview of sha is cached.
func (s *Store) LargePreviewPath(sha string) string {
	return filepath.Join(s.root, filepath.FromSlash(LargePreviewRelPath(sha)))
}

// ErrNoLargePreview: this original gets no large preview (video, an
// unsupported type, or not larger than the standard preview).
var ErrNoLargePreview = errors.New("no large preview for this original")

type largeState struct {
	mu      sync.Mutex
	making  map[string]*sync.Mutex
	written int
}

// LargePreview returns the path of the large preview of the original with
// hash sha and media type mime, making it first when it is not cached.
// ErrNoLargePreview: serve the standard preview instead.
func (s *Store) LargePreview(ctx context.Context, sha, mime string) (string, error) {
	if _, err := prefixOf(sha); err != nil {
		return "", err
	}
	path := s.LargePreviewPath(sha)
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		now := time.Now()
		_ = os.Chtimes(path, now, now) // least recently served go first
		return path, nil
	}
	builtin := typeMatches(builtinTypes, mime)
	if !builtin && (strings.HasPrefix(mime, "video/") || s.PreviewMode(mime) != PreviewExternal) {
		return "", ErrNoLargePreview
	}
	// One maker per original; a second viewer waits and reuses the file.
	s.large.mu.Lock()
	if s.large.making == nil {
		s.large.making = map[string]*sync.Mutex{}
	}
	m := s.large.making[sha]
	if m == nil {
		m = &sync.Mutex{}
		s.large.making[sha] = m
	}
	s.large.mu.Unlock()
	m.Lock()
	defer func() {
		m.Unlock()
		s.large.mu.Lock()
		delete(s.large.making, sha)
		s.large.mu.Unlock()
	}()
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		return path, nil
	}
	if err := s.vol.Check(); err != nil {
		return "", err
	}
	var err error
	if builtin {
		err = s.makeBuiltinLarge(sha, path)
	} else {
		err = s.makeConvertedLarge(ctx, sha, mime, path)
	}
	if err != nil {
		return "", err
	}
	s.large.mu.Lock()
	s.large.written++
	prune := s.large.written%largePruneEvery == 0
	s.large.mu.Unlock()
	if prune {
		s.PruneLargePreviews(LargePreviewCacheBytes)
	}
	return path, nil
}

func (s *Store) makeBuiltinLarge(sha, path string) (err error) {
	previewSlots <- struct{}{}
	defer func() { <-previewSlots }()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("large preview: decoder panic: %v", r)
		}
	}()
	f, err := os.Open(s.PoolPath(sha))
	if err != nil {
		return err
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return err
	}
	if max(cfg.Width, cfg.Height) <= PreviewMaxSide {
		return ErrNoLargePreview
	}
	if !decodablePixels(cfg, format) {
		return ErrNoLargePreview
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}
	return writeJPEGOriented(img, path, LargePreviewMaxSide, largePreviewQuality, exifOrientation(f))
}

func (s *Store) makeConvertedLarge(ctx context.Context, sha, mime, path string) error {
	img, err := s.convertImage(withMaxSide(ctx, LargePreviewMaxSide), sha, mime)
	if errors.Is(err, ErrNoConverter) {
		return ErrNoLargePreview
	}
	if err != nil {
		return err
	}
	b := img.Bounds()
	if max(b.Dx(), b.Dy()) <= PreviewMaxSide || int64(b.Dx())*int64(b.Dy()) > maxLargeSourcePixels {
		return ErrNoLargePreview
	}
	return writeJPEG(img, path, LargePreviewMaxSide, largePreviewQuality)
}

// PruneLargePreviews deletes the least recently served large previews
// until the cache holds at most limit bytes, and leftover temp files.
func (s *Store) PruneLargePreviews(limit int64) {
	s.pruneDerived(LargePreviewRelDir, limit, time.Time{}, "large previews")
}

const (
	// largePreviewIdle: a large preview nobody opened for this long goes.
	// Since M133 apps ask for one only when the screen shows more than the
	// standard preview holds, so most of the cache is never asked for again.
	largePreviewIdle = 30 * 24 * time.Hour
	// smallPreviewAge: apps since M123 ask for thumbnails; what an older
	// app still needs is made again in a moment.
	smallPreviewAge = 7 * 24 * time.Hour
)

// ExpirePreviews removes the large previews not served lately and the
// small previews made a while ago (M133): derived caches that had only a
// size limit, so they kept up to 4 and 2 GiB of pictures no app asks for.
func (s *Store) ExpirePreviews(now time.Time) {
	s.pruneDerived(LargePreviewRelDir, LargePreviewCacheBytes, now.Add(-largePreviewIdle), "large previews")
	s.pruneDerived(SmallPreviewRelDir, SmallPreviewCacheBytes, now.Add(-smallPreviewAge), "small previews")
}

// pruneDerived deletes the files of a derived preview cache under rel with
// the oldest modification time first (large previews touch theirs when
// served) until it holds at most limit bytes, those older than before (when
// it is not zero), and leftover temp files.
//
// 2026-12-10: walked and removed through an os.Root of the cache directory,
// so a symlink swapped in during the walk cannot send a removal outside it
// (gosec G122).
func (s *Store) pruneDerived(rel string, limit int64, before time.Time, label string) {
	root, err := os.OpenRoot(filepath.Join(s.root, filepath.FromSlash(rel)))
	if err != nil {
		return
	}
	defer root.Close()
	type file struct {
		path string
		size int64
		at   time.Time
	}
	var files, stale []file
	var total int64
	_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		if strings.HasPrefix(d.Name(), largePreviewTmp) || strings.HasPrefix(d.Name(), previewTempPrefix) {
			if time.Since(fi.ModTime()) > time.Hour {
				stale = append(stale, file{path: p})
			}
			return nil
		}
		files = append(files, file{p, fi.Size(), fi.ModTime()})
		total += fi.Size()
		return nil
	})
	for _, f := range stale {
		_ = root.Remove(f.path)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].at.Before(files[j].at) })
	removed := 0
	var freed int64
	for _, f := range files {
		if total <= limit && !f.at.Before(before) {
			break
		}
		if root.Remove(f.path) == nil {
			total -= f.size
			freed += f.size
			removed++
		}
	}
	if removed > 0 {
		log.Printf("%s: removed %d least recently used, %d bytes (cache limit %d bytes)", label, removed, freed, limit)
	}
}
