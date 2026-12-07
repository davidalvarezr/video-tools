# video-tools

A command-line tool (`vidtool`) and a local web app (`vidtool-web`) that downscale videos and compress them to H.265 with ffmpeg.

**Status:** early development. Downscaling and GPU compression work, separately or in one pass; CPU compression and upscaling are planned (see [ROADMAP.md](ROADMAP.md)).

![The vidtool-web page: videos worth compressing with their expected savings, the settings, a queue paused at 35%, and the history of encoded videos](docs/web-app.png)

<sub>The web app on a demo library: suggested videos with their expected savings, a paused queue and the history.</sub>

## Features

- Downscale a video to a given height; the width follows the aspect ratio.
  - Keeps the source codec (H.264, H.265/HEVC or MPEG-4 Part 2).
  - Keeps the source quality: reuses the CRF the video was encoded with when x264/x265 recorded it.
- Compress a video to H.265 on an NVIDIA GPU (NVENC), with an optional constant quality.
  - Can downscale in the same pass, so the video is only re-encoded once.
  - Warns when the result is bigger than the source, and suggests a setting for a smaller file.
- Shows the progress as a percentage.
- Keeps HDR10 and HLG videos HDR: 10-bit, with their color tags and mastering metadata.
- Copies audio and subtitle tracks without re-encoding them.
  - Keeps the source's extension. An MP4 holding subtitles that ffmpeg can't write in MP4, such as Blu-ray (PGS) subtitles, comes out as an MKV instead, so no track is lost.
  - Optionally keeps only the French and English DTS audio (`--audio fr-en-dts`), reducing DTS-HD to its DTS core, or the main languages, which add Japanese for anime (`--audio main`).
  - Or only removes those audio tracks, copying the video as it is: for videos already compressed.
- Never overwrites an existing file.

## How it works

```mermaid
flowchart TB
    subgraph USER["👤 User"]
        direction LR
        BROWSER["🌐 Browser<br/><small>index.html · app.js</small>"]
        TERM["⌨️ Terminal"]
    end

    subgraph APP["⚙️ video-tools · Go"]
        direction TB
        subgraph WEB["vidtool-web · internal/web"]
            direction TB
            API["HTTP server<br/><small>JSON API · Server-Sent Events</small>"]
            QUEUE["Queue<br/><small>one video at a time<br/>pause · resume · stop</small>"]
            ANALYZER["Analyzer<br/><small>worth compressing?<br/>worth removing audio?</small>"]
            HISTORY["History<br/><small>content fingerprints</small>"]
        end
        CLI["vidtool CLI<br/><small>cmd/vidtool</small>"]
        PIPELINE["Pipeline · internal/pipeline<br/><small>encoder, quality, size,<br/>audio tracks, HDR</small>"]
        RUNNER["ffmpeg runner · internal/ffmpeg<br/><small>progress · SIGSTOP / SIGCONT</small>"]
    end

    subgraph MEDIA["🎞️ Media engine"]
        direction LR
        FFPROBE["ffprobe<br/><small>streams, codecs, HDR, languages</small>"]
        FFMPEG["ffmpeg<br/><small>decode · scale · encode · mux</small>"]
    end

    subgraph HW["🖥️ Hardware"]
        direction LR
        CPU["CPU<br/><small>decoding · scaling<br/>libx264 / libx265</small>"]
        GPU["NVIDIA GPU<br/><small>NVENC · hevc_nvenc</small>"]
        DISK[("Storage · local disk or NAS<br/><small>source and new videos</small>")]
        STATE[("~/.cache/vidtool<br/><small>analysis.json · history.json</small>")]
    end

    BROWSER -->|"HTTP · JSON<br/>browse, search, queue"| API
    API -.->|"live state<br/>(Server-Sent Events)"| BROWSER
    TERM --> CLI

    API --> QUEUE
    API --> ANALYZER
    QUEUE --> HISTORY
    ANALYZER -->|"skips videos<br/>already done"| HISTORY
    QUEUE --> PIPELINE
    ANALYZER -->|"5-second samples"| PIPELINE
    CLI --> PIPELINE
    PIPELINE --> RUNNER

    RUNNER --> FFPROBE
    RUNNER --> FFMPEG
    FFMPEG -.->|"progress"| RUNNER

    FFPROBE -->|"reads"| DISK
    FFMPEG <-->|"reads source<br/>writes result"| DISK
    FFMPEG --> CPU
    FFMPEG -->|"H.265 encode"| GPU
    HISTORY --- STATE
    ANALYZER --- STATE

    classDef user fill:#e8f0fe,stroke:#1a73e8,color:#0b3d91
    classDef app fill:#e6f4ea,stroke:#188038,color:#0d4d24
    classDef media fill:#fef7e0,stroke:#e37400,color:#7a3e00
    classDef hw fill:#f1f3f4,stroke:#5f6368,color:#202124
    class BROWSER,TERM user
    class API,QUEUE,ANALYZER,HISTORY,CLI,PIPELINE,RUNNER app
    class FFPROBE,FFMPEG media
    class CPU,GPU,DISK,STATE hw
    style USER fill:#f8fbff,stroke:#1a73e8,stroke-width:2px,color:#0b3d91
    style APP fill:#f6fbf7,stroke:#188038,stroke-width:2px,color:#0d4d24
    style WEB fill:#ffffff,stroke:#188038,stroke-dasharray:4 3,color:#0d4d24
    style MEDIA fill:#fffcf2,stroke:#e37400,stroke-width:2px,color:#7a3e00
    style HW fill:#f8f9fa,stroke:#5f6368,stroke-width:2px,color:#202124
    linkStyle default stroke:#6e7781,stroke-width:1.5px
```

