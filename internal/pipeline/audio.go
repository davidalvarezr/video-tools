package pipeline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

// The audio choices keep, for each of their languages, the track a home
// cinema plays: its DTS track, or its best track when it has no DTS.
// AudioMain also keeps Japanese, for anime: a Japanese track is rare in other
// videos.
const (
	AudioFrEnDTS = "fr-en-dts"
	AudioMain    = "main"
)

// AudioChoices are the audio choices, other than keeping every track.
var AudioChoices = []string{AudioFrEnDTS, AudioMain}

// audioLanguages are the languages each audio choice keeps.
var audioLanguages = map[string][]string{
	AudioFrEnDTS: {"fr", "en"},
	AudioMain:    {"fr", "en", "ja"},
}

// dtsCoreBitRate is the usual bitrate of the DTS core of a DTS-HD track, to
// estimate its size: the file only tells the whole track's.
const dtsCoreBitRate = 1509000

// KeptAudio is a source audio track a job keeps.
type KeptAudio struct {
	ffmpeg.Audio
	// Core reduces a DTS-HD track to its DTS core, losslessly: the part
	// that soundbars without DTS-HD play.
	Core bool
}

func (k KeptAudio) String() string {
	s := fmt.Sprintf("%s %s %dch", languageOr(k.Language), k.Codec, k.Channels)
	if k.Core {
		s += fmt.Sprintf(" (core of the %s)", k.Profile)
	}
	return s
}

// BitRate is the track's bitrate once kept, 0 when unknown.
func (k KeptAudio) BitRate() int64 {
	if k.Core {
		return dtsCoreBitRate
	}
	return k.Audio.BitRate
}

func languageOr(lang string) string {
	if lang == "" {
		return "und"
	}
	return lang
}

// checkAudio rejects unknown audio choices.
func checkAudio(audio string) error {
	if _, ok := audioLanguages[audio]; audio != "" && !ok {
		return fmt.Errorf("unknown audio choice %q, choose %s", audio, strings.Join(AudioChoices, " or "))
	}
	return nil
}

// ChooseAudio picks the audio tracks to keep. With "" it returns nil: every
// track is kept as it is. With AudioFrEnDTS, for French and English (and
// Japanese with AudioMain), it keeps the first DTS track with the most
// channels, reduced to its core when it is DTS-HD; a language without DTS
// keeps its track with the most channels, then the highest bitrate. A video
// with none of the languages keeps every track, so it is never silent. The
// tracks keep the source's order.
func ChooseAudio(tracks []ffmpeg.Audio, audio string) []KeptAudio {
	languages, ok := audioLanguages[audio]
	if !ok {
		return nil
	}
	var kept []KeptAudio
	for _, lang := range languages {
		var dts, other *ffmpeg.Audio
		for i, t := range tracks {
			if language(t.Language) != lang {
				continue
			}
			if t.Codec == "dts" {
				if dts == nil || t.Channels > dts.Channels {
					dts = &tracks[i]
				}
			} else if other == nil || t.Channels > other.Channels ||
				t.Channels == other.Channels && t.BitRate > other.BitRate {
				other = &tracks[i]
			}
		}
		switch {
		case dts != nil:
			kept = append(kept, KeptAudio{Audio: *dts, Core: strings.HasPrefix(dts.Profile, "DTS-HD")})
		case other != nil:
			kept = append(kept, KeptAudio{Audio: *other})
		}
	}
	if len(kept) == 0 {
		return nil
	}
	slices.SortFunc(kept, func(a, b KeptAudio) int { return a.Index - b.Index })
	return kept
}

// ErrNoAudioToRemove is returned when an audio-only job would keep every
// audio track as it is.
var ErrNoAudioToRemove = errors.New("no audio track to remove")

// PrepareAudio probes input and plans a job that copies the video as it is,
// and only drops the audio tracks opts.Audio does not keep. It is refused when
// it would keep them all. The output is named <name>_audio<suffix>.<ext>.
func PrepareAudio(ctx context.Context, input string, opts Options) (Job, error) {
	info, err := ffmpeg.Probe(ctx, input)
	if err != nil {
		return Job{}, err
	}
	return AudioJob(input, info, opts)
}

// AudioJob is PrepareAudio for a video already probed as info.
func AudioJob(input string, info ffmpeg.Info, opts Options) (Job, error) {
	if err := checkAudio(opts.Audio); err != nil {
		return Job{}, err
	}
	kept := ChooseAudio(info.Audio, opts.Audio)
	if !changesAudio(kept, info.Audio) {
		return Job{}, fmt.Errorf("%s: %w", input, ErrNoAudioToRemove)
	}
	output, newContainer, err := newOutput(input, info, "audio", opts.Suffix)
	if err != nil {
		return Job{}, err
	}
	return Job{Input: input, Output: output, Source: info, Encoder: "copy", Audio: kept, NewContainer: newContainer}, nil
}

// changesAudio reports whether keeping kept out of tracks drops a track or
// reduces one to its core.
func changesAudio(kept []KeptAudio, tracks []ffmpeg.Audio) bool {
	if kept == nil {
		return false
	}
	return len(kept) < len(tracks) || slices.ContainsFunc(kept, func(k KeptAudio) bool { return k.Core })
}

// language names a track's language tag by its two-letter code: "fre",
// "fra" and "fr-FR" are all "fr".
func language(tag string) string {
	tag = strings.ToLower(tag)
	switch {
	case tag == "fre" || tag == "fra" || tag == "fr" || strings.HasPrefix(tag, "fr-"):
		return "fr"
	case tag == "eng" || tag == "en" || strings.HasPrefix(tag, "en-"):
		return "en"
	case tag == "jpn" || tag == "ja" || strings.HasPrefix(tag, "ja-"):
		return "ja"
	}
	return tag
}

// audioArgs map the audio tracks the job keeps, and reduce the DTS-HD ones
// to their core. They are copied either way.
func (j Job) audioArgs() []string {
	if j.Audio == nil {
		return []string{"-map", "0:a?"}
	}
	var maps, filters []string
	for i, k := range j.Audio {
		maps = append(maps, "-map", "0:a:"+strconv.Itoa(k.Index))
		if k.Core {
			filters = append(filters, "-bsf:a:"+strconv.Itoa(i), "dca_core")
		}
	}
	return append(maps, filters...)
}

// AudioBitRate is the bitrate of the audio the job keeps, counting unknown
// tracks as 0.
func (j Job) AudioBitRate() int64 {
	var total int64
	if j.Audio == nil {
		for _, t := range j.Source.Audio {
			total += t.BitRate
		}
		return total
	}
	for _, k := range j.Audio {
		total += k.BitRate()
	}
	return total
}

// AudioSaving is about how many bytes the job saves on the audio, by dropping
// tracks and reducing DTS-HD ones to their core; 0 when it saves nothing, or
// the bitrates are unknown.
func (j Job) AudioSaving() int64 {
	var all int64
	for _, t := range j.Source.Audio {
		all += t.BitRate
	}
	return max(0, int64(float64(all-j.AudioBitRate())/8*j.Source.Duration.Seconds()))
}

// AudioSummary says which audio tracks the job keeps, or "" when it keeps
// them all.
func (j Job) AudioSummary() string {
	if j.Audio == nil {
		return ""
	}
	names := make([]string, len(j.Audio))
	for i, k := range j.Audio {
		names[i] = k.String()
	}
	return fmt.Sprintf("audio: keeps %s; drops %d of %d tracks",
		strings.Join(names, ", "), len(j.Source.Audio)-len(j.Audio), len(j.Source.Audio))
}
