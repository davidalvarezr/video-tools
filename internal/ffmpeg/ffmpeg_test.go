package ffmpeg

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// TestPauserFreezesTheEncode encodes a long synthetic video and checks that
// it makes no progress while paused, then goes on once resumed.
func TestPauserFreezesTheEncode(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ffmpeg for a few seconds")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var position atomic.Int64
	pauser := &Pauser{}
	done := make(chan error, 1)
	go func() {
		// Slow enough to still run when it is paused: an hour of video at
		// real-time speed (-re).
		done <- Run(ctx, []string{"-re", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25:duration=3600", "-f", "null", "-"},
			func(d time.Duration) { position.Store(int64(d)) }, pauser)
	}()

	waitFor(t, "the encode to start", func() bool { return position.Load() > 0 })
	pauser.Pause()
	time.Sleep(300 * time.Millisecond) // let the last report arrive
	frozen := position.Load()
	time.Sleep(time.Second)
	if got := position.Load(); got != frozen {
		t.Fatalf("the encode went on while paused: %v -> %v", time.Duration(frozen), time.Duration(got))
	}

	pauser.Resume()
	waitFor(t, "the encode to go on", func() bool { return position.Load() > frozen })

	// Cancelling kills it, even frozen.
	pauser.Pause()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a cancelled encode returned no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a cancelled, paused encode is still running")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestParseProbe(t *testing.T) {
	// An HDR10 Matroska file as mkvmerge writes it: no stream bitrates, but
	// BPS tags.
	out := []byte(`{"streams": [
		{"codec_type": "video", "codec_name": "hevc", "width": 3840, "height": 1600, "pix_fmt": "yuv420p10le",
		 "color_transfer": "smpte2084", "color_primaries": "bt2020", "color_space": "bt2020nc", "tags": {"BPS": "41000000"}},
		{"codec_type": "audio", "codec_name": "dts", "profile": "DTS-HD MA", "channels": 6,
		 "tags": {"BPS-eng": "3400000", "language": "eng"}},
		{"codec_type": "audio", "codec_name": "aac", "channels": 2, "bit_rate": "128000", "tags": {"language": "fre"}},
		{"codec_type": "subtitle", "codec_name": "subrip", "tags": {"BPS": "100", "language": "fre"}},
		{"codec_type": "subtitle", "codec_name": "hdmv_pgs_subtitle", "tags": {"BPS": "30000", "language": "eng"}},
		{"codec_type": "attachment", "codec_name": "ttf"}
	], "format": {"duration": "7200.5", "bit_rate": "42000000"}}`)
	info, err := parseProbe(out, "film.mkv")
	if err != nil {
		t.Fatal(err)
	}
	want := Info{
		Codec: "hevc", Width: 3840, Height: 1600, Duration: 7200500 * time.Millisecond, BitRate: 41000000,
		PixFmt: "yuv420p10le", ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", ColorSpace: "bt2020nc",
		Audio: []Audio{
			{Index: 0, Codec: "dts", Profile: "DTS-HD MA", Language: "eng", Channels: 6, BitRate: 3400000},
			{Index: 1, Codec: "aac", Language: "fre", Channels: 2, BitRate: 128000},
		},
		Subtitles: []Subtitle{
			{Index: 0, Codec: "subrip", Language: "fre"},
			{Index: 1, Codec: "hdmv_pgs_subtitle", Language: "eng"},
		},
		SubtitleBitRate: 30100,
	}
	if !reflect.DeepEqual(info, want) {
		t.Errorf("parseProbe =\n%+v, want\n%+v", info, want)
	}
	if !info.HDR() {
		t.Error("a PQ video is not reported as HDR")
	}

	sdr, err := parseProbe([]byte(`{"streams": [{"codec_type": "video", "codec_name": "h264", "color_transfer": "unknown"}],
		"format": {"duration": "60", "bit_rate": "5000000"}}`), "clip.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if sdr.HDR() || sdr.ColorTransfer != "" || sdr.BitRate != 5000000 {
		t.Errorf("SDR clip parsed as %+v", sdr)
	}
}
