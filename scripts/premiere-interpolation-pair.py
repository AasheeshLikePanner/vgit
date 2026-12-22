#!/usr/bin/env python3
"""Experimental offline transfer of ONLY the time interpolation element of a pinned clip pair."""
import argparse
from pathlib import Path
import os
import runpy
import json
import hashlib
import sys
import zlib
import xml.etree.ElementTree as ET

F = runpy.run_path(str(Path(__file__).with_name("premiere-list-scratch-controls.py")))
need = F["need"]
sha = lambda b: hashlib.sha256(b).hexdigest()
PINS = {
    "56c11e19c31384e5ad681ef011646186fb7a1be961882d299d2e4d20739d9c1c": ("blending","29"),
    "df8e129f4da4b9a08a8f2996cbba4077b28b45d8c77aeed908d5e80dc73e077a": ("sampling","35"),
}
CLIP = 'b4ec34c7-6132-4364-b9eb-fcd7d1405645'
TRACK = '6ebedbf5-b08f-44cc-97d5-de8bb43bc837'
SEQ = 'aa2443f9-40e9-4463-ae38-fb44acc677c3'
MASTER = '49ba8429-6c69-4c09-b6dc-c0733973f40f'
ELEMENT = b'\t\t<TimeInterpolationType>1</TimeInterpolationType>\n'
ANCHOR = ('<ClipID>'+CLIP+'</ClipID>\n\t\t</Clip>\n').encode()


def whole(xml, state, counter):
    r=ET.fromstring(xml)
    def exactly(path):
        nodes=r.findall(path);need(len(nodes)==1,"ambiguous or missing "+path);return nodes[0]
    seq=exactly("Sequence[@ObjectUID='"+SEQ+"']")
    need(seq.findtext("Name")=="Seq B" and len(seq.findall("TrackGroups/TrackGroup/Second[@ObjectRef='85']"))==1,
         "unknown sequence/group")
    exactly("VideoTrackGroup[@ObjectID='85']/TrackGroup/Tracks/Track[@Index='0'][@ObjectURef='"+TRACK+"']")
    exactly("VideoClipTrack[@ObjectUID='"+TRACK+"']/ClipTrack/ClipItems/TrackItems/TrackItem[@Index='0'][@ObjectRef='94']")
    exactly("VideoClipTrackItem[@ObjectID='94']/ClipTrackItem/SubClip[@ObjectRef='110']")
    exactly("SubClip[@ObjectID='110']/Clip[@ObjectRef='137']")
    clip=exactly("VideoClip[@ObjectID='137']")
    need(clip.get("Version")=="11" and clip.findtext("Clip/ClipID")==CLIP and
         [e.tag for e in clip]==(["Clip","TimeInterpolationType"] if state=="blending" else ["Clip"])
         and clip.findtext("TimeInterpolationType")==("1" if state=="blending" else None),
         "unknown clip identity or interpolation state")
    exactly("VideoClip[@ObjectID='137']/Clip/Source[@ObjectRef='66']")
    rev=exactly("MasterClip[@ObjectUID='"+MASTER+"']/MasterClipChangeVersion")
    need(rev.text==counter and not list(rev) and not rev.attrib,"unknown sequence revision")
    pos=xml.find(ANCHOR);need(pos>=0 and xml.count(ANCHOR)==1,"ambiguous clip suffix")
    pos+=len(ANCHOR); line=ELEMENT if state=="blending" else b""
    need(xml.startswith(line+b"\t</VideoClip>",pos),"unknown clip serialization")
    token=("<MasterClipChangeVersion>"+counter+"</MasterClipChangeVersion>").encode()
    # Also prove the byte-literal occurrence is unique before using it to compare
    # the two saved projects. The actual output must retain its original counter.
    need(xml.count(token)==1,"ambiguous revision token")
    return pos,len(line),token


def run(mode,src,donor,out,pin,old):
    need(mode in ("edit","verify") and out.name.startswith("VGit-scratch-") and out.suffix==".prproj" and
         out.parent.resolve()==src.parent.resolve(),"use a new sibling VGit-scratch-*.prproj")
    raw,xml=F["read"](src);peer,ref=F["read"](donor)
    other=sha(peer)
    need(sha(raw)==pin and pin in PINS and other in PINS and pin!=other and old==PINS[pin][0],
         "requires the exact two distinct reviewed inputs and expected state")
    state,counter=PINS[pin];new,other_counter=PINS[other]
    at,n,rev=whole(xml,state,counter)
    start,m,donor_rev=whole(ref,new,other_counter)
    # Read actual bytes to transfer; no numeric mode mapping, regenerated XML,
    # or importing someone else's complete VideoClip.
    outxml=xml[:at]+ref[start:start+m]+xml[at+n:]
    whole(outxml,new,counter)
    need(outxml.replace(rev,b"<counter/>",1)==ref.replace(donor_rev,b"<counter/>",1),
         "donor differs anywhere beyond the independently tracked revision")
    if mode=="edit":F["O"]["publish_copy"](src,out,raw,outxml)
    need(out.is_file() and not out.is_symlink() and not os.path.samefile(src,out) and not os.path.samefile(donor,out),
         "must verify a separate scratch file")
    result,actual=F["read"](out)
    need(actual==outxml and F["read"](src)[0]==raw and F["read"](donor)[0]==peer,"scratch or input changed")
    return dict(scope="offline pinned native-file time interpolation pair", sequence="Seq B", clipItem=94, subClip=110,
                videoClip=137, field="TimeInterpolationType", before=state, after=new, byteOffset=at,
                removedXmlBytes=n, addedXmlBytes=m, sourceSHA256=pin,referenceSHA256=other,scratchSHA256=sha(result),
                sourceRevisionPreserved=counter, equalToEntireDonorExceptRevision=True,
                nativeReopenVerified=False,nativeRenderVerified=False)

if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode",choices=("edit","verify"));p.add_argument("source",type=Path)
    p.add_argument("--reference",type=Path,required=True);p.add_argument("--scratch",type=Path,required=True)
    p.add_argument("--reviewed-sha256",required=True);p.add_argument("--expect",choices=("sampling","blending"),required=True)
    a=p.parse_args()
    try:print(json.dumps(run(a.mode,a.source,a.reference,a.scratch,a.reviewed_sha256,a.expect),indent=2))
    except (ValueError,OSError,zlib.error,ET.ParseError) as err:sys.exit(str(err))
