package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

func TestOutputPath(t *testing.T) {
	tests := map[string]string{
		"clip.mp4":             "clip_720_gen.mp4",
		"dir/my.video.mkv":     "dir/my.video_720_gen.mkv",
		"/abs/no-extension":    "/abs/no-extension_720_gen",
		"Sample_1080_x265.MP4": "Sample_1080_x265_720_gen.MP4",
	}
	for in, want := range tests {
		if got := OutputPath(in, "720", "_gen"); got != want {
			t.Errorf("OutputPath(%q) = %q, want %q", in, got, want)
		}
	}
	if got := OutputPath("clip.mp4", "720", ""); got != "clip_720.mp4" {
		t.Errorf("OutputPath without a suffix = %q, want %q", got, "clip_720.mp4")
	}
}

func TestPercent(t *testing.T) {
	total := 3 * time.Second
	tests := []struct {
		done time.Duration
		want int
	}{
		{0, 0},
		{1500 * time.Millisecond, 50},
		{total, 99}, // 100 is reserved for when ffmpeg has exited
		{4 * time.Second, 99},
	}
	for _, tt := range tests {
		if got := Percent(tt.done, total); got != tt.want {
			t.Errorf("Percent(%v, %v) = %d, want %d", tt.done, total, got, tt.want)
		}
	}
	if got := Percent(time.Second, 0); got != 0 {
		t.Errorf("Percent with an unknown duration = %d, want 0", got)
	}
}

func TestQualityArgs(t *testing.T) {
	tests := []struct {
		q    Quality
		want string
	}{
		{Quality{}, ""},
		{Quality{Flag: "crf", Value: 22}, "-crf 22"},
		{Quality{Flag: "cq", Value: 24}, "-rc vbr -cq 24 -b:v 0"},
		{Quality{Flag: "b:v", Value: 1243000}, "-b:v 1243000"},
	}
	for _, tt := range tests {
		if got := strings.Join(tt.q.args(), " "); got != tt.want {
			t.Errorf("%+v.args() = %q, want %q", tt.q, got, tt.want)
		}
	}
}

func TestSmallerCQ(t *testing.T) {
	tests := []struct {
		q    Quality
		want int
	}{
		{Quality{}, 28}, // ffmpeg's default settings
		{Quality{Flag: "cq", Value: 18}, 22},
		{Quality{Flag: "cq", Value: 50}, MaxCQ},
	}
	for _, tt := range tests {
		if got := (Job{Quality: tt.q}).SmallerCQ(); got != tt.want {
			t.Errorf("SmallerCQ with %+v = %d, want %d", tt.q, got, tt.want)
		}
	}
}

func TestPrepareRejectsInvalidOptions(t *testing.T) {
	tests := map[string]Options{
		"nothing to do":         {},
		"unknown compression":   {Compress: "cpu"},
		"cq without the GPU":    {Height: 720, CQ: 24},
		"odd height":            {Height: 719},
		"cq out of range (GPU)": {Compress: "gpu", CQ: MaxCQ + 1},
	}
	for name, opts := range tests {
		// The options are checked before the input is probed.
		if _, err := Prepare(context.Background(), "missing.mp4", opts); err == nil {
			t.Errorf("%s: Prepare(%+v) succeeded, want an error", name, opts)
		}
	}
}

