// Package pipeline turns a user request into an ffmpeg job and runs it.
package pipeline

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"video-tools/internal/ffmpeg"
)

// encoder is how a source codec is re-encoded when the user keeps it.
type encoder struct {
	name string
	// defaultCRF is used when the source's CRF cannot be detected; 0 means
	// the encoder has no CRF mode.
	defaultCRF float64
}

var encoders = map[string]encoder{
	"h264":  {name: "libx264", defaultCRF: 23},
	"hevc":  {name: "libx265", defaultCRF: 24},
	"mpeg4": {name: "mpeg4"},
}

// fallbackQScale is used by encoders without CRF when the source bitrate is
// unknown (1 is best, 31 worst).
const fallbackQScale = 4

// Quality is the quality setting a job encodes with.
type Quality struct {
	// Flag is the ffmpeg option: "crf", "b:v" (bitrate) or "q:v" (qscale).
	Flag  string
	Value float64
	// Origin says where Value comes from, for the user.
	Origin string
}

func (q Quality) String() string {
	switch q.Flag {
	case "b:v":
		return fmt.Sprintf("bitrate %.0f kb/s (%s)", q.Value/1000, q.Origin)
	case "q:v":
		return fmt.Sprintf("q %g (%s)", q.Value, q.Origin)
	default:
		return fmt.Sprintf("%s %g (%s)", q.Flag, q.Value, q.Origin)
	}
}

// chooseQuality keeps the source CRF when the encoder recorded it, and
// otherwise falls back, in order, to the encoder's default CRF, the source
// bitrate scaled to the new size, and a fixed qscale.
func chooseQuality(ctx context.Context, input string, info ffmpeg.Info, enc encoder, height int) (Quality, error) {
	if enc.defaultCRF > 0 {
		crf, found, err := ffmpeg.DetectCRF(ctx, input, info.Codec)
		if err != nil {
			return Quality{}, err
		}
		if found {
			return Quality{Flag: "crf", Value: crf, Origin: "detected"}, nil
		}
		return Quality{Flag: "crf", Value: enc.defaultCRF, Origin: "default"}, nil
	}

	if info.BitRate > 0 {
		// Same bits per pixel: the width shrinks with the height.
		ratio := float64(height) / float64(info.Height)
		bitRate := math.Round(float64(info.BitRate) * ratio * ratio)
		return Quality{Flag: "b:v", Value: bitRate, Origin: "scaled from the source"}, nil
	}
	return Quality{Flag: "q:v", Value: fallbackQScale, Origin: "default"}, nil
}

// Job is a downscale ready to run.
type Job struct {
	Input   string
	Output  string
	Height  int
	Source  ffmpeg.Info
	Encoder string
	Quality Quality
}

// PrepareDownscale probes input and plans a downscale to height, keeping the
// source codec and, when it can be detected, the source quality. suffix, which
// may be empty, is added to the output name, before the extension.
func PrepareDownscale(ctx context.Context, input string, height int, suffix string) (Job, error) {
	if height <= 0 || height%2 != 0 {
		return Job{}, fmt.Errorf("the height must be a positive even number, got %d", height)
	}

	info, err := ffmpeg.Probe(ctx, input)
	if err != nil {
		return Job{}, err
	}
	if height >= info.Height {
		return Job{}, fmt.Errorf("the video is %d pixels high, the new height must be smaller (got %d)", info.Height, height)
	}

	enc, ok := encoders[info.Codec]
	if !ok {
		return Job{}, fmt.Errorf("re-encoding %q videos is not supported yet", info.Codec)
	}

	output := OutputPath(input, height, suffix)
	// Checked here because ffmpeg -n exits successfully without writing.
	if _, err := os.Stat(output); err == nil {
		return Job{}, fmt.Errorf("%s already exists", output)
	}

	quality, err := chooseQuality(ctx, input, info, enc, height)
	if err != nil {
		return Job{}, err
	}

	return Job{
		Input:   input,
		Output:  output,
		Height:  height,
		Source:  info,
		Encoder: enc.name,
		Quality: quality,
	}, nil
}

// OutputPath names the result after the input:
// video.mp4, 720, "_gen" -> video_720_gen.mp4.
func OutputPath(input string, height int, suffix string) string {
	ext := filepath.Ext(input)
	return strings.TrimSuffix(input, ext) + "_" + strconv.Itoa(height) + suffix + ext
}

// Args are the ffmpeg arguments that perform the job.
func (j Job) Args() []string {
	args := []string{
		"-n", // never overwrite an existing file
		"-i", j.Input,
		"-map", "0:v:0", "-map", "0:a?",
		"-vf", fmt.Sprintf("scale=-2:%d", j.Height),
		"-c:v", j.Encoder,
		"-" + j.Quality.Flag, strconv.FormatFloat(j.Quality.Value, 'f', -1, 64),
		"-c:a", "copy",
	}
	if j.Encoder == "libx265" {
		// Keep the encoder's own logs quiet; errors still reach ffmpeg's stderr.
		args = append(args, "-x265-params", "log-level=error")
		if ext := strings.ToLower(filepath.Ext(j.Output)); ext == ".mp4" || ext == ".mov" {
			// Apple players only accept HEVC in MP4/MOV with the hvc1 tag.
			args = append(args, "-tag:v", "hvc1")
		}
	}
	return append(args, j.Output)
}

// Run performs the job, calling onPercent each time the progress changes.
// It always reports 0 first and 100 once the output is complete.
func (j Job) Run(ctx context.Context, onPercent func(int)) error {
	last := 0
	onPercent(last)

	err := ffmpeg.Run(ctx, j.Args(), func(done time.Duration) {
		pct := Percent(done, j.Source.Duration)
		if pct > last {
			last = pct
			onPercent(pct)
		}
	})
	if err != nil {
		return err
	}

	onPercent(100)
	return nil
}

// Percent is how far done is through total, capped at 99 so that 100 is only
// reported once ffmpeg has actually finished.
func Percent(done, total time.Duration) int {
	if total <= 0 {
		return 0
	}
	return min(int(done*100/total), 99)
}
