#!/usr/bin/env bash
set -euo pipefail
files=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
base=${VGIT_CLOUD_SCRUB_ORIGIN:-https://s3.amazonaws.com/download.opencontent.netflix.com/Chimera}
a=$base/Chimera_DCI4k2398p_HDR_P3PQ.mp4
b=$base/Chimera_DCI4k5994p_HDR_P3PQ.mp4
vgit=${VGIT:-vgit}
address=${VGIT_SCRUB_ADDR:-127.0.0.1:7889}
cd "$work"
python3 "$files/mkotio.py" cut.otio 'Cloud scrub' 23.976 \
  "$a:20:7" "$b:300:7:V1:59.94" "$a:60:7" "$b:900:7:V1:59.94" \
  "$a:120:7" "$b:1200:7:V1:59.94" "$a:180:7" "$b:1500:7:V1:59.94"
"$vgit" init cut.otio >&2
"$vgit" save -m '4K mixed-rate cloud scrub fixture' >&2
if [[ ${VGIT_PREPARE_REVIEW:-0} == 1 ]]; then
  time "$vgit" prepare-review
fi
if [[ ${VGIT_REQUIRE_RAW:-0} == 1 ]]; then
  [[ ${VGIT_PREPARE_REVIEW:-0} == 0 ]]
  # Import can read MP4 indexes into the read-through cache. Start each raw
  # trial with the saved timeline and source identities, but no cached bytes.
  for dir in cache proxies; do
    if [[ -d .vgit/$dir ]]; then mv ".vgit/$dir" "import-$dir"; fi
  done
  echo 'Starting with empty media, frame and playback caches'
fi
"$vgit" serve -addr "$address" > server.log 2>&1 &
server=$!
trap 'kill "$server" 2>/dev/null || true; if [[ ${VGIT_DEBUG:-} != "" ]]; then grep -F "VideoToolbox decoded source frame" server.log || true; fi' EXIT
for _ in {1..50}; do
  if curl -fsS "http://$address/api/status" >/dev/null 2>&1; then break; fi
  sleep 0.1
done
node "$files/cloudscrub.cjs" "http://$address"
