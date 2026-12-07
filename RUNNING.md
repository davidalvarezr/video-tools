# Running vidtool-web

This guide walks you from cloning the repository to using the web app, then explains how the web app works under the hood. For the command-line tool and the full list of features, see the [README](README.md).

## 1. Install the requirements

You need:

| Tool | Why | Check |
| --- | --- | --- |
| [Go](https://go.dev/dl/) 1.26 or newer | Builds and runs the app | `go version` |
| [ffmpeg](https://ffmpeg.org/) and ffprobe | Read and encode the videos | `ffmpeg -version` |
| git | Clones the repository | `git --version` |
| An NVIDIA GPU with NVENC *(optional)* | Compression to H.265 | `nvidia-smi` |

ffmpeg must include the `libx264` and `libx265` encoders, and `hevc_nvenc` for GPU compression:

```sh
ffmpeg -hide_banner -encoders | grep -E 'libx264|libx265|hevc_nvenc'
```

Without an NVIDIA GPU, downscaling and removing audio tracks still work; only the GPU compression and the **💡 Worth compressing** analysis need NVENC.

On Fedora, for example:

```sh
sudo dnf install golang git ffmpeg     # ffmpeg from RPM Fusion includes libx264, libx265 and hevc_nvenc
```

On Debian or Ubuntu:

```sh
sudo apt install golang git ffmpeg     # check the Go version: older releases ship one that is too old
```

On macOS, with [Homebrew](https://brew.sh): `brew install go git ffmpeg`. Recent Macs have no NVIDIA GPU, so GPU compression isn't available there. Windows isn't supported: pausing relies on Unix signals.

## 2. Get the code

```sh
git clone https://github.com/davidalvarezr/video-tools.git
cd video-tools
```

Go downloads the dependencies by itself the first time you build; there is nothing else to install.

## 3. Start the web app

```sh
go run ./cmd/vidtool-web --dir ~/Videos
```

It prints:

```console
serving the videos of /home/you/Videos on http://127.0.0.1:8080
```

Open <http://127.0.0.1:8080> in your browser. Press **Ctrl+C** in the terminal to stop the server; a video being encoded is cancelled and its partial file deleted.

`--dir` is the folder the page is allowed to see: choose the one that holds your videos. The page can't open anything outside it.

### Options

| Flag | Default | Effect |
| --- | --- | --- |
| `--dir` | your home folder | The folder whose videos the page can open. |
| `--addr` | `127.0.0.1:8080` | Where to listen. Use another port if 8080 is taken, e.g. `127.0.0.1:9000`. |
| `--cache` | `~/.cache/vidtool/analysis.json` | Where the analysis remembers what it found. |
| `--history` | `~/.cache/vidtool/history.json` | Where the encoded videos are remembered. |

> **Keep it local.** The page can encode, replace and delete videos, and it has no login. Leave `--addr` on `127.0.0.1` so only your own computer can reach it.

### Build it once instead

`go run` compiles the app on every start. To get a binary you can launch directly:

```sh
go build -o bin/vidtool-web ./cmd/vidtool-web
./bin/vidtool-web --dir ~/Videos
```

Or install it in `$(go env GOPATH)/bin`, usually `~/go/bin`, to run it from any folder:

```sh
go install ./cmd/vidtool-web
vidtool-web --dir ~/Videos
```

The page is built into the binary, so the binary alone is enough.

You can also skip the clone and install it straight from GitHub:

```sh
go install github.com/davidalvarezr/video-tools/cmd/vidtool-web@latest
```

## 4. Use it

1. **Pick videos.** Browse the folders, or type in the search box. Tick the videos you want; you can tick some in one folder, open another and tick more.
2. **Choose the settings** in the Settings panel: a smaller height, H.265 compression on the GPU, both, or only removing audio tracks. Under Output, choose whether to add a suffix to the new file's name, or to replace the original when the new file is smaller.
3. **Add to the queue.** The videos are encoded one after the other. Each shows its progress, then ✓ (done), ⚠ (original kept, because the new file wasn't smaller), ✗ (failed, with the reason) or ⏹ (stopped).
4. **Pause, resume or stop** at any time with ⏸, ▶ and ⏹.

You can close the page while the queue runs: the work happens in the server, and the page catches up when you open it again.

**Not sure which videos to pick?** Click **💡 Worth compressing** or **🔈 Worth removing audio**, then **▶ Analyse**. The app checks every video in the current folder and its subfolders and lists the ones that would get smaller, with the expected saving. Tick them and add them to the queue with the suggested settings.

## 5. How it works

### The big picture

```
 Browser (index.html + app.js)
    │  HTTP requests: browse, search, queue, pause, …
    │  ▲ live updates (Server-Sent Events)
    ▼  │
 vidtool-web  (Go HTTP server, cmd/vidtool-web)
    │
    ├── internal/web        folder browsing, queue, analysis, history
    ├── internal/pipeline   chooses the encoder, quality, size and audio tracks
    └── internal/ffmpeg     starts ffmpeg / ffprobe, reads their output
                 │
                 ▼
         ffmpeg on your CPU or NVIDIA GPU, reading and writing files in --dir
```

Everything runs on your computer. Nothing is uploaded: the browser only sends the paths of the videos you ticked, and the server reads and writes the files in place.

The same `internal/pipeline` and `internal/ffmpeg` packages power the command-line tool, `vidtool`, so both give the same results.

### The server

`cmd/vidtool-web/main.go` reads the flags and starts a standard Go HTTP server. The page (`internal/web/static/`: one HTML file, one script and one stylesheet, with no framework) is embedded in the binary with `go:embed`.

The page talks to a small JSON API, defined in `internal/web/server.go`:

| Route | What it does |
| --- | --- |
| `GET /api/browse`, `GET /api/search` | List a folder, or search the folder and its subfolders |
| `POST /api/queue` | Add videos to the queue with some settings |
| `POST /api/pause`, `/api/play`, `/api/stop` | Control the queue |
| `POST /api/analysis/play`, `/pause`, `/stop` | Control the analysis |
| `GET /api/analysis/known` | What earlier analyses found |
| `GET /api/history`, `POST /api/history/forget` | The encoded videos |
| `GET /api/events` | A stream of the queue and analysis state |

`/api/events` uses [Server-Sent Events](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events): the connection stays open, and the server sends the whole state each time something changes (a new percentage, a finished video, …). That is how the page stays live without asking again and again, and how a reopened page catches up straight away.

**Safety:** every path the page sends is resolved and checked to be inside `--dir` before anything is read or written (`internal/web/browse.go`), so `../` tricks and absolute paths elsewhere are refused.

### Reading a video

Before doing anything, the app runs `ffprobe` on the video (`internal/ffmpeg`), which describes its streams as JSON: codec, resolution, duration, HDR color information, and every audio and subtitle track with its language, codec, channels and bitrate.

### Choosing the settings

`internal/pipeline` turns your settings and the probe into an ffmpeg command:

- **Downscale:** the new width follows the aspect ratio. The video is re-encoded with its own codec, at the quality it was made with when x264/x265 recorded it in the file, so it doesn't look worse than before.
- **Compress on the GPU:** `hevc_nvenc` encodes to H.265, either with ffmpeg's defaults or at the constant quality (`cq`) you chose.
- **Audio:** for each language kept (French and English, plus Japanese with *Main languages*), the best track is picked; a DTS-HD track is cut down to its DTS core without re-encoding.
- **Always:** HDR10 and HLG stay HDR (10-bit, with their color tags), subtitles and kept audio are copied as they are, and an existing file is never overwritten. The new file keeps the original's extension, except an MP4 whose subtitles ffmpeg can't write in MP4 (Blu-ray PGS subtitles): it becomes an MKV, and the queue says why.

### The queue

`internal/web/queue.go` runs the videos **one at a time**: they share the one GPU, and ffmpeg already uses every CPU core.

- **Progress:** ffmpeg reports how far it has got (`-progress`); dividing by the video's duration gives the percentage.
- **Pause:** the ffmpeg process is frozen with the `SIGSTOP` signal and woken with `SIGCONT`. It picks up at the exact frame where it stopped, without starting over.
- **Stop:** ffmpeg is killed, the partial file is deleted, and the waiting videos are dropped. Originals are never touched.
- **Replace the original:** once the new file is ready, its size is compared with the original's. If it's smaller, it takes the original's place (an MKV made from an MP4 takes its name with `.mkv`, and the MP4 is removed); if not, it's deleted and the original stays (⚠).

### Finding videos worth compressing

`internal/web/analysis.go` walks the folder and its subfolders, one file at a time, and only when you click **▶ Analyse**.

1. `pipeline.Suggest` keeps the videos where H.265 is likely to help: 4K in any codec, or 1080p in an older codec like H.264. Videos already in HEVC, AV1 or VP9, or below 1080p, are skipped.
2. `pipeline.EstimateSize` can't know the final size without encoding, and encoding a whole film would take too long. So it **encodes four 5-second samples** spread over the video with the exact settings, scales their size up to the whole duration, and adds the audio and subtitles that will be copied.
3. If the estimate is smaller than the file, the video is listed with the expected saving, biggest savings first.

For **🔈 Worth removing audio**, no encoding is needed: the saving is the bitrate of the dropped tracks times the duration.

Results are saved in the cache file (`--cache`), keyed by path, size and modification time, so an unchanged video is never analysed twice.

### The history

`internal/web/history.go` records every video the queue finished in the history file (`--history`), with the date, the settings and the sizes.

A video is recognised by a **fingerprint** of its content rather than its name: its size plus 1 MiB read at its start, middle and end. That's only 3 MiB to read, even for a 50 GB file, yet renaming or moving the video doesn't fool it. The analysis uses the history so it never proposes the same video again.

## 6. Run the tests

```sh
go test ./...
```

This runs the unit tests and the [Gherkin](https://cucumber.io/docs/gherkin/) scenarios in `features/`, which drive the real `vidtool` and `vidtool-web` with real ffmpeg. The scenarios need two small test videos in `testdata/`; the [README](README.md#test-videos) shows how to make them. Scenarios whose video is missing are skipped, and so are the GPU ones on a machine without NVENC.

## Troubleshooting

| Problem | Fix |
| --- | --- |
| `address already in use` | Another program uses port 8080: add `--addr 127.0.0.1:9000` and open that port instead. |
| `executable file not found: ffmpeg` | Install ffmpeg, or add its folder to your `PATH`. |
| GPU compression fails with `hevc_nvenc` errors | Your ffmpeg lacks NVENC, or the NVIDIA driver isn't loaded: check with the `ffmpeg -encoders` command above and `nvidia-smi`. |
| The page doesn't show a folder | It's outside `--dir`, hidden (its name starts with a dot), or a NAS system folder like `@eaDir`. |
| `go: go.mod requires go >= 1.26` | Your Go is too old: install a newer one from [go.dev/dl](https://go.dev/dl/). |
