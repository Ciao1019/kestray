<div align="center">

<img src="design/logo/v2/kestray-horizontal.png" width="380" alt="Kestray logo">

**A fresh take on local desktop search — pure native Go feel, finding a phrase, a voice memo, or a frame of subtitles in milliseconds.**

[简体中文](README.md) · English

<a href="mygo.json"><img src="https://img.shields.io/badge/version-0.0.1-F21158" alt="Version 0.0.1"></a>
<img src="https://img.shields.io/badge/platform-macOS%20%7C%20Windows-F25F11" alt="macOS and Windows">
<a href="https://github.com/egoist/mygo"><img src="https://img.shields.io/badge/built%20with-Go%20%2B%20MyGo-00ADD8?logo=go&amp;logoColor=white" alt="Built natively with Go and MyGo"></a>
<a href="https://kestray.wl.do"><img src="https://img.shields.io/badge/website-kestray.wl.do-2088ff" alt="Kestray Website"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-C912D6" alt="AGPL-3.0 License"></a>

</div>

https://github.com/user-attachments/assets/3950d166-0f33-4e37-b5e5-2d18fafb8702

<div align="center">

<br>

<a href="https://kestray.wl.do/#download"><img src="docs/images/download-macos-en.svg" height="56" alt="Download Kestray for macOS — Apple Silicon and Intel"></a>
<a href="https://kestray.wl.do/#download"><img src="docs/images/download-windows-en.svg" height="56" alt="Download Kestray for Windows — x64 Installer"></a>

<sub>The current version is 0.0.1. Download from the <a href="https://kestray.wl.do/#download">official website</a> (auto-detects your device) or <a href="https://github.com/Ciao1019/kestray/releases">GitHub Releases</a>, or <a href="#build-from-source">build from source</a>.</sub>

<br><br>

