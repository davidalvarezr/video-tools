// Package pipeline turns a user request into an ffmpeg job and runs it.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
)

// Quality is the quality setting a job encodes with.
type Quality struct {
	// Flag is the ffmpeg option: "crf", "cq" (NVENC constant quality),
	// "b:v" (bitrate) or "q:v" (qscale). Empty keeps ffmpeg's defaults.
	Flag  string
	Value float64
	// Origin says where Value comes from, for the user.
	Origin string
}

func (q Quality) String() string {
	switch q.Flag {
	case "":
		return "quality: ffmpeg default"
	case "b:v":
		return fmt.Sprintf("bitrate %.0f kb/s (%s)", q.Value/1000, q.Origin)
	case "q:v":
		return fmt.Sprintf("q %g (%s)", q.Value, q.Origin)
	default:
		return fmt.Sprintf("%s %g (%s)", q.Flag, q.Value, q.Origin)
	}
}

func (q Quality) args() []string {
	value := strconv.FormatFloat(q.Value, 'f', -1, 64)
	switch q.Flag {
	case "":
		return nil
	case "cq":
		// -cq only applies in VBR mode, and -b:v 0 lifts ffmpeg's default
		// 2 Mb/s target so the quality alone decides the size.
		return []string{"-rc", "vbr", "-cq", value, "-b:v", "0"}
	default:
		return []string{"-" + q.Flag, value}
	}
}

// Job is an encode ready to run.
type Job struct {
	Input  string
	Output string
	// Height is the new height, or 0 to keep the source's. With MaxWidth,
	// the video fits in a MaxWidth×Height box instead.
	Height   int
	MaxWidth int
	Source   ffmpeg.Info
	Encoder  string
	Quality  Quality
	// Audio are the audio tracks kept; nil keeps them all.
	Audio []KeptAudio
	// NotResized, when set, says why the job skips the resize the user
	// asked for: the video was not bigger than the chosen size.
	NotResized string
	// NewContainer, when set, says why the output does not keep the
	// source's extension.
	NewContainer string
	// Pauser, which may be nil, can freeze the encode while it runs.
	Pauser *ffmpeg.Pauser
}

// Options is what the user asked for, from the CLI flags or the web app.
type Options struct {
	// Height downscales to this height; 0 keeps the resolution.
	Height int
	// MaxWidth, with Height, fits the video in a MaxWidth×Height box,
	// keeping its shape: 3840x1600 fits in 1920x1080 as 1920x800. 0 only
	// sets the height.
	MaxWidth int
	// Compress is the device to compress to H.265 on: "gpu", or "" to keep
	// the source codec.
	Compress string
	// CQ is the NVENC constant quality; 0 keeps ffmpeg's defaults.
	CQ int
	// Suffix, which may be empty, is added to the output name.
	Suffix string
	// Audio chooses the audio tracks to keep: "" keeps them all, and
	// one of AudioChoices only some of them (see ChooseAudio).
	Audio string
}

// Prepare checks opts and plans the job that performs them on input.
func Prepare(ctx context.Context, input string, opts Options) (Job, error) {
	switch {
	case opts.Height == 0 && opts.Compress == "" && opts.Audio == "":
		return Job{}, errors.New("choose a height, a compression, an audio choice, or several")
	case opts.Compress != "" && opts.Compress != "gpu":
		return Job{}, fmt.Errorf("unknown compression %q, only gpu is supported for now", opts.Compress)
	case opts.CQ != 0 && opts.Compress == "":
		return Job{}, errors.New("--cq only applies with --compress gpu")
	case opts.MaxWidth != 0 && opts.Height == 0:
		return Job{}, errors.New("a maximum width needs a height")
	}
	if err := checkAudio(opts.Audio); err != nil {
		return Job{}, err
	}
	prepare := PrepareDownscale
	switch {
	case opts.Compress == "gpu":
		prepare = PrepareCompressGPU
	case opts.Height == 0:
		prepare = PrepareAudio
	}
	job, err := prepare(ctx, input, opts)
	if err != nil {
		return Job{}, err
	}
	job.Audio = ChooseAudio(job.Source.Audio, opts.Audio)
	return job, nil
}

// Compresses reports whether the job compresses to H.265 rather than
// keeping the source codec.
func (j Job) Compresses() bool {
	return j.Encoder == "hevc_nvenc"
}

