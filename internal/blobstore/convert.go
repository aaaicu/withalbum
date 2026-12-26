package blobstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aaaicu/withalbum/internal/capturetime"
)

// Previews of types the Go standard library cannot decode (HEIC/HEIF/AVIF
// stills, videos) are made by optional external tools: macOS sips, libheif's
// heif-dec and ffmpeg. They are found at startup (FindConverters); when a tool is
// missing, its types simply have no preview ("unsupported") and the
// original is stored as always. A tool:
//
//   - is run directly with an argument list (never through a shell), with
//     a minimal environment, no stdin, captured and bounded output, a
//     timeout, and in its own process group so that a timeout kills every
//     process it started;
//   - reads the original from the pool, where it is read-only (0400), and
//     the original's size and mode are checked again afterwards;
//   - writes only into a fresh scratch directory in .system/work, which is
//     removed afterwards (and at startup, after a crash);
//   - has its output accepted only if it decodes as a JPEG of sane
//     dimensions; the stored preview is re-encoded from the decoded image
//     by the same code as built-in previews.
//
// ffmpeg is limited to local files (-protocol_whitelist file) and to the
// usual container formats (-format_whitelist), so a crafted "video" cannot
// make it read other files or the network, and to one thread and 256 MiB
// per allocation. A tool that takes too much memory is killed (toolmem.go);
// conversions run one at a time (convertSlots) and still images larger than
// maxConvertInput are not converted.

// Converter runs one external preview tool.
type Converter struct {
	Name string // "sips", "heif-dec" or "ffmpeg"
	Path string // absolute path of the executable
	// Types are the media types (SniffMIME) it converts; an entry ending in
	// "/" is a prefix.
	Types []string
	// MaxInput bounds the original's size (0: no bound).
	MaxInput int64
	// ToneMap: the video converter turns HDR (PQ, HLG) into SDR BT.709
	// colours (ffmpeg with zscale), as the playback copy does.
	ToneMap bool
	// attempts returns the argument lists to try in order until one writes
	// out (a video shorter than the seek position gets a second try). It
	// may run the tool itself (in dir) to inspect src.
	attempts func(ctx context.Context, src, out, dir string) ([][]string, error)
}

// Preview modes (PreviewMode).
const (
	PreviewBuiltin     = "builtin"     // decoded in-process (JPEG, PNG, GIF)
	PreviewExternal    = "external"    // a Converter handles it, or the JPEG in a RAW file
	PreviewUnsupported = "unsupported" // no preview for this type
)

// ErrNoConverter: no converter for this type on this server.
var ErrNoConverter = errors.New("no preview converter for this media type")

// ErrConvert: a converter ran but made no acceptable preview. The preview
// is "failed"; it is not retried.
var ErrConvert = errors.New("preview conversion failed")

const (
	maxConvertInput = 256 << 20 // still images
	// maxConvertPixels bounds the canvas of a still image given to sips
	// (decoded at 4 bytes per pixel: about 480 MiB). Panoramas and 48 MP
	// phone photos are well below it.
	maxConvertPixels = 120_000_000
	maxToolOutput    = 96 << 20 // bytes of the JPEG a tool writes (a 48 MP photo at full size)
	toolLogLimit     = 2048     // bytes of a tool's stdout/stderr kept for the log
	workPrefix       = "preview-"
)

// convertSlots runs one external conversion at a time. It is separate from
// previewSlots so that a long video conversion never holds up the built-in
// preview an upload waits for.
var convertSlots = make(chan struct{}, 1)

// convertTimeout bounds one run of a converter (a variable for tests).
var convertTimeout = 90 * time.Second

// WorkRelDir is the scratch space of preview converters.
const WorkRelDir = ".system/work"

var builtinTypes = []string{"image/jpeg", "image/png", "image/gif"}

func typeMatches(list []string, mime string) bool {
	for _, t := range list {
		if t == mime || strings.HasSuffix(t, "/") && strings.HasPrefix(mime, t) {
			return true
		}
	}
	return false
}

