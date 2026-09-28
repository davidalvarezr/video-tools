# video-tools

A command-line tool (`vidtool`) that downscales videos with ffmpeg, keeping the source codec and quality.

**Status:** early development. Downscaling works; compression and upscaling are planned (see [ROADMAP.md](ROADMAP.md)).

## Features

- Downscale a video to a given height; the width follows the aspect ratio.
- Keeps the source codec (H.264, H.265/HEVC or MPEG-4 Part 2).
- Keeps the source quality: reuses the CRF the video was encoded with when x264/x265 recorded it.
- Shows the progress as a percentage.
- Copies audio tracks without re-encoding them.
- Never overwrites an existing file.

## Requirements

- Go 1.26 or newer
- ffmpeg and ffprobe on your `PATH`, with the `libx264` and `libx265` encoders

Check your ffmpeg with:

```sh
ffmpeg -hide_banner -encoders | grep -E 'libx264|libx265'
```

## Install

Run it straight from the repository, without installing:

```sh
go run ./cmd/vidtool --height 720 video.mp4
```

Or install it, so `vidtool` works from any folder:

```sh
go install ./cmd/vidtool
```

This puts the binary in `$(go env GOPATH)/bin` (usually `~/go/bin`). If `vidtool` isn't found afterwards, add that folder to your `PATH`, for example in `~/.bashrc`:

```sh
export PATH="$PATH:$(go env GOPATH)/bin"
```

## Usage

```sh
vidtool --height <pixels> <video>
```

For example:

```console
$ vidtool --height 720 holidays.mp4
holidays.mp4: 1080p -> 720p
codec: hevc (source), crf 22 (detected)
progress: 100%
done: holidays_720.mp4
```

The result is written next to the source, named `<name>_<height>.<ext>`, plus the suffix if you set one.

### Environment variables

| Variable | Default | Effect |
| --- | --- | --- |
| `VIDTOOL_SUFFIX` | none | Added to the output name, before the extension. |

```sh
VIDTOOL_SUFFIX=_gen vidtool --height 720 holidays.mp4   # -> holidays_720_gen.mp4
```

To always use it, add `export VIDTOOL_SUFFIX=_gen` to your `~/.bashrc`.

`vidtool` stops with an error when the new height isn't smaller than the video's, isn't an even number, or when the output file already exists.

### How the quality is chosen

Changing the resolution means re-encoding the video, so `vidtool` picks the settings for that encode:

| Source | Encoder | Quality |
| --- | --- | --- |
| H.264 | libx264 | CRF found in the file, otherwise CRF 23 |
| H.265 / HEVC | libx265 | CRF found in the file, otherwise CRF 24 |
| MPEG-4 Part 2 | mpeg4 | Source bitrate scaled to the new size, otherwise q 4 |

The CRF is found only in videos made with x264 or x265 (ffmpeg, HandBrake, …). Phone, camera and hardware-encoded videos don't record one, so the default is used. The line starting with `codec:` tells you which setting was used and where it came from.

### Limitations

- Only the first video stream and the audio tracks are kept; subtitles are dropped.
- Other codecs (VP9, AV1, …) are not supported yet.

## Development

The project is built with BDD: each behaviour is a Gherkin scenario in [`features/`](features/), run by [godog](https://github.com/cucumber/godog) through `go test`.

```sh
go test ./...      # unit tests and scenarios
make fmt           # format Go (gofumpt) and Gherkin (ghokin)
make fmt-check     # fail if anything needs formatting
```

The formatters are pinned in `go.mod` as Go tools, so there is nothing to install.

### Test videos

The scenarios use videos from `testdata/`. They are not committed, so create them once:

```sh
cd testdata
# Any 3-second, 1080p video:
ffmpeg -i <some-1080p-video> -t 3 Sample_3_seconds_1080.mp4
# The same video in H.265 with a known CRF:
ffmpeg -i Sample_3_seconds_1080.mp4 -c:v libx265 -crf 22 Sample_3_seconds_1080_x265_crf22.mp4
```

A scenario whose video is missing is skipped.

### Layout

| Path | Contents |
| --- | --- |
| `cmd/vidtool/` | Command-line entry point |
| `internal/pipeline/` | Chooses the encoder and quality, tracks the progress |
| `internal/ffmpeg/` | Runs ffmpeg and ffprobe |
| `features/` | Gherkin scenarios and their step definitions |
| `testdata/` | Local test videos (gitignored) |
