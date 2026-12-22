#!/usr/bin/env python3
"""Transfer the saved mixer mute between two documented fixture revisions; scratch files only."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib

F=runpy.run_path(str(Path(__file__).with_name("premiere-list-scratch-controls.py")))
G=runpy.run_path(str(Path(__file__).with_name("inventory-premiere-corpus.py")))
need=F["need"]
sha=lambda b:hashlib.sha256(b).hexdigest()
PINS={"0fa81e713c2403620bce7e9f647604817db55bf3e9b02a751269e34370fd43f2":"unmuted",
      "c39ce082bb3e1df1140521dbc5f1d55d9ea357f78af9db20cd0ec0cd20944544":"muted"}
SEQ="9c19c828-f5f5-4cf2-a82a-ebe25a1a15e2"
TRACK="883f2bfb-7059-4759-955e-86d174309a2d"
CLASS="32657501-3aa4-445f-a49b-d09ecb9fa1ae"
HEADER=('<AudioComponentParam ObjectID="153" ClassID="'+CLASS+'" Version="10">\n').encode()
ANCHOR=b"\t\t<Name>Mute</Name>\n\t\t<RangeLocked>false</RangeLocked>\n\t</AudioComponentParam>"
KEY="-91445760000000000,true,0,0,0,0,0,0"


def shape(xml,state):
    root=ET.fromstring(xml)
    F["index_graph"](root)  # reject duplicate XML graph IDs
    def get(tag,attr,key):
        items=root.findall(tag+"[@"+attr+"='"+key+"']");need(len(items)==1,"missing/ambiguous "+tag)
        return items[0]
    def oid(tag,key):return get(tag,"ObjectID",key)
    def edge(obj,path,attr,key):
        items=obj.findall(path);need(len(items)==1 and items[0].get(attr)==key,"unexpected "+path)
    seq=get("Sequence","ObjectUID",SEQ); group=oid("AudioTrackGroup","82"); track=get("AudioClipTrack","ObjectUID",TRACK)
    chain=oid("AudioComponentChain","100");fader=oid("AudioFader","126");par=oid("AudioComponentParam","153")
    need(seq.findtext("Name")=="Seq A" and track.findtext("ClipTrack/Track/Index")=="0" and
         track.find("ClipTrack/Track/IsMuted") is None,"unexpected sequence or video-style mute switch")
    edge(seq,"TrackGroups/TrackGroup[@Index='1']/Second","ObjectRef","82")
    edge(group,"TrackGroup/Tracks/Track[@Index='0']","ObjectURef",TRACK)
    edge(track,"AudioTrack/ComponentOwner/Components","ObjectRef","100")
    edge(chain,"ComponentChain/Components/Component[@Index='0']","ObjectRef","126")
    need([x.attrib for x in fader.findall("AudioComponent/Component/Params/Param")]==
         [{"Index":"0","ObjectRef":"152"},{"Index":"1","ObjectRef":"153"}],"unknown fader slots")
    volume=oid("AudioComponentParam","152");need(volume.findtext("Name")=="Volume","wrong sibling parameter")
    item=oid("AudioClipTrackItem","99")
    edge(track,"ClipTrack/ClipItems/TrackItems/TrackItem","ObjectRef","99")
    expected={"unmuted":[("Name","Mute"),("RangeLocked","false")],
              "muted":[("StartKeyframe",KEY),("CurrentValue","true"),("Name","Mute"),("RangeLocked","false")]}
    need(par.attrib=={"ObjectID":"153","ClassID":CLASS,"Version":"10"} and
         [(n.tag,n.text) for n in par]==expected[state] and not any(n.attrib or len(n) for n in par),
         "uncharacterized or automated fader")
    need(sum(n.get("ObjectRef")=="153" for n in root.iter())==1,"shared Mute parameter")
    rows=G["track_fader_mutes"](root)
    need(rows==([{"sequence_uid":SEQ,"track_index":0,"track_uid":TRACK,"fader_id":"126","parameter_id":"153",
                  "placements":1}] if state=="muted" else []),"wrong active mixer graph")
    need(xml.count(HEADER)==1,"ambiguous literal parameter")
    start=xml.index(HEADER)+len(HEADER)
    end=xml.index(b"\t</AudioComponentParam>",start)+len(b"\t</AudioComponentParam>")
    need(xml[start:end].endswith(ANCHOR),"unexpected parameter serialization")
    stop=end-len(ANCHOR)
    record=xml[start:stop]
    need(record==(("\t\t<StartKeyframe>"+KEY+"</StartKeyframe>\n\t\t<CurrentValue>true</CurrentValue>\n").encode()
         if state=="muted" else b""),"unexpected literal state")
    authority=tuple(ET.tostring(n) for n in (seq,group,track,chain,fader,volume,item))
    return start,stop,authority


def run(mode,src,ref,out,pin,old,track):
    need(mode in ("edit","verify") and out.parent.resolve()==src.parent.resolve() and
         out.name.startswith("VGit-scratch-") and out.suffix==".prproj","use a disposable sibling")
    raw,xml=F["read"](src); donor,other=F["read"](ref); dp=sha(donor)
    need(track==TRACK and sha(raw)==pin and pin in PINS and dp in PINS and dp!=pin and old==PINS[pin],
         "wrong track, source, donor, or expected state")
    new=PINS[dp]
    a,b,owner=shape(xml,old);c,d,peer=shape(other,new)
    need(owner==peer,"independent owner chains differ")
    patch=other[c:d]; changed=xml[:a]+patch+xml[b:]
    x,y,checkowner=shape(changed,new)
    need(checkowner==owner and (x,y)==(a,a+len(patch)),"owner graph or span changed")
    if mode=="edit":
        need(F["read"](ref)[0]==donor,"donor changed")
        F["O"]["publish_copy"](src,out,raw,changed)
    need(out.is_file() and not out.is_symlink() and not os.path.samefile(src,out) and not os.path.samefile(ref,out),
         "must verify an independent disposable copy")
    stored,actual=F["read"](out)
    need(actual==changed and F["read"](src)[0]==raw and F["read"](ref)[0]==donor,"file mismatch")
    return {"scope":"offline transfer of fixture-pair Audio 1 track fader mute","sequenceUID":SEQ,"trackUID":TRACK,
        "faderObjectID":126,"parameterObjectID":153,"before":old,"after":new,"removedBytes":b-a,"insertedBytes":len(patch),
        "untouchedPrefixBytes":a,"untouchedSuffixBytes":len(xml)-b,"sourceSHA256":pin,"donorSHA256":dp,
        "outputSHA256":sha(stored),"absoluteXMLMatchesDonor":actual==other,"nativeReopenVerified":False,"nativeRenderVerified":False}


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("mode",choices=("edit","verify"));p.add_argument("source",type=Path)
    p.add_argument("--reference",required=True,type=Path);p.add_argument("--scratch",required=True,type=Path)
    p.add_argument("--reviewed-sha256",required=True);p.add_argument("--track-uid",required=True)
    p.add_argument("--expect",required=True,choices=PINS.values())
    a=p.parse_args()
    try:print(json.dumps(run(a.mode,a.source,a.reference,a.scratch,a.reviewed_sha256,a.expect,a.track_uid),indent=2))
    except (ValueError,OSError,ET.ParseError,zlib.error) as e:sys.exit(str(e))
