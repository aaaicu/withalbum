package httpapi

import (
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// Compressed replies (M133, 2026-12-26). The photo list of an album is
// JSON that repeats itself: all pages of 35,000 photos were 19.5 MB and are
// 2.5 MB with gzip. The app's HTTP client has asked for gzip all along.
//
// Only the routes named here are compressed: lists of photos, comments and
// tags. Never add one whose reply holds a secret (a token, an invite link,
// a one-time code): how well a reply compresses says something about its
// contents to whoever sees the size of the encrypted traffic.
var compressedRoutes = map[string]bool{
	"GET /api/v1/folders":                                      true,
	"GET /api/v1/folders/{folderID}/assets":                    true,
	"GET /api/v1/folders/{folderID}/sync":                      true,
	"GET /api/v1/folders/{folderID}/subfolders":                true,
	"GET /api/v1/folders/{folderID}/trash":                     true,
	"GET /api/v1/folders/{folderID}/assets/{assetID}/comments": true,
	"GET /api/v1/me/tags":                                      true,
	"GET /api/v1/me/favorites":                                 true,
	"GET /api/v1/me/activity":                                  true,
}

const (
	// gzipMinBytes: a reply that fits one packet gains nothing.
	gzipMinBytes = 1400
	// gzipLevel 2 makes a photo list as small as the default level (6),
	// 16%, in less than half the time (BenchmarkGzipPhotoList).
	gzipLevel = 2
)

var gzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(nil, gzipLevel) // only a bad level is an error
	return w
}}

// compressible wraps the handler of a route in compressedRoutes.
func compressible(pattern string, h http.Handler) http.Handler {
	if !compressedRoutes[pattern] {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")
		if r.Method != http.MethodGet || !acceptsGzip(r.Header.Get("Accept-Encoding")) {
			h.ServeHTTP(w, r)
			return
		}
		g := &gzipReply{ResponseWriter: w}
		h.ServeHTTP(g, r)
		// Not deferred: after a panic the reply must not look complete.
		g.finish()
	})
}

// acceptsGzip reads an Accept-Encoding header.
func acceptsGzip(header string) bool {
	for part := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q, ok := strings.CutPrefix(strings.ReplaceAll(params, " ", ""), "q=")
		if !ok {
			return true
		}
		v, err := strconv.ParseFloat(q, 64)
		return err == nil && v > 0
	}
	return false
}

// gzipReply holds back the start of a reply until it knows whether the
// reply is worth compressing: a 200 with JSON of at least gzipMinBytes.
type gzipReply struct {
	http.ResponseWriter
	status int
	head   []byte
	gz     *gzip.Writer
	plain  bool
}

// Unwrap lets http.ResponseController reach the connection.
func (g *gzipReply) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *gzipReply) WriteHeader(status int) {
	if g.status == 0 {
		g.status = status
	}
}

func (g *gzipReply) Write(p []byte) (int, error) {
	g.WriteHeader(http.StatusOK)
	if g.gz != nil {
		return g.gz.Write(p)
	}
	if g.plain {
		return g.ResponseWriter.Write(p)
	}
	h := g.Header()
	if g.status != http.StatusOK || h.Get("Content-Encoding") != "" || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		if err := g.sendPlain(); err != nil {
			return 0, err
		}
		return g.ResponseWriter.Write(p)
	}
	if len(g.head)+len(p) < gzipMinBytes {
		g.head = append(g.head, p...)
		return len(p), nil
	}
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
	g.ResponseWriter.WriteHeader(g.status)
	g.gz = gzipWriters.Get().(*gzip.Writer)
	g.gz.Reset(g.ResponseWriter)
	if _, err := g.gz.Write(g.head); err != nil {
		return 0, err
	}
	g.head = nil
	return g.gz.Write(p)
}

// sendPlain sends what was held back as it is.
func (g *gzipReply) sendPlain() error {
	g.plain = true
	g.ResponseWriter.WriteHeader(g.status)
	if len(g.head) == 0 {
		return nil
	}
	_, err := g.ResponseWriter.Write(g.head)
	g.head = nil
	return err
}

func (g *gzipReply) finish() {
	switch {
	case g.gz != nil:
		_ = g.gz.Close()
		g.gz.Reset(nil)
		gzipWriters.Put(g.gz)
		g.gz = nil
	case !g.plain && g.status != 0:
		_ = g.sendPlain()
	}
}
