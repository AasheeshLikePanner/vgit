#!/usr/bin/env python3
"""Compare the two known saves, or restore the earlier static Level on an independent scratch copy."""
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
A=F["A"];need=F["need"]
sha=lambda b:hashlib.sha256(b).hexdigest()
STATIC=A["SOURCE"];KEYED="bea6f5656304081739cbb3becbdcb0c7dad2308558178f37dc8e37ece2ac9ea2"
HEADER=('<AudioComponentParam ObjectID="172" ClassID="'+A["PARAM_CLASS"]+'" Version="10">').encode()
SEQ="9c19c828-f5f5-4cf2-a82a-ebe25a1a15e2";TRACK="883f2bfb-7059-4759-955e-86d174309a2d"
CLIP="40fa5f43-33c0-4a3a-b889-463bee037f2e"


def record(xml,keyed):
    root=ET.fromstring(xml);F["index_graph"](root)
    def one(path):
        n=root.findall(path);need(len(n)==1,"missing/ambiguous "+path);return n[0]
    key=one("AudioComponentParam[@ObjectID='172']")
    names=["StartKeyframe","CurrentValue","Keyframes" if keyed else "IsTimeVarying","Name"]
    if keyed:names.append("Timestamp")
    names.append("UnitsString")
    need([n.tag for n in key]==names and not any(n.attrib or len(n) for n in key),"unknown scalar record")
    raw=A["ORIGINAL"]
    need(key.findtext("Name")=="Level" and key.findtext("UnitsString")=="dB" and
         key.findtext("StartKeyframe")==A["TICK"]+","+raw[0]+",0,0,0,0,0,0" and key.findtext("CurrentValue")==raw[1],
         "different underlying static scalar")
    keys=[]
    if keyed:
        s=key.findtext("Keyframes",""); entries=s.removesuffix(";").split(";")
        need(s.endswith(";") and len(entries)==2 and key.findtext("Timestamp")=="8429183871500","unknown keys or timestamp")
        for entry in entries:
            parts=entry.split(",");need(len(parts)==8,"unknown tuple")
            keys.append({"rawTicks":parts[0],"rawValue":parts[1],"remainingRawFields":parts[2:]})
        need([(x["rawTicks"],x["rawValue"]) for x in keys]==[("254016000000","0.20000000298"),("508032000000","0.800000011921")],
             "wrong witnessed keys")
    else:
        need(key.findtext("IsTimeVarying")=="false","not static")
        A["placement"](xml,raw)
    seq=one("Sequence[@ObjectUID='"+SEQ+"']")
    one("Sequence[@ObjectUID='"+SEQ+"']/TrackGroups/TrackGroup/Second[@ObjectRef='82']")
    one("AudioTrackGroup[@ObjectID='82']/TrackGroup/Tracks/Track[@Index='0'][@ObjectURef='"+TRACK+"']")
    one("AudioClipTrack[@ObjectUID='"+TRACK+"']/ClipTrack/ClipItems/TrackItems/TrackItem[@Index='0'][@ObjectRef='99']")
    clip=one("AudioClipTrackItem[@ObjectID='99']")
    need(seq.findtext("Name")=="Seq A" and clip.findtext("ID")==CLIP,"wrong placement identity")
    owner=tuple(ET.tostring(one(tag+"[@ObjectID='"+num+"']")) for tag,num in
        (("AudioTrackGroup","82"),("AudioClipTrackItem","99"),("AudioComponentChain","124"),("SubClip","125"),
         ("AudioFilterComponent","151"),("AudioClip","152"),("AudioComponentParam","171"),("SecondaryContent","173"),("AudioMediaSource","60")))
    need(xml.count(HEADER)==1,"ambiguous record")
    lo=xml.index(HEADER);stop=b"</AudioComponentParam>";hi=xml.index(stop,lo)+len(stop)
    return lo,hi,owner,keys


def run(mode,source,reference,pin,out=None):
    raw,xml=F["read"](source);donor,other=F["read"](reference)
    dp=sha(donor)
    need(pin==sha(raw) and {pin,dp}=={STATIC,KEYED},"need two distinct pinned saves, correct source digest")
    need(mode in ("compare","restore-static","verify-static"),"unknown operation")
    old_keyed=pin==KEYED
    a,b,owner,old=record(xml,old_keyed);c,d,peer,new=record(other,not old_keyed)
    need(owner==peer,"different clip/fader/neighbor/source state")
    # Drop no other part of the project. Only the independently saved, complete
    # earlier parameter may be restored. We do not mint or transplant session timestamps.
    if old_keyed:keyedxml=xml; unkeyedrecord=other[c:d];u,v=a,b
    else:keyedxml=other; unkeyedrecord=xml[a:b];u,v=c,d
    restored=keyedxml[:u]+unkeyedrecord+keyedxml[v:]
    A["placement"](restored,A["ORIGINAL"])
    x,y,updated,_=record(restored,False)
    need(updated==owner and restored[x:y]==unkeyedrecord,"failed restored readback")
    report={"scope":"fixture pair only; raw saved automation, no audible curve","sequence":"Seq A","sequenceUID":SEQ,
            "trackUID":TRACK,"clipUID":CLIP,"parameterObjectID":"172","beforeState":"keyed" if old_keyed else "static",
            "afterReferenceState":"static" if old_keyed else "keyed","beforeKeys":old,"afterReferenceKeys":new,
            "sameStartScalar":A["ORIGINAL"][0],"sameCurrentScalar":A["ORIGINAL"][1],
            "otherDecodedXMLIdentical":xml[:a]+xml[b:]==other[:c]+other[d:],"sourceSHA256":pin,"referenceSHA256":dp,
            "nativeReopenVerified":False,"nativeRenderVerified":False}
    if mode=="compare":
        need(out is None,"compare takes no destination")
    else:
        need(old_keyed and out is not None and out.name.startswith("VGit-scratch-") and out.suffix==".prproj" and
             out.parent.resolve()==source.parent.resolve(),"only keyed-to-static into a disposable sibling is supported")
        if mode=="restore-static":
            need(F["read"](reference)[0]==donor,"reference changed")
            F["O"]["publish_copy"](source,out,raw,restored)
        need(out.is_file() and not out.is_symlink() and not os.path.samefile(source,out) and
             not os.path.samefile(reference,out),"not an independent copy")
        result,actual=F["read"](out)
        need(actual==restored,"unexpected scratch bytes")
        report.update(scratchSHA256=sha(result),untouchedPrefixBytes=u,untouchedSuffixBytes=len(keyedxml)-v,
                      resultParameterMatchesOriginalStaticRecord=True)
    need(F["read"](source)[0]==raw and F["read"](reference)[0]==donor,"source or reference changed")
    return report


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("mode",choices=("compare","restore-static","verify-static"))
    p.add_argument("source",type=Path);p.add_argument("--reference",type=Path,required=True)
    p.add_argument("--reviewed-sha256",required=True);p.add_argument("--scratch",type=Path)
    a=p.parse_args()
    try:print(json.dumps(run(a.mode,a.source,a.reference,a.reviewed_sha256,a.scratch),indent=2))
    except (ValueError,OSError,ET.ParseError,zlib.error) as err:sys.exit(str(err))
