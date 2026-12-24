#!/bin/sh
# On an Apple Silicon build host with CMake, stage both whisper.cpp runtimes.
# Use --fetch once to populate .cache. Normal packaging stays offline.
set -eu
cd "$(dirname "$0")/.."
case ${1:-} in
  --fetch|'') ;;
  *) echo "usage: $0 [--fetch]" >&2; exit 2 ;;
esac
fetch=${1:-}
cache=.cache/speech
mkdir -p "$cache" .cache/models

asset() {
  file=$1
  digest=$2
  url=$3
  if [ ! -f "$file" ] && [ "$fetch" = --fetch ]; then
    curl --fail --location --retry 2 --output "$file.part" "$url"
    printf '%s  %s\n' "$digest" "$file.part" | shasum -a 256 -c -
    mv "$file.part" "$file"
  else
    printf '%s  %s\n' "$digest" "$file" | shasum -a 256 -c -
  fi
}

asset "$cache/source.tar.gz" a6abd064fcca8b85e794d205abf328c522e9451db43a3eadc178b883b7d0e9cd \
  https://codeload.github.com/ggml-org/whisper.cpp/tar.gz/refs/tags/v1.9.2
asset "$cache/whisper-bin-x64.zip" 49dcc16de826f20bd53d44f947a1ae49dfa81f86cad67a64d80820cb192d674a \
  https://github.com/ggml-org/whisper.cpp/releases/download/v1.9.2/whisper-bin-x64.zip
asset "$cache/whisper-license" b5d65a59060e68c4ff940e1eddfa6f94b2d68fdf58ed7f4dd57721c997e35e9d \
  https://raw.githubusercontent.com/openai/whisper/main/LICENSE
asset "$cache/silero-license" 2e63e9a38b6e8fc0c7bc37ce174caca1862870856c6daf5697cfb785e925520b \
  https://raw.githubusercontent.com/snakers4/silero-vad/master/LICENSE
hf=${HF_ENDPOINT:-https://huggingface.co}
asset .cache/models/ggml-small-q5_1.bin ae85e4a935d7a567bd102fe55afc16bb595bdb618e11b2fc7591bc08120411bb \
  "$hf/ggerganov/whisper.cpp/resolve/main/ggml-small-q5_1.bin"
asset .cache/models/ggml-silero-v6.2.0.bin 2aa269b785eeb53a82983a20501ddf7c1d9c48e33ab63a41391ac6c9f7fb6987 \
  "$hf/ggml-org/whisper-vad/resolve/main/ggml-silero-v6.2.0.bin"

cmake=${CMAKE:-cmake}
if ! command -v "$cmake" >/dev/null && [ -x "$cache/cmake/data/bin/cmake" ]; then
  cmake="$cache/cmake/data/bin/cmake"
fi
tar -xzf "$cache/source.tar.gz" -C "$cache"
src="$cache/whisper.cpp-1.9.2"
build="$cache/darwin-arm64"
"$cmake" -S "$src" -B "$build" -DCMAKE_BUILD_TYPE=Release \
  -DCMAKE_OSX_ARCHITECTURES=arm64 -DCMAKE_OSX_DEPLOYMENT_TARGET=13.3 \
  -DBUILD_SHARED_LIBS=OFF -DWHISPER_BUILD_TESTS=OFF -DWHISPER_BUILD_SERVER=OFF \
  -DGGML_METAL=ON -DGGML_METAL_EMBED_LIBRARY=ON -DGGML_NATIVE=OFF \
  -DGGML_OPENMP=OFF -DGGML_CCACHE=OFF
"$cmake" --build "$build" --target whisper-cli --parallel 4 --config Release
mac=resources/darwin-arm64/speech
win=resources/windows-amd64/speech
for dest in "$mac" "$win"; do
  mkdir -p "$dest"
  cp "$src/LICENSE" "$dest/LICENSE-whisper.cpp"
  cp "$cache/whisper-license" "$dest/LICENSE-whisper"
  cp "$cache/silero-license" "$dest/LICENSE-silero"
done
cp "$build/bin/whisper-cli" "$mac/"
unzip -j -qo "$cache/whisper-bin-x64.zip" 'Release/whisper-cli.exe' 'Release/whisper.dll' 'Release/ggml*.dll' -d "$win"
