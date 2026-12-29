package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/aaaicu/withalbum/internal/blobstore"
	"github.com/aaaicu/withalbum/internal/capturetime"
	"github.com/aaaicu/withalbum/internal/lookalike"
	"github.com/aaaicu/withalbum/internal/meta"
)

// Photo groups (M138, feature "photo_groups"): the photos of an album that
// are one shot saved more than once, and those of one moment, for the
// apps' tidying up. The apps used to group by the 64-bit visual hash alone
// and called another pose a copy; now the server compares the pictures
// themselves (internal/lookalike), in the background, and keeps the
// numbers (photo_pairs). It removes nothing by them.

const (
	// pairRescan is how often the worker looks for albums that changed.
	pairRescan = 2 * time.Minute
	pairBatch  = 64
	// pairPause separates batches so that the worker leaves the processor
	// and the disk to uploads and to the grid.
	pairPause = 100 * time.Millisecond
	// pairPictures is how many prepared pictures are kept: a shot is
	// compared with the few before it.
	pairPictures = 48
)

// photoGroups: GET /folders/{id}/photo-groups (readers). Groups of asset
// IDs: "same" (every two are copies of each other) and "similar" (shots
// taken within seconds that show the same scene, earliest first), and how
// many photos or pairs the server has not looked at yet. Assets the caller
// may not see take no part.
func (s *Server) photoGroups(w http.ResponseWriter, r *http.Request, a albumRequest) {
	select {
	case s.groupSlot <- struct{}{}:
		defer func() { <-s.groupSlot }()
	case <-r.Context().Done():
		return
	}
	al, err := s.albumPairs(r.Context(), a.Folder.Folder.ID, a.view())
	if err != nil {
		metaReadFailed(w, err)
		return
	}
	g := lookalike.Group(al.shots, al.pairs, al.diff)
	type groupJSON struct {
		Kind     string   `json:"kind"`
		AssetIDs []string `json:"asset_ids"`
	}
	out := make([]groupJSON, 0, len(g.Same)+len(g.Similar))
	add := func(kind string, groups [][]int) {
		for _, m := range groups {
			ids := make([]string, len(m))
			for i, k := range m {
				ids[i] = al.photos[k].AssetID
			}
			out = append(out, groupJSON{kind, ids})
		}
	}
	add("same", g.Same)
	add("similar", g.Similar)
	pending := al.waiting + len(al.missing())
	if pending > 0 {
		s.kickPairs(a.Folder.Folder.ID)
	}
	jsonReply(w, 200, map[string]any{"groups": out, "pending": pending})
}

// albumPairs is an album ready to be grouped.
type albumPairs struct {
	photos  []meta.AlbumPhoto
	shots   []lookalike.Shot
	pairs   []lookalike.Pair
	known   map[meta.PairKey]meta.PairDiff
	waiting int // photos without a visual hash yet
}

func (s *Server) albumPairs(ctx context.Context, folderID string, view meta.View) (*albumPairs, error) {
	al := &albumPairs{}
	var err error
	if al.photos, al.waiting, err = s.meta.AlbumPhotos(ctx, folderID, view); err != nil {
		return nil, err
	}
	al.photos = withoutFolderCopies(al.photos)
	al.shots = make([]lookalike.Shot, len(al.photos))
	for i, p := range al.photos {
		al.shots[i] = shotOf(p)
	}
	al.pairs = lookalike.Candidates(al.shots)
	if len(al.pairs) == 0 {
		return al, nil
	}
	al.known, err = s.meta.PhotoPairs(ctx, folderID, lookalike.Method)
	return al, err
}

// withoutFolderCopies leaves out the copies somebody made of a photo in
// other folders of the album (M144): they are meant to be there, so tidying
// up must not propose to delete them. Photos of one original in one folder
// all stay.
func withoutFolderCopies(photos []meta.AlbumPhoto) []meta.AlbumPhoto {
	place := make(map[string]string, len(photos))
	return slices.DeleteFunc(photos, func(p meta.AlbumPhoto) bool {
		first, ok := place[p.SHA256]
		if !ok {
			place[p.SHA256] = p.SubfolderID
			return false
		}
		return first != p.SubfolderID
	})
}

func shotOf(p meta.AlbumPhoto) lookalike.Shot {
	sh := lookalike.Shot{SHA: p.SHA256, Hash: p.VisualHash, Camera: p.Camera, W: p.Width, H: p.Height, Bytes: p.Bytes, Mime: p.MimeType}
	if t, ok := capturetime.Parse(p.CapturedAt); ok && t.Known() {
		sh.Wall = t.Wall.Format("2006-01-02T15:04:05")
		if at, ok := t.Instant(); ok {
			sh.Taken = at
		} else { // no zone: the home's
			w := t.Wall
			sh.Taken = time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, time.Local)
		}
	}
	return sh
}

func (al *albumPairs) key(p lookalike.Pair) meta.PairKey {
	a, b := al.photos[p.A].SHA256, al.photos[p.B].SHA256
	return meta.PairKey{A: min(a, b), B: max(a, b)}
}

func (al *albumPairs) diff(p lookalike.Pair) (lookalike.Diff, bool) {
	d, ok := al.known[al.key(p)]
	if !ok || p.Copy && d.Copy < 0 {
		return lookalike.Diff{}, false
	}
	return lookalike.Diff{Copy: d.Copy, Alike: lookalike.Alike{Layout: d.Layout, Detail: d.Detail, Colour: d.Colour}}, true
}

