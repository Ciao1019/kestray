#!/bin/sh
# Local builds from macOS. The optional, checksum-pinned release archives and
# weights are outside source control. Building never downloads model weights.
set -eu
cd "$(dirname "$0")/.."
if [ -f .cache/runtime/llama-b13435.tar.gz ]; then sh scripts/stage-llama-mac.sh; fi
if [ -f .cache/runtime/llama-b13435-bin-win-cpu-x64.zip ]; then sh scripts/stage-llama-windows.sh; fi
if [ -f .cache/speech/source.tar.gz ]; then sh scripts/stage-speech.sh; fi
sh scripts/notices.sh
out=${KESTRAY_BUILD_DIR:-build}
go tool mygo build -skip-dmg -skip-installer -platform darwin/arm64,windows/amd64 -o "$out"

# Keep the large model out of the app bundle. MyGo recreates output folders.
for name in embeddinggemma-2-Q8_0.gguf mmproj-embeddinggemma-2-Q8_0.gguf ggml-small-q5_1.bin ggml-silero-v6.2.0.bin; do
  if [ -f ".cache/models/$name" ]; then
    for target in "$out/darwin-arm64" "$out/windows-amd64"; do
      mkdir -p "$target/models"
      cp -c ".cache/models/$name" "$target/models/"
    done
  fi
done
