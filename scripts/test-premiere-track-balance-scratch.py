#!/usr/bin/env python3
"""Supply Adobe's actual Audio and Color lesson project files (not media)."""
import gzip
from pathlib import Path
import re
import runpy
import sys
import tempfile
import xml.etree.ElementTree as ET

M=runpy.run_path(str(Path(__file__).with_name("premiere-track-balance-scratch.py")))
track=M["TRACK"]
src, color=map(Path,sys.argv[1:])
raw,other=src.read_bytes(),color.read_bytes()
assert M["sha"](raw)==M["SOURCE"] and M["sha"](other)==M["OTHER_STAGE"]
xml=gzip.decompress(raw)
def balance_set(data):
    root=ET.fromstring(data)
    ids={n.get("ObjectID"):n for n in root if "ObjectID" in n.attrib}
    group=next(t for t in root.findall("Sequence") if t.get("ObjectUID")==M["SEQ"]).find("TrackGroups/TrackGroup[@Index='1']/Second")
    group=ids[group.get("ObjectRef")]
    tracks={t.get("ObjectUID"):t for t in root.findall("AudioClipTrack")}
    result={}
    for ref in group.findall("TrackGroup/Tracks/Track"):
        k=ref.get("ObjectURef")
        processor=ids[tracks[k].find("AudioTrack/Panner").get("ObjectRef")]
        param=ids[processor.find(".//Params/Param[@Index='0']").get("ObjectRef")]
        result[k]=(processor.tag,processor.get("ObjectID"),param.get("ObjectID"),param.findtext("Name"),param.findtext("CurrentValue"),param.findtext("StartKeyframe").split(",")[1])
    return result
original=balance_set(xml)
assert len(original)==3 and original[track]==("StereoToStereoPanProcessor","420","465","Balance","0.5","0.5")
assert balance_set(gzip.decompress(other))[track]==("StereoToStereoPanProcessor","427","480","Balance","0.5","0.5")
def reject(fn,reason):
    try:fn()
    except (ValueError, FileExistsError) as e:assert reason in str(e),(reason,str(e))
    else:raise AssertionError(reason)
def tweak(data,a,b):
    assert data.count(a)==1
    return data.replace(a,b)
with tempfile.TemporaryDirectory() as work:
    src=Path(work)/"original.prproj"; src.write_bytes(raw)
    for target in ("0.25","0.75"):
        dest=Path(work)/("VGit-scratch-"+target+".prproj")
        run=lambda mode,t: M["run"](mode,src,dest,track,"0.5",t)
        report=run("edit",target)
        assert run("verify",target)==report
        actual=gzip.decompress(dest.read_bytes())
        record=re.search(rb'<AudioComponentParam ObjectID="465" [^>]+>[^<]*(?:(?!</AudioComponentParam>).)*</AudioComponentParam>',xml,re.S).group()
        assert record.count(b"0.5")==2
        assert actual==tweak(xml,record,record.replace(b"0.5",target.encode()))
        others=balance_set(actual)
        assert {k:v for k,v in others.items() if k!=track}=={k:v for k,v in original.items() if k!=track}
        assert others[track][-2:]==(target,target) and src.read_bytes()==raw
        reject(lambda:run("edit",target),"not exist")
        reject(lambda:run("verify","0.75" if target=="0.25" else "0.25"),"differs")
    dest=Path(work)/"VGit-scratch-refused.prproj"
    reject(lambda: M["run"]("edit",src,dest,next(k for k in original if k!=track),"0.5","0.25"),"second audio track")
    reject(lambda: M["run"]("edit",src,dest,track,"0.25","0.75"),"stale expected")
    reject(lambda: M["run"]("edit",src,src,track,"0.5","0.25"),"disposable")
    src.write_bytes(other); reject(lambda: M["run"]("edit",src,dest,track,"0.5","0.25"),"reviewed Audio")
    assert not dest.exists()
for a,b,why in [
    (b'<Panner ObjectRef="420"/>',b'<Panner ObjectRef="416"/>',"wrong AudioTrack/Panner"),
    (b'<Param Index="0" ObjectRef="458"/>',b'<Param Index="0" ObjectRef="465"/>',"shared panner or parameter"),
    (b'<Source Index="1" ObjectURef="'+track.encode()+b'"/>',b'<Source Index="1" ObjectURef="wrong"/>',"wrong Sources/Source"),
    (b'<Component Index="1" ObjectRef="464"/>',b'<Component Index="1" ObjectRef="463"/>',"unknown track chain"),
    (b'<Timestamp>331854108523083</Timestamp>',b'<Keyframes>1,0.5</Keyframes>',"automation or unknown processor"),
    (b'<Timestamp>331854108523083</Timestamp>',b'<Timestamp>331854108523083</Timestamp><CurrentValue>0.5</CurrentValue>',"unknown Balance"),
    (b'<Timestamp>331854108523083</Timestamp>',b'<Timestamp>331854108523083</Timestamp><PrivateData>AA==</PrivateData>',"unknown Balance"),
]:
    reject(lambda:M["changed"](tweak(xml,a,b),track,"0.5","0.25"),why)
print("PASS: 2 disposable raw Balance edits, complete XML equality, untouched neighboring Balance controls, second genuine Adobe lesson validator, and 15 refusal controls")