1. **You choose the videos and settings,** in the browser or in the terminal. Everything runs on your own machine: the browser only sends file paths, and videos are never uploaded.
2. **The pipeline reads the video with ffprobe** (codec, resolution, HDR, audio languages) and builds the ffmpeg command: which encoder, which quality, which size, which audio tracks to keep.
3. **ffmpeg does the heavy work.** The CPU decodes and scales the video. The NVIDIA GPU encodes it to H.265 with NVENC, or the CPU does with libx264/libx265 when only downscaling. Audio and subtitles are copied without re-encoding.
4. **The progress flows back** from ffmpeg to the terminal, or to every open page through Server-Sent Events. Pausing freezes the ffmpeg process with `SIGSTOP`, and resuming continues from the same frame.
5. **The result is written next to the source,** or replaces it when it's smaller. The web app records it in the history, so it's never proposed again, even after a rename or a move.

[RUNNING.md](RUNNING.md) details each part.

## Requirements

- Go 1.26 or newer
- ffmpeg and ffprobe on your `PATH`, with the `libx264` and `libx265` encoders
- For GPU compression: an NVIDIA GPU with NVENC, and ffmpeg built with `hevc_nvenc`

Check your ffmpeg with:

```sh
ffmpeg -hide_banner -encoders | grep -E 'libx264|libx265|hevc_nvenc'
```

## Install

Install both tools without cloning the repository:

```sh
go install github.com/davidalvarezr/video-tools/cmd/vidtool@latest
go install github.com/davidalvarezr/video-tools/cmd/vidtool-web@latest
```

Or, from a clone, run it straight from the repository, without installing:

```sh
go run ./cmd/vidtool --height 720 video.mp4
```

Or install it from the clone, so `vidtool` works from any folder:

```sh
go install ./cmd/vidtool
```

Either way, `go install` puts the binary in `$(go env GOPATH)/bin` (usually `~/go/bin`). If `vidtool` isn't found afterwards, add that folder to your `PATH`, for example in `~/.bashrc`:

```sh
export PATH="$PATH:$(go env GOPATH)/bin"
```

## Usage

```sh
vidtool --height <pixels> <video>                                # downscale
vidtool --compress gpu [--cq <1-51>] <video>                     # compress to H.265 on the GPU
vidtool --compress gpu [--cq <1-51>] --height <pixels> <video>   # both, in one pass
vidtool --audio main|fr-en-dts <video>                           # only remove audio tracks
```