// SetConverters sets the external converters, in order of preference. It
// must be called before the store is used concurrently.
func (s *Store) SetConverters(cs []Converter) { s.converters = cs }

// Converters returns the configured converters.
func (s *Store) Converters() []Converter { return s.converters }

// PreviewMode says how a preview for mime is made.
func (s *Store) PreviewMode(mime string) string {
	if typeMatches(builtinTypes, mime) {
		return PreviewBuiltin
	}
	if typeMatches(tiffTypes, mime) {
		return PreviewExternal // the embedded JPEG, else a Converter
	}
	for _, c := range s.converters {
		if typeMatches(c.Types, mime) {
			return PreviewExternal
		}
	}
	return PreviewUnsupported
}

// sipsTypes are the still image types sips (ImageIO) reads.
var sipsTypes = append([]string{"image/heic", "image/heif", "image/avif", "image/webp", "image/bmp"}, tiffTypes...)

// heifTypes are the still image types libheif's heif-dec reads (Linux,
// where there is no sips).
var heifTypes = []string{"image/heic", "image/heif", "image/avif"}

// NewHeifDec returns the libheif converter (heif-dec, or the older name
// heif-convert) for the executable at path. heif-dec does not scale and
// has no size query, so the canvas size is read from the file's own
// headers first (capturetime, the same bounded reader as capture times)
// and an image whose size is unknown or above maxConvertPixels is not
// given to the tool; the full-size JPEG it writes is scaled down by the
// common re-encoding.
func NewHeifDec(path string) Converter {
	return Converter{Name: "heif-dec", Path: path, Types: heifTypes, MaxInput: maxConvertInput,
		attempts: func(_ context.Context, src, out, _ string) ([][]string, error) {
			w, h, err := heifSize(src)
			if err != nil {
				return nil, err
			}
			if int64(w)*int64(h) > maxConvertPixels {
				return nil, fmt.Errorf("image of %dx%d pixels is above the %d limit", w, h, maxConvertPixels)
			}
			return [][]string{{"-q", "90", src, out}}, nil
		}}
}

// sameShape reports whether a w×h picture has the aspect of an ow×oh one
// (either way round: a rotation tag may turn it), within 2%.
func sameShape(w, h, ow, oh int) bool {
	if w <= 0 || h <= 0 || ow <= 0 || oh <= 0 {
		return false
	}
	near := func(a, b float64) bool { return math.Abs(a-b) <= 0.02*b }
	r, or := float64(w)/float64(h), float64(ow)/float64(oh)
	return near(r, or) || near(r, 1/or)
}

// heifSize is the displayed size of the HEIF/AVIF still at path.
func heifSize(path string) (int, int, error) {
	f, err := os.Open(path) // #nosec G304 -- the pooled original being converted
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	m, err := capturetime.ExtractMediaInfo(f, fi.Size())
	if err != nil {
		return 0, 0, err
	}
	if m.Width <= 0 || m.Height <= 0 {
		return 0, 0, errors.New("cannot read the image size from the file")
	}
	return m.Width, m.Height, nil
}

// ffmpegFormats are the demuxers ffmpeg may use for an original.
const ffmpegFormats = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi"

// NewSips returns the sips converter for the executable at path. sips -Z
// also enlarges, so the size is read first and only larger images are
// scaled down.
func NewSips(path string) Converter {
	return Converter{Name: "sips", Path: path, Types: sipsTypes, MaxInput: maxConvertInput,
		attempts: func(ctx context.Context, src, out, dir string) ([][]string, error) {
			info, err := runTool(ctx, path, []string{"-g", "pixelWidth", "-g", "pixelHeight", src}, dir)
			if err != nil {
				return nil, err
			}
			w, h := sipsDimension(info, "pixelWidth"), sipsDimension(info, "pixelHeight")
			if w <= 0 || h <= 0 {
				return nil, fmt.Errorf("cannot read the image size: %q", info)
			}
			// A small file can declare a huge canvas (a decompression
			// bomb); sips would decode all of it in memory.
			if int64(w)*int64(h) > maxConvertPixels {
				return nil, fmt.Errorf("image of %dx%d pixels is above the %d limit", w, h, maxConvertPixels)
			}
			args := []string{"-s", "format", "jpeg", "-s", "formatOptions", "92"}
			if m := maxSideFrom(ctx); max(w, h) > m {
				args = append(args, "-Z", strconv.Itoa(m))
			}
			return [][]string{append(args, src, "--out", out)}, nil
		}}
}

