package pipeline

import (
	"context"
	"fmt"
	"os"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

// MaxCQ is the highest NVENC constant quality (the lowest quality).
const MaxCQ = 51

// PrepareCompressGPU probes input and plans an H.265 encode on the GPU
// (NVENC). opts.Height (and opts.MaxWidth) downscale the video in the same
// encode, unless the video is not bigger than that: it is then only
// compressed, and Job.NotResized says why. 0 keeps the resolution. opts.CQ is the constant quality, lower is
// better; 0 keeps ffmpeg's default settings. opts.Suffix, which may be empty,
// is added to the output name, before the extension.
func PrepareCompressGPU(ctx context.Context, input string, opts Options) (Job, error) {
	if opts.CQ < 0 || opts.CQ > MaxCQ {
		return Job{}, fmt.Errorf("--cq must be between 1 and %d, got %d", MaxCQ, opts.CQ)
	}

	if opts.Height != 0 {
		if err := checkSize(opts); err != nil {
			return Job{}, err
		}
	}

	info, err := ffmpeg.Probe(ctx, input)
	if err != nil {
		return Job{}, err
	}
	var notResized string
	if opts.Height != 0 {
		if why := notSmaller(info, opts); why != "" {
			notResized = why + "; not resized"
			opts.Height, opts.MaxWidth = 0, 0
		}
	}

	tag := "h265"
	if opts.Height != 0 {
		tag = sizeTag(opts) + "_" + tag
	}
	output, err := newOutput(input, tag, opts.Suffix)
	if err != nil {
		return Job{}, err
	}

	var quality Quality
	if opts.CQ > 0 {
		quality = Quality{Flag: "cq", Value: float64(opts.CQ), Origin: "chosen"}
	}

	return Job{
		Input:    input,
		Output:   output,
		Height:   opts.Height,
		MaxWidth: opts.MaxWidth,
		Source:   info,
		Encoder:  "hevc_nvenc",
		Quality:  quality,

		NotResized: notResized,
	}, nil
}

// Growth compares the sizes of the source and the output, once the job has
// run.
func (j Job) Growth() (src, out int64, err error) {
	srcInfo, err := os.Stat(j.Input)
	if err != nil {
		return 0, 0, err
	}
	outInfo, err := os.Stat(j.Output)
	if err != nil {
		return 0, 0, err
	}
	return srcInfo.Size(), outInfo.Size(), nil
}

// ReplaceSource moves the output over the source when it is smaller, once
// the job has run. Otherwise it deletes the output and keeps the source.
func (j Job) ReplaceSource() (replaced bool, err error) {
	src, out, err := j.Growth()
	if err != nil {
		return false, err
	}
	if out >= src {
		return false, os.Remove(j.Output)
	}
	// Same folder and extension, so the rename is atomic.
	return true, os.Rename(j.Output, j.Input)
}

// SmallerCQ suggests a --cq that should give a smaller file than the job's
// quality did.
func (j Job) SmallerCQ() int {
	if j.Quality.Flag != "cq" {
		// ffmpeg's default targets a bitrate; 28 is a common starting point
		// for a noticeably smaller HEVC file.
		return 28
	}
	return min(int(j.Quality.Value)+4, MaxCQ)
}
