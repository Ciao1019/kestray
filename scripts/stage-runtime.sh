#!/bin/sh
# Download, verify (SHA-256), build where needed, and stage the pinned
# llama.cpp (b13435) and whisper.cpp (v1.9.2) runtimes for one target platform.
# Model weights are never downloaded by this script.
set -eu

target=${1:-}
case "$target" in
  darwin-arm64|darwin-amd64|windows-amd64) ;;
  *) echo "usage: $0 <darwin-arm64|darwin-amd64|windows-amd64>" >&2; exit 2 ;;
esac

cd "$(dirname "$0")/.."

verify_sha256() {
  digest=$1
  file=$2
  if command -v shasum >/dev/null 2>&1; then
    printf '%s  %s\n' "$digest" "$file" | shasum -a 256 -c -
  elif command -v sha256sum >/dev/null 2>&1; then
    printf '%s  %s\n' "$digest" "$file" | sha256sum -c -
  else
    echo "neither shasum nor sha256sum is available" >&2
    exit 1
  fi
}

fetch_verified() {
  dest=$1
  digest=$2
  url=$3
  mkdir -p "$(dirname "$dest")"
  if [ ! -f "$dest" ]; then
    curl --fail --location --retry 3 --output "$dest.part" "$url"
    verify_sha256 "$digest" "$dest.part"
    mv "$dest.part" "$dest"
  else
    verify_sha256 "$digest" "$dest"
  fi
}

extract_zip() {
  zip=$1
  dest=$2
  shift 2
  if command -v unzip >/dev/null 2>&1; then
    unzip -j -qo "$zip" "$@" -d "$dest"
  elif command -v 7z >/dev/null 2>&1; then
    7z e -y "-o$dest" "$zip" "$@" >/dev/null
  else
    echo "neither unzip nor 7z is available" >&2
    exit 1
  fi
}

cache_runtime=.cache/runtime
cache_speech=.cache/speech
mkdir -p "$cache_runtime" "$cache_speech"

llama_dir="resources/$target/llama"
speech_dir="resources/$target/speech"
rm -rf "$llama_dir" "$speech_dir"
mkdir -p "$llama_dir" "$speech_dir"

# Common whisper.cpp and Silero VAD licenses
whisper_src_url=https://codeload.github.com/ggml-org/whisper.cpp/tar.gz/refs/tags/v1.9.2
whisper_src_sha=a6abd064fcca8b85e794d205abf328c522e9451db43a3eadc178b883b7d0e9cd

fetch_verified "$cache_speech/whisper-license" \
  b5d65a59060e68c4ff940e1eddfa6f94b2d68fdf58ed7f4dd57721c997e35e9d \
  https://raw.githubusercontent.com/openai/whisper/main/LICENSE
fetch_verified "$cache_speech/silero-license" \
  2e63e9a38b6e8fc0c7bc37ce174caca1862870856c6daf5697cfb785e925520b \
  https://raw.githubusercontent.com/snakers4/silero-vad/master/LICENSE
fetch_verified "$cache_speech/whisper.cpp-license" \
  94f29bbed6a22c35b992c5c6ebf0e7c92f13b836b90f36f461c9cf2f0f1d010d \
  https://raw.githubusercontent.com/ggml-org/whisper.cpp/v1.9.2/LICENSE

cp "$cache_speech/whisper.cpp-license" "$speech_dir/LICENSE-whisper.cpp"
cp "$cache_speech/whisper-license" "$speech_dir/LICENSE-whisper"
cp "$cache_speech/silero-license" "$speech_dir/LICENSE-silero"

