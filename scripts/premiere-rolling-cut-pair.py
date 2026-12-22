#!/usr/bin/env python3
"""One offline, independently saved two-video rolling edit, preserving the original linked-audio graph."""
import argparse
from copy import deepcopy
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
PINS={"61ebd1630caad319d498b638e272238ef645789b58c1480f4b1fd0a7408e54a3":60,
      "14fe04999b79430011f39853225d8f465fe39fb13a45b94fda9c659ef26c9e67":70}
FRAME=8475667200
SEQ="aa2443f9-40e9-4463-ae38-fb44acc677c3"
NEST="9c19c828-f5f5-4cf2-a82a-ebe25a1a15e2"
TRACKS=(("Video","6ebedbf5-b08f-44cc-97d5-de8bb43bc837","86","66"),
        ("Audio","3184e1a3-b664-4002-b92c-4b51dd9b63e9","87","63"))
KEYS=(("b4ec34c7-6132-4364-b9eb-fcd7d1405645","d725f36b-d66b-4951-959e-4c1e9d28acad"),
      ("3a43f44a-59cb-4e5f-acd7-b01af3a8bed6","ec17a912-b616-48cd-b55c-a2bdd0ef0ba3"))
ROLES=("item","subclip","clip","chain")


def observed(xml,cut):
    root=ET.fromstring(xml)
    ids={}
    for n in root:
        if n.get("ObjectID"):
            key=n.get("ObjectID");need(key not in ids,"duplicate ID");ids[key]=n
    def obj(key,tag):
        need(key in ids and ids[key].tag==tag,"incorrect typed owner");return ids[key]
    def ref(e,path):
        es=e.findall(path);need(len(es)==1 and "ObjectRef" in es[0].attrib,"broken ownership "+path);return es[0].get("ObjectRef")
    def one(path):
        hits=root.findall(path);need(len(hits)==1,"wrong sequence or track");return hits[0]
    seq=one("Sequence[@ObjectUID='"+SEQ+"']")
    need(seq.findtext("Name")=="Seq B" and [e.get("ObjectRef") for e in seq.findall(".//Links/Link")]==["84","85"],"wrong link table")
    known={}; records=[]; clips={};spans={}
    for ti,(kind,uid,grp,media) in enumerate(TRACKS):
        need(len(seq.findall("TrackGroups/TrackGroup/Second[@ObjectRef='"+grp+"']"))==1,"misplaced group")
        group=obj(grp,kind+"TrackGroup")
        need(len(group.findall("TrackGroup/Tracks/Track[@Index='0'][@ObjectURef='"+uid+"']"))==1,"misplaced track")
        if kind=="Video":need(group.findtext(".//FrameRate")==str(FRAME),"unexpected frame rate")
        mediaobj=obj(media,kind+"SequenceSource")
        need(mediaobj.find("SequenceSource/Sequence[@ObjectURef='"+NEST+"']") is not None and mediaobj.findtext("OriginalDuration")==str(178*FRAME),
             "nested source duration or identity differs")
        t=one(kind+"ClipTrack[@ObjectUID='"+uid+"']")
        entries=t.findall("ClipTrack/ClipItems/TrackItems/TrackItem")
        need([e.get("Index") for e in entries]==["0","1"] and not t.findall("ClipTrack/TransitionItems/TrackItems/TrackItem"),
             "unexpected slot or transition")
        for j,q in enumerate(entries):
            item=obj(q.get("ObjectRef"),kind+"ClipTrackItem")
            sub=obj(ref(item,"ClipTrackItem/SubClip"),"SubClip");cl=obj(ref(sub,"Clip"),kind+"Clip")
            chain=obj(ref(item,"ClipTrackItem/ComponentOwner/Components"),kind+"ComponentChain")
            need(cl.findtext("Clip/ClipID")==KEYS[ti][j] and ref(cl,"Clip/Source")==media and
                 sub.find("MasterClip[@ObjectURef='bd8a254f-43ec-41c0-a4ac-40a956a7876e']") is not None,"wrong stable clip")
            start,end=((0,cut),(cut,178))[j] if ti==0 else ((0,60),(60,178))[j]
            need(item.findtext("ClipTrackItem/TrackItem/Start")== (None if j==0 else str(start*FRAME)) and
                 item.findtext("ClipTrackItem/TrackItem/End")==str(end*FRAME) and
                 cl.findtext("Clip/InPoint")==str(start*FRAME) and cl.findtext("Clip/OutPoint")==str(end*FRAME),"invalid edit/source range")
            clips[ti,j]=item.get("ObjectID")
            for name,element in zip(ROLES,(item,sub,cl,chain)):
                oid=element.get("ObjectID");need(oid not in known,"shared edited objects")
                known[oid]=f"{kind}:{KEYS[ti][j]}:{name}";records.append(element)
            if ti==0:
                for obj_,tag in ((item,"End" if j==0 else "Start"),(cl,"OutPoint" if j==0 else "InPoint")):
                    head=('<'+obj_.tag+' ObjectID="'+obj_.get("ObjectID")+'" ').encode()
                    need(xml.count(head)==1,"ambiguous serialized object");l=xml.index(head);h=xml.index(("</"+obj_.tag+">").encode(),l)
                    literal=f"<{tag}>{cut*FRAME}</{tag}>".encode();need(xml.count(literal,l,h)==1,"ambiguous field")
                    a=xml.index(literal,l,h)+len(tag)+2;spans[j,tag]=(a,a+len(str(cut*FRAME)))
    for i in (0,1):
        link=obj(str(84+i),"Link")
        ns=list(link.iter("TrackItem"))
        need([n.get("Index") for n in ns]==["0","1"] and {n.get("ObjectRef") for n in ns}=={clips[0,i],clips[1,i]},
             "link does not join the expected stable audio/video pair")
    # Local IDs differ between saves. This mapping is only for comparing the
    # 16 already-identified typed records; NO donor ID is copied to the output.
    canonical=[]
    for original in records:
        el=deepcopy(original)
        for n in el.iter():
            for attr in ("ObjectID","ObjectRef"):
                if n.get(attr) in known:n.set(attr,known[n.get(attr)])
        canonical.append(ET.tostring(el))
    return spans,tuple(canonical)


