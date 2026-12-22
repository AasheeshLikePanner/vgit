#!/usr/bin/env python3
"""Disposable native-file video-only end trim using two independently saved Premiere fixtures."""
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
sha=lambda data:hashlib.sha256(data).hexdigest()
PINS={"85fa22f44e1b9770eaee2af9c165143fe704e671b4e260d82d45f9cdeaf20e8f":70,
      "b5d28adfc75c192b68298b115ada4e5d060e7f46684cfd9dd71e3bb62b83ad0f":60}
FRAME=8475667200
SEQ="aa2443f9-40e9-4463-ae38-fb44acc677c3"
NEST="9c19c828-f5f5-4cf2-a82a-ebe25a1a15e2"
V1="6ebedbf5-b08f-44cc-97d5-de8bb43bc837"
A1="3184e1a3-b664-4002-b92c-4b51dd9b63e9"


def locate(xml,frames):
    root=ET.fromstring(xml)
    def one(path):
        ns=root.findall(path);need(len(ns)==1,"unexpected or ambiguous graph: "+path);return ns[0]
    seq=one("Sequence[@ObjectUID='"+SEQ+"']")
    need(seq.findtext("Name")=="Seq B" and len(seq.findall("TrackGroups/TrackGroup/Second[@ObjectRef='86']"))==1
         and len(seq.findall(".//Links/Link[@ObjectRef='84']"))==1,"wrong timeline")
    group=one("VideoTrackGroup[@ObjectID='86']")
    need(group.findtext(".//FrameRate")==str(FRAME) and len(group.findall("TrackGroup/Tracks/Track[@Index='0'][@ObjectURef='"+V1+"']"))==1,
         "unexpected sequence timebase or track")
    track=one("VideoClipTrack[@ObjectUID='"+V1+"']")
    need([e.attrib for e in track.findall("ClipTrack/ClipItems/TrackItems/TrackItem")]==
         [{"Index":"0","ObjectRef":"95"},{"Index":"1","ObjectRef":"98"}] and
         not track.findall("ClipTrack/TransitionItems/TrackItems/TrackItem"),"wrong video arrangement")
    need([e.get("ObjectRef") for e in one("Link[@ObjectID='84']").iter("TrackItem")]==["95","96"],"linked audio differs")
    one("AudioClipTrack[@ObjectUID='"+A1+"']/ClipTrack/ClipItems/TrackItems/TrackItem[@Index='0'][@ObjectRef='96']")
    audio=one("AudioClipTrackItem[@ObjectID='96']/ClipTrackItem/TrackItem")
    nxt=one("VideoClipTrackItem[@ObjectID='98']/ClipTrackItem/TrackItem")
    need(audio.find("Start") is None and audio.findtext("End")==str(60*FRAME) and nxt.findtext("Start")==str(70*FRAME),
         "linked audio or neighboring clip differs")
    item=one("VideoClipTrackItem[@ObjectID='95']")
    tick=str(frames*FRAME)
    need(item.find("ClipTrackItem/TrackItem/Start") is None and item.findtext("ClipTrackItem/TrackItem/End")==tick and
         item.find("ClipTrackItem/SubClip[@ObjectRef='113']") is not None, "unexpected timeline range")
    one("SubClip[@ObjectID='113']/Clip[@ObjectRef='144']")
    c=one("VideoClip[@ObjectID='144']")
    need(c.findtext("Clip/ClipID")=="b4ec34c7-6132-4364-b9eb-fcd7d1405645" and c.findtext("Clip/OutPoint")==tick and
         c.findtext("Clip/InPoint")=="0" and c.find("Clip/Source[@ObjectRef='66']") is not None,"nested source extent or ID differs")
    src=one("VideoSequenceSource[@ObjectID='66']")
    need(src.find("SequenceSource/Sequence[@ObjectURef='"+NEST+"']") is not None and
         src.findtext("OriginalDuration")=="1508668761600" and one("Sequence[@ObjectUID='"+NEST+"']").findtext("Name")=="Seq A",
         "wrong source sequence or duration")
    spans=[]
    # Return only literal decimal spans; preserve all tags, indentation and sibling
    # objects. Whole-file input pins bound all other ownership/reference paths.
    for obj,field in ((item,"End"),(c,"OutPoint")):
        header=('<'+obj.tag+' ObjectID="'+obj.get("ObjectID")+'" ').encode()
        need(xml.count(header)==1,"duplicate object literal")
        lo=xml.index(header); hi=xml.index(("</"+obj.tag+">").encode(),lo)
        b=("<"+field+">"+tick+"</"+field+">").encode()
        need(xml.count(b,lo,hi)==1,"ambiguous time value")
        ix=xml.index(b,lo,hi)+len(field)+2;spans.append((ix,ix+len(tick)))
    # Same outer sequence, all track/media/effect/transition/audio objects, links
    # and subclips as donor. Leave different project UI/revision records untouched.
    graph=tuple(ET.tostring(n) for n in root if n.tag.startswith(("Video","Audio")) or n.tag in ("Link","SubClip") or n is seq)
    return spans,graph


def run(mode,source,donor,out,digest,old):
    need(mode in ("edit","verify") and out.name.startswith("VGit-scratch-") and out.suffix==".prproj" and
         out.parent.resolve()==source.parent.resolve(),"requires disposable sibling output")
    raw,xml=F["read"](source);peer,ref=F["read"](donor);other=sha(peer)
    need(digest==sha(raw) and digest in PINS and other in PINS and digest!=other and old==PINS[digest],
         "requires the two distinct reviewed inputs and exact expected frame")
    new=PINS[other];left,_=locate(xml,old);right,independent=locate(ref,new)
    (a,b),(c,d)=left;(w,x),(y,z)=right;need(b<c,"unexpected field order")
    keep=(xml[:a],xml[b:c],xml[d:])
    expected=keep[0]+ref[w:x]+keep[1]+ref[y:z]+keep[2]
    need(locate(expected,new)[1]==independent,"timeline or linked media graph differs from independent save")
    if mode=="edit":F["O"]["publish_copy"](source,out,raw,expected)
    need(out.is_file() and not out.is_symlink() and not os.path.samefile(source,out) and not os.path.samefile(donor,out),
         "scratch must be independent from both inputs")
    saved,actual=F["read"](out)
    need(actual==expected and F["read"](source)[0]==raw and F["read"](donor)[0]==peer,"unclassified change in scratch or input")
    return dict(scope="one pinned offline video-only nested tail trim",sequence="Seq B",sourceSequence="Seq A",videoClipItem="95",videoClip="144",
                fromEndFrame=old,toEndFrame=new,nextClipStartFrame=70,linkedAudioEndFrame=60,gapAfterFrames=70-new,
                unchangedXmlBytesOutsideTwoValues=sum(map(len,keep)),independentSavedTimelineMatches=True,sourceSHA256=digest,
                referenceSHA256=other,scratchSHA256=sha(saved),nativeReopenVerified=False,nativeRenderVerified=False)

if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("mode",choices=("edit","verify"));p.add_argument("source",type=Path)
    p.add_argument("--reference",type=Path,required=True);p.add_argument("--scratch",type=Path,required=True)
    p.add_argument("--reviewed-sha256",required=True);p.add_argument("--expect-end-frame",type=int,choices=(60,70),required=True)
    a=p.parse_args()
    try:print(json.dumps(run(a.mode,a.source,a.reference,a.scratch,a.reviewed_sha256,a.expect_end_frame),indent=2))
    except (ValueError,OSError,ET.ParseError,zlib.error) as e:sys.exit(str(e))