// sipsDimension reads "  key: N" from sips -g output.
func sipsDimension(info, key string) int {
	for _, line := range strings.Split(info, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && k == key {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err == nil {
				return n
			}
		}
	}
	return 0
}

// NewFFmpeg returns the ffmpeg converter (videos) for the executable at
// path, without HDR tone mapping.
func NewFFmpeg(path string) Converter { return NewFFmpegToneMapped(path, false) }

// NewFFmpegToneMapped is NewFFmpeg that, when toneMap (the build has the
// zscale and tonemap filters), turns an HDR frame (PQ, HLG — the default
// of iPhone videos) into SDR BT.709 like the playback copy. Without it the
// frame's BT.2020 values were written as they are and the preview looked
// washed out next to the video (2026-12-13).
func NewFFmpegToneMapped(path string, toneMap bool) Converter {
	return Converter{Name: "ffmpeg", Path: path, Types: []string{"video/"}, ToneMap: toneMap,
		attempts: func(ctx context.Context, src, out, dir string) ([][]string, error) {
			vf := "scale=w='min(2048,iw)':h='min(2048,ih)':force_original_aspect_ratio=decrease:flags=lanczos"
			if toneMap {
				// The stream list of "ffmpeg -i" (it exits with an error: no
				// output was named) tells the transfer function.
				info, _ := runToolLimit(ctx, path, []string{"-nostdin", "-hide_banner", "-protocol_whitelist", "file",
					"-format_whitelist", ffmpegFormats, "-i", src}, dir, playbackLogLimit)
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if isHDRStreamInfo(info) {
					vf = ffmpegToneMap + "," + vf + ",format=yuvj420p"
				}
			}
			args := func(seek []string) []string {
				a := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-threads", "1", "-max_alloc", "268435456"}
				a = append(a, seek...)
				a = append(a, "-protocol_whitelist", "file", "-format_whitelist", ffmpegFormats, "-i", src,
					"-map", "0:v:0", "-frames:v", "1", "-an", "-sn", "-dn",
					"-vf", vf,
					"-f", "image2", "-c:v", "mjpeg", "-q:v", "2", "-y", out)
				return a
			}
			// A frame one second in avoids the black first frame of many
			// clips; shorter clips get their first frame.
			return [][]string{args([]string{"-ss", "1"}), args(nil)}, nil
		}}
}

