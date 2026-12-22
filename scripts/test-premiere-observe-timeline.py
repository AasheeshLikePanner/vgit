#!/usr/bin/env python3
"""Real independent saved inputs; adversarial edits exist only in memory."""
import copy
import hashlib
import json
from pathlib import Path
import runpy
import subprocess
import sys
import xml.etree.ElementTree as ET

M=runpy.run_path(str(Path(__file__).with_name("premiere-observe-timeline.py")))
roll,trim,creator=map(Path,sys.argv[1:4])
pairs=[(roll/"35_razor.prproj",roll/"52_roll.prproj",4,6),
       (trim/"44_slide.prproj",trim/"45_move.prproj",2,6),
       (creator/"fade-in.prproj",creator/"fade-in+轉場.prproj",0,1)]
originals={p:hashlib.sha256(p.read_bytes()).hexdigest() for a,b,_,_ in pairs for p in (a,b)}
script=Path(__file__).with_name("premiere-observe-timeline.py")
def run(a,b,code):
    p=subprocess.run([sys.executable,"-B",str(script),str(a),str(b)],capture_output=True,text=True,timeout=10)
    assert p.returncode==code,p.stderr
    result=json.loads(p.stdout)
    assert result["otherProjectDifferences"]=="not-classified"
    return result

for a,b,changes,matched in pairs:
    for old,new in ((a,b),(b,a)):
        d=run(old,new,0)
        assert d["matchedClipCount"]==matched and len(d["observedChanges"])==changes
        assert d["status"]=="observed-scoped-timing" and not d["nativeRenderVerified"]
        for c in d["observedChanges"]:
            assert c["trackKind"]=="Video" and c["beforeTicks"].isdigit() and c["afterTicks"].isdigit()
assert run(pairs[0][0],pairs[0][0],2)["status"]=="unclassified"

original=ET.fromstring(M["F"]["read"](pairs[0][0])[1])
baseline=M["observe"](original)
remapped=copy.deepcopy(original)
for node in remapped.iter():
    for key in ("ObjectID","ObjectRef"):
        value=node.get(key)
        if value and value.isdecimal(): node.set(key,str(int(value)+10000))
assert M["compare_rows"](baseline,M["observe"](remapped))=={"matchedClipCount":6,"unclassifiedOwnerCount":0,"observedChanges":[]}

def fails(doc):
    try:M["observe"](doc)
    except ValueError:return
    raise AssertionError("ambiguous or wrong typed graph accepted")

bad=copy.deepcopy(original)
track=next(t for t in bad.findall("VideoClipTrack") if len(t.findall("ClipTrack/ClipItems/TrackItems/TrackItem"))==2)
items=track.find("ClipTrack/ClipItems/TrackItems")
audio=bad.find("AudioClipTrackItem")
items[0].set("ObjectRef",audio.get("ObjectID"));fails(bad)
bad=copy.deepcopy(original)
track=next(t for t in bad.findall("VideoClipTrack") if len(t.findall("ClipTrack/ClipItems/TrackItems/TrackItem"))==2)
items=track.find("ClipTrack/ClipItems/TrackItems");items.append(copy.deepcopy(items[0]));fails(bad)
items[-1].set("Index","99");fails(bad) # even unique slot: repeated owner
bad=copy.deepcopy(original)
clips=bad.findall("VideoClip")
# Locate the two independently saved nested clips by stable IDs.
stable_ids={k[3] for k in baseline if k[0]=="aa2443f9-40e9-4463-ae38-fb44acc677c3" and k[1]=="Video"}
subset=[c for c in clips if c.findtext("Clip/ClipID") in stable_ids]
assert len(subset)==2
subset[1].find("Clip/ClipID").text=subset[0].findtext("Clip/ClipID");fails(bad)
bad=copy.deepcopy(original)
track=next(t for t in bad.findall("VideoClipTrack") if len(t.findall("ClipTrack/ClipItems/TrackItems/TrackItem"))==2)
ids={x.get("ObjectID"):x for x in bad if x.get("ObjectID")}
clip=ids[ids[ids[track.find("ClipTrack/ClipItems/TrackItems/TrackItem").get("ObjectRef")].find("ClipTrackItem/SubClip").get("ObjectRef")].find("Clip").get("ObjectRef")]
media=bad.find("VideoMediaSource");assert media is not None
clip.find("Clip/Source").set("ObjectRef",media.get("ObjectID"))
assert M["compare_rows"](baseline,M["observe"](bad))=={"matchedClipCount":5,"unclassifiedOwnerCount":1,"observedChanges":[]}
assert all(hashlib.sha256(p.read_bytes()).hexdigest()==h for p,h in originals.items())
print("PASS: six real pair directions, explicit no-equivalence scope, remapped numeric IDs, source mismatch and four ambiguous controls; all original files untouched.")