def run(mode,src,donor,out,pin,old):
    need(mode in ("edit","verify") and out.name.startswith("VGit-scratch-") and out.suffix==".prproj" and
         out.parent.resolve()==src.parent.resolve(),"use sibling scratch")
    raw,xml=F["read"](src);peer,ref=F["read"](donor);other=sha(peer)
    need(pin==sha(raw) and pin in PINS and other in PINS and other!=pin and PINS[pin]==old,"expected two different pinned saves and reviewed boundary")
    new=PINS[other];left,_=observed(xml,old);right,target=observed(ref,new)
    parts=[];pos=0;kept=0
    for key,(l,h) in sorted(left.items(),key=lambda kv:kv[1]):
        need(l>=pos,"overlapping fields")
        a,b=right[key];parts.extend((xml[pos:l],ref[a:b]));kept+=l-pos;pos=h
    parts.append(xml[pos:]);kept+=len(xml)-pos;expected=b"".join(parts)
    need(observed(expected,new)[1]==target,"normalized edited/linked records do not match donor")
    if mode=="edit":F["O"]["publish_copy"](src,out,raw,expected)
    need(out.is_file() and not out.is_symlink() and not os.path.samefile(src,out) and not os.path.samefile(donor,out),"requires independent scratch")
    written,actual=F["read"](out)
    need(actual==expected and F["read"](src)[0]==raw and F["read"](donor)[0]==peer,"scratch or original changed")
    return dict(scope="pinned offline video rolling cut",fromFrame=old,toFrame=new,unchangedAudioCutFrame=60,
                unchangedTrackEndFrame=178,fieldsTransferred=len(left),stableClipIDs=KEYS,
                unchangedXmlBytesOutsideFields=kept,sourceSHA256=pin,referenceSHA256=other,outputSHA256=sha(written),
                nativeReopenVerified=False,nativeRenderVerified=False)


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("mode",choices=("edit","verify"));p.add_argument("source",type=Path)
    p.add_argument("--reference",type=Path,required=True);p.add_argument("--scratch",type=Path,required=True)
    p.add_argument("--reviewed-sha256",required=True);p.add_argument("--expect-cut-frame",type=int,choices=(60,70),required=True)
    a=p.parse_args()
    try:print(json.dumps(run(a.mode,a.source,a.reference,a.scratch,a.reviewed_sha256,a.expect_cut_frame),indent=2))
    except (ValueError,OSError,zlib.error,ET.ParseError) as e:sys.exit(str(e))
