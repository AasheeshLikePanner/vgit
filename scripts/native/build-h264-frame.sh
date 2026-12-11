#!/usr/bin/env bash
set -euo pipefail

src=$(cd "$(dirname "$0")" && pwd)
output=${1:-vgit-h264-frame}
cc -O2 -std=c11 "$src/h264-frame.c" -o "$output" \
  $(pkg-config --cflags --libs libavformat libavcodec libavutil) \
  -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreFoundation
