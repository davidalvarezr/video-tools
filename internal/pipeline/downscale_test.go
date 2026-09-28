package pipeline

import (
	"testing"
	"time"
)

func TestOutputPath(t *testing.T) {
	tests := map[string]string{
		"clip.mp4":             "clip_720_gen.mp4",
		"dir/my.video.mkv":     "dir/my.video_720_gen.mkv",
		"/abs/no-extension":    "/abs/no-extension_720_gen",
		"Sample_1080_x265.MP4": "Sample_1080_x265_720_gen.MP4",
	}
	for in, want := range tests {
		if got := OutputPath(in, 720, "_gen"); got != want {
			t.Errorf("OutputPath(%q) = %q, want %q", in, got, want)
		}
	}
	if got := OutputPath("clip.mp4", 720, ""); got != "clip_720.mp4" {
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
