#!/usr/bin/env bash
# Build the prepared dialogue conflict from the Blender Foundation's 24 fps master.
set -euo pipefail
movie=${1:?path to tears_of_steel_720p.mov}
movie=$(cd "$(dirname "$movie")" && pwd)/$(basename "$movie")
workdir=${2:?empty output directory}
mkdir -p "$workdir"
workdir=$(cd "$workdir" && pwd)
if [[ -n "$(ls -A "$workdir")" ]]; then
  printf 'Use an empty output directory: %s\n' "$workdir" >&2
  exit 1
fi
mkotio=$(cd "$(dirname "$0")" && pwd)/mkotio.py
vgit=${VGIT:-vgit}
cd "$workdir"
python3 -I "$mkotio" cut.otio "Tears of Steel dialogue" 24 \
  "$movie:118:3" "$movie:133.5:6" "$movie:145:3"
"$vgit" init cut.otio
"$vgit" save -m "Shared cut"
"$vgit" checkout HEAD cut.otio
cp cut.otio base.otio

trim_dialogue() {
  python3 - "$1" <<'PY'
import json
import sys

with open("base.otio") as original:
    timeline = json.load(original)
dialogue = timeline["tracks"]["children"][0]["children"][1]
source_range = dialogue["source_range"]
start = source_range["start_time"]
new_start = int(sys.argv[1])
source_range["duration"]["value"] -= new_start - start["value"]
start["value"] = new_start
with open("cut.otio", "w") as working_copy:
    json.dump(timeline, working_copy)
PY
}

"$vgit" try agent
trim_dialogue 3287
"$vgit" save -m "Agent trims through the first word"
"$vgit" switch main
trim_dialogue 3260
"$vgit" save -m "Editor tightens the pause"
"$vgit" bring agent
"$vgit" conflicts -json > conflict.json
conflict=$(python3 -c '
import json
with open("conflict.json") as report:
    conflicts = json.load(report)
assert len(conflicts) == 1 and conflicts[0]["field"] == "in", conflicts
print(conflicts[0]["id"])
')
"$vgit" preview "$conflict" ours -o editor.mp4
"$vgit" preview "$conflict" theirs -o agent.mp4
"$vgit" branch resolved-agent HEAD
"$vgit" switch resolved-agent
"$vgit" resolve "$conflict" theirs
"$vgit" render -o chosen-agent.mp4
"$vgit" switch main
"$vgit" resolve "$conflict" ours
"$vgit" render -o chosen-editor.mp4
"$vgit" fsck
