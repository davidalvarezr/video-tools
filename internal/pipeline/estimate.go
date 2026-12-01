package pipeline

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

// CandidateCQ is the NVENC constant quality proposed to compress videos: it
// stays very sharp on a large TV.
const CandidateCQ = 20

// efficientCodecs already compress about as well as H.265.
var efficientCodecs = []string{"hevc", "av1", "vp9"}

// Suggest proposes how to compress a video, from its probe:
//   - 4K, any codec: fit in 1920x1080 and compress to H.265 on the GPU;
//   - 1080p in an older codec: compress to H.265 on the GPU.
//
// kind is "4K" or "1080p". For any other video, ok is false and reason says
// why it is left as it is.
func Suggest(info ffmpeg.Info) (opts Options, kind string, ok bool, reason string) {
	gpu := Options{Compress: "gpu", CQ: CandidateCQ}
	switch {
	// Width or height: cinemascope 4K is 3840x1600, and 1080p 1920x800.
	case info.Width >= 3200 || info.Height >= 2000:
		gpu.Height, gpu.MaxWidth = 1080, 1920
		return gpu, "4K", true, ""
	case info.Width < 1800 && info.Height < 1000:
		return Options{}, "", false, fmt.Sprintf("below 1080p (%dx%d)", info.Width, info.Height)
	case slices.Contains(efficientCodecs, info.Codec):
		return Options{}, "", false, fmt.Sprintf("already efficient (%s)", info.Codec)
	}
	return gpu, "1080p", true, ""
}

// Estimate is the expected size of a job's output.
type Estimate struct {
	Job Job
	// Source and Output are in bytes.
	Source, Output int64
}

// Sampling: estimates encode a few short samples spread over the video, or
// the whole video when it is short.
const (
	sampleCount  = 4
	sampleLength = 5 * time.Second
	wholeBelow   = 30 * time.Second
)

// EstimateSize predicts the size of the output of opts on input, by encoding
// samples with the job's own settings and scaling their size to the whole
// video. The audio and subtitles kept, which are copied, are counted from
// their bitrate. pauser, which may be nil, can freeze the samples.
func EstimateSize(ctx context.Context, input string, opts Options, pauser *ffmpeg.Pauser) (Estimate, error) {
	job, err := Prepare(ctx, input, opts)
	if err != nil {
		return Estimate{}, err
	}
	info, err := os.Stat(input)
	if err != nil {
		return Estimate{}, err
	}

	duration := job.Source.Duration
	if duration <= 0 {
		return Estimate{}, fmt.Errorf("%s has no duration", input)
	}
	starts := []time.Duration{0}
	length := duration
	if duration >= wholeBelow {
		length = sampleLength
		starts = starts[:0]
		for i := 1; i <= sampleCount; i++ {
			starts = append(starts, duration*time.Duration(i)/(sampleCount+1))
		}
	}

	var sampled int64
	for _, start := range starts {
		n, err := ffmpeg.Count(ctx, job.SampleArgs(start, length), pauser)
		if err != nil {
			return Estimate{}, fmt.Errorf("encoding a sample of %s: %w", input, err)
		}
		sampled += n
	}

	video := float64(sampled) * duration.Seconds() / (length.Seconds() * float64(len(starts)))
	other := float64(job.AudioBitRate()+job.Source.SubtitleBitRate) / 8 * duration.Seconds()
	return Estimate{Job: job, Source: info.Size(), Output: int64(video + other)}, nil
}
