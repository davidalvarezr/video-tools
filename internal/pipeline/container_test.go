package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

func subs(codecs ...string) []ffmpeg.Subtitle {
	var s []ffmpeg.Subtitle
	for i, c := range codecs {
		s = append(s, ffmpeg.Subtitle{Index: i, Codec: c})
	}
	return s
}

func TestOutputExt(t *testing.T) {
	tests := []struct {
		input     string
		subtitles []ffmpeg.Subtitle
		want      string
	}{
		{"show.mp4", nil, ".mp4"},
		{"show.mp4", subs("mov_text"), ".mp4"},
		{"show.mp4", subs("dvd_subtitle", "mov_text"), ".mp4"},
		{"show.MP4", subs("mov_text"), ".MP4"},
		// Blu-ray subtitles, which ffmpeg reads in MP4 but can't write there.
		{"show.mp4", subs("hdmv_pgs_subtitle", "hdmv_pgs_subtitle", "hdmv_pgs_subtitle"), ".mkv"},
		{"show.mp4", subs("mov_text", "hdmv_pgs_subtitle"), ".mkv"},
		{"show.m4v", subs("dvd_subtitle"), ".mkv"},
		{"show.mov", subs("subrip"), ".mkv"},
		// Matroska and the others take their subtitles as they are.
		{"show.mkv", subs("hdmv_pgs_subtitle"), ".mkv"},
		{"show.webm", subs("webvtt"), ".webm"},
		{"show.avi", subs("xsub"), ".avi"},
	}
	for _, tt := range tests {
		got, why := outputExt(tt.input, tt.subtitles)
		if got != tt.want {
			t.Errorf("outputExt(%q, %v) = %q, want %q", tt.input, tt.subtitles, got, tt.want)
		}
		changed := !strings.EqualFold(got, filepath.Ext(tt.input))
		if changed != (why != "") {
			t.Errorf("outputExt(%q, %v): why = %q, want it set only when the extension changes", tt.input, tt.subtitles, why)
		}
	}

	_, why := outputExt("show.mp4", subs("hdmv_pgs_subtitle", "hdmv_pgs_subtitle"))
	if want := "written as .mkv: its hdmv_pgs_subtitle subtitles can't be written in .mp4, MKV keeps them"; why != want {
		t.Errorf("why = %q, want %q", why, want)
	}
}

func TestNewOutputChangesTheExtension(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "show.mp4")
	pgs := ffmpeg.Info{Subtitles: subs("hdmv_pgs_subtitle")}

	output, why, err := newOutput(input, pgs, "1080_h265", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "show_1080_h265.mkv"); output != want || why == "" {
		t.Errorf("newOutput = %q, %q; want %q and a reason", output, why, want)
	}

	output, why, err = newOutput(input, ffmpeg.Info{Subtitles: subs("mov_text")}, "1080_h265", "_gen")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "show_1080_h265_gen.mp4"); output != want || why != "" {
		t.Errorf("newOutput = %q, %q; want %q and no reason", output, why, want)
	}

	// The MKV name is checked too, never the MP4 one.
	writeFile(t, filepath.Join(dir, "show_1080_h265.mkv"), "earlier")
	if _, _, err := newOutput(input, pgs, "1080_h265", ""); !errors.Is(err, ErrOutputExists) {
		t.Errorf("newOutput over an existing MKV: err = %v, want ErrOutputExists", err)
	}
}

func TestReplaceSourceWithANewExtension(t *testing.T) {
	dir := t.TempDir()
	job := Job{Input: filepath.Join(dir, "show.mp4"), Output: filepath.Join(dir, "show_1080_h265.mkv")}
	writeFile(t, job.Input, "original")
	writeFile(t, job.Output, "new")

	if got, want := job.ReplacedPath(), filepath.Join(dir, "show.mkv"); got != want {
		t.Fatalf("ReplacedPath = %q, want %q", got, want)
	}
	replaced, err := job.ReplaceSource()
	if err != nil || !replaced {
		t.Fatalf("ReplaceSource = %v, %v; want true, nil", replaced, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "show.mkv")); string(got) != "new" {
		t.Errorf("show.mkv holds %q, want the new video", got)
	}
	for _, gone := range []string{job.Input, job.Output} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there", filepath.Base(gone))
		}
	}
}

func TestReplaceSourceKeepsAnExistingVideo(t *testing.T) {
	dir := t.TempDir()
	job := Job{Input: filepath.Join(dir, "show.mp4"), Output: filepath.Join(dir, "show_1080_h265.mkv")}
	writeFile(t, job.Input, "original")
	writeFile(t, job.Output, "new")
	other := filepath.Join(dir, "show.mkv")
	writeFile(t, other, "another video")

	replaced, err := job.ReplaceSource()
	if err == nil || replaced {
		t.Fatalf("ReplaceSource = %v, %v; want an error", replaced, err)
	}
	for path, want := range map[string]string{job.Input: "original", job.Output: "new", other: "another video"} {
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%s holds %q, want %q", filepath.Base(path), got, want)
		}
	}
}

func TestReplaceSourceKeepsTheSourceWhenTheMKVIsBigger(t *testing.T) {
	dir := t.TempDir()
	job := Job{Input: filepath.Join(dir, "show.mp4"), Output: filepath.Join(dir, "show_1080_h265.mkv")}
	writeFile(t, job.Input, "small")
	writeFile(t, job.Output, "much bigger")

	replaced, err := job.ReplaceSource()
	if err != nil || replaced {
		t.Fatalf("ReplaceSource = %v, %v; want false, nil", replaced, err)
	}
	if got, _ := os.ReadFile(job.Input); string(got) != "small" {
		t.Errorf("the source holds %q, want it untouched", got)
	}
	for _, gone := range []string{job.Output, filepath.Join(dir, "show.mkv")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is there, want it removed or never made", filepath.Base(gone))
		}
	}
}