case "$target" in
  darwin-arm64)
    fetch_verified "$cache_runtime/llama-b13435.tar.gz" \
      b8fc9481304339d3cc5f65765c15a586ac23685a889e7f1c0d72a2e3218240b4 \
      https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-macos-arm64.tar.gz
    tar -xzf "$cache_runtime/llama-b13435.tar.gz" -C "$cache_runtime"
    src="$cache_runtime/llama-b13435"
    cp -L "$src"/llama-server "$src"/LICENSE "$src"/libllama-server-impl.dylib "$src"/*.1.dylib "$llama_dir/"

    fetch_verified "$cache_speech/source.tar.gz" "$whisper_src_sha" "$whisper_src_url"
    tar -xzf "$cache_speech/source.tar.gz" -C "$cache_speech"
    cmake -S "$cache_speech/whisper.cpp-1.9.2" -B "$cache_speech/build-darwin-arm64" \
      -DCMAKE_BUILD_TYPE=Release \
      -DCMAKE_OSX_ARCHITECTURES=arm64 \
      -DCMAKE_OSX_DEPLOYMENT_TARGET=13.3 \
      -DBUILD_SHARED_LIBS=OFF \
      -DWHISPER_BUILD_TESTS=OFF \
      -DWHISPER_BUILD_SERVER=OFF \
      -DGGML_METAL=ON \
      -DGGML_METAL_EMBED_LIBRARY=ON \
      -DGGML_NATIVE=OFF \
      -DGGML_OPENMP=OFF \
      -DGGML_CCACHE=OFF
    cmake --build "$cache_speech/build-darwin-arm64" --target whisper-cli --parallel 4 --config Release
    cp "$cache_speech/build-darwin-arm64/bin/whisper-cli" "$speech_dir/"
    ;;

  darwin-amd64)
    llama_commit=0c93da0d76cbbb62489684e048407cfeff73bd31
    fetch_verified "$cache_runtime/llama-b13435-source.tar.gz" \
      cc167f4585c7953ce26d81f749b9985a1cecfc5c6c7ef4b0b202972270c36b18 \
      "https://codeload.github.com/ggml-org/llama.cpp/tar.gz/$llama_commit"
    rm -rf "$cache_runtime/llama.cpp-$llama_commit"
    tar -xzf "$cache_runtime/llama-b13435-source.tar.gz" -C "$cache_runtime"
    llama_src="$cache_runtime/llama.cpp-$llama_commit"
    cmake -S "$llama_src" -B "$cache_runtime/build-llama-darwin-amd64" \
      -DCMAKE_BUILD_TYPE=Release \
      -DCMAKE_OSX_ARCHITECTURES=x86_64 \
      -DCMAKE_OSX_DEPLOYMENT_TARGET=13.3 \
      -DBUILD_SHARED_LIBS=OFF \
      -DGGML_METAL=OFF \
      -DGGML_NATIVE=OFF \
      -DGGML_OPENMP=OFF \
      -DGGML_CCACHE=OFF \
      -DLLAMA_BUILD_TESTS=OFF \
      -DLLAMA_BUILD_EXAMPLES=OFF \
      -DLLAMA_BUILD_TOOLS=ON \
      -DLLAMA_BUILD_SERVER=ON \
      -DLLAMA_BUILD_MTMD=OFF \
      -DLLAMA_BUILD_UI=OFF \
      -DLLAMA_USE_PREBUILT_UI=OFF \
      -DLLAMA_OPENSSL=OFF \
      -DLLAMA_BUILD_COMMIT=0c93da0d7 \
      -DLLAMA_BUILD_NUMBER=13435
    cmake --build "$cache_runtime/build-llama-darwin-amd64" --target llama-server --parallel 4 --config Release
    cp "$cache_runtime/build-llama-darwin-amd64/bin/llama-server" "$llama_dir/"
    cp "$llama_src/LICENSE" "$llama_dir/LICENSE"
    cp "$llama_src/vendor/cpp-httplib/LICENSE" "$llama_dir/LICENSE-cpp-httplib"
    cp "$llama_src/vendor/wuffs/LICENSE" "$llama_dir/LICENSE-wuffs"

    fetch_verified "$cache_speech/source.tar.gz" "$whisper_src_sha" "$whisper_src_url"
    tar -xzf "$cache_speech/source.tar.gz" -C "$cache_speech"
    cmake -S "$cache_speech/whisper.cpp-1.9.2" -B "$cache_speech/build-darwin-amd64" \
      -DCMAKE_BUILD_TYPE=Release \
      -DCMAKE_OSX_ARCHITECTURES=x86_64 \
      -DCMAKE_OSX_DEPLOYMENT_TARGET=13.3 \
      -DBUILD_SHARED_LIBS=OFF \
      -DGGML_METAL=OFF \
      -DGGML_NATIVE=OFF \
      -DGGML_OPENMP=OFF \
      -DGGML_CCACHE=OFF \
      -DWHISPER_BUILD_TESTS=OFF \
      -DWHISPER_BUILD_SERVER=OFF
    cmake --build "$cache_speech/build-darwin-amd64" --target whisper-cli --parallel 4 --config Release
    cp "$cache_speech/build-darwin-amd64/bin/whisper-cli" "$speech_dir/"
    ;;

  windows-amd64)
    fetch_verified "$cache_runtime/llama-b13435-bin-win-cpu-x64.zip" \
      370cb8d2d0c1735a5fb83eec6d4a6916f39566b9fbb864baee9f0d409b47189c \
      https://github.com/ggml-org/llama.cpp/releases/download/b13435/llama-b13435-bin-win-cpu-x64.zip
    extract_zip "$cache_runtime/llama-b13435-bin-win-cpu-x64.zip" "$llama_dir" \
      'ggml*.dll' 'llama-server*' llama.dll llama-common.dll mtmd.dll libomp.dll LICENSE-LLVM-OpenMP
    cp scripts/licenses/llama.cpp.txt "$llama_dir/LICENSE"

    fetch_verified "$cache_speech/whisper-bin-x64.zip" \
      49dcc16de826f20bd53d44f947a1ae49dfa81f86cad67a64d80820cb192d674a \
      https://github.com/ggml-org/whisper.cpp/releases/download/v1.9.2/whisper-bin-x64.zip
    extract_zip "$cache_speech/whisper-bin-x64.zip" "$speech_dir" \
      'Release/whisper-cli.exe' 'Release/whisper.dll' 'Release/ggml*.dll'
    ;;
esac

echo "Staged runtimes for $target:"
ls -lh "$llama_dir" "$speech_dir"
