package blobstore

import (
	"context"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeFFmpegScript is a shell script standing in for ffmpeg: "-filters"
// lists filters, a run with no output file prints the stream line and
// fails like ffmpeg -i does.
func fakeFFmpegScript(t *testing.T, filters, stream string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\n" +
		"for a in \"$@\"; do if [ \"$a\" = -filters ]; then printf '%s\\n' \"" + filters + "\"; exit 0; fi; done\n" +
		"echo \"  Stream #0:0[0x1](und): Video: " + stream + "\" >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func vfOf(t *testing.T, args []string) string {
	t.Helper()
	i := slices.Index(args, "-vf")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("no -vf in %v", args)
	}
	return args[i+1]
}

// TestFFmpegPreviewToneMapsHDR (2026-12-13): an iPhone HLG video's preview
// is tone mapped to BT.709 like its playback copy; SDR is left alone, and
// so is everything when the build has no zscale.
func TestFFmpegPreviewToneMapsHDR(t *testing.T) {
	const hlg = "hevc (Main 10) (hvc1 / 0x31637668), yuv420p10le(tv, bt2020nc/bt2020/arib-std-b67), 1920x1080"
	const sdr = "h264 (High) (avc1 / 0x31637661), yuv420p(tv, bt709), 1920x1080"
	dir := t.TempDir()
	src, out := filepath.Join(dir, "src"), filepath.Join(dir, "out.jpg")
	for _, c := range []struct {
		name    string
		stream  string
		toneMap bool
		want    bool
	}{
		{"hlg", hlg, true, true},
		{"pq", strings.Replace(hlg, "arib-std-b67", "smpte2084", 1), true, true},
		{"sdr", sdr, true, false},
		{"hlg without zscale", hlg, false, false},
	} {
		tool := fakeFFmpegScript(t, "", c.stream)
		attempts, err := NewFFmpegToneMapped(tool, c.toneMap).attempts(context.Background(), src, out, dir)
		if err != nil || len(attempts) != 2 {
			t.Fatalf("%s: %v %v", c.name, attempts, err)
		}
		for _, a := range attempts {
			vf := vfOf(t, a)
			if got := strings.Contains(vf, "tonemap="); got != c.want {
				t.Errorf("%s: tone map %v, vf %q", c.name, got, vf)
			}
			if !strings.Contains(vf, "scale=w='min(2048,iw)'") {
				t.Errorf("%s: no scaling in %q", c.name, vf)
			}
		}
	}
}

func TestFFmpegToneMapsNeedsZscaleAndTonemap(t *testing.T) {
	both := " .S tonemap           V->V       Conversion to/from different dynamic ranges.\n ... zscale            V->V       Apply resizing, colorspace and bit depth conversion."
	if !ffmpegToneMaps(fakeFFmpegScript(t, both, "")) {
		t.Error("zscale and tonemap: false")
	}
	only := " .S tonemap           V->V       Conversion to/from different dynamic ranges."
	if ffmpegToneMaps(fakeFFmpegScript(t, only, "")) {
		t.Error("tonemap only: true")
	}
}

// TestFixVideoPreviewColors: once, and only with a tone-mapping converter,
// the previews of video originals are made again; photos are left alone.
func TestFixVideoPreviewColors(t *testing.T) {
	s, _ := newTestStore(t)
	video := pooled(t, s, append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'q', 't', ' ', ' '}, make([]byte, 64)...))
	photo := pooled(t, s, jpegWithOrientation(t, 80, 40, 1))
	for _, sha := range []string{video, photo} {
		// As an older server wrote it.
		if err := writeJPEG(image.NewRGBA(image.Rect(0, 0, 10, 10)), s.PreviewPath(sha), PreviewMaxSide, previewQuality); err != nil {
			t.Fatal(err)
		}
	}
	width := func(sha string) int {
		f, err := os.Open(s.PreviewPath(sha))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		cfg, err := jpeg.DecodeConfig(f)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Width
	}

	// No tone mapping: nothing, and no marker (a later ffmpeg can still fix).
	s.SetConverters([]Converter{fakeConverter("jpeg")})
	if n, err := s.FixVideoPreviewColors(context.Background()); n != 0 || err != nil {
		t.Fatalf("without tone map: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(s.root, filepath.FromSlash(videoPreviewColorsMarker))); err == nil {
		t.Fatal("marker written without tone map")
	}

	c := fakeConverter("jpeg")
	c.ToneMap = true
	s.SetConverters([]Converter{c})
	n, err := s.FixVideoPreviewColors(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("fixed %d %v", n, err)
	}
	if width(video) == 10 {
		t.Error("video preview not made again")
	}
	if width(photo) != 10 {
		t.Error("photo preview touched")
	}
	if n, err := s.FixVideoPreviewColors(context.Background()); n != 0 || err != nil {
		t.Fatalf("second run %d %v", n, err)
	}
}

