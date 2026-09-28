// Package ffmpeg wraps the ffmpeg and ffprobe command-line tools.
package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Info describes the first video stream of a file.
type Info struct {
	Codec    string
	Width    int
	Height   int
	Duration time.Duration
	// BitRate is in bits per second, 0 when the container does not tell.
	BitRate int64
}

// Probe reads the codec, size and duration of path with ffprobe.
func Probe(ctx context.Context, path string) (Info, error) {
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name,width,height,bit_rate:format=duration,bit_rate",
		"-of", "json", path).Output()
	if err != nil {
		return Info{}, fmt.Errorf("ffprobe %s: %w", path, commandError(err))
	}

	var probe struct {
		Streams []struct {
			CodecName string `json:"codec_name"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
			BitRate   string `json:"bit_rate"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
			BitRate  string `json:"bit_rate"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return Info{}, fmt.Errorf("decoding ffprobe output: %w", err)
	}
	if len(probe.Streams) == 0 {
		return Info{}, fmt.Errorf("%s has no video stream", path)
	}

	seconds, err := strconv.ParseFloat(probe.Format.Duration, 64)
	if err != nil {
		return Info{}, fmt.Errorf("reading the duration of %s: %w", path, err)
	}

	s := probe.Streams[0]
	// Some containers (MKV, WebM) only give the bitrate of the whole file.
	bitRate, err := strconv.ParseInt(s.BitRate, 10, 64)
	if err != nil {
		bitRate, _ = strconv.ParseInt(probe.Format.BitRate, 10, 64)
	}
	return Info{
		Codec:    s.CodecName,
		Width:    s.Width,
		Height:   s.Height,
		Duration: time.Duration(seconds * float64(time.Second)),
		BitRate:  bitRate,
	}, nil
}

var crfPattern = regexp.MustCompile(`crf=(\d+(?:\.\d+)?)`)

// rawFormats maps a codec to the raw bitstream muxer that keeps its headers,
// where x264 and x265 write their encoder settings.
var rawFormats = map[string]string{
	"h264": "h264",
	"hevc": "hevc",
}

// DetectCRF returns the CRF the source was encoded with, when the encoder
// recorded it (x264 and x265 do). Only the first frame is read.
func DetectCRF(ctx context.Context, path, codec string) (crf float64, found bool, err error) {
	format, ok := rawFormats[codec]
	if !ok {
		return 0, false, nil
	}

	out, err := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-i", path,
		"-map", "0:v:0", "-c", "copy", "-frames:v", "1", "-f", format, "-").Output()
	if err != nil {
		return 0, false, fmt.Errorf("reading the first frame of %s: %w", path, commandError(err))
	}

	m := crfPattern.FindSubmatch(out)
	if m == nil {
		return 0, false, nil
	}
	crf, err = strconv.ParseFloat(string(m[1]), 64)
	if err != nil {
		return 0, false, err
	}
	return crf, true, nil
}

// Run executes ffmpeg with args and calls onProgress with the position
// reached in the output, each time ffmpeg reports it.
func Run(ctx context.Context, args []string, onProgress func(time.Duration)) error {
	full := append([]string{"-nostdin", "-hide_banner", "-v", "error", "-nostats", "-progress", "pipe:1", "-stats_period", "0.25"}, args...)
	cmd := exec.CommandContext(ctx, "ffmpeg", full...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting ffmpeg: %w", err)
	}

	readProgress(stdout, onProgress)

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// readProgress parses the key=value lines ffmpeg writes with -progress.
func readProgress(r io.Reader, onProgress func(time.Duration)) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), "=")
		if !ok || key != "out_time_us" {
			continue
		}
		// ffmpeg reports N/A before the first frame is written.
		us, err := strconv.ParseInt(value, 10, 64)
		if err != nil || us < 0 {
			continue
		}
		onProgress(time.Duration(us) * time.Microsecond)
	}
}

// commandError adds the command's stderr to the error, when there is one.
func commandError(err error) error {
	if exitErr, ok := err.(*exec.ExitError); ok && len(exitErr.Stderr) > 0 {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
	}
	return err
}