// CopiesVideo reports whether the job copies the video as it is, only
// changing the audio tracks.
func (j Job) CopiesVideo() bool {
	return j.Encoder == "copy"
}

// ErrOutputExists is returned when the output of a job is already there.
var ErrOutputExists = errors.New("already exists")

// newOutput names the output after the input, with the extension that can
// hold info's tracks, refusing to overwrite an existing file. why, when set,
// says why the extension is not the input's.
func newOutput(input string, info ffmpeg.Info, tag, suffix string) (output, why string, err error) {
	ext, why := outputExt(input, info.Subtitles)
	output = OutputPath(input, tag, suffix)
	output = strings.TrimSuffix(output, filepath.Ext(output)) + ext
	// Checked here because ffmpeg -n exits successfully without writing.
	if _, err := os.Stat(output); err == nil {
		return "", "", fmt.Errorf("%s %w", output, ErrOutputExists)
	}
	return output, why, nil
}

// OutputPath names the result after the input:
// video.mp4, "720", "_gen" -> video_720_gen.mp4.
func OutputPath(input, tag, suffix string) string {
	ext := filepath.Ext(input)
	return strings.TrimSuffix(input, ext) + "_" + tag + suffix + ext
}

// Args are the ffmpeg arguments that perform the job.
func (j Job) Args() []string {
	args := []string{
		"-n", // never overwrite an existing file
		"-i", j.Input,
		"-map", "0:v:0",
	}
	args = append(args, j.audioArgs()...)
	args = append(args, "-map", "0:s?")
	args = append(args, j.videoArgs()...)
	// The output's container can hold the source's subtitles as they are:
	// it is Matroska when the source's could not (see outputExt).
	args = append(args, "-c:a", "copy", "-c:s", "copy")

	if j.Encoder == "libx265" || j.Encoder == "hevc_nvenc" {
		if ext := strings.ToLower(filepath.Ext(j.Output)); ext == ".mp4" || ext == ".mov" {
			// Apple players only accept HEVC in MP4/MOV with the hvc1 tag.
			args = append(args, "-tag:v", "hvc1")
		}
	}
	return append(args, j.Output)
}

// rawFormats are the muxers that write an encoder's bare bitstream, used to
// measure samples.
var rawFormats = map[string]string{
	"libx264":    "h264",
	"libx265":    "hevc",
	"hevc_nvenc": "hevc",
	"mpeg4":      "m4v",
}

// SampleArgs encode length of the video from start the way the job would,
// video only, to stdout: what the samples of an estimate measure.
func (j Job) SampleArgs(start, length time.Duration) []string {
	args := []string{
		"-ss", seconds(start), "-t", seconds(length), "-i", j.Input,
		"-map", "0:v:0",
	}
	args = append(args, j.videoArgs()...)
	return append(args, "-f", rawFormats[j.Encoder], "pipe:1")
}

func seconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}

// videoArgs are the scale filter, encoder and quality of the video stream.
func (j Job) videoArgs() []string {
	var args []string
	if j.Height > 0 {
		filter := fmt.Sprintf("scale=-2:%d", j.Height)
		if j.MaxWidth > 0 {
			filter = fmt.Sprintf("scale=w=%d:h=%d:force_original_aspect_ratio=decrease:force_divisible_by=2", j.MaxWidth, j.Height)
		}
		args = append(args, "-vf", filter)
	}
	args = append(args, "-c:v", j.Encoder)
	args = append(args, j.Quality.args()...)
	args = append(args, j.hdrArgs()...)

	if j.Encoder == "libx265" {
		// Keep the encoder's own logs quiet; errors still reach ffmpeg's stderr.
		args = append(args, "-x265-params", "log-level=error")
	}
	return args
}

// hdrArgs keep an HDR source HDR: 10 bits, and the source's color tags, which
// are what makes a TV switch to HDR. libx265 does both by itself; NVENC
// would fall back to 8 bits.
func (j Job) hdrArgs() []string {
	if j.Encoder != "hevc_nvenc" || !j.Source.HDR() {
		return nil
	}
	args := []string{"-profile:v", "main10", "-pix_fmt", "p010le"}
	for _, color := range [][2]string{
		{"-color_primaries", j.Source.ColorPrimaries},
		{"-color_trc", j.Source.ColorTransfer},
		{"-colorspace", j.Source.ColorSpace},
	} {
		if color[1] != "" {
			args = append(args, color[0], color[1])
		}
	}
	return args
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
	}, j.Pauser)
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