// ffmpegToneMaps reports whether the ffmpeg at path has the zscale and
// tonemap filters.
func ffmpegToneMaps(path string) bool {
	dir, err := os.MkdirTemp("", "withalbum-ffmpeg-filters-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	filters, err := runToolLimit(context.Background(), path, []string{"-hide_banner", "-nostdin", "-filters"}, dir, playbackLogLimit)
	if err != nil {
		return false
	}
	has := func(name string) bool {
		for _, line := range strings.Split(filters, "\n") {
			if f := strings.Fields(line); len(f) >= 2 && f[1] == name {
				return true
			}
		}
		return false
	}
	return has("zscale") && has("tonemap")
}

// toolDirs are searched after PATH: a service started by launchd has a
// minimal PATH without Homebrew.
var toolDirs = []string{"/usr/bin", "/opt/homebrew/bin", "/usr/local/bin"}

// FindConverters looks for sips, heif-dec (libheif, for HEIC on Linux) and
// ffmpeg, in that order of preference. getenv("WITHALBUM_PREVIEW_TOOLS")
// == "off" disables all; WITHALBUM_SIPS / WITHALBUM_HEIFDEC /
// WITHALBUM_FFMPEG name an
// executable explicitly ("" searches PATH and the usual directories, "off"
// disables that tool). Only absolute paths of regular executable files are
// accepted.
func FindConverters(getenv func(string) string) []Converter {
	if getenv("WITHALBUM_PREVIEW_TOOLS") == "off" {
		return nil
	}
	var out []Converter
	if p := findTool("sips", getenv("WITHALBUM_SIPS")); p != "" {
		out = append(out, NewSips(p))
	}
	if p := findTool("heif-dec", getenv("WITHALBUM_HEIFDEC")); p != "" {
		out = append(out, NewHeifDec(p))
	} else if p := findTool("heif-convert", getenv("WITHALBUM_HEIFDEC")); p != "" {
		out = append(out, NewHeifDec(p))
	}
	if p := findTool("ffmpeg", getenv("WITHALBUM_FFMPEG")); p != "" {
		out = append(out, NewFFmpegToneMapped(p, ffmpegToneMaps(p)))
	}
	return out
}

func findTool(name, configured string) string {
	if configured == "off" {
		return ""
	}
	candidates := []string{configured}
	if configured == "" {
		candidates = nil
		if p, err := exec.LookPath(name); err == nil {
			candidates = append(candidates, p)
		}
		for _, d := range toolDirs {
			candidates = append(candidates, filepath.Join(d, name))
		}
	}
	for _, p := range candidates {
		if !filepath.IsAbs(p) {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0111 != 0 {
			return p
		}
	}
	return ""
}

// MakeConvertedPreview writes the preview of the pooled original sha of
// type mime with the first converter that handles the type. ErrNoConverter,
// ErrConvert (wrapping the reason); other errors (storage, cancellation)
// mean the preview may be tried again later.
func (s *Store) MakeConvertedPreview(ctx context.Context, sha, mime string) error {
	img, err := s.convertImage(ctx, sha, mime)
	if err != nil {
		return err
	}
	return writeJPEGPreview(img, s.PreviewPath(sha))
}

type maxSideKey struct{}

// withMaxSide asks a converter for an image whose longer side is at most n
// (sips scales while decoding); the default is PreviewMaxSide.
func withMaxSide(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, maxSideKey{}, n)
}

func maxSideFrom(ctx context.Context) int {
	if n, ok := ctx.Value(maxSideKey{}).(int); ok && n > 0 {
		return n
	}
	return PreviewMaxSide
}

// convertImage runs the first converter for mime on the original of sha
// and returns its decoded, checked output (not yet scaled or written).
func (s *Store) convertImage(ctx context.Context, sha, mime string) (img image.Image, err error) {
	convertSlots <- struct{}{}
	defer func() { <-convertSlots }()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: decoder panic: %v", ErrConvert, r)
		}
	}()
	var conv *Converter
	for i := range s.converters {
		if typeMatches(s.converters[i].Types, mime) {
			conv = &s.converters[i]
			break
		}
	}
	raw := typeMatches(tiffTypes, mime)
	if conv == nil && !raw {
		return nil, ErrNoConverter
	}
	if err := s.vol.Check(); err != nil {
		return nil, err
	}
	src := s.PoolPath(sha)
	before, err := os.Lstat(src)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: original is not a regular file", ErrConvert)
	}
	if raw {
		embedded, embErr := embeddedPreview(src, maxSideFrom(ctx))
		logEmbedded(sha, embErr)
		if embErr == nil {
			if conv == nil || longSide(embedded) >= goodEmbeddedSide {
				return embedded, nil
			}
			// A small picture only: a tool may make a better one of the
			// sensor data; if it does not, this one it is.
			defer func() {
				if ctx.Err() == nil && (err != nil || longSide(img) < longSide(embedded)) {
					img, err = embedded, nil
				}
			}()
		} else if conv == nil {
			if err := s.vol.Check(); err != nil {
				return nil, err
			}
			return nil, ErrNoConverter
		}
	}
	if conv.MaxInput > 0 && before.Size() > conv.MaxInput {
		return nil, fmt.Errorf("%w: original has %d bytes, %s limit %d", ErrConvert, before.Size(), conv.Name, conv.MaxInput)
	}
	work, err := os.MkdirTemp(filepath.Join(s.root, filepath.FromSlash(WorkRelDir)), workPrefix+"*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	out := filepath.Join(work, "out.jpg")
	attempts, runErr := conv.attempts(ctx, src, out, work)
	for _, args := range attempts {
		_ = os.Remove(out)
		if _, runErr = runTool(ctx, conv.Path, args, work); runErr == nil {
			if fi, err := os.Lstat(out); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
				break
			}
			runErr = errors.New("no output")
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Whatever happened, the original must be exactly as it was.
	after, err := os.Lstat(src)
	if err != nil || after.Size() != before.Size() || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		return nil, fmt.Errorf("%w: INTEGRITY: original %s changed while %s ran (%v)", ErrConvert, sha, conv.Name, err)
	}
	if runErr != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrConvert, conv.Name, runErr)
	}
	img, err = decodeToolJPEG(out)
	if err != nil {
		return nil, fmt.Errorf("%w: %s output: %w", ErrConvert, conv.Name, err)
	}
	if raw {
		img = uprightTool(img, out)
	}
	// 2026-12-14: some iPhone HEIC previews were one 512x512 grid tile (a
	// corner of the photo) instead of the whole picture. A HEIF output must
	// have the original's shape; otherwise no preview beats a wrong one.
	if typeMatches(heifTypes, mime) {
		if w, h, err := heifSize(src); err == nil {
			b := img.Bounds()
			if !sameShape(b.Dx(), b.Dy(), w, h) {
				return nil, fmt.Errorf("%w: %s output %dx%d is not the shape of the %dx%d original", ErrConvert, conv.Name, b.Dx(), b.Dy(), w, h)
			}
		}
	}
	if err := s.vol.Check(); err != nil {
		return nil, err
	}
	return img, nil
}

