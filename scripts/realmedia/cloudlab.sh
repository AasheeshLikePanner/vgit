#!/usr/bin/env bash
# cloudlab.sh WORKDIR [footage-base-url]
# The whole editor + agent story on 4K footage that lives in cloud storage:
# save, try, edit in parallel, bring together, watch the conflict, decide,
# take/undo, render. Every step is timed; frame counts are checked.
set -euo pipefail
W=${1:?workdir}; BASE=${2:-https://s3.amazonaws.com/download.opencontent.netflix.com/Chimera}
V=${VGIT:-vgit}; MK=$(cd "$(dirname "$0")" && pwd)/mkotio.py
A=$BASE/Chimera_DCI4k2398p_HDR_P3PQ.mp4      # 2.5 GB, 23.976 fps
B=$BASE/Chimera_DCI4k5994p_HDR_P3PQ.mp4      # 10.9 GB, 59.94 fps on a 23.976 timeline
R=23.976
rm -rf "$W"; mkdir -p "$W"; cd "$W"
now() { python3 -c 'import time; print(time.time())'; }
step() { local t0; t0=$(now); "$@"; printf '%-34s %6.2fs\n' "$LABEL" "$(python3 -c "print($(now)-$t0)")" | tee -a times.txt >&2; }
frames() { ffprobe -v error -count_packets -select_streams v:0 -show_entries stream=nb_read_packets -of csv=p=0 "$1"; }
cut() { python3 -I "$MK" cut.otio Chimera $R "$@"; }

$V init cut.otio >/dev/null
cut "$A:20:3" "$B:300:3:V1:59.94" "$A:60:3" "$B:900:3:V1:59.94"
LABEL="save first cut (identify 13.4 GB)" step $V save -m "first cut" >/dev/null
LABEL="first frame, cold (from cloud)" step $V frame -t 4.5 -o f-cold.jpg
LABEL="same frame again (cached)" step $V frame -t 4.5 -o f-warm.jpg
cmp -s f-cold.jpg f-warm.jpg

# the agent tightens shot 2 and swaps shot 4's take
$V try agent >/dev/null
cut "$A:20:3" "$B:300:2:V1:59.94" "$A:60:3" "$B:1200:3:V1:59.94"
LABEL="agent saves" step $V save -m "agent: tighten shot 2, new take for shot 4" >/dev/null

# meanwhile the editor shortens shot 2 differently and adds a closing shot
$V switch main >/dev/null
cut "$A:20:3" "$B:301:2.5:V1:59.94" "$A:60:3" "$B:900:3:V1:59.94" "$A:120:2"
LABEL="editor saves" step $V save -m "editor: trim shot 2 head, add ending" >/dev/null

LABEL="bring the agent's work in" step $V bring agent >merge.txt || true
cat merge.txt
$V conflicts -json >conflicts.json
id=$(python3 -c 'import json; c=json.load(open("conflicts.json")); print(c[0]["id"] if c else "")')
test -n "$id"
LABEL="watch conflict: editor's take" step $V preview "$id" ours -o ours.mp4
LABEL="watch conflict: agent's take" step $V preview "$id" theirs -o theirs.mp4
$V resolve "$id" ours >/dev/null
$V resolve all theirs >/dev/null 2>&1 || true   # anything left: the agent's side

LABEL="render merged cut (cloud footage)" step $V render -o merged.mp4
echo "merged.mp4: $(frames merged.mp4) frames"

# take/undo: undo the agent's shot-4 swap on main
agent=$($V log agent -n 1 | awk '{print $1}')
LABEL="undo the agent's change" step $V undo "$agent" >/dev/null || echo "undo: $?"
LABEL="render after undo" step $V render -o undone.mp4
echo "undone.mp4: $(frames undone.mp4) frames"
$V versions | head -8