// TestRealFFmpegToneMappedPreview makes an HLG (BT.2020) clip from SDR
// colour bars and checks that the tone-mapped preview is much closer to
// the SDR colours than the frame taken as it is (2026-12-13: iPhone video
// previews looked washed out). Runs only with an ffmpeg that has zscale
// (Debian/Ubuntu packages; CI job "hdr-preview").
func TestRealFFmpegToneMappedPreview(t *testing.T) {
	ffmpeg := realTool(t, "ffmpeg")
	if !ffmpegToneMaps(ffmpeg) {
		if os.Getenv("WITHALBUM_REQUIRE_ZSCALE") != "" {
			t.Fatal("ffmpeg has no zscale/tonemap")
		}
		t.Skip("ffmpeg has no zscale/tonemap")
	}
	work := t.TempDir()
	sdr, hlg := filepath.Join(work, "sdr.mp4"), filepath.Join(work, "hlg.mov")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(ffmpeg, append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run("-f", "lavfi", "-i", "smptehdbars=size=640x360:rate=10", "-t", "2", "-pix_fmt", "yuv420p",
		"-color_primaries", "bt709", "-color_trc", "bt709", "-colorspace", "bt709", "-c:v", "mpeg4", "-q:v", "2", sdr)
	run("-i", sdr, "-vf", "zscale=tin=bt709:pin=bt709:min=bt709:t=arib-std-b67:p=bt2020:m=bt2020nc:npl=100,format=yuv420p10le",
		"-color_primaries", "bt2020", "-color_trc", "arib-std-b67", "-colorspace", "bt2020nc", "-c:v", "libx265", "-x265-params", "log-level=error", hlg)

	preview := func(c Converter, path string) image.Image {
		t.Helper()
		s, _ := newTestStore(t)
		s.SetConverters([]Converter{c})
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sha := pooled(t, s, body)
		if err := s.MakeConvertedPreview(context.Background(), sha, "video/quicktime"); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(s.PreviewPath(sha))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		img, err := jpeg.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	ref := preview(NewFFmpeg(ffmpeg), sdr)
	plain := preview(NewFFmpeg(ffmpeg), hlg)
	mapped := preview(NewFFmpegToneMapped(ffmpeg, true), hlg)
	// The seven top bars (grey, yellow, cyan, green, magenta, red, blue).
	diff := func(img image.Image) float64 {
		b := img.Bounds()
		total := 0.0
		for i := 0; i < 7; i++ {
			x := b.Min.X + int(float64(b.Dx())*(0.125+(float64(i)+0.5)*0.75/7))
			y := b.Min.Y + b.Dy()*3/10
			r1, g1, b1, _ := ref.At(x, y).RGBA()
			r2, g2, b2, _ := img.At(x, y).RGBA()
			for _, d := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
				if d < 0 {
					d = -d
				}
				total += float64(d)
			}
		}
		return total / 21
	}
	dp, dm := diff(plain), diff(mapped)
	t.Logf("mean channel difference from the SDR bars: as is %.1f, tone mapped %.1f", dp, dm)
	if dm >= dp*0.6 || dm > 40 {
		t.Fatalf("tone-mapped preview not close to SDR colours: as is %.1f, tone mapped %.1f", dp, dm)
	}
}