func TestReplaceSource(t *testing.T) {
	tests := []struct {
		name         string
		src, out     string
		wantReplaced bool
		wantSource   string
	}{
		{"smaller output", "original", "new", true, "new"},
		{"same size", "original", "replaced", false, "original"},
		{"bigger output", "original", "bigger output", false, "original"},
	}
	for _, tt := range tests {
		dir := t.TempDir()
		job := Job{Input: filepath.Join(dir, "clip.mp4"), Output: filepath.Join(dir, "clip_720.mp4")}
		writeFile(t, job.Input, tt.src)
		writeFile(t, job.Output, tt.out)

		replaced, err := job.ReplaceSource()
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if replaced != tt.wantReplaced {
			t.Errorf("%s: replaced = %v, want %v", tt.name, replaced, tt.wantReplaced)
		}
		if got, _ := os.ReadFile(job.Input); string(got) != tt.wantSource {
			t.Errorf("%s: source holds %q, want %q", tt.name, got, tt.wantSource)
		}
		if _, err := os.Stat(job.Output); !os.IsNotExist(err) {
			t.Errorf("%s: the output is still there", tt.name)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFitInABox(t *testing.T) {
	fit := Options{Height: 1080, MaxWidth: 1920}
	tests := []struct {
		width, height int
		alreadyFits   bool
		wantHeight    int
	}{
		{3840, 2160, false, 1080},
		{3840, 1600, false, 800},
		{2560, 1440, false, 1080},
		{1920, 1080, true, 0}, // already fits
		{1920, 800, true, 0},
		{1440, 1080, true, 0},
	}
	for _, tt := range tests {
		info := ffmpeg.Info{Width: tt.width, Height: tt.height}
		why := notSmaller(info, fit)
		if (why != "") != tt.alreadyFits {
			t.Errorf("%dx%d: notSmaller = %q, want already fits %v", tt.width, tt.height, why, tt.alreadyFits)
		}
		if why == "" {
			if got := outputHeight(info, fit); got != tt.wantHeight {
				t.Errorf("%dx%d: outputHeight = %d, want %d", tt.width, tt.height, got, tt.wantHeight)
			}
		}
	}

	job := Job{Input: "in.mkv", Output: "out.mkv", Height: 1080, MaxWidth: 1920, Encoder: "hevc_nvenc"}
	if args := strings.Join(job.Args(), " "); !strings.Contains(args,
		"-vf scale=w=1920:h=1080:force_original_aspect_ratio=decrease:force_divisible_by=2") {
		t.Errorf("fit args = %s", args)
	}
	if got := sizeTag(fit); got != "1080p" {
		t.Errorf("sizeTag = %q, want 1080p", got)
	}
}

func TestHDRArgs(t *testing.T) {
	hdr := ffmpeg.Info{ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", ColorSpace: "bt2020nc"}
	tests := []struct {
		encoder string
		source  ffmpeg.Info
		want    string
	}{
		{"hevc_nvenc", hdr, "-profile:v main10 -pix_fmt p010le -color_primaries bt2020 -color_trc smpte2084 -colorspace bt2020nc"},
		{"hevc_nvenc", ffmpeg.Info{ColorTransfer: "bt709"}, ""},
		{"libx265", hdr, ""}, // keeps HDR by itself
	}
	for _, tt := range tests {
		if got := strings.Join((Job{Encoder: tt.encoder, Source: tt.source}).hdrArgs(), " "); got != tt.want {
			t.Errorf("%s: hdrArgs = %q, want %q", tt.encoder, got, tt.want)
		}
	}
}

func TestSampleArgs(t *testing.T) {
	job := Job{Input: "in.mkv", Output: "out.mkv", Encoder: "hevc_nvenc", Quality: Quality{Flag: "cq", Value: 20}}
	want := "-ss 90.000 -t 5.000 -i in.mkv -map 0:v:0 -c:v hevc_nvenc -rc vbr -cq 20 -b:v 0 -f hevc pipe:1"
	if got := strings.Join(job.SampleArgs(90*time.Second, 5*time.Second), " "); got != want {
		t.Errorf("SampleArgs =\n%s, want\n%s", got, want)
	}
}

func TestSuggest(t *testing.T) {
	tests := []struct {
		width, height int
		codec         string
		kind          string
		reason        string
	}{
		{3840, 2160, "hevc", "4K", ""},
		{3840, 1600, "hevc", "4K", ""},
		{4096, 1716, "av1", "4K", ""},
		{1920, 1080, "h264", "1080p", ""},
		{1920, 800, "mpeg4", "1080p", ""}, // a wide 1080p film
		{1920, 1080, "hevc", "", "already efficient"},
		{1920, 1080, "av1", "", "already efficient"},
		{1280, 720, "h264", "", "below 1080p"},
	}
	for _, tt := range tests {
		opts, kind, ok, reason := Suggest(ffmpeg.Info{Width: tt.width, Height: tt.height, Codec: tt.codec})
		if kind != tt.kind || ok != (tt.kind != "") || !strings.Contains(reason, tt.reason) {
			t.Errorf("Suggest(%dx%d %s) = %q, %v, %q; want %q, reason %q", tt.width, tt.height, tt.codec, kind, ok, reason, tt.kind, tt.reason)
		}
		switch kind {
		case "4K":
			if opts != (Options{Height: 1080, MaxWidth: 1920, Compress: "gpu", CQ: CandidateCQ}) {
				t.Errorf("4K options = %+v", opts)
			}
		case "1080p":
			if opts != (Options{Compress: "gpu", CQ: CandidateCQ}) {
				t.Errorf("1080p options = %+v", opts)
			}
		}
	}
}
