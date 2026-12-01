package pipeline

import (
	"fmt"
	"slices"
	"testing"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

func tracks(specs ...string) []ffmpeg.Audio {
	var out []ffmpeg.Audio
	for i, s := range specs {
		var t ffmpeg.Audio
		var bitRate int
		fmt.Sscanf(s, "%s %s %d %d", &t.Language, &t.Codec, &t.Channels, &bitRate)
		t.Index, t.BitRate = i, int64(bitRate)
		if t.Codec == "dtshd" {
			t.Codec, t.Profile = "dts", "DTS-HD MA"
		}
		out = append(out, t)
	}
	return out
}

func TestChooseAudio(t *testing.T) {
	tests := map[string]struct {
		tracks []ffmpeg.Audio
		want   []string
	}{
		"Split: DTS-HD MA reduced to its core, the duplicate and other languages dropped": {
			tracks(
				"eng dtshd 6 3408108", "eng dts 6 1509000", "fra dts 6 768000", "deu dts 6 768000",
				"ita dts 6 768000", "spa dts 6 768000", "rus dts 6 768000", "eng ac3 2 192000", "fra ac3 2 192000"),
			[]string{"0 eng dts 6ch (core of the DTS-HD MA)", "2 fra dts 6ch"},
		},
		"a language without DTS keeps its best track": {
			tracks("fre ac3 2 192000", "eng dts 6 768000", "fre eac3 6 384000", "fre ac3 6 448000"),
			[]string{"1 eng dts 6ch", "3 fre ac3 6ch"},
		},
		"the DTS track with the most channels": {
			tracks("eng dts 2 768000", "eng dts 6 768000"),
			[]string{"1 eng dts 6ch"},
		},
		"language tags in any form": {
			tracks("fr-FR aac 2 128000", "en dts 6 768000", "jpn aac 2 128000"),
			[]string{"0 fr-FR aac 2ch", "1 en dts 6ch"},
		},
		"no French or English: every track is kept": {
			tracks("jpn aac 2 128000", "kor ac3 6 448000"),
			nil,
		},
	}
	for name, tt := range tests {
		var got []string
		for _, k := range ChooseAudio(tt.tracks, AudioFrEnDTS) {
			got = append(got, fmt.Sprintf("%d %s", k.Index, k))
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s:\ngot  %q\nwant %q", name, got, tt.want)
		}
	}
	if kept := ChooseAudio(tracks("deu dts 6 768000"), ""); kept != nil {
		t.Errorf("without a choice, kept = %v, want every track", kept)
	}
}

func TestAudioArgs(t *testing.T) {
	source := ffmpeg.Info{Audio: tracks("eng dtshd 6 3408108", "eng dts 6 1509000", "fra dts 6 768000", "deu dts 6 768000")}
	job := Job{Source: source, Audio: ChooseAudio(source.Audio, AudioFrEnDTS)}
	want := []string{"-map", "0:a:0", "-map", "0:a:2", "-bsf:a:0", "dca_core"}
	if got := job.audioArgs(); !slices.Equal(got, want) {
		t.Errorf("audioArgs = %q, want %q", got, want)
	}
	if got := job.AudioBitRate(); got != dtsCoreBitRate+768000 {
		t.Errorf("AudioBitRate = %d, want the core's and the French track's", got)
	}

	all := Job{Source: source}
	if got := all.audioArgs(); !slices.Equal(got, []string{"-map", "0:a?"}) {
		t.Errorf("keeping every track: audioArgs = %q", got)
	}
	if got := all.AudioBitRate(); got != 3408108+1509000+768000+768000 {
		t.Errorf("keeping every track: AudioBitRate = %d", got)
	}
}

func TestPrepareRejectsUnknownAudio(t *testing.T) {
	if _, err := Prepare(t.Context(), "missing.mp4", Options{Height: 720, Audio: "all-but-german"}); err == nil {
		t.Error("an unknown audio choice was accepted")
	}
}

func TestChangesAudio(t *testing.T) {
	dts := ffmpeg.Audio{Index: 0, Codec: "dts", Profile: "DTS", Language: "eng", Channels: 6}
	hd := ffmpeg.Audio{Index: 0, Codec: "dts", Profile: "DTS-HD MA", Language: "eng", Channels: 6}
	ac3 := ffmpeg.Audio{Index: 1, Codec: "ac3", Language: "ger", Channels: 6}
	for _, test := range []struct {
		name   string
		tracks []ffmpeg.Audio
		want   bool
	}{
		{"drops a track", []ffmpeg.Audio{dts, ac3}, true},
		{"reduces DTS-HD to its core", []ffmpeg.Audio{hd}, true},
		{"keeps the only DTS track", []ffmpeg.Audio{dts}, false},
		{"no French or English audio", []ffmpeg.Audio{ac3}, false},
	} {
		if got := changesAudio(ChooseAudio(test.tracks, AudioFrEnDTS), test.tracks); got != test.want {
			t.Errorf("%s: changesAudio = %v, want %v", test.name, got, test.want)
		}
	}
}
