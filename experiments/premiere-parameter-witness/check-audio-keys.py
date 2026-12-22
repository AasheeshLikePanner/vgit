#!/usr/bin/env python3
"""Compare a pinned Premiere save and author's in-Premiere property dump. No render inference."""
import argparse
from copy import deepcopy
import gzip
import hashlib
import json
from pathlib import Path
import struct
from xml.etree import ElementTree as ET

PROJECT = (14929, "bea6f5656304081739cbb3becbdcb0c7dad2308558178f37dc8e37ece2ac9ea2")
DUMP = (28619, "411601815969493950bdf5373d835c170fd94b1648437f6f3bc05530f0aa5e5b")
TICKS = 254016000000


def require(ok, detail):
    if not ok:
        raise ValueError(detail)


def pinned(path, spec):
    with path.open("rb") as f:
        data = f.read(spec[0] + 1)
    require(len(data) == spec[0] and hashlib.sha256(data).hexdigest() == spec[1],
            "not the pinned producer file (check LFS pointer, version, or substitution)")
    return data


def one(items):
    items = list(items)
    require(len(items) == 1, "no unique matching owner/parameter")
    return items[0]


def f32(value):
    return struct.pack(">f", float(value))


def verify(root, dump):
    ids = {n.get("ObjectID"): n for n in root if n.get("ObjectID")}
    uids = {n.get("ObjectUID"): n for n in root if n.get("ObjectUID")}
    seq = one(s for s in dump["sequences"] if s["name"] == "Seq A")
    native = uids[seq["sequenceID"]]
    require(native.tag == "Sequence" and native.findtext("Name") == seq["name"], "wrong sequence")
    groups = (ids[n.get("ObjectRef")] for n in native.findall("TrackGroups/TrackGroup/Second"))
    group = one(g for g in groups if g.tag == "AudioTrackGroup")
    track = uids[one(group.findall('./TrackGroup/Tracks/Track[@Index="0"]')).get("ObjectURef")]
    require(track.tag == "AudioClipTrack" and str(seq["audioTracks"][0]["id"]) == track.findtext("ClipTrack/Track/ID"), "wrong track")
    item = ids[one(track.findall("ClipTrack/ClipItems/TrackItems/TrackItem")).get("ObjectRef")]
    require(item.tag == "AudioClipTrackItem", "not an audio timeline clip")
    owner = item.find("ClipTrackItem")
    sub = ids[owner.find("SubClip").get("ObjectRef")]
    clip = ids[sub.find("Clip").get("ObjectRef")]
    ref = one(seq["audioTracks"][0]["clips"])
    require(clip.tag == "AudioClip" and sub.findtext("Name") == ref["name"] == "tone_440_1s.wav", "wrong clip")
    spans = [int(owner.findtext("TrackItem/"+k)) for k in ("Start", "End")]
    trims = [int(clip.findtext("Clip/"+k)) for k in ("InPoint", "OutPoint")]
    require(spans + trims == [int(ref[k]["ticks"]) for k in ("start", "end", "inPoint", "outPoint")],
            "clip placement/trim disagreement")
    chain = ids[owner.find("ComponentOwner/Components").get("ObjectRef")]
    comp = ids[one(chain.findall("ComponentChain/Components/Component")).get("ObjectRef")]
    control = one(c for c in ref["components"] if c["matchName"] == "Internal Volume Mono")
    require(comp.tag == "AudioFilterComponent" and comp.findtext("FilterMatchName") == control["matchName"], "wrong effect owner")
    param = ids[one(comp.findall('.//Param[@Index="1"]')).get("ObjectRef")]
    runtime = one(p for p in control["params"] if p["displayName"] == "Level")
    require(param.tag == "AudioComponentParam" and param.findtext("Name") == "Level" and
            runtime["isTimeVarying"] is True, "not intrinsic animated clip volume")
    rows = [r.split(",") for r in param.findtext("Keyframes","").strip(";").split(";")]
    keys = runtime["keys"]
    require(len(rows) == len(keys) == 2 and all(len(r) == 8 for r in rows), "not the authored two-key shape")
    times = [int(r[0]) for r in rows]
    require(times == [int(k["time"]["ticks"]) for k in keys] == [TICKS, 2*TICKS], "key times disagree")
    require([f32(r[1]) for r in rows] == [f32(k["value"]) for k in keys] == [f32(.2), f32(.8)], "key values disagree")
    require(f32(param.findtext("CurrentValue")) == f32(runtime["value"]) == f32(.35), "saved current scalar disagrees")
    require(trims == [0,245794348800] and spans == [1262874412800,1508668761600], "unexpected audible placement")
    require(trims[1]-trims[0] == spans[1]-spans[0] and trims[1]<min(times) and max(times)<spans[0],
            "fixture is not the trimmed-out-key control")
    return {"component":control["matchName"], "keys_ticks":times, "stored_key_values":[r[1] for r in rows],
            "current_scalar":param.findtext("CurrentValue"), "trim_ticks":trims, "placement_ticks":spans,
            "source_relative_keys_inside_trim":0, "sequence_relative_keys_inside_placement":0,
            "paired_pcm_render":False,"verified_audible_curve":False}


def controls(root, dump):
    def effect(d): return one(s for s in d["sequences"] if s["name"]=="Seq A")["audioTracks"][0]["clips"][0]["components"][0]
    mods = [("one tick",lambda d: effect(d)["params"][1]["keys"][0]["time"].update(ticks=str(TICKS+1))),
            ("scalar fallback",lambda d: effect(d)["params"][1]["keys"][0].update(value=.35)),
            ("swapped channels/owner",lambda d: effect(d).update(matchName="Internal Volume Stereo")),
            ("trim changed",lambda d: d["sequences"][0]["audioTracks"][0]["clips"][0]["outPoint"].update(ticks=str(TICKS*2))),
            ("not animated",lambda d: effect(d)["params"][1].update(isTimeVarying=False))]
    for name,op in mods:
        bad=deepcopy(dump);op(bad)
        try: verify(root,bad)
        except ValueError: continue
        raise AssertionError("accepted negative control: "+name)
    return [n for n,_ in mods]


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("project",type=Path);parser.add_argument("dump",type=Path)
    args=parser.parse_args()
    root=ET.fromstring(gzip.decompress(pinned(args.project, PROJECT)))
    dump=json.loads(pinned(args.dump,DUMP))
    result=verify(root,dump)
    result["refused_mutations"]=controls(root,dump)
    print(json.dumps(result,indent=2))