Add `--audio main` or `--audio fr-en-dts` to any of them to keep only the main languages, or French and English, see [Keep only the French and English DTS audio](#keep-only-the-french-and-english-dts-audio).

### Downscale

```console
$ vidtool --height 720 holidays.mp4
holidays.mp4: 1080p -> 720p
codec: hevc (source), crf 22 (detected)
progress: 100%
done: holidays_720.mp4
```

The result is written next to the source, named `<name>_<height>.<ext>`, plus the suffix if you set one.

`vidtool` stops with an error when the new height isn't smaller than the video's, isn't an even number, or when the output file already exists.

#### How the quality is chosen

Changing the resolution means re-encoding the video, so `vidtool` picks the settings for that encode:

| Source | Encoder | Quality |
| --- | --- | --- |
| H.264 | libx264 | CRF found in the file, otherwise CRF 23 |
| H.265 / HEVC | libx265 | CRF found in the file, otherwise CRF 24 |
| MPEG-4 Part 2 | mpeg4 | Source bitrate scaled to the new size, otherwise q 4 |

The CRF is found only in videos made with x264 or x265 (ffmpeg, HandBrake, …). Phone, camera and hardware-encoded videos don't record one, so the default is used. The line starting with `codec:` tells you which setting was used and where it came from.

### Compress on the GPU

```console
$ vidtool --compress gpu holidays.mp4
holidays.mp4: h264 -> hevc on the GPU (hevc_nvenc)
quality: ffmpeg default
progress: 100%
done: holidays_h265.mp4
```

The result keeps the resolution and is named `<name>_h265.<ext>`, plus the suffix if you set one.

- **Without `--cq`**, ffmpeg's default NVENC settings are used. They target about 2 Mb/s whatever the resolution: fine for 1080p, too low for 4K.
- **With `--cq <1-51>`**, NVENC encodes at a constant quality instead, and the size follows the content. Lower is better and bigger; around 24–28 is a common range.

If the result is bigger than the source (the source was already well compressed), the file is kept and `vidtool` prints a warning with a higher `--cq` to try.

### Downscale and compress at the same time

Add `--height` to `--compress gpu` to downscale and compress in one encode:

```console
$ vidtool --compress gpu --cq 26 --height 720 holidays.mp4
holidays.mp4: h264 -> hevc on the GPU (hevc_nvenc)
resolution: 1080p -> 720p
cq 26 (chosen)
progress: 100%
done: holidays_720_h265.mp4
```

The result is named `<name>_<height>_h265.<ext>`, plus the suffix if you set one. The height must be an even number. When the video isn't bigger than the chosen size, the resize is skipped: the video is only compressed, named `<name>_h265.<ext>`, and the program says it's not resized.

### Keep only the French and English DTS audio

Films from a Blu-ray often carry many audio tracks, which can take as much space as the compressed video: lossless DTS-HD Master Audio at 3–4 Mb/s, a lossy copy of the same mix, other languages and stereo versions. `--audio fr-en-dts` keeps one track per language:

- **French, then English:** its DTS track with the most channels. A DTS-HD track (Master Audio or High Resolution) is reduced to its DTS core, about 1.5 Mb/s, without re-encoding: it's the part that a soundbar without DTS-HD plays anyway.
- **A language without DTS** keeps its track with the most channels, then the highest bitrate: a French dub only in AC3 2.0 stays.
- **A video without French or English audio** keeps all its audio, so it's never silent.
- **`--audio main`, the main languages,** does the same and also keeps Japanese, by the same rule, when the video has a Japanese track: anime keep their original voices, wherever they are stored. Elsewhere it changes nothing, since a Japanese track is rare outside anime.
- The tracks keep their order; everything else is dropped, and the program lists what it keeps.

Alone, without `--height` or `--compress`, it copies the video as it is and only removes audio tracks, into `<name>_audio.<ext>`: about a minute for a film, with no quality lost, for videos already in HEVC. A video with nothing to remove is refused ("no audio track to remove").

Apple's own players (Files, TV, Safari) don't decode DTS, nor play MKV. Plex, Jellyfin, Infuse and VLC play it, or convert it on the fly.

### Web app

`vidtool-web` offers the same features in a page served on your machine, with a queue. [RUNNING.md](RUNNING.md) walks through it from cloning to running, and explains how it works.

```sh
go run ./cmd/vidtool-web --dir ~/Videos     # then open http://127.0.0.1:8080
```

- **Choosing videos:** the page browses the folder given with `--dir` (default: your home folder) and shows each video's full path. Tick videos in one or several folders, then add them to the queue. Nothing is uploaded: the server reads and writes the files in place, and refuses any path outside that folder.
- **Searching:** the search box finds folders and videos in the current folder and all its subfolders. It ignores case and accents (`chateau` finds "Château"), and each word must appear in the name (`lighthouse keeper`). Click a folder to open it, or tick videos straight from the results. It shows the first 200 matches; add words to narrow it down.
- **Videos worth compressing,** and **worth removing audio:** see below.
- **Audio:** in Settings → Output, **Main languages** works as `--audio main`, and **French and English only** as `--audio fr-en-dts`. It also applies to the videos queued from 💡 Worth compressing, whose size estimate still counts every audio track.
- **Settings:** downscale, compress on the GPU, both, or **only remove audio tracks** (French and English DTS, video copied), with the same height and `--cq` rules as the CLI. The height list also offers **1080p, fit in 1920×1080**: the video shrinks until it fits, so a 3840×1600 film becomes 1920×800 instead of 2592×1080. With the GPU compression, a video already inside the chosen size is only compressed, and the queue says it wasn't resized.
  - **Suffix:** off by default. Tick "Add a suffix" to set one.
  - **Replace the original:** the new file takes the original's place, but only if it's smaller. Otherwise it's deleted and the original is kept (⚠ in the queue). An MKV made from an MP4 takes the original's name with `.mkv`, and the MP4 is removed; an existing video with that name is never overwritten. While this is ticked, the suffix is disabled.
- **Queue:** the videos run one after the other. The current one shows its percentage, and each finished one gets ✓ (done), ⚠ (original kept), ✗ (failed, with the reason) or ⏹ (stopped).
  - **⏸ Pause** freezes the current video right where it is (ffmpeg is suspended), and no other video starts. **▶ Play** resumes from the same frame.
  - **⏹ Stop** cancels the current video and every waiting one. The partial file is deleted and the originals are untouched. Videos you add afterwards start normally.
  - The queue lives in the server: reloading or closing the page doesn't affect it, and the page shows the current video, its percentage and the pause state again as soon as it reopens. Restarting the server clears the queue, but not the history.
- **History:** every video the queue finished, done (✓) or with its original kept (⚠), with the date, the settings and the sizes before and after. It's kept on disk across restarts.
  - A video is recognised by its content, not its name: a fingerprint of its size and of 1 MiB at its start, middle and end (3 MiB read, even for a 50 GB film). Renaming or moving a video doesn't hide it from the history.
  - The analysis never proposes a video in the history again, including one whose original was kept because the result wasn't smaller. **Forget** removes an entry, so the video can be proposed again. The files are untouched.

| Flag | Default | Effect |
| --- | --- | --- |
| `--dir` | home folder | The folder whose videos the page can open. |
| `--addr` | `127.0.0.1:8080` | Where to listen. Keep it local: the page can encode and replace files. |
| `--cache` | `~/.cache/vidtool/analysis.json` | Where the analysis remembers what it found. |
| `--history` | `~/.cache/vidtool/history.json` | Where the encoded videos are remembered. |

`VIDTOOL_SUFFIX` doesn't apply to the web app; the page sets the suffix.

#### Finding videos worth compressing

**💡 Worth compressing**, next to the search box, lists the videos of the current folder and its subfolders that would get smaller with these settings:

| Video | Settings |
| --- | --- |
| 4K (width ≥ 3200 or height ≥ 2000), any codec | Fit in 1920×1080, H.265 on the GPU at cq 20 |
| 1080p (width ≥ 1800 or height ≥ 1000) in H.264, MPEG-4 or another older codec | H.265 on the GPU at cq 20 |

Other videos are skipped: below 1080p, or already in HEVC, AV1 or VP9.

- **How it decides:** a video's size at cq 20 depends on its content (grain needs more, animation less), so the analysis encodes four 5-second samples with the exact settings (the whole video if it's shorter than 30 s). It scales their size to the whole video and adds the audio and subtitle tracks, which are copied. A video is listed when that estimate is smaller than the file. A video whose result already exists next to it is skipped, and so is a video in the history.
- **Cost:** a few seconds per video, mostly decoding 4K on the CPU. Only the samples are read, about 20 s of each video.
- **Nothing runs on its own.** Opening the list only shows what earlier analyses found. **▶ Analyse** starts, **⏸ Pause** / **▶ Play** freeze and resume (the sample being encoded is suspended), and **⏹ Stop** cancels. The page shows the progress again after a reload.
- **Your own settings:** **Select them, to use my Settings** moves the ticked videos to **Selected**, where the Settings panel and its **Add to the queue** button apply, instead of the suggested settings.
- **Only the big savings:** tick **Only the videos that save at least 30%** to hide the others, for example a 4K HEVC video that's already well compressed, where a small saving isn't worth a re-encode. The status line says how many are hidden. This browser remembers the choice.
- **Remembered:** results are cached by path, size and modification time. An unchanged video is never analysed twice, so analysing a folder again only looks at new or changed videos, and the lists keep what's already known while it runs. A video leaves the list as soon as it's encoded.
- **Queuing:** tick videos, or **All**, then **Add to the queue with suggested settings**. Shift-click ticks or unticks every video from the last one clicked. Each video gets its own settings, together with the Output choices (suffix, replace the original).

