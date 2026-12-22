#!/usr/bin/env python3
"""Exercise both directions of each real independent saved pair and refusal controls."""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET

SCRIPT = Path(__file__).with_name("premiere-compare-timeline-pair.py")
FRAME = 8475667200


def invoke(a,b):
    cp = subprocess.run([sys.executable,"-B",str(SCRIPT),str(a),str(b)],
                        capture_output=True, text=True, check=False)
    return cp.returncode, json.loads(cp.stdout)


def timing(path):
    """Independent identity audit from sequence/track references and ClipID fields."""
    root = ET.fromstring(gzip.decompress(path.read_bytes()))
    index = {x.get("ObjectID"):x for x in root if x.get("ObjectID")}
    uidx = {x.get("ObjectUID"):x for x in root if x.get("ObjectUID")}
    seq = uidx["aa2443f9-40e9-4463-ae38-fb44acc677c3"]
    observed = {}
    for tg in seq.findall("TrackGroups/TrackGroup/Second"):
        g = index[tg.get("ObjectRef")]
        if g.tag not in ("VideoTrackGroup","AudioTrackGroup"):
            continue
        for entry in g.findall("TrackGroup/Tracks/Track"):
            uid = entry.get("ObjectURef")
            track = uidx[uid]
            kind = "Video" if g.tag.startswith("Video") else "Audio"
            for slot in track.findall("ClipTrack/ClipItems/TrackItems/TrackItem"):
                ti = index[slot.get("ObjectRef")]
                sub = index[ti.find("ClipTrackItem/SubClip").get("ObjectRef")]
                clip = index[sub.find("Clip").get("ObjectRef")]
                stable = clip.findtext("Clip/ClipID")
                for name, owner, location in (("Start",ti,"ClipTrackItem/TrackItem/Start"),
                                               ("End",ti,"ClipTrackItem/TrackItem/End"),
                                               ("InPoint",clip,"Clip/InPoint"),
                                               ("OutPoint",clip,"Clip/OutPoint")):
                    t = owner.findtext(location)
                    key = kind,uid,stable,name
                    assert key not in observed
                    observed[key] = int(t or 0)
    return observed


def check(a,b,operation,count):
    before,after = timing(a),timing(b)
    rc,result = invoke(a,b)
    assert rc == 0 and result["status"] == "classified-reviewed-pair"
    assert result["operation"] == operation and len(result["changes"]) == count
    assert result["otherProjectDifferences"] == "not-classified"
    assert not result["nativeReopenVerified"] and not result["nativeRenderVerified"]
    assert result["ticksPerFrame"] == str(FRAME)
    assert len(result["observedUnchanged"]) >= 2 and result["links"]
    for row in result["changes"] + result["observedUnchanged"]:
        k = tuple(row[n] for n in ("trackKind","trackUID","stableClipID","field"))
        assert row["beforeTicks"] == str(before[k]) and row["afterTicks"] == str(after[k])
        assert row["beforeFrame"]*FRAME == before[k] and row["afterFrame"]*FRAME == after[k]
    observed = {tuple(r[n] for n in ("trackKind","trackUID","stableClipID","field"))
                for r in result["changes"]}
    assert set(before) == set(after)
    assert observed == {k for k in before if before[k] != after[k]}
    assert len(observed) == count
    for row in result["changes"]:
        assert row["beforeTicks"] != row["afterTicks"]
    for row in result["observedUnchanged"]:
        assert row["beforeTicks"] == row["afterTicks"]


def refusal(a,b):
    rc,result = invoke(a,b)
    assert rc == 2 and result["status"] == "unclassified"
    assert not result["changes"] and not result["observedUnchanged"] and result["reason"]


def main(roll,trim,work):
    a,b = [roll/name for name in ("35_razor.prproj","52_roll.prproj")]
    c,d = [trim/name for name in ("44_slide.prproj","45_move.prproj")]
    originals = {p:hashlib.sha256(p.read_bytes()).hexdigest() for p in (a,b,c,d)}
    for left,right,op,count in ((a,b,"video-rolling-cut",4),(b,a,"video-rolling-cut",4),
                                (c,d,"video-nested-tail-trim",2),(d,c,"video-nested-tail-trim",2)):
        check(left,right,op,count)
    refusal(a,a)
    refusal(a,c)
    with tempfile.TemporaryDirectory(dir=work) as dest:
        p = Path(dest)
        x = p/"changed.prproj"
        xml = gzip.decompress(a.read_bytes())
        x.write_bytes(gzip.compress(xml+b"\n"))
        bad = p/"malformed.prproj"
        bad.write_bytes(b"bad gzip")
        alias = p/"symlink.prproj"
        alias.symlink_to(a.resolve())
        names = sorted(p.iterdir())
        for f in (x,bad):
            os.chmod(f,0o400)
        os.chmod(p,0o500)
        try:
            for target in (x,bad,alias):
                refusal(a,target)
            assert names == sorted(p.iterdir())
        finally:
            os.chmod(p,0o700)
    assert all(hashlib.sha256(p.read_bytes()).hexdigest()==digest for p,digest in originals.items())
    print("PASS: four actual saved-pair directions and five explicit unclassified controls; inputs unchanged")


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("roll", type=Path)
    p.add_argument("trim", type=Path)
    p.add_argument("work", type=Path)
    args = p.parse_args()
    main(args.roll,args.trim,args.work)
