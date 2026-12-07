// Command vidtool downscales and compresses videos with ffmpeg.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/davidalvarezr/video-tools/internal/pipeline"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "vidtool:", err)
		os.Exit(1)
	}
}

func run() error {
	height := flag.Int("height", 0, "downscale to this height in pixels, e.g. 720 (the width keeps the aspect ratio)")
	compress := flag.String("compress", "", "compress to H.265 on this device: gpu")
	cq := flag.Int("cq", 0, fmt.Sprintf("with --compress gpu: constant quality, 1-%d, lower is better and bigger (default: ffmpeg's settings)", pipeline.MaxCQ))
	audio := flag.String("audio", "", "keep only some audio tracks: "+pipeline.AudioFrEnDTS+
		" keeps the French and English DTS tracks (or each language's best track without DTS), "+
		pipeline.AudioMain+" also keeps Japanese when there is one, for anime")
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintln(out, "Usage:")
		fmt.Fprintln(out, "  vidtool --height <pixels> <video>")
		fmt.Fprintln(out, "  vidtool --compress gpu [--cq <1-51>] [--height <pixels>] <video>")
		fmt.Fprintln(out, "  vidtool --audio "+pipeline.AudioFrEnDTS+"|"+pipeline.AudioMain+" <video>  (copies the video, only drops audio tracks)")
		fmt.Fprintln(out, "  add --audio to the others to drop the other audio tracks too")
		flag.PrintDefaults()
		fmt.Fprintln(out, "\nEnvironment:")
		fmt.Fprintln(out, "  VIDTOOL_SUFFIX\tadded to the output name, before the extension (e.g. _gen)")
	}
	flag.Parse()

	if flag.NArg() != 1 || (*height == 0 && *compress == "" && *audio == "") {
		flag.Usage()
		return errors.New("a video and --height, --compress or --audio are required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	job, err := pipeline.Prepare(ctx, flag.Arg(0), pipeline.Options{
		Height:   *height,
		Compress: *compress,
		CQ:       *cq,
		Suffix:   os.Getenv("VIDTOOL_SUFFIX"),
		Audio:    *audio,
	})
	if err != nil {
		return err
	}
	if s := job.AudioSummary(); s != "" {
		fmt.Println(s)
	}
	if job.NewContainer != "" {
		fmt.Println(job.NewContainer)
	}
	if job.Compresses() {
		fmt.Printf("%s: %s -> hevc on the GPU (%s)\n", job.Input, job.Source.Codec, job.Encoder)
		if job.NotResized != "" {
			fmt.Println(job.NotResized)
		} else if job.Height != 0 {
			fmt.Printf("resolution: %dp -> %dp\n", job.Source.Height, job.Height)
		}
		fmt.Println(job.Quality)
	} else if job.CopiesVideo() {
		fmt.Printf("%s: video copied as it is, about %s less audio\n", job.Input, megabytes(job.AudioSaving()))
	} else {
		fmt.Printf("%s: %dp -> %dp\n", job.Input, job.Source.Height, job.Height)
		fmt.Printf("codec: %s (source), %s\n", job.Source.Codec, job.Quality)
	}

	err = job.Run(ctx, func(pct int) {
		fmt.Printf("\rprogress: %3d%%", pct)
	})
	fmt.Println()
	if err != nil {
		return err
	}

	fmt.Println("done:", job.Output)

	if job.Compresses() {
		src, out, err := job.Growth()
		if err != nil {
			return err
		}
		if out > src {
			fmt.Fprintf(os.Stderr, "warning: the output (%s) is bigger than the source (%s); "+
				"the source is probably already well compressed. For a smaller file, try a higher --cq, e.g. --cq %d\n",
				megabytes(out), megabytes(src), job.SmallerCQ())
		}
	}
	return nil
}

func megabytes(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}