#### Finding videos worth removing audio tracks from

**🔈 Worth removing audio** lists the videos where an audio choice would drop tracks, or reduce DTS-HD to its core, with the space saved and the tracks kept. A selector at the top picks the choice: the main languages (the default), or French and English only. The analysis works out both, and the browser remembers the choice. It's meant for the videos already compressed, so those are listed too; the video is copied as it is.

- The same **▶ Analyse** fills both lists. It only reads each video's tracks (no sample encode), so videos already analysed for compressing only take a moment.
- The saving is computed from the tracks' bitrates; a track whose bitrate the file doesn't say counts as 0.
- A video leaves the list once it went through the queue. Removing audio tracks doesn't count as compressing: the video can still be proposed in 💡 Worth compressing.
- The 30% filter, Shift-click, **All**, and **Select them, to use my Settings** (which picks **Only remove audio tracks**) work as in the other list.

### Environment variables

| Variable | Default | Effect |
| --- | --- | --- |
| `VIDTOOL_SUFFIX` | none | Added to the output name, before the extension. |

```sh
VIDTOOL_SUFFIX=_gen vidtool --height 720 holidays.mp4   # -> holidays_720_gen.mp4
```

To always use it, add `export VIDTOOL_SUFFIX=_gen` to your `~/.bashrc`.

