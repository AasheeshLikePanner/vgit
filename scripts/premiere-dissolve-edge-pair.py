#!/usr/bin/env python3
"""Transfer only one pinned Additive Dissolve's head/tail placement; never edit an original."""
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
need=F["need"]
sha=lambda b: hashlib.sha256(b).hexdigest()
PINS={"b52c419dfaa1d8823ef2a8c82165ea8d99c54ff544ad8edbc28e45e4777ef790":"head",
      "a3d8a88e2514026f956059779aefcc8da6313bb7d4f56582478fc4827c150f8c":"tail"}
TRACK="580c9a07-45d5-442f-9b2b-832e4b958f10"
SEQ="9c19c828-f5f5-4cf2-a82a-ebe25a1a15e2"
DUR=245794348800
END=1262874412800


def literal(xml, fragment, start, stop):
    need(xml.count(fragment,start,stop)==1,"unknown/ambiguous saved layout")
    at=xml.index(fragment,start,stop)
    return at,at+len(fragment)


def observed(xml, edge):
    root=ET.fromstring(xml)
    def one(path):
        matches=root.findall(path);need(len(matches)==1,"wrong or ambiguous owner: "+path);return matches[0]
    seq=one("Sequence[@ObjectUID='"+SEQ+"']")
    need(seq.findtext("Name")=="Seq A" and len(seq.findall("TrackGroups/TrackGroup/Second[@ObjectRef='81']"))==1,"wrong sequence")
    one("VideoTrackGroup[@ObjectID='81']/TrackGroup/Tracks/Track[@Index='0'][@ObjectURef='"+TRACK+"']")
    t=one("VideoClipTrack[@ObjectUID='"+TRACK+"']")
    for kind,oid in (("ClipItems","98"),("TransitionItems","99")):
        need([n.attrib for n in t.findall("ClipTrack/"+kind+"/TrackItems/TrackItem")]==[{"Index":"0","ObjectRef":oid}],
             "unknown track occupants")
    clip=one("VideoClipTrackItem[@ObjectID='98']")
    node=one("VideoTransitionTrackItem[@ObjectID='99']")
    one("SubClip[@ObjectID='124']/Clip[@ObjectRef='151']")
    need(clip.find("ClipTrackItem/SubClip[@ObjectRef='124']") is not None and clip.findtext("ClipTrackItem/TrackItem/End")==str(END)
         and clip.find("ClipTrackItem/TrackItem/Start") is None, "unexpected clip extent")
    attachment=edge.title()+"Transition"
    one("VideoClipTrackItem[@ObjectID='98']/ClipTrackItem/"+attachment+"[@ObjectRef='99']")
    need(sum(n.get("ObjectRef")=="99" for n in root.iter())==2,"transition is shared or ambiguously owned")
    tr=node.find("TransitionTrackItem")
    need(tr is not None and tr.findtext("MatchName")=="ADBE Additive Dissolve" and
         tr.findtext("DisplayName")=="Additive Dissolve (Legacy)", "not the characterized transition")
    head=edge=="head"
    st,en=(0,DUR) if head else (END-DUR,END)
    fs,fe=tr.findtext("TrackItem/Start"),tr.findtext("TrackItem/End")
    alignment=str(0 if head else DUR)
    outgoing,incoming=("false","true") if head else ("true","false")
    need(fs==(None if head else str(st)) and fe==str(en) and tr.findtext("Alignment")==alignment and
         (tr.findtext("HasOutgoingClip"),tr.findtext("HasIncomingClip"))==(outgoing,incoming),"inconsistent saved transition")
    ranges=[]
    for obj,oid,parts in ((clip,"98",[('<'+attachment+' ObjectRef="99"/>').encode()]),
        (node,"99",[((b"" if head else (f"<Start>{st}</Start>\n\t\t\t\t").encode())+
                     f"<End>{en}</End>".encode()),
                    f"<Alignment>{alignment}</Alignment>".encode(),
                    f"<HasOutgoingClip>{outgoing}</HasOutgoingClip>".encode(),
                    f"<HasIncomingClip>{incoming}</HasIncomingClip>".encode()])):
        header=('<'+obj.tag+' ObjectID="'+oid+'" ').encode()
        a,_=literal(xml,header,0,len(xml));b=xml.index(("</"+obj.tag+">").encode(),a)
        ranges.extend(literal(xml,part,a,b) for part in parts)
    need(all(h<=l for (_,h),(l,_) in zip(ranges,ranges[1:])),"unordered fields")
    return ranges,(ET.tostring(clip),ET.tostring(node))


def run(mode,source,donor,out,digest,old):
    need(mode in ("edit","verify") and out.name.startswith("VGit-scratch-") and out.suffix==".prproj"
         and out.parent.resolve()==source.parent.resolve(),"use a disposable sibling path")
    raw,xml=F["read"](source);peer,other=F["read"](donor); pin=sha(peer)
    need(digest==sha(raw) and digest in PINS and pin in PINS and pin!=digest and old==PINS[digest],"exact reviewed source and opposite donor required")
    new=PINS[pin];left,_=observed(xml,old);right,dst_graph=observed(other,new)
    parts=[];cursor=0;kept=0
    for (i,j),(k,l) in zip(left,right):
        parts.extend((xml[cursor:i],other[k:l]));kept+=i-cursor;cursor=j
    expected=b"".join([*parts,xml[cursor:]]);kept+=len(xml)-cursor
    need(observed(expected,new)[1]==dst_graph,"complete transition/clip not equal to independently authored donor")
    if mode=="edit":F["O"]["publish_copy"](source,out,raw,expected)
    need(out.is_file() and not out.is_symlink() and not os.path.samefile(source,out) and not os.path.samefile(donor,out),"independent scratch required")
    output,actual=F["read"](out)
    need(actual==expected and F["read"](source)[0]==raw and F["read"](donor)[0]==peer,"unrelated change or stale input")
    return dict(scope="one pinned saved transition placement",sequence="Seq A",trackUID=TRACK,clipObjectID="98",
                transitionObjectID="99",transition="ADBE Additive Dissolve",before=old,after=new,durationTicks=DUR,
                unchangedXmlBytesOutsideFields=kept,sourceSHA256=digest,referenceSHA256=pin,scratchSHA256=sha(output),
                donorClipAndTransitionRecordsMatch=True,nativeReopenVerified=False,nativeRenderVerified=False)


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode",choices=("edit","verify"));p.add_argument("source",type=Path)
    p.add_argument("--reference",type=Path,required=True);p.add_argument("--scratch",type=Path,required=True)
    p.add_argument("--reviewed-sha256",required=True);p.add_argument("--expect",choices=("head","tail"),required=True)
    a=p.parse_args()
    try: print(json.dumps(run(a.mode,a.source,a.reference,a.scratch,a.reviewed_sha256,a.expect),indent=2))
    except (ValueError,OSError,zlib.error,ET.ParseError) as e:sys.exit(str(e))
