package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Tidying a target after a complete backup (M133, 2026-12-26):
//
//  1. Options.Keep: the oldest snapshots of this library go, so that Keep
//     remain. Snapshots of another library (a server set up anew that uses
//     the same backup disk) are never counted or removed: they may be the
//     only copy of what was there before.
//  2. Every file of pool/, thumbs/, previews/ and damaged/ that no remaining
//     snapshot lists is removed. A photo deleted for good from the library
//     is thereby gone from the backup too, once the last snapshot that holds
//     it is.
//
// The second step needs to know what every snapshot lists. When one cannot
// be read, nothing is removed (Report.TidySkipped): a file that stays costs
// space, a file removed by mistake costs a photo.

// snapshotIDRE matches the name of a finished snapshot (newSnapshotID).
var snapshotIDRE = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{6}$`)

// finished lists the target's directories named like a snapshot and holding
// a manifest, oldest first (the id starts with the UTC time).
func finished(t target) ([]string, error) {
	dir := t.dir(SnapshotsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !snapshotIDRE.MatchString(e.Name()) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, e.Name(), ManifestName)); err == nil && fi.Mode().IsRegular() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// tidy runs both steps after the snapshot cur is in place. Its failures
// never fail the backup: they are in the report.
func tidy(ctx context.Context, t target, cur *Manifest, keep int, r *Report) {
	if keep > 0 {
		if err := prune(ctx, t, cur, keep, r); err != nil {
			r.PruneError = err.Error()
		}
	}
	if err := sweep(ctx, t, cur.ID, r); err != nil {
		r.TidySkipped = err.Error()
	}
}

// ours reports whether the snapshot id is of the same library as cur. It is
// told by the library id (in the manifest, or in the database of a format 1
// snapshot): the volume id changes when a backup is restored to a new disk,
// and stays when a library is started anew on the same one. A snapshot that
// says nothing readable about itself cannot be restored and counts as ours,
// so that it goes when it is old enough. err: it cannot be read just now.
func ours(ctx context.Context, t target, id string, cur *Manifest) (bool, error) {
	dir := filepath.Join(t.dir(SnapshotsDir), id)
	m, err := readManifest(filepath.Join(dir, ManifestName))
	if err != nil && !errors.Is(err, ErrBackupDamaged) {
		return false, err
	}
	lib := ""
	if err == nil {
		lib = m.LibraryID
	}
	if lib == "" {
		lib = libraryOf(ctx, filepath.Join(dir, DBName))
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
	}
	if lib != "" && cur.LibraryID != "" {
		return lib == cur.LibraryID, nil
	}
	return m == nil || m.SourceVolumeID == cur.SourceVolumeID, nil
}

// libraryOf is the library id in a snapshot's database, "" when there is
// none to read.
func libraryOf(ctx context.Context, path string) string {
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	sqlDB, err := openSnapshot(path)
	if err != nil {
		return ""
	}
	defer sqlDB.Close()
	id, err := libraryID(ctx, sqlDB)
	if err != nil {
		return ""
	}
	return id
}

// prune removes the oldest finished snapshots of this library other than
// cur so that keep remain. Each one is first renamed to a .partial- name
// (atomic), so an interruption leaves a directory the next backup removes,
// never a half-deleted snapshot under a valid name. Only directories named
// like a snapshot and holding a manifest count; anything else is left alone.
func prune(ctx context.Context, t target, cur *Manifest, keep int, r *Report) error {
	dir := t.dir(SnapshotsDir)
	names, err := finished(t)
	if err != nil {
		return err
	}
	var others []string
	var unread error
	for _, id := range names {
		if id == cur.ID {
			continue
		}
		mine, err := ours(ctx, t, id, cur)
		switch {
		case err != nil:
			unread = errors.Join(unread, fmt.Errorf("snapshot %s: %w", id, err))
		case mine:
			others = append(others, id)
		default:
			r.OtherSnapshots++
		}
	}
	extra := len(others) - (keep - 1)
	for i := 0; i < extra; i++ {
		id := others[i]
		if err := t.vol.Check(); err != nil {
			return err
		}
		doomed := filepath.Join(dir, partialPrefix+"pruned-"+id)
		if err := os.Rename(filepath.Join(dir, id), doomed); err != nil {
			return err
		}
		if err := syncDir(dir); err != nil {
			return err
		}
		r.Pruned = append(r.Pruned, id)
		if err := os.RemoveAll(doomed); err != nil {
			return err
		}
	}
	return unread
}

// listed is what the remaining snapshots need, by kind of file.
type listed struct{ blobs, thumbs, previews map[string]struct{} }

// listedBySnapshots reads the manifest of every snapshot of the target,
// whatever library it is of and whatever its directory is called now.
func listedBySnapshots(ctx context.Context, t target, current string) (*listed, error) {
	dir := t.dir(SnapshotsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	l := &listed{map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}}
	seen := false
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if strings.HasPrefix(e.Name(), ".") {
			continue // a snapshot being removed or left unfinished
		}
		if e.Type()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s/%s is a link", SnapshotsDir, e.Name())
		}
		if !e.IsDir() {
			continue
		}
		hasDB, err := exists(filepath.Join(dir, e.Name(), DBName))
		if err != nil {
			return nil, err
		}
		m, err := readManifest(filepath.Join(dir, e.Name(), ManifestName))
		if errors.Is(err, fs.ErrNotExist) && !hasDB {
			continue // not a snapshot
		}
		if err != nil {
			return nil, fmt.Errorf("snapshot %s: %w", e.Name(), err)
		}
		seen = seen || m.ID == current
		for _, b := range m.Blobs {
			l.blobs[b.SHA256] = struct{}{}
		}
		for _, p := range m.Thumbs {
			l.thumbs[p.SHA256] = struct{}{}
		}
		for _, p := range m.Previews {
			l.previews[p.SHA256] = struct{}{}
		}
	}
	if !seen {
		return nil, fmt.Errorf("the new snapshot %s is not there", current)
	}
	return l, nil
}

// sweep removes from the target the files no remaining snapshot lists.
// Only names the backup gives its files are touched.
func sweep(ctx context.Context, t target, current string, r *Report) error {
	l, err := listedBySnapshots(ctx, t, current)
	if err != nil {
		return err
	}
	for _, k := range []struct {
		dir, suffix string
		keep        map[string]struct{}
		original    bool
	}{{"pool", "", l.blobs, true}, {"thumbs", ".jpg", l.thumbs, false}, {"previews", ".jpg", l.previews, false}} {
		if err := sweepDir(ctx, t, k.dir, k.suffix, k.keep, k.original, r); err != nil {
			return err
		}
	}
	return sweepDamaged(t, l.blobs, r)
}

func sweepDir(ctx context.Context, t target, name, suffix string, keep map[string]struct{}, original bool, r *Report) error {
	tops, err := os.ReadDir(t.dir(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, top := range tops {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !top.IsDir() || len(top.Name()) != 2 || !isHex(top.Name()) {
			continue
		}
		dir := filepath.Join(t.dir(name), top.Name())
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if err := t.vol.Check(); err != nil {
			return err
		}
		removed, left := 0, len(entries)
		for _, e := range entries {
			sha, ok := strings.CutSuffix(e.Name(), suffix)
			if !ok || !isSHA(sha) || sha[:2] != top.Name() || !e.Type().IsRegular() {
				continue
			}
			if _, ok := keep[sha]; ok {
				continue
			}
			var size int64
			if fi, err := e.Info(); err == nil {
				size = fi.Size()
			}
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
			removed++
			left--
			if original {
				r.Removed++
				r.RemovedBytes += size
			} else {
				r.RemovedPictures++
			}
		}
		if removed > 0 {
			if err := syncDir(dir); err != nil {
				return err
			}
		}
		if left == 0 && len(keep) == 0 {
			_ = os.Remove(dir) // previews/ of format 1 empties for good
		}
	}
	if len(keep) == 0 && name == "previews" {
		_ = os.Remove(t.dir(name)) // only when nothing is left in it
	}
	return nil
}

// sweepDamaged removes the damaged copies (damaged/<sha>.<time>) of
// originals no snapshot lists any more.
func sweepDamaged(t target, keep map[string]struct{}, r *Report) error {
	dir := t.dir("damaged")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		sha, _, ok := strings.Cut(e.Name(), ".")
		if !ok || !isSHA(sha) || !e.Type().IsRegular() {
			continue
		}
		if _, ok := keep[sha]; ok {
			continue
		}
		if err := t.vol.Check(); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