### Limitations

- Only the first video stream, the audio tracks and the subtitle tracks are kept; other streams (attachments such as fonts, data) are dropped.
- Other codecs (VP9, AV1, …) are not supported yet for downscaling.
- Compression only runs on the GPU for now; CPU compression is planned.
- Dolby Vision is not kept: a Dolby Vision video comes out as HDR10 (its base layer), or without HDR if it has no HDR10 base layer (profile 5, used by some streaming files).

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
# A 1080p clip from a phone or camera (high bitrate, so compressing it makes it smaller),
# here 3 seconds starting at 0:10:
ffmpeg -ss 10 -i <some-1080p-video> -t 3 -c copy Sample_3_seconds_1080.mp4
# The same video in H.265 with a known CRF:
ffmpeg -i Sample_3_seconds_1080.mp4 -c:v libx265 -crf 22 Sample_3_seconds_1080_x265_crf22.mp4
```

The 4K, HDR and low-bitrate videos the scenarios need are made from these two when a scenario runs.

A scenario whose video is missing is skipped, and so are the GPU scenarios on a machine without NVENC.

### Layout

| Path | Contents |
| --- | --- |
| `cmd/vidtool/` | Command-line entry point |
| `cmd/vidtool-web/` | Web app entry point ([RUNNING.md](RUNNING.md) explains how to run it and how it works) |
| `internal/web/` | Web server: folder browsing, queue, analysis, history, and the page (`static/`) |
| `internal/pipeline/` | Chooses the encoder and quality, tracks the progress |
| `internal/ffmpeg/` | Runs ffmpeg and ffprobe |
| `features/` | Gherkin scenarios and their step definitions |
| `testdata/` | Local test videos (gitignored) |
| `docs/` | Images for the README |

## License

[MIT](LICENSE)
