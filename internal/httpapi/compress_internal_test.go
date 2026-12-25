package httpapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aaaicu/withalbum/internal/meta"
)

func TestAcceptsGzip(t *testing.T) {
	for header, want := range map[string]bool{
		"": false, "gzip": true, "GZIP": true, "deflate, gzip;q=0.5, br": true, "gzip; q=1": true,
		"gzip;q=0": false, "gzip;q=0.0": false, "gzip;q=x": false, "br": false, "identity": false, "xgzip": false,
	} {
		if got := acceptsGzip(header); got != want {
			t.Errorf("%q: %v", header, got)
		}
	}
}

// TestGzipReply: whatever way a handler writes, the client gets the same
// bytes, compressed only when that is a gain.
func TestGzipReply(t *testing.T) {
	long := strings.Repeat(`{"sha256":"0123456789abcdef"}`, 100)
	route := "GET /api/v1/folders/{folderID}/assets"
	run := func(h http.HandlerFunc) *http.Response {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Accept-Encoding", "gzip")
		compressible(route, h).ServeHTTP(w, r)
		return w.Result()
	}
	for name, c := range map[string]struct {
		h      http.HandlerFunc
		status int
		body   string
		gzip   bool
	}{
		"one write": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			io.WriteString(w, long)
		}, 200, long, true},
		"many small writes": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			for i := range len(long) {
				io.WriteString(w, long[i:i+1])
			}
		}, 200, long, true},
		"small": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"a":`)
			io.WriteString(w, `1}`)
		}, 200, `{"a":1}`, false},
		"a long error": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(500)
			io.WriteString(w, long)
		}, 500, long, false},
		"another type": {func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			io.WriteString(w, long)
			io.WriteString(w, long)
		}, 200, long + long, false},
		"not modified": {func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(304) }, 304, "", false},
		"nothing":      {func(w http.ResponseWriter, r *http.Request) {}, 200, "", false},
	} {
		res := run(c.h)
		body, _ := io.ReadAll(res.Body)
		if got := res.Header.Get("Content-Encoding") == "gzip"; got != c.gzip || res.StatusCode != c.status {
			t.Errorf("%s: status %d, compressed %v", name, res.StatusCode, got)
			continue
		}
		if c.gzip {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			body, err = io.ReadAll(zr)
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if string(body) != c.body {
			t.Errorf("%s: %d bytes, want %d", name, len(body), len(c.body))
		}
	}
	// A handler that panics half way must not leave a complete reply.
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	func() {
		defer func() { _ = recover() }()
		compressible(route, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, long)
			panic("half way")
		})).ServeHTTP(w, r)
	}()
	if zr, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes())); err == nil {
		if _, err := io.ReadAll(zr); err == nil {
			t.Fatal("a reply cut short looks complete")
		}
	}
	if h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}); compressible("POST /api/v1/auth/login", h) == nil {
		t.Fatal("no handler")
	}
}

// BenchmarkGzipPhotoList compresses one page of 500 photos as the app
// receives it, at the levels to choose from.
func BenchmarkGzipPhotoList(b *testing.B) {
	hash := func(kind string, i int) string {
		s := sha256.Sum256([]byte(fmt.Sprint(kind, i)))
		return hex.EncodeToString(s[:])
	}
	page := make([]assetJSON, 500)
	for i := range page {
		page[i] = assetView(meta.Asset{ID: hash("id", i)[:32], SHA256: hash("sha", i), Filename: fmt.Sprintf("IMG_%04d.HEIC", i*7%9999),
			MimeType: "image/heic", Bytes: int64(1_200_000 + i*7919%900_000), PreviewReady: true, PreviewStatus: meta.PreviewStatusReady,
			UploadedAt:   fmt.Sprintf("2026-11-%02dT%02d:%02d:07.%06dZ", i%28+1, i%24, i%60, i*1709%1_000_000),
			CapturedAt:   fmt.Sprintf("2024-%02d-%02dT%02d:%02d:%02d+09:00", i%12+1, i%28+1, i*5%24, i*13%60, i*29%60),
			UploaderName: "가족", MediaKind: "photo"}, locationViewer{}, meta.SocialSummary{})
	}
	body, err := json.Marshal(map[string]any{"assets": page})
	if err != nil {
		b.Fatal(err)
	}
	for _, level := range []int{1, 2, 3, 4, 5, 6, 9} {
		b.Run(fmt.Sprintf("level=%d", level), func(b *testing.B) {
			var out bytes.Buffer
			w, _ := gzip.NewWriterLevel(&out, level)
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				out.Reset()
				w.Reset(&out)
				_, _ = w.Write(body)
				_ = w.Close()
			}
			b.ReportMetric(float64(out.Len())/float64(len(body))*100, "%size")
		})
	}
}
