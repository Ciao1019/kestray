<div align="center">

<img src="docs/images/readme/intro-en.svg" width="840" alt="Kestray — Instant local desktop search in Go">

[简体中文](README.md) · English · [Website](https://kestray.wl.do/) · [Releases](https://github.com/Ciao1019/kestray/releases)

<a href="mygo.json"><img src="https://img.shields.io/badge/version-0.0.4-F21158" alt="Version 0.0.4"></a>
<img src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows-F25F11" alt="macOS and Windows">
<a href="https://github.com/egoist/mygo"><img src="https://img.shields.io/badge/built%20with-Go%20%2B%20MyGo-00ADD8?logo=go&amp;logoColor=white" alt="Built natively with Go and MyGo"></a>
<a href=".github/workflows/ci.yml"><img src="https://img.shields.io/badge/CI-GitHub%20Actions-2088ff?logo=githubactions&amp;logoColor=white" alt="CI workflow configuration"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-C912D6" alt="AGPL-3.0 License"></a>

<br>

<a href="https://kestray.wl.do/#download"><img src="docs/images/download-macos-en.svg" height="56" alt="Download Kestray for macOS — Apple Silicon and Intel"></a>
<a href="https://kestray.wl.do/#download"><img src="docs/images/download-windows-en.svg" height="56" alt="Download Kestray for Windows — x64 Installer"></a>

<sub>Version 0.0.4 · <a href="https://github.com/Ciao1019/kestray/releases">All Releases</a> · <a href="#build-from-source">Build from Source</a> · <a href="#local-only--models">Local-only &amp; Models</a></sub>

<br><br>

<a href="https://hellogithub.com/repository/Ciao1019/kestray" target="_blank"><img src="https://api.hellogithub.com/v1/widgets/recommend.svg?rid=99286cacf3354c9695dcb852cd33f130&claim_uid=OTFpImdJ2BM4aef" alt="Featured｜HelloGitHub" style="width: 250px; height: 54px;" width="250" height="54" /></a>

</div>

<br>

https://github.com/user-attachments/assets/3950d166-0f33-4e37-b5e5-2d18fafb8702

**Kestray** is a fully local desktop search client built natively in **Go** with **[MyGo](https://github.com/egoist/mygo) Native UI** (no Electron or WebView). Press a shortcut to find filenames, document text, OCR matches, semantic concepts, spoken words, and video subtitles in milliseconds.

## Dynamic Island (macOS)

Enabled by default on macOS, living right along the hardware camera notch:

- **Seamless Notch Geometry**: On notched MacBooks, Kestray paints concave top ears in pure black on the GPU flush against the very top edge (`Y = 0`) for zero-seam blending. On non-notched / external displays it floats cleanly at top center with full click-through over transparent regions.
- **Live Status**: Shows real-time file scanning, full-text / OCR, semantic encoding, media recognition progress bars, and model download progress. Stays minimal when idle and gently swells on hover to prevent accidental menu-bar triggers.
- **120fps Liquid Morph & Scroll Gesture**: Click or scroll down on the capsule to morph the exact same window into the search panel with spring physics and fixed inner layout (zero reflow jitter). Scroll up, press `Esc`, or blur to retract smoothly.
- **Drag-to-Search Drop Zone**: Drag an image or file from Finder / your browser toward the top edge and the island opens a drop target — release to run visual search or filename lookup immediately.
- **Independent from Shortcut Popup**: Works alongside the centered frosted search box (`⌥ Space`) without interfering. Toggle it anytime from the menu bar or **Settings › Shortcuts**.

## Highlights

- **Millisecond Instant Search**: Two-stage search returns filename prefix and SQLite FTS5 hits immediately, merging expanded keyword and semantic results 130 ms later. Supports Chinese Pinyin, initials, polyphones, and filters like `pdf:contract`, `in:Archive`, `>1mb`, and `7d`.
- **Documents & OCR**: Extracts text from plain text, Markdown, code, DOCX/XLSX/PPTX/EPUB, and PDFs page by page. Images and scanned PDFs use native Apple Vision (macOS) or WinRT OCR (Windows) with zero bundled OCR weights.
- **Local Semantic & Visual Search**: Powered by EmbeddingGemma 2 (768-dim) with an in-memory `int8` pre-filter. Search concepts and photos with plain text, or paste / drop an image to find similar visuals.
- **Voice & Video Subtitles**: Reads `.lrc`/`.srt`/`.vtt` first and transcribes remaining audio via local `whisper.cpp` with inline clip playback. Videos index external/embedded subtitles, keyframe visual vectors, and hard-subtitle OCR, plus an opt-in audio transcription toggle for videos without subtitles.
- **Launcher & Read-Only CLI / MCP**: App launching, quick commands, calculator, pin-on-top, system themes, plus read-only CLI and MCP endpoints for local tools.
- **English & Chinese Interface**: Follows the system language, or pick one under **Settings › Shortcuts › Interface language**.

## Preview

<p align="center"><img src="docs/images/readme/preview-indexing.jpg" width="100%" alt="Kestray settings and live indexing progress"></p>

<p align="center">
  <img src="docs/images/readme/preview-instant.png" width="32%" alt="Instant keyword search and highlighting">
  <img src="docs/images/readme/preview-voice.png" width="32%" alt="Voice search and inline clip playback">
  <img src="docs/images/readme/preview-video.png" width="32%" alt="Video subtitle search and keyframe preview">
</p>

## Shortcuts

| Action | macOS | Windows |
| --- | --- | --- |
| Toggle centered search box | <kbd>⌥</kbd> <kbd>Space</kbd> | <kbd>Alt</kbd> + <kbd>Space</kbd> |
| Expand / collapse Dynamic Island | Click or scroll down / up | — |
| Switch type & engine | <kbd>Tab</kbd> / <kbd>⌘</kbd> <kbd>/</kbd> | <kbd>Tab</kbd> / <kbd>Ctrl</kbd> <kbd>/</kbd> |
| Preview / Quick Look | <kbd>→</kbd> or <kbd>⌘</kbd> <kbd>Y</kbd> | <kbd>→</kbd> or <kbd>Ctrl</kbd> <kbd>Y</kbd> |
| Open / reveal in Finder or Explorer | <kbd>Enter</kbd> / <kbd>⌘</kbd> <kbd>Enter</kbd> | <kbd>Enter</kbd> / <kbd>Ctrl</kbd> <kbd>Enter</kbd> |
| Settings / dismiss | <kbd>⌘</kbd> <kbd>,</kbd> / <kbd>Esc</kbd> | <kbd>Ctrl</kbd> <kbd>,</kbd> / <kbd>Esc</kbd> |

## Local-Only & Models

- The index lives locally (`~/Library/Application Support/Kestray/index` on macOS, `%APPDATA%\Kestray\index` on Windows). Original files are never modified or uploaded — delete that folder to clear the index.
- Semantic search is enabled by default using local `llama.cpp` with `EmbeddingGemma 2` GGUF weights (~865 MB, SHA-256 verified, loopback only). Voice transcription uses local `whisper.cpp`.
- On macOS you can optionally grant Full Disk Access to cover protected folders; Kestray works without it.

<details>
<summary>Environment Variables</summary>

| Variable | Description |
| --- | --- |
| `KESTRAY_MODEL_DIR` | Custom model directory (defaults to `models/` beside `.app`/`.exe`, then user data dir). |
| `KESTRAY_LLAMA_SERVER` | Absolute path to `llama-server`. |
| `KESTRAY_WHISPER_CLI` / `KESTRAY_WHISPER_MODEL` | Absolute paths to local `whisper-cli` and model file. |
| `KESTRAY_WHISPER_LANGUAGE` | Transcription language (`auto` by default, e.g. `zh` or `en`). |
| `KESTRAY_FFMPEG` | Optional FFmpeg absolute path (not bundled). |

</details>

## Build from Source

Requires **Go 1.27.3+** (MyGo `v1.0.0-beta.14`):

```sh
git clone https://github.com/Ciao1019/kestray.git
cd kestray
go run ./cmd/kestray  # or go tool mygo dev
```

<details>
<summary>Packaging & Checks</summary>

```sh
# Build macOS arm64 and Windows x64 local bundles
sh scripts/build-desktop.sh

# Fetch and verify whisper.cpp v1.9.2 runtime
sh scripts/stage-speech.sh --fetch

# Format, vet, and race tests
gofmt -l . && go vet ./... && go test -race ./...
```

</details>

## Star History

<a href="https://www.star-history.com/?repos=ciao1019%2Fkestray&type=timeline&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
 </picture>
</a>

## Acknowledgements & License

Built with [MyGo](https://github.com/egoist/mygo), [llama.cpp](https://github.com/ggml-org/llama.cpp), [EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2), and [whisper.cpp](https://github.com/ggml-org/whisper.cpp). Inspired by Everything, Listary, Raycast, Alfred, Findex, and boring.notch.

Licensed under [AGPL-3.0](LICENSE). Copyright © 2026 Ciao1019.