[Core Highlights](#four-core-highlights) · [Interface & Flow](#interface--interaction) · [100% Local](#100-local-zero-lock-in) · [Features](#features-at-a-glance) · [Shortcuts](#essential-shortcuts) · [Models & Runtime](#models--runtime) · [Build from source](#build-from-source) · [Contributing](#contributing)

</div>

<br>

Kestray is a fully local desktop search client built for **macOS** and **Windows**.
**Built natively in Go with [MyGo](https://github.com/egoist/mygo)'s Native UI** — windows, GPU drawing, glyph shaping, incremental indexing, and filesystem watching run directly from Go with **no HTML, JavaScript, WebView, or Electron**.

| ⚡ Millisecond Instant Search | 🧠 Semantic, Voice & Subtitles | 🔒 100% Local, Zero Uploads |
| --- | --- | --- |
| The first lookup never waits for embedding inference — results appear immediately from filename prefixes, SQLite FTS5, and Pinyin indices, merging semantic hits 130 ms later. | Filename, full-text, image OCR, local semantic vectors, audio transcripts, and video subtitles / on-screen text live inside one calm floating popup. | Indexing, embeddings, transcription, and inference all run strictly on your machine. Your files and queries never leave your computer. |

---

## Four Core Highlights

Stop jumping between apps and nested folders — press <kbd>⌥ Space</kbd> (<kbd>Alt</kbd> + <kbd>Space</kbd> on Windows) and every clue unfolds inside one frosted search box:

| ⚡ Millisecond Search | 🧠 Local Semantic Search |
| --- | --- |
| Every keystroke cancels the previous lookup immediately. The first pass reads bounded candidates from filename prefix indices, SQLite FTS5 trigrams, and recent items, with full Chinese Pinyin, initials, and polyphone matching. | Powered by [EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2) in a unified 768-dimensional space. A compact in-memory `int8` mirror pre-filters candidates in milliseconds before exact `float32` re-ranking in SQLite — describe a vibe or textless photo in plain words. |
| **🎙️ Voice Search & Snippet Playback** | **🎬 Video Subtitle & Frame Search** |
| Reads matching `.lrc`, `.srt`, and `.vtt` sidecars first, then transcribes remaining audio locally with [whisper.cpp](https://github.com/ggml-org/whisper.cpp) at millisecond precision. Search a spoken line to jump straight to its timestamp and play the snippet inline. | Indexes external subtitles (`.srt`, `.vtt`, `.ass`, `.ssa`), embedded soft subtitle tracks, keyframe visual vectors, and on-screen OCR text (**never counts or transcribes video audio tracks**). Search a line of dialogue to jump right to that scene. |

---

## Interface & Interaction

### Settings & live indexing progress: clear dot-matrix status, full control

<p align="center"><img src="docs/images/readme/preview-indexing.jpg" width="100%" alt="Kestray settings and indexing overview with live dot-matrix progress bars for text, semantic vectors, audio, and video subtitles"></p>

Open the main window (or choose **Settings & Indexing Progress…** from the menu bar / tray) to monitor indexed counts per volume alongside live dot-matrix bars for text & OCR, semantic vectors, audio transcription, and video subtitles, plus skipped/permission stats. Collapse the sidebar on the left, switch between Light, Dark, and System themes on the right, and close the window anytime while Kestray stays quietly in the menu bar / system tray.

### Floating search popup: instant results, inline audio, video previews

<p align="center">
  <img src="docs/images/readme/preview-instant.png" width="32%" alt="Millisecond keyword search and highlights">
  <img src="docs/images/readme/preview-voice.png" width="32%" alt="Voice search with live snippet playback">
  <img src="docs/images/readme/preview-video.png" width="32%" alt="Video subtitle search with decoded frame preview">
</p>

Invoke the standalone **dark frosted popup** from anywhere without interrupting your active app. Results group cleanly by type as the panel height adapts smoothly; semantic hits display a brain-circuit **Semantic Match** badge. Press <kbd>→</kbd> (or <kbd>⌘ Y</kbd> / <kbd>Ctrl Y</kbd>) to slide into the preview pane, copy paths, reveal files, or play matched audio/video snippets. Toggle the pin icon to keep the popup visible across app switches.

---

## 100% Local, Zero Lock-in

Kestray stores its index inside your user data directory: `~/Library/Application Support/Kestray/index` on macOS and `%APPDATA%\Kestray\index` on Windows. It uses SQLite WAL with a dedicated read-only search connection and **never modifies or uploads your original files**. Quit the app and delete that folder anytime to wipe the local index cleanly.

- **First-run scope**: Defaults to Documents, Pictures, Videos, Music, Desktop, and Downloads, with "Other local locations" off by default. No scan starts until you save your scope. Content indexing for documents, images, and videos stays strictly within your checked folders; enabling any scope indexes audio across non-excluded user folders.
- **Smart exclusions & live watching**: Skips OS internals, app containers & caches, hidden toolchains, dependency caches (`node_modules`, `target`, `DerivedData`, etc.), and common sensitive paths (`.ssh`, `.env`, private keys, certificates) — see [scan.go](internal/search/scan.go). Watches changes incrementally via macOS FSEvents and Windows ReadDirectoryChangesW, checking mounted volumes every 15 seconds.
- **macOS Full Disk Access**: Scans the boot volume and browsable local volumes under `/Volumes`. MyGo PermissionFlow checks Full Disk Access; if unconfirmed, a dismissible banner lets you open System Settings and automatically rescans once granted.

---

## Features at a Glance

| Area | Built-in Capabilities |
| --- | --- |
| **Instant Search & Filters** | Dual-stage lookup (immediate first pass + concurrent keyword & semantic expansion after 130 ms); SQLite FTS5 trigram matching for literals and 2-character CJK; Chinese Pinyin, initials & polyphones; combine filters like `pdf:contract`, `.pdf`, `in:Archive`, `>1mb`, `<=2gb`, `7d`, `30d`, today / yesterday / this week / this month (up to 100 hits). |
| **Text, Images & PDFs** | UTF-8 plain text, Markdown, CSV, JSON, selected code, and DOCX main body (up to 8 MiB); native Apple Vision OCR on macOS and PowerShell WinRT OCR on Windows (no bundled OCR weights); page-by-page PDF extraction (PDFKit on macOS / Go PDF reader on Windows, auto-OCR on image pages, up to 1,500 pages); PNG, JPEG, BMP, and WebP images (up to 24 MiB, in-memory conversion leaves originals untouched). |
| **Local Semantic & Multimodal** | Unified 768-dim EmbeddingGemma 2 vector space; long documents encode start/middle/end first and backfill up to 128 chunks when idle; in-memory `int8` pre-filtering + exact `float32` SQLite re-ranking; deduplicates by file, page, or timestamp and appends up to 12 semantic hits — great for textless photos and concepts. |
| **Audio Transcription** | Prefers matching `.lrc`, `.srt`, and `.vtt` lyrics/subtitles; otherwise converts to 16 kHz mono and runs local Whisper for millisecond-accurate timestamps. Supports `.mp3`, `.flac`, `.wav`, `.m4a`, `.ogg`, `.opus`, `.aac`, `.aiff`, `.caf`, `.wma` (natively or via FFmpeg) with inline snippet playback. |
| **Video Subtitles & Frames** | Subtitles and visuals only (**never counts or transcribes video audio tracks**): reads external subtitles (`.srt`, `.vtt`, `.ass`, `.ssa`) and embedded soft subtitle tracks, extracts keyframe visual embeddings, and runs on-screen OCR. Uses native playback first (MP4 H.264/AAC recommended) with optional local FFmpeg support for extra formats. |
| **Popup & System Integration** | Customizable global shortcut, pin-on-top, recent files, type/engine picker, one-click App/Local switch; built-in app launcher, quick commands (sleep display / lock screen, trash empty with confirmation), and calculator; launch at login, index compaction, and Light / Dark / System theme picker. |

---

## Essential Shortcuts

The global toggle shortcut can be changed in **Settings → Shortcuts**:

| Action | macOS | Windows |
| --- | --- | --- |
| Toggle floating search box | <kbd>⌥</kbd> <kbd>Space</kbd> | <kbd>Alt</kbd> + <kbd>Space</kbd> |
| Show recent files (empty query) | <kbd>↓</kbd> | <kbd>↓</kbd> |
| Filter types & search engine | <kbd>Tab</kbd> or <kbd>⌘</kbd> <kbd>/</kbd> | <kbd>Tab</kbd> or <kbd>Ctrl</kbd> <kbd>/</kbd> |
| Enter result preview | <kbd>→</kbd> at end of input, or <kbd>⌘</kbd> <kbd>Y</kbd> | <kbd>→</kbd> at end of input, or <kbd>Ctrl</kbd> <kbd>Y</kbd> |
| System Quick Look | <kbd>⌘</kbd> <kbd>Y</kbd> in preview, or <kbd>Space</kbd> when find is empty | Not supported |
| Navigate / open result | <kbd>↑</kbd> <kbd>↓</kbd>, <kbd>Enter</kbd> | <kbd>↑</kbd> <kbd>↓</kbd>, <kbd>Enter</kbd> |
| Reveal in Finder / Explorer | <kbd>⌘</kbd> <kbd>Enter</kbd> | <kbd>Ctrl</kbd> <kbd>Enter</kbd> |
| Open Settings & Progress | <kbd>⌘</kbd> <kbd>,</kbd> | <kbd>Ctrl</kbd> <kbd>,</kbd> |
| Clear input / dismiss popup | <kbd>Esc</kbd> | <kbd>Esc</kbd> |

> On macOS, "Turn Off Display" requests display sleep; lock timing follows system security settings. On Windows, "Lock Screen" locks the current session. Emptying the trash requires explicit confirmation (defaults to Cancel).

---

## Models & Runtime

Semantic search uses the 768-dimensional [EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2) model loaded as [GGUF weights](https://hf-mirror.com/ggml-org/embeddinggemma-2-GGUF) through a local [llama.cpp](https://github.com/ggml-org/llama.cpp) server — **no Python required**. Model and multimodal projector total ~**865 MB**:

- `embeddinggemma-2-Q8_0.gguf`: text embedding model.
- `mmproj-embeddinggemma-2-Q8_0.gguf`: image and audio encoder projector.

Semantic search is enabled by default. Missing weights download automatically from `hf-mirror.com` and are verified against pinned revisions and SHA-256 checksums in [model.go](internal/embedding/model.go). The server binds only to loopback with an ephemeral port and random API key (no proxy, no redirects) and stops automatically when disabled or on quit.

Audio transcription runs local [whisper.cpp](https://github.com/ggml-org/whisper.cpp) (`whisper-cli`) with multilingual `ggml-small-q5_1.bin` and optional `ggml-silero-v6.2.0.bin` VAD over pipes. Kestray never transcribes online or downloads speech weights at startup; when absent, pending audio jobs wait while all other search features work normally.

<details>
<summary>Lookup order & environment variables</summary>

| Variable | Purpose & default lookup order |
| --- | --- |
| `KESTRAY_MODEL_DIR` | Model folder. Checks this env var first, then `models/` next to `.app` / `.exe`, then `models/` inside user data dir. |
| `KESTRAY_LLAMA_SERVER` | Absolute path to `llama-server` (`llama-server.exe` on Windows). Falls back to bundled `llama/`, Homebrew, or `PATH`. |
| `KESTRAY_WHISPER_CLI` | Absolute path to local `whisper-cli`. |
| `KESTRAY_WHISPER_MODEL` | Absolute path to Whisper model weights. |
| `KESTRAY_WHISPER_LANGUAGE` | Transcription language (`auto` by default; e.g. `zh` or `en`). |
| `KESTRAY_FFMPEG` | Optional absolute path to FFmpeg. Falls back to bundled `ffmpeg/`, Windows sibling `ffmpeg/ffmpeg.exe`, or `PATH`. Build scripts do not bundle FFmpeg. |

Windows `llama-server.exe` and speech binaries require the Microsoft Visual C++ 2015–2022 x64 runtime.

</details>

---

## Download & Build from Source

Download installers from the [Kestray website](https://kestray.wl.do/#download) (auto-detects your device) or [GitHub Releases](https://github.com/Ciao1019/kestray/releases):

| Platform | Chip / Architecture | Package |
| --- | --- | --- |
| macOS | Apple Silicon (M1 / M2 / M3 / M4) | macOS 13.3+ installer |
| macOS | Intel | macOS 13.3+ installer |
| Windows | x64 | Windows 10 / 11 (64-bit) installer |

### Build from Source

Requires **Go 1.27.3+** (MyGo is pinned to `v1.0.0-beta.14`). Basic filename and text search require no extra models or inference runtimes:

```sh
git clone https://github.com/Ciao1019/kestray.git
cd kestray
go mod download
go run ./cmd/kestray  # or go tool mygo dev
```

After updating the artwork or monochrome SVG under `design/logo/v2/`, run `go generate ./...` to regenerate desktop icons.

Build local macOS Apple Silicon and Windows x64 bundles:

```sh
sh scripts/build-desktop.sh
```

Outputs are placed at `build/darwin-arm64/Kestray.app` and `build/windows-amd64/Kestray.exe` (override with `KESTRAY_BUILD_DIR`; keep sibling `models/` and Windows `llama/` / `speech/` directories when moving). Builds use local ad-hoc signing without notarization or store packaging.

<details>
<summary>Bundling inference runtimes & running integration tests</summary>

#### 1. Bundle `llama.cpp b13435`

Place these verified archives locally before building. If weights already exist in `.cache/models/`, the build script copies them beside the output binaries:

| Archive | Local path |
| --- | --- |
| [macOS arm64](https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-macos-arm64.tar.gz) | `.cache/runtime/llama-b13435.tar.gz` |
| [Windows x64 CPU](https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-win-cpu-x64.zip) | `.cache/runtime/llama-b13435-bin-win-cpu-x64.zip` |

#### 2. Bundle `whisper.cpp v1.9.2`

On an Apple Silicon build machine with CMake and Xcode Command Line Tools installed:

```sh
sh scripts/stage-speech.sh --fetch
```

This verifies source archives, Windows binaries, and ~191 MB of speech weights by SHA-256 (`HF_ENDPOINT` overrides the mirror). Subsequent `scripts/build-desktop.sh` runs verify, compile, and stage them offline.

#### 3. Scale & local integration tests

```sh
# 100k synthetic filenames write/query/queue benchmark
KESTRAY_TEST_SCALE=1 go test -count=1 -v -run '^TestLargeCatalog$' ./internal/search

# Real local model, watcher & download flow (macOS, requires weights, Vision, Swift & Samantha voice)
KESTRAY_TEST_WATCH=1 KESTRAY_TEST_BUNDLE="$PWD/build/darwin-arm64/Kestray.app" \
  go test -count=1 -run '^Test(LocalModel|LocalWatch|ModelDownloadFlow)$' -v ./cmd/kestray

# 12 synthetic long documents vector coverage & backfill timing
KESTRAY_TEST_SCALE=1 KESTRAY_TEST_BUNDLE="$PWD/build/darwin-arm64/Kestray.app" \
  go test -count=1 -run '^TestLongDocumentCoverage$' -v ./internal/search

# Local video, subtitle & playback tests (also set KESTRAY_TEST_FFMPEG)
KESTRAY_TEST_FFMPEG=/path/to/ffmpeg KESTRAY_TEST_BUNDLE="$PWD/build/darwin-arm64/Kestray.app" \
  go test -count=1 -v -run '^Test(LocalVideo|VideoPlayerUI|VideoCodecs)$' ./cmd/kestray ./internal/extract

# Read-only first-keystroke timing against an existing schema v9 index
KESTRAY_TEST_READONLY_INDEX="/abs/path/index.sqlite" \
  go test -count=1 -v -run '^TestReadOnlyTyping$' ./internal/search
```

</details>

---

## Contributing

Bug reports, feature ideas, and pull requests are welcome on [GitHub Issues](https://github.com/Ciao1019/kestray/issues). Before submitting changes, please run:

```sh
gofmt -l .
go test ./...
go vet ./...
go test -race ./...
```

## Star History

<a href="https://www.star-history.com/?repos=ciao1019%2Fkestray&type=timeline&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=ciao1019/kestray&type=date&legend=top-left" />
 </picture>
</a>

## Acknowledgments

- Search flow and local indexing draw inspiration from [Everything](https://www.voidtools.com/support/everything/using_everything/), [Listary](https://help.listary.com/zh-Hans/options-index), [Raycast](https://manual.raycast.com/file-search), [Alfred](https://www.alfredapp.com/help/features/default-results/), and [Findex](https://findexmac.com/).
- Thanks to [MyGo](https://github.com/egoist/mygo), [llama.cpp](https://github.com/ggml-org/llama.cpp), [EmbeddingGemma 2](https://hf-mirror.com/google/embeddinggemma-2), and [whisper.cpp](https://github.com/ggml-org/whisper.cpp).
- Artwork and tray icon notes are documented in [design/logo/v2/README.md](design/logo/v2/README.md).

## License

Kestray is open-source under the [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE). Third-party components retain their respective licenses: Go dependency notices are collected during builds, `llama.cpp` ships with its MIT license, EmbeddingGemma 2 specifies Apache 2.0 on its model card, and the bundled `speech` directory preserves whisper.cpp, Whisper, and Silero VAD notices.

Copyright (c) 2026 Ciao1019.