// decodeToolJPEG accepts a converter's output only if it is a JPEG of sane
// size and dimensions.
func decodeToolJPEG(path string) (image.Image, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxToolOutput {
		return nil, fmt.Errorf("unexpected output file (%d bytes)", fi.Size())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	// heif-dec writes the photo at full size (24 or 48 MP from recent
	// iPhones); it is scaled down after. 2026-12-08: a 4096 px bound here
	// failed every such photo's preview.
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxConvertPixels {
		return nil, fmt.Errorf("unexpected dimensions %dx%d", cfg.Width, cfg.Height)
	}
	return jpeg.Decode(bytes.NewReader(b))
}

// boundedBuffer keeps the first limit bytes written to it.
type boundedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// runTool runs path with args in dir, isolated as described above, and
// returns the start of its output.
func runTool(ctx context.Context, path string, args []string, dir string) (string, error) {
	return runToolLimit(ctx, path, args, dir, toolLogLimit)
}

// runToolLimit is runTool keeping up to limit bytes of the output (a
// stream list or filter list is longer than a log line).
func runToolLimit(ctx context.Context, path string, args []string, dir string, limit int) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, convertTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...) // #nosec G204 -- absolute tool path from FindConverters, argument array, no shell
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir, "LC_ALL=C"}
	cmd.Stdin = nil
	output := &boundedBuffer{limit: limit}
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.WaitDelay = 5 * time.Second
	isolateProcess(cmd)
	err := runGuarded(cmd, toolMemoryLimit(), nil)
	text := output.buf.String()
	if ctx.Err() == context.DeadlineExceeded {
		return text, fmt.Errorf("timed out after %s", convertTimeout)
	}
	if err != nil {
		return text, fmt.Errorf("%w: %s", err, strings.TrimSpace(text))
	}
	return text, nil
}

// cleanWork removes converter and playback tool scratch directories left
// by a crash.
func (s *Store) cleanWork() error {
	dir := filepath.Join(s.root, filepath.FromSlash(WorkRelDir))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), workPrefix) && !strings.HasPrefix(e.Name(), playbackWorkPrefix) {
			continue
		}
		if err := s.vol.Check(); err != nil {
			return err
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
