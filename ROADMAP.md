# Roadmap

Written in Go, using BDD (behavior driven development).

## Phase 1 — CLI tool

- [ ] Feature 1: video downscaling
- [ ] Feature 2: h265 compression using GPU (NVENC)
- [ ] Feature 3: h265 compression using CPU (slower, but better compression)
- [ ] Feature 4: video upscaling using Real-ESRGAN models x2 and x4 (we might use
      Upscayl to directly handle videos)
- [ ] Downscaling or upscaling doable at the same time as the compression

## Phase 2 — WebApp

- [ ] A nice WebApp with the same features, running locally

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
