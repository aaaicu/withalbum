package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/aaaicu/withalbum/internal/blobstore"
	"github.com/aaaicu/withalbum/internal/storage"
)

// thumbSpare is the free space copying thumbnails leaves for the manifest
// and the next database snapshots (a variable for tests).
var thumbSpare uint64 = 256 << 20

// copyThumbs brings the target's grid thumbnails of the originals shas up
// to date and returns their manifest entries. A thumbnail is read only when
// it is new or its size or time changed since the last snapshot of this
// volume. Thumbnails are derived data: one that is missing in the source is
// only counted, and when the target has no room for them the backup goes on
// without the new ones.
func copyThumbs(ctx context.Context, src *storage.Volume, t target, shas []string, opt Options, r *Report) ([]PreviewEntry, error) {
	type job struct {
		at   int // index into out
		path string
	}
	before := lastThumbs(t, src.ID())
	out := make([]PreviewEntry, 0, len(shas))
	var todo []job
	var need int64
	for _, sha := range shas {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := filepath.Join(src.Root(), filepath.FromSlash(blobstore.ThumbRelPath(sha)))
		fi, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) || err == nil && (!fi.Mode().IsRegular() || fi.Size() == 0) {
			r.ThumbsMissing++
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("thumbnail %s: %w", sha, err)
		}
		if p, ok := before[sha]; ok && p.ModTime != 0 && p.Bytes == fi.Size() && p.ModTime == fi.ModTime().UnixNano() && goodCopy(t.thumbPath(sha), p, opt.Rehash) {
			out = append(out, p)
			continue
		}
		out = append(out, PreviewEntry{SHA256: sha})
		todo = append(todo, job{len(out) - 1, path})
		need += fi.Size()
	}
	if free, err := t.vol.FreeBytes(); err == nil && need > 0 && uint64(need)+thumbSpare >= free {
		// Originals come first: a full backup disk must not stop them.
		if opt.Progress != nil {
			fmt.Fprintf(opt.Progress, "backup: no room for %d grid thumbnails (%d bytes); the server makes them again after a restore\n", len(todo), need)
		}
		r.ThumbsMissing += len(todo)
		todo = nil
	}
	dirs := map[string]bool{}
	last := time.Now()
	for i, j := range todo {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sha := out[j.at].SHA256
		e, err := copyThumb(t, sha, j.path)
		if errors.Is(err, fs.ErrNotExist) {
			r.ThumbsMissing++ // removed since (its photo was deleted for good)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("thumbnail %s: %w", sha, err)
		}
		out[j.at] = e
		dirs[filepath.Dir(t.thumbPath(sha))] = true
		r.ThumbsCopied++
		if opt.Progress != nil && time.Since(last) >= 5*time.Second {
			last = time.Now()
			fmt.Fprintf(opt.Progress, "backup: %d/%d grid thumbnails\n", i+1, len(todo))
		}
	}
	for dir := range dirs {
		if err := syncDir(dir); err != nil {
			return nil, err
		}
	}
	kept := out[:0]
	for _, e := range out {
		if e.FileSHA256 != "" {
			kept = append(kept, e)
		}
	}
	r.Thumbs = len(kept)
	return kept, nil
}

// goodCopy reports whether the target holds the file p describes: by size,
// or by its hash as well when rehash is set.
func goodCopy(path string, p PreviewEntry, rehash bool) bool {
	if rehash {
		size, sum, err := hashRegular(path)
		return err == nil && size == p.Bytes && sum == p.FileSHA256
	}
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() == p.Bytes
}

// copyThumb copies one thumbnail into the target, replacing an older copy.
// The caller syncs the directory.
func copyThumb(t target, sha, path string) (PreviewEntry, error) {
	e := PreviewEntry{SHA256: sha}
	before, err := os.Lstat(path)
	if err != nil {
		return e, err
	}
	if err := t.vol.Check(); err != nil {
		return e, err
	}
	tmp, size, sum, err := copyVerified(path, t.dir("tmp"))
	if err != nil {
		return e, err
	}
	if size == 0 {
		os.Remove(tmp)
		return e, fs.ErrNotExist
	}
	e.Bytes, e.FileSHA256 = size, sum
	// Replaced by a new one while it was copied: the time of either file
	// could be wrong for these bytes, so the next backup copies it again.
	if after, err := os.Lstat(path); err == nil && after.ModTime().Equal(before.ModTime()) && after.Size() == size {
		e.ModTime = after.ModTime().UnixNano()
	}
	dst := t.thumbPath(sha)
	if err := storage.MkdirIn(filepath.Dir(dst)); err != nil {
		os.Remove(tmp)
		return e, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return e, err
	}
	return e, nil
}

// lastThumbs are the thumbnail entries of the newest finished snapshot of
// the volume volumeID, by original. None when it cannot be read: every
// thumbnail is copied again.
func lastThumbs(t target, volumeID string) map[string]PreviewEntry {
	names, err := finished(t)
	if err != nil {
		return nil
	}
	for i := len(names) - 1; i >= 0; i-- {
		m, err := readManifest(filepath.Join(t.dir(SnapshotsDir), names[i], ManifestName))
		if err != nil || m.SourceVolumeID != volumeID {
			continue
		}
		out := make(map[string]PreviewEntry, len(m.Thumbs))
		for _, p := range m.Thumbs {
			out[p.SHA256] = p
		}
		return out
	}
	return nil
}
