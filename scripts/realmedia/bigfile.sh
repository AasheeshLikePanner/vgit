#!/bin/bash
# bigfile.sh <vgit> <media file> <workdir>
# Runs the real vgit binary against one big real file and prints timings:
# first commit (identity), probe, frames from the original at start/middle/end,
# a range render, window proxies, frames again, a branch + merge on the cut,
# and the full-hash verification. Nothing is mocked; every number is measured.
set -euo pipefail
V=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
F=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
W=$3
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$W"; cd "$W"
if [[ -n "$(ls -A)" ]]; then
  printf 'Use an empty work directory: %s\n' "$PWD" >&2
  exit 1
fi
t() { local s=$(python3 -c 'import time;print(time.time())'); "$@"; local rc=$?; python3 -c "import time;print(f'    [{time.time()-$s:.2f}s]')"; return $rc; }

dur=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$F" | cut -d. -f1)
fps=$(ffprobe -v error -select_streams v -show_entries stream=r_frame_rate -of csv=p=0 "$F")
rate=$(python3 -c "n,d='$fps'.split('/');print(int(n)/int(d))")
size=$(python3 -c 'import os, sys; print(os.path.getsize(sys.argv[1]))' "$F")
echo "== $F  ($((size/1000000)) MB, ${dur}s, ${fps} fps)"
mid=$((dur/2)); end=$((dur-20))
# a cut using the start, the middle and near the end of the file, with its own sound
python3 "$here/mkotio.py" cut.otio "big file" "$rate" "$F:10:8:V1:$rate" "$F:$mid:8:V1:$rate" "$F:$end:8:V1:$rate" "$F:$mid:8:A1:$rate"

echo "-- init + first commit (sampled identity)"; t "$V" init cut.otio >/dev/null; t "$V" commit -m "assembly"
echo "-- second commit, nothing changed (cache)"; t "$V" status >/dev/null
echo "-- media"; "$V" media | cut -c1-140
echo "-- frames from the ORIGINAL"; for s in 1 12 20; do t "$V" frame -t $s -o orig$s.jpg; done
echo "-- render 0..24s from the original"; t "$V" render -o orig.mp4
ffprobe -v error -count_frames -show_entries stream=codec_type,duration,nb_read_frames -of compact orig.mp4
echo "-- proxies (windows for long sources)"; t "$V" proxies
"$V" media | cut -c1-140
"$V" gc -cache 1MB >/dev/null   # drop cached frames and pieces so the proxy really gets used
echo "-- frames from proxies"; for s in 1 12 20; do t "$V" frame -t $s -o prox$s.jpg; done
echo "-- render 0..24s again, from proxies"; t "$V" render -o prox.mp4
ffprobe -v error -count_frames -show_entries stream=codec_type,duration,nb_read_frames -of compact prox.mp4
for s in 1 12 20; do printf "    ssim orig vs proxy @%ss: " "$s"; ffmpeg -hide_banner -nostats -i "orig$s.jpg" -i "prox$s.jpg" -lavfi ssim -f null - 2>&1 | rg -o "All:[0-9.]*"; done
echo "-- branch, trim on both sides, merge"
"$V" branch alt >/dev/null
python3 "$here/mkotio.py" cut.otio "big file" "$rate" "$F:10:5:V1:$rate" "$F:$mid:8:V1:$rate" "$F:$end:8:V1:$rate" "$F:$mid:8:A1:$rate"
t "$V" commit -m "shorter opening"
"$V" switch alt >/dev/null
python3 "$here/mkotio.py" cut.otio "big file" "$rate" "$F:10:8:V1:$rate" "$F:$mid:4:V1:$rate" "$F:$end:8:V1:$rate" "$F:$mid:8:A1:$rate"
t "$V" commit -m "tighter middle"
"$V" switch main >/dev/null
t "$V" merge alt -m "both edits"
"$V" show | sed -n 6,14p
echo "-- render the merge"; t "$V" render -o merged.mp4
ffprobe -v error -count_frames -show_entries stream=codec_type,duration,nb_read_frames -of compact merged.mp4
echo "-- full-hash verification (every byte, once)"; t "$V" media -verify
echo "== done"
