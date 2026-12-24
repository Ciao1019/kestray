#!/bin/sh
# Stage the CPU backend and its dispatch libraries for a Windows x64 build.
set -eu
cd "$(dirname "$0")/.."
archive=${1:-.cache/runtime/llama-b13435-bin-win-cpu-x64.zip}
digest=370cb8d2d0c1735a5fb83eec6d4a6916f39566b9fbb864baee9f0d409b47189c
printf '%s  %s\n' "$digest" "$archive" | shasum -a 256 -c -
out=resources/windows-amd64/llama
mkdir -p "$out"
unzip -o -q "$archive" 'ggml*.dll' 'llama-server*' llama.dll llama-common.dll mtmd.dll libomp.dll LICENSE-LLVM-OpenMP -d "$out"
cp scripts/licenses/llama.cpp.txt "$out"/LICENSE
