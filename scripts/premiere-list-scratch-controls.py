#!/usr/bin/env python3
"""Discover force-free, offline scratch editing candidates. Never opens a destination."""
import argparse
from collections import defaultdict
import hashlib
import json
import os
import stat
from pathlib import Path
import re
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib

base=Path(__file__).parent
M=runpy.run_path(str(base/"premiere-motion-scalar-scratch.py"))
O=M["S"]
E=runpy.run_path(str(base/"premiere-exposure-scratch.py"))
A=runpy.run_path(str(base/"premiere-mono-level-scratch.py"))
B=runpy.run_path(str(base/"premiere-track-balance-scratch.py"))
need=O["valid"]


def read(path):
    need(path.suffix.lower()==".prproj" and not path.is_symlink() and path.is_file(),"regular .prproj required")
    flags=os.O_RDONLY | getattr(os,"O_NONBLOCK",0) | getattr(os,"O_NOFOLLOW",0) | getattr(os,"O_BINARY",0)
    with os.fdopen(os.open(path,flags),"rb") as f:
        info=os.fstat(f.fileno())
        need(stat.S_ISREG(info.st_mode) and 0<info.st_size<=4<<20,"compressed scan limit exceeded")
        raw=f.read((4<<20)+1)
        need(len(raw)==info.st_size and (info.st_dev,info.st_ino)==(path.lstat().st_dev,path.lstat().st_ino),"source path changed during open")
    need(len(raw)<=4<<20,"compressed scan limit exceeded")
    d=zlib.decompressobj(16+zlib.MAX_WBITS);xml=d.decompress(raw,(8<<20)+1)
    need(len(xml)<=8<<20 and d.eof and not d.unused_data,"unrecognized or oversized gzip project")
    need(xml.startswith(b'<?xml version="1.0" encoding="UTF-8"') and not re.search(rb"<!\s*(?:DOCTYPE|ENTITY)",xml,re.I),"unsupported XML")
    return raw,xml


def index_graph(root):
    links=defaultdict(list);seen_ids=set()
    tables={"Sequence":("TrackGroups","TrackGroup","sequence","ObjectRef","Second")}
    for flavor in ("Video","Audio"):
        tables[flavor+"TrackGroup"]=("TrackGroup/Tracks","Track","group","ObjectURef",None)
        tables[flavor+"ClipTrack"]=("ClipTrack/ClipItems/TrackItems","TrackItem","track","ObjectRef",None)
        tables[flavor+"ComponentChain"]=("ComponentChain/Components","Component","chain","ObjectRef",None)
    for o in root:
        for attr in ("ObjectID","ObjectUID"):
            if attr in o.attrib:
                key=(attr,o.get(attr));need(key not in seen_ids and key[1],"duplicate/empty graph identifier");seen_ids.add(key)
        if o.tag in ("VideoClipTrackItem","AudioClipTrackItem"):
            edges=o.findall("ClipTrackItem/ComponentOwner/Components")
            for ref in edges:links["clip",ref.get("ObjectRef")].append((o,None) if len(edges)==1 else None)
        if o.tag not in tables:continue
        loc,child,kind,attr,inner=tables[o.tag];nodes=o.findall(loc)
        for t in nodes:
            slots=[n.get("Index","") for n in t]
            good=len(nodes)==1 and len(set(slots))==len(slots) and all(n.tag==child and re.fullmatch(r"0|[1-9][0-9]{0,9}",i) for n,i in zip(t,slots))
            for n in t:
                refs=n.findall(inner) if inner else [n]
                for ref in refs:links[kind,ref.get(attr)].append((o,n.get("Index")) if good and len(refs)==1 else None)
    def parent(kind,key):
        edges=links[kind,key];need(len(edges)==1 and edges[0],"ambiguous/missing "+kind);return edges[0]
    def placement(fx):
        kind="Audio" if fx.tag=="AudioFilterComponent" else "Video"
        chain,_=parent("chain",fx.get("ObjectID"));clip,_=parent("clip",chain.get("ObjectID"))
        track,slot=parent("track",clip.get("ObjectID"));group,tr=parent("group",track.get("ObjectUID"))
        seq,_=parent("sequence",group.get("ObjectID"))
        need([chain.tag,clip.tag,track.tag,group.tag]==[kind+s for s in ("ComponentChain","ClipTrackItem","ClipTrack","TrackGroup")] and
             seq.get("ObjectUID") and track.get("ObjectUID") and [v.text for v in track.findall("ClipTrack/Track/IsLocked")] in ([],["false"]),"unusable owner")
        return dict(sequenceUID=seq.get("ObjectUID"),sequenceName=seq.findtext("Name"),trackUID=track.get("ObjectUID"),
                    trackIndex=int(tr),clipSlot=int(slot),clipObjectID=clip.get("ObjectID"),chainObjectID=chain.get("ObjectID"),componentObjectID=fx.get("ObjectID"))
    return placement


