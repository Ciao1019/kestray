#!/bin/sh
# Package the verified Apple Silicon runtime with MyGo, keeping the GGUFs separate.
set -eu
cd "$(dirname "$0")/.."
archive=${1:-.cache/runtime/llama-b13435.tar.gz}
digest=b8fc9481304339d3cc5f65765c15a586ac23685a889e7f1c0d72a2e3218240b4
printf '%s  %s\n' "$digest" "$archive" | shasum -a 256 -c -
out=resources/darwin-arm64/llama
mkdir -p .cache/runtime "$out"
tar -xzf "$archive" -C .cache/runtime
src=.cache/runtime/llama-b13435
# Use the install names from otool -L, without duplicating versioned symlinks.
cp -L "$src"/llama-server "$src"/LICENSE "$src"/libllama-server-impl.dylib "$src"/*.1.dylib "$out/"