// missing returns the pairs not compared yet, in the order of time, so
// that shots of one moment are worked through together.
func (al *albumPairs) missing() []lookalike.Pair {
	var out []lookalike.Pair
	for _, p := range al.pairs {
		if _, ok := al.diff(p); !ok {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(p, q lookalike.Pair) int { return al.shots[p.A].Taken.Compare(al.shots[q.A].Taken) })
	return out
}

// kickPairs asks the worker for an album someone is looking at.
func (s *Server) kickPairs(folderID string) {
	select {
	case s.pairKick <- folderID:
	default:
	}
}

// RunPhotoPairs runs the comparison worker until ctx ends.
func (s *Server) RunPhotoPairs(ctx context.Context) {
	if _, err := s.meta.PrunePhotoPairs(ctx); err != nil && ctx.Err() == nil {
		log.Printf("photo groups: %v", err)
	}
	done := map[string]int64{} // the feed sequence each album was compared at
	t := time.NewTicker(pairRescan)
	defer t.Stop()
	for {
		if err := s.processAlbums(ctx, done); err != nil && ctx.Err() == nil {
			log.Printf("photo groups: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case id := <-s.pairKick:
			if _, err := s.ProcessPhotoPairs(ctx, id); err != nil && ctx.Err() == nil {
				log.Printf("photo groups: %v", err)
			}
		case <-t.C:
		}
	}
}

// processAlbums compares the photos of the albums that changed since.
func (s *Server) processAlbums(ctx context.Context, done map[string]int64) error {
	seqs, err := s.meta.FolderSeqs(ctx)
	if err != nil {
		return err
	}
	for id, seq := range seqs {
		if at, ok := done[id]; ok && at == seq {
			continue
		}
		if _, err := s.ProcessPhotoPairs(ctx, id); err != nil {
			return err
		}
		done[id] = seq
	}
	return nil
}

// ProcessPhotoPairs compares the pairs of an album that were not compared
// yet and returns how many it compared. Of a picture that cannot be read
// it records that it is unlike the others.
func (s *Server) ProcessPhotoPairs(ctx context.Context, folderID string) (int, error) {
	al, err := s.albumPairs(ctx, folderID, meta.ViewAll)
	if err != nil {
		return 0, err
	}
	pics := pictures{s: s, by: map[string]*lookalike.Picture{}}
	n := 0
	for batch := range slices.Chunk(al.missing(), pairBatch) {
		found := make(map[meta.PairKey]meta.PairDiff, len(batch))
		for _, p := range batch {
			a, err := pics.load(ctx, al.photos[p.A].SHA256)
			if err != nil {
				return n, err
			}
			b, err := pics.load(ctx, al.photos[p.B].SHA256)
			if err != nil {
				return n, err
			}
			k := al.key(p)
			if a == nil || b == nil {
				found[k] = meta.PairDiff{Copy: lookalike.Different}
				continue
			}
			d := lookalike.Compare(p, a, b)
			m := meta.PairDiff{Copy: -1, Layout: d.Layout, Detail: d.Detail, Colour: d.Colour}
			if p.Copy {
				m.Copy = d.Copy
			}
			found[k] = m
		}
		if err := s.meta.SetPhotoPairs(context.WithoutCancel(ctx), lookalike.Method, found); err != nil {
			return n, err
		}
		n += len(batch)
		select {
		case <-ctx.Done():
			return n, ctx.Err()
		case <-time.After(pairPause):
		}
	}
	return n, nil
}

// pictures loads the pictures to compare, keeping the last ones.
type pictures struct {
	s     *Server
	by    map[string]*lookalike.Picture
	order []string
}

// load returns nil without an error for a picture that cannot be read.
func (p *pictures) load(ctx context.Context, sha string) (*lookalike.Picture, error) {
	if pic, ok := p.by[sha]; ok {
		return pic, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := p.s.vol.Check(); err != nil {
		return nil, err
	}
	pic, err := p.s.picture(ctx, sha)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if verr := p.s.vol.Check(); verr != nil {
			return nil, verr
		}
		log.Printf("photo groups: %s: %v", sha[:12], err)
		pic = nil
	}
	if len(p.order) >= pairPictures {
		delete(p.by, p.order[0])
		p.order = p.order[1:]
	}
	p.by[sha] = pic
	p.order = append(p.order, sha)
	return pic, nil
}

// picture prepares the grid thumbnail of an original, or its standard
// preview where that is no larger.
func (s *Server) picture(ctx context.Context, sha string) (pic *lookalike.Picture, err error) {
	path, err := "", error(nil)
	if s.blobs.HasThumb(sha) {
		path = s.blobs.ThumbPath(sha)
	} else {
		if err := s.blobs.EnsurePreview(ctx, sha); err != nil {
			return nil, err
		}
		if path, err = s.blobs.Thumb(sha); errors.Is(err, blobstore.ErrNoThumb) {
			path = s.blobs.PreviewPath(sha)
		} else if err != nil {
			return nil, err
		}
	}
	f, err := os.Open(path) // #nosec G304 -- a derived file of the store
	if err != nil {
		return nil, err
	}
	defer f.Close()
	defer func() { // the decoder on a damaged file
		if r := recover(); r != nil {
			pic, err = nil, fmt.Errorf("decoder: %v", r)
		}
	}()
	return lookalike.Load(f)
}