def discover(path,reviewed=None):
    raw,xml=read(path);pin=hashlib.sha256(raw).hexdigest()
    need(reviewed is None or pin==reviewed,"reviewed SHA-256 differs from source")
    root=ET.fromstring(xml);need(root.tag=="PremiereData" and root.get("Version")=="3","unknown project graph")
    need(sum(1 for _ in root.iter())<=85000,"too many XML elements for bounded discovery")
    owner=index_graph(root);rows=[];rejected=work=0
    out="<NEW_SIBLING_VGit-scratch-NAME.prproj>"
    # This panner belongs directly to an AudioTrack, not a clip or the track
    # fader chain. Never discover Balance/Left by name or from similar stages.
    if pin==B["SOURCE"]:
        B["check"](xml,B["TRACK"],"0.5")
        t=root.find("AudioClipTrack[@ObjectUID='"+B["TRACK"]+"']")
        need([v.text for v in t.findall("ClipTrack/Track/IsLocked")] in ([],["false"]),"locked or unknown track")
        row={"ownerKind":"track","sequenceUID":B["SEQ"],"sequenceName":"Barbershop Promo",
             "trackUID":B["TRACK"],"trackIndex":1,"component":"StereoToStereoPanProcessor",
             "componentObjectID":"420","parameter":"Balance","parameterObjectID":"465",
             "savedValue":"0.5","savedCurrentValue":"0.5","allowedTargets":list(B["TARGETS"])}
        if reviewed:
            row["scratchArgvTemplate"]=["python3","scripts/premiere-track-balance-scratch.py","edit",str(path),
                  "--track-uid",B["TRACK"],"--expect","0.5","--set","<NEW_RAW_BALANCE>","--scratch",out]
        rows.append(row)
    for fx in root:
        match=fx.findtext("MatchName") if fx.tag=="VideoFilterComponent" else (fx.findtext("FilterMatchName") if fx.tag=="AudioFilterComponent" else None)
        if match=="AE.ADBE Motion":names=[*M["SPEC"],*M["POINT_SLOTS"]]
        elif match=="AE.ADBE Opacity":names=["Opacity"]
        elif match=="AE.ADBE Lumetri" and pin==E["PIN"]:names=["Exposure"]
        elif match=="Internal Volume Mono" and pin==A["SOURCE"]:names=["Level"]
        else:continue
        for name in names:
            work+=1;need(work<=128 and work*len(xml)<=48<<20,"scan work limit exceeded; no partial list")
            try:
                place=owner(fx);clip,comp=place["clipObjectID"],place["componentObjectID"]
                need(clip and comp,"absent ID");extra={}
                if match=="AE.ADBE Motion":
                    slot=M["POINT_SLOTS"][name] if name in M["POINT_SLOTS"] else M["SPEC"][name][0]
                    refs=fx.findall(f"Component/Params/Param[@Index='{slot}']")
                    need(len(refs)==1 and refs[0].get("ObjectRef"),"unresolved parameter");param=refs[0].get("ObjectRef")
                    val,_=M["locate"](xml,clip,comp,param,name)
                    script="premiere-motion-scalar-scratch.py"
                    args=["edit",str(path),"--clip-id",clip,"--effect-id",comp,"--param-id",param,"--parameter",name,"--expect",val,"--sha256",pin,"--scratch",out,"--set","<NEW_VALUE>"]
                elif name=="Opacity":
                    param,val=O["locate"](xml,comp,clip);O["value_span"](xml,param,val)
                    script="premiere-static-opacity.py";args=[str(path),"--clip-id",clip,"--effect-id",comp,"--expect",val,"--sha256",pin,"--out",out,"--set","<NEW_VALUE>"]
                elif name=="Exposure":
                    need((clip,comp)==("98","150"),"wrong pinned clip");E["confirm"](xml,"1.")
                    script="premiere-exposure-scratch.py";param,val="190","1."
                    args=["edit",str(path),"--expect","1","--set","0","--scratch",out];extra["allowedTargets"]=["0"]
                else:
                    need((clip,comp)==("99","151"),"wrong pinned clip");A["placement"](xml,A["ORIGINAL"])
                    script="premiere-mono-level-scratch.py";param,val="172",A["ORIGINAL"][0]
                    args=["edit",str(path),"--set","<NEW_RAW_LEVEL>","--scratch",out];extra["allowedTargets"]=list(A["TARGETS"]);extra["savedCurrentValue"]=A["ORIGINAL"][1]
                row={**place,"ownerKind":"clip","component":match,"parameter":name,"parameterObjectID":param,"savedValue":val,**extra}
                if reviewed:row["scratchArgvTemplate"]=["python3","scripts/"+script,*args]
                rows.append(row)
            except ValueError:rejected+=1
    need(read(path)[0]==raw,"source changed during listing")
    return {"scope":"offline scratch-copy candidates only","sourceSHA256":pin,"reviewedDigestProvided":reviewed is not None,
            "candidates":rows,"rejectedCandidateChecks":rejected,"nativeReopenVerified":False,"nativeRenderVerified":False}


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("source",type=Path)
    p.add_argument("--reviewed-sha256",help="independently reviewed source digest; required for argument templates")
    a=p.parse_args()
    try:print(json.dumps(discover(a.source,a.reviewed_sha256),indent=2))
    except (OSError,ValueError,ET.ParseError,zlib.error) as err:sys.exit(str(err))
