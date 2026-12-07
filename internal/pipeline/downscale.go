package pipeline

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/davidalvarezr/video-tools/internal/ffmpeg"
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

// checkHeight rejects heights that can't be encoded: the scale filter keeps
// the width even, and most encoders need the height even too.
func checkHeight(height int) error {
	if height <= 0 || height%2 != 0 {
		return fmt.Errorf("the height must be a positive even number, got %d", height)
	}
	return nil
}

// checkSize rejects sizes that can't be encoded: the scale filter keeps the
// other side even, and most encoders need both even. maxWidth, when set,
// fits the video in a maxWidth×height box instead.
func checkSize(opts Options) error {
	if err := checkHeight(opts.Height); err != nil {
		return err
	}
	if opts.MaxWidth < 0 || opts.MaxWidth%2 != 0 {
		return fmt.Errorf("the maximum width must be a positive even number, got %d", opts.MaxWidth)
	}
	return nil
}

// notSmaller says why the new size would not downscale the source, or
// returns "" when it does.
func notSmaller(info ffmpeg.Info, opts Options) string {
	if opts.MaxWidth > 0 {
		if info.Width <= opts.MaxWidth && info.Height <= opts.Height {
			return fmt.Sprintf("the video is %dx%d, it already fits in %dx%d", info.Width, info.Height, opts.MaxWidth, opts.Height)
		}
		return ""
	}
	if opts.Height >= info.Height {
		return fmt.Sprintf("the video is %d pixels high, not more than %d", info.Height, opts.Height)
	}
	return ""
}

// sizeTag names the new size in the output: "720" for a height, "1080p" for
// a fit in a box.
func sizeTag(opts Options) string {
	if opts.MaxWidth > 0 {
		return strconv.Itoa(opts.Height) + "p"
	}
	return strconv.Itoa(opts.Height)
}

// outputHeight is the height the video will have once scaled.
func outputHeight(info ffmpeg.Info, opts Options) int {
	if opts.MaxWidth > 0 && info.Width > 0 {
		return min(opts.Height, info.Height*opts.MaxWidth/info.Width/2*2)
	}
	return opts.Height
}

// PrepareDownscale probes input and plans a downscale to opts.Height (or to
// fit opts.MaxWidth×opts.Height), keeping the source codec and, when it can
// be detected, the source quality. opts.Suffix, which may be empty, is added
// to the output name, before the extension.
func PrepareDownscale(ctx context.Context, input string, opts Options) (Job, error) {
	if err := checkSize(opts); err != nil {
		return Job{}, err
	}

	info, err := ffmpeg.Probe(ctx, input)
	if err != nil {
		return Job{}, err
	}
	// Without a compression, a video that is not resized has nothing to do.
	if why := notSmaller(info, opts); why != "" {
		return Job{}, fmt.Errorf("%s: the new size must be smaller", why)
	}
	output, newContainer, err := newOutput(input, info, sizeTag(opts), opts.Suffix)
	if err != nil {
		return Job{}, err
	}
	height := outputHeight(info, opts)

	enc, ok := encoders[info.Codec]
	if !ok {
		return Job{}, fmt.Errorf("re-encoding %q videos is not supported yet", info.Codec)
	}

	quality, err := chooseQuality(ctx, input, info, enc, height)
	if err != nil {
		return Job{}, err
	}

	return Job{
		Input:    input,
		Output:   output,
		Height:   opts.Height,
		MaxWidth: opts.MaxWidth,
		Source:   info,
		Encoder:  enc.name,
		Quality:  quality,

		NewContainer: newContainer,
	}, nil
}
