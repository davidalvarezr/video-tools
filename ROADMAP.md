# Roadmap

Written in Go, using BDD (behavior driven development).

## Phase 1 — CLI tool

- [ ] Feature 1: video downscaling
- [x] Feature 2: h265 compression using GPU (NVENC)
- [ ] Feature 3: h265 compression using CPU (slower, but better compression)
- [ ] Feature 4: video upscaling using Real-ESRGAN models x2 and x4 (we might use
      Upscayl to directly handle videos)
- [ ] Downscaling or upscaling doable at the same time as the compression
      (downscaling + GPU compression done)

## Phase 2 — WebApp

- [x] A nice WebApp with the same features, running locally (`vidtool-web`):
      folder browser by full path, queue with progress, optional suffix,
      replace the original when smaller, videos worth compressing, history

## Stack

- Go
- godog — Gherkin / BDD
- ffmpeg + ffprobe
- libx265 (CPU compression)
- hevc_nvenc (GPU compression)
- Real-ESRGAN / Upscayl (planned, Feature 4)

## Verified environment

- ffmpeg 8.1.2 — libx265, hevc_nvenc, hevc_vaapi, CUDA hwaccel, h264/hevc decoders
- NVIDIA GeForce RTX 2080, driver 610.57.04
- Go installed via dnf (no Nix on this machine)
- Real-ESRGAN / Upscayl not installed yet

## Scenario log

| Scenario | Feature | Status |
| --- | --- | --- |
| The user wants to downscale a video with the CLI | 1 | done |
| The downscaled video keeps the quality of the source | 1 | done |
| The user chooses the suffix of the generated file | 1 | done |
| The downscaled video keeps the subtitles of the source | 1 | done |
| The user compresses a video with the GPU | 2 | done |
| The compressed video is bigger than the source | 2 | done |
| The user downscales and compresses a video with the GPU at the same time | 2 | done |
| A video not bigger than the chosen height is compressed without resizing | 2 | done |
| The user keeps only the French and English DTS tracks | Audio | done |
| A language without DTS keeps its best track | Audio | done |
| A video without French or English audio keeps all its audio | Audio | done |
| The web app keeps only the French and English DTS tracks | Audio | done |
| Only the audio changes when no height or compression is chosen | Audio | done |
| A video with no audio track to remove is refused | Audio | done |
| The web app proposes to remove audio tracks | Audio | done |
| A video already compressed is still worth removing audio | Audio | done |
| Removing audio tracks does not hide a video worth compressing | Audio | done |
| The main languages keep the Japanese audio of an anime | Audio | done |
| The web app proposes the main languages of an anime | Audio | done |
| The user queues a downscale in the web app | Web | done |
| The original is replaced by the smaller new video | Web | done |
| The original is kept when the new video is bigger | Web | done |
| Replacing the original ignores the suffix | Web | done |
| The user pauses and resumes the queue | Web | done |
| The user stops the queue | Web | done |
| The user browses the served folder | Web | done |
| A high-bitrate 1080p H.264 video is proposed | Candidates | done |
| A video that would not get smaller is not proposed | Candidates | done |
| A video already in HEVC is not proposed | Candidates | done |
| A 4K video is proposed for 1080p | Candidates | done |
| A wide 4K video keeps its shape and never gets taller | Candidates | done |
| A 4K HDR10 video is proposed and stays HDR10 | Candidates | done |
| The analysis remembers what it found | Candidates | done |
| Opening the list does not start an analysis | Candidates | done |
| The downscaled video keeps HDR10 | 1 | done |
| The user searches the served folder | Web | done |
| The web app refuses to open a folder outside the served folder | Web | done |
| The web app refuses to queue a video outside the served folder | Web | done |
| The history keeps the encoded videos after a restart | History | done |
| The history keeps a video whose original was kept | History | done |
| A video encoded before is not proposed again, even renamed | History | done |
