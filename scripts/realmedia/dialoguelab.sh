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
export VGIT_AUTHOR=editor   # who saves each version is recorded with it
agent_branch=agent/tighten-dialogue   # vgit marks versions saved on agent/ branches as agent work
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

"$vgit" try "$agent_branch"
trim_dialogue 3287
VGIT_AUTHOR=trim-agent "$vgit" save -m "Tighten the pause before the line"
"$vgit" switch main
trim_dialogue 3260
"$vgit" save -m "Tighten the pause, keep the breath"
editor_version=$("$vgit" log main -n 1 | awk '{print $1}')
agent_version=$("$vgit" log "$agent_branch" -n 1 | awk '{print $1}')
shared_version=$("$vgit" log main -n 3 | awk 'END {print $1}')
"$vgit" bring "$agent_branch"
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

# What the page shows comes from here: each side as vgit stored it, and where
# the spoken line starts (voice-band loudness, measured from the master).
for v in "$shared_version" "$editor_version" "$agent_version"; do "$vgit" show -json "$v" > "show-$v.json"; done
line_start=$(ffmpeg -v error -ss 133.5 -t 6 -i "$movie" -vn -af highpass=f=300,lowpass=f=3400 -ac 1 -ar 8000 -f s16le - | python3 -I -c '
import array, math, sys
a = array.array("h", sys.stdin.buffer.read())
for i in range(0, len(a), 800):  # 0.1 s windows: the first one 15 dB over the room tone
    w = a[i:i + 800]
    if 20 * math.log10(max(1, math.sqrt(sum(x * x for x in w) / len(w))) / 32768) > -32:
        print(133.5 + i / 8000); break
')
python3 -I - "$shared_version" "$editor_version" "$agent_version" "$line_start" "$agent_branch" > demo.json <<'PY'
import json, sys
from fractions import Fraction
shared, editor, agent, line, agent_branch = sys.argv[1:]
def side(v, branch):
    d = json.load(open(f"show-{v}.json"))
    t, c = d["timeline"], d["commit"]
    shots = [{"in": float(Fraction(t["items"][i]["in"])), "out": float(Fraction(t["items"][i]["out"]))} for i in t["storyline"]]
    return {"branch": branch, "version": v, "author": c["author"], "agent": bool(c.get("agent")), "message": c["message"], "shots": shots}
json.dump({"conflict": json.load(open("conflict.json"))[0], "line_starts": round(float(line), 2), "disputed_shot": 1,
           "base": side(shared, "main"), "editor": side(editor, "main"), "agent": side(agent, agent_branch)}, sys.stdout, indent=1)
PY
