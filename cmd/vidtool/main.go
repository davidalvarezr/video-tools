// Command vidtool downscales videos with ffmpeg.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"video-tools/internal/pipeline"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "vidtool:", err)
		os.Exit(1)
	}
}

func run() error {
	height := flag.Int("height", 0, "new height in pixels, e.g. 720 (the width keeps the aspect ratio)")
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintln(out, "Usage: vidtool --height <pixels> <video>")
		flag.PrintDefaults()
		fmt.Fprintln(out, "\nEnvironment:")
		fmt.Fprintln(out, "  VIDTOOL_SUFFIX\tadded to the output name, before the extension (e.g. _gen)")
	}
	flag.Parse()

	if flag.NArg() != 1 || *height == 0 {
		flag.Usage()
		return errors.New("a video and --height are required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	job, err := pipeline.PrepareDownscale(ctx, flag.Arg(0), *height, os.Getenv("VIDTOOL_SUFFIX"))
	if err != nil {
		return err
	}

	fmt.Printf("%s: %dp -> %dp\n", job.Input, job.Source.Height, job.Height)
	fmt.Printf("codec: %s (source), %s\n", job.Source.Codec, job.Quality)

	err = job.Run(ctx, func(pct int) {
		fmt.Printf("\rprogress: %3d%%", pct)
	})
	fmt.Println()
	if err != nil {
		return err
	}

	fmt.Println("done:", job.Output)
	return nil
}
