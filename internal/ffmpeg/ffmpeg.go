// Package ffmpeg wraps the ffmpeg and ffprobe command-line tools.
package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
	// PixFmt and the color fields are as ffprobe names them, e.g.
	// "yuv420p10le", "smpte2084", "bt2020", "bt2020nc"; empty when unset.
	PixFmt         string
	ColorTransfer  string
	ColorPrimaries string
	ColorSpace     string
	// Audio are the audio tracks, in order.
	Audio []Audio
	// Subtitles are the subtitle tracks, in order.
	Subtitles []Subtitle
	// SubtitleBitRate is the bitrate of the subtitle tracks together, in
	// bits per second; tracks that don't tell count as 0.
	SubtitleBitRate int64
}

// Subtitle is a subtitle track.
type Subtitle struct {
	// Index is the track's position among the subtitle tracks, as in
	// -map 0:s:N.
	Index int
	// Codec is as ffprobe names it, e.g. "mov_text" or "hdmv_pgs_subtitle";
	// Language is the track's tag, e.g. "eng", or empty.
	Codec    string
	Language string
}

// Audio is an audio track.
type Audio struct {
	// Index is the track's position among the audio tracks, as in -map 0:a:N.
	Index int
	// Codec and Profile are as ffprobe names them, e.g. "dts" and
	// "DTS-HD MA"; Language is the track's tag, e.g. "fre", or empty.
	Codec    string
	Profile  string
	Language string
	Channels int
	// BitRate is in bits per second, 0 when the file does not tell.
	BitRate int64
}

// HDR reports whether the video uses an HDR transfer: PQ (HDR10, Dolby
// Vision's base layer) or HLG.
func (i Info) HDR() bool {
	return i.ColorTransfer == "smpte2084" || i.ColorTransfer == "arib-std-b67"
}

type probeStream struct {
	CodecType      string            `json:"codec_type"`
	CodecName      string            `json:"codec_name"`
	Width          int               `json:"width"`
	Height         int               `json:"height"`
	Profile        string            `json:"profile"`
	Channels       int               `json:"channels"`
	BitRate        string            `json:"bit_rate"`
	PixFmt         string            `json:"pix_fmt"`
	ColorTransfer  string            `json:"color_transfer"`
	ColorPrimaries string            `json:"color_primaries"`
	ColorSpace     string            `json:"color_space"`
	Tags           map[string]string `json:"tags"`
}

// bitRate is the stream's bitrate, from ffprobe or, in Matroska files, from
// the BPS tag that mkvmerge writes (BPS-eng in older files).
func (s probeStream) bitRate() int64 {
	for _, v := range []string{s.BitRate, s.Tags["BPS"], s.Tags["BPS-eng"]} {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return 0
}

// Probe reads the first video stream of path, its audio tracks and its
// subtitle tracks, with ffprobe.
func Probe(ctx context.Context, path string) (Info, error) {
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error",
		"-show_entries", "stream=codec_type,codec_name,profile,channels,width,height,bit_rate,pix_fmt,color_transfer,color_primaries,color_space:"+
			"stream_tags=BPS,BPS-eng,language:format=duration,bit_rate",
		"-of", "json", path).Output()
	if err != nil {
		return Info{}, fmt.Errorf("ffprobe %s: %w", path, commandError(err))
	}
	return parseProbe(out, path)
}

func parseProbe(out []byte, path string) (Info, error) {
	var probe struct {
		Streams []probeStream `json:"streams"`
		Format  struct {
			Duration string `json:"duration"`
			BitRate  string `json:"bit_rate"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &probe); err != nil {
		return Info{}, fmt.Errorf("decoding ffprobe output: %w", err)
	}

	var video *probeStream
	var audio []Audio
	var subtitles []Subtitle
	var subtitleBitRate int64
	for i, s := range probe.Streams {
		switch s.CodecType {
		case "video":
			if video == nil {
				video = &probe.Streams[i]
			}
		case "audio":
			audio = append(audio, Audio{
				Index: len(audio), Codec: s.CodecName, Profile: s.Profile,
				Language: s.Tags["language"], Channels: s.Channels, BitRate: s.bitRate(),
			})
		case "subtitle":
			subtitles = append(subtitles, Subtitle{
				Index: len(subtitles), Codec: s.CodecName, Language: s.Tags["language"],
			})
			subtitleBitRate += s.bitRate()
		}
	}
	if video == nil {
		return Info{}, fmt.Errorf("%s has no video stream", path)
	}

	seconds, err := strconv.ParseFloat(probe.Format.Duration, 64)
	if err != nil {
		return Info{}, fmt.Errorf("reading the duration of %s: %w", path, err)
	}

	// Some containers (MKV, WebM) only give the bitrate of the whole file.
	bitRate := video.bitRate()
	if bitRate == 0 {
		bitRate, _ = strconv.ParseInt(probe.Format.BitRate, 10, 64)
	}
	return Info{
		Codec:           video.CodecName,
		Width:           video.Width,
		Height:          video.Height,
		Duration:        time.Duration(seconds * float64(time.Second)),
		BitRate:         bitRate,
		PixFmt:          video.PixFmt,
		ColorTransfer:   unknownAsEmpty(video.ColorTransfer),
		ColorPrimaries:  unknownAsEmpty(video.ColorPrimaries),
		ColorSpace:      unknownAsEmpty(video.ColorSpace),
		Audio:           audio,
		Subtitles:       subtitles,
		SubtitleBitRate: subtitleBitRate,
	}, nil
}

// unknownAsEmpty drops the "unknown" ffprobe reports for unset colors.
func unknownAsEmpty(s string) string {
	if s == "unknown" {
		return ""
	}
	return s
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

// Pauser freezes and resumes the ffmpeg process a Run is running, by
// suspending it (SIGSTOP): it picks up at the same frame. A Run that starts
// while paused starts frozen. The zero value is ready to use.
type Pauser struct {
	mu     sync.Mutex
	proc   *os.Process
	paused bool
}

// Pause freezes the running process, if any, and the next ones.
func (p *Pauser) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paused = true
	p.signal(syscall.SIGSTOP)
}

// Resume lets the process run again.
func (p *Pauser) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paused = false
	p.signal(syscall.SIGCONT)
}

func (p *Pauser) signal(sig os.Signal) {
	if p.proc != nil {
		// Fails only once the process has exited, which Run notices anyway.
		p.proc.Signal(sig)
	}
}

func (p *Pauser) attach(proc *os.Process) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.proc = proc
	if p.paused {
		p.signal(syscall.SIGSTOP)
	}
}

func (p *Pauser) detach() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.proc = nil
}

// Run executes ffmpeg with args and calls onProgress with the position
// reached in the output, each time ffmpeg reports it. pauser, which may be
// nil, can freeze it meanwhile; cancelling ctx kills it even when frozen.
func Run(ctx context.Context, args []string, onProgress func(time.Duration), pauser *Pauser) error {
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
	pauser.attach(cmd.Process)
	defer pauser.detach()

	readProgress(stdout, onProgress)

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Count executes ffmpeg with args, which must write to stdout ("pipe:1"),
// and returns how many bytes it wrote. pauser, which may be nil, can freeze
// it meanwhile.
func Count(ctx context.Context, args []string, pauser *Pauser) (int64, error) {
	full := append([]string{"-nostdin", "-hide_banner", "-v", "error"}, args...)
	cmd := exec.CommandContext(ctx, "ffmpeg", full...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting ffmpeg: %w", err)
	}
	pauser.attach(cmd.Process)
	defer pauser.detach()

	n, copyErr := io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		return 0, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return n, copyErr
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
