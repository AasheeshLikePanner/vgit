#!/usr/bin/env python3
"""mkotio.py out.otio name rate  file:start:dur[:track[:mediarate]] ...   (file may be an https:// URL)
Builds a plain OTIO cut (what an editor would export): one Video track per track id, no vgit metadata."""
import json, sys, subprocess
out, name, rate = sys.argv[1], sys.argv[2], float(sys.argv[3])
def rt(v, r): return {"OTIO_SCHEMA": "RationalTime.1", "rate": r, "value": v}
tracks = {}
for spec in sys.argv[4:]:
    if spec.split(":")[0].lower() in ("http", "https", "file"):  # a URL: its colons (scheme, port) are not separators
        end = spec.index(":", spec.rindex("/"))
        p = [spec[:end]] + spec[end + 1:].split(":")
    else:
        p = spec.split(":")
    f, s, d = p[0], float(p[1]), float(p[2])
    tr = p[3] if len(p) > 3 else "V1"
    mr = float(p[4]) if len(p) > 4 else rate
    kind = "Audio" if tr.startswith("A") else "Video"
    clip = {"OTIO_SCHEMA": "Clip.2", "name": f.rsplit("/", 1)[-1], "active_media_reference_key": "DEFAULT_MEDIA",
            "media_references": {"DEFAULT_MEDIA": {"OTIO_SCHEMA": "ExternalReference.1", "target_url": f, "metadata": {}}},
            "source_range": {"OTIO_SCHEMA": "TimeRange.1", "start_time": rt(round(s * mr), mr), "duration": rt(round(d * mr), mr)},
            "metadata": {}}
    tracks.setdefault((tr, kind), []).append(clip)
d = {"OTIO_SCHEMA": "Timeline.1", "name": name, "metadata": {}, "tracks": {"OTIO_SCHEMA": "Stack.1", "metadata": {},
     "children": [{"OTIO_SCHEMA": "Track.1", "name": t, "kind": k, "children": c, "metadata": {}} for (t, k), c in tracks.items()]}}
json.dump(d, open(out, "w"))
