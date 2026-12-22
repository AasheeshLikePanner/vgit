#!/usr/bin/env python3
"""Two Adobe lesson saves and their dry music: five transition links, not a rendered mix."""
import argparse
import array
from fractions import Fraction as F
import gzip
import hashlib
import json
from math import ceil,floor
from pathlib import Path
import sys
import wave
import xml.etree.ElementTree as ET

AUDIO="0f84de1069e7d0f3d7cc73f95739c0a6094dfc58303aa4e4cba7a1965831bb4b"
COLOR="935a0b9e9ad0c63e7dc20a9c14b8ca5571db290c6a2219e065e6d3c079d115ca"
A2="9d2edb31-b9b7-4c8f-81c0-845103ecfd36"
SEQ="c64d82cd-533d-4aa7-8847-c8d8d906a92e"
NEST="2b73d893-d1ef-42ab-86bb-f26b9b8628e5"
TR="3194bf8d-b6ec-4457-9327-74b232495186"
WAV="In-The-Electronic-Cloud---Loop_AdobeStock_676139648.wav"
WAVSHA="a45c85b8fcee9e742e2fa15b18c776ebea75a567085853fcc49aa8e2c4abbcbb"
T=254016000000
def need(ok,msg):
    if not ok:raise ValueError(msg)
def pin(path,n,h):
    need(path.is_file() and path.stat().st_size==n,"wrong fixture size")
    b=path.read_bytes();need(hashlib.sha256(b).hexdigest()==h,"wrong fixture revision");return b
def one(nodes):
    need(len(nodes)==1,"missing or ambiguous native graph edge");return nodes[0]
def read_stage(root):
    ids={n.get("ObjectID"):n for n in root if n.get("ObjectID")}
    uids={n.get("ObjectUID"):n for n in root if n.get("ObjectUID")}
    def follow(x,path,kind,uid=False):
        edge=one(x.findall(path));tab,attr=(uids,"ObjectURef") if uid else (ids,"ObjectRef")
        y=tab.get(edge.get(attr));need(y is not None and y.tag==kind,"wrong target for "+path);return y
    def track(s,idx):
        groups=[ids[n.get("ObjectRef")] for n in s.findall("TrackGroups/TrackGroup/Second")]
        group=one([g for g in groups if g.tag=="AudioTrackGroup"])
        return follow(group,"TrackGroup/Tracks/Track[@Index='"+str(idx)+"']","AudioClipTrack",True)
    def ordered(t,path,kind):
        refs=t.findall("ClipTrack/"+path+"/TrackItems/TrackItem")
        need([i.get("Index") for i in refs]==[str(i) for i in range(len(refs))],"wrong slot order")
        out=[ids[n.get("ObjectRef")] for n in refs]
        need(all(x is not None and x.tag==kind for x in out),"wrong item type")
        return out
    return uids,follow,track,ordered
def map_joins(root):
    uids,follow,track,ordered=read_stage(root);t=track(uids[SEQ],1);need(t.get("ObjectUID")==A2,"wrong main track")
    main=one(ordered(t,"ClipItems","AudioClipTrackItem")).find("ClipTrackItem")
    s=follow(main,"SubClip","SubClip");need(s.findtext("Name")==WAV,"wrong main source")
    remix=follow(s,"Clip","RemixClip")
    src=follow(remix,"AudioClip/Clip/Source","AudioSequenceSource")
    parent_in=int(remix.findtext("AudioClip/Clip/InPoint"));parent_out=int(remix.findtext("AudioClip/Clip/OutPoint"))
    inner=follow(src,"SequenceSource/Sequence","Sequence",True)
    need(inner.get("ObjectUID")==NEST and inner.findtext("Name")=="Auto Reframe","wrong nested source")
    tr=track(inner,0);need(tr.get("ObjectUID")==TR,"wrong nested track")
    clips=ordered(tr,"ClipItems","AudioClipTrackItem");trans=ordered(tr,"TransitionItems","AudioTransitionTrackItem")
    need(len(clips)==6 and len(trans)==5,"unexpected number of nested placements/joins")
    bounds=[]
    for clip in clips:
        it=clip.find("ClipTrackItem");sub=follow(it,"SubClip","SubClip");ac=follow(sub,"Clip","AudioClip")
        source=follow(ac,"Clip/Source","AudioMediaSource");media=follow(source,"MediaSource/Media","Media",True)
        need(source.get("ObjectID")=="656" and media.findtext("Title")==sub.findtext("Name")==WAV and
             int(source.findtext("OriginalDuration"))==96*T,"wrong underlying music")
        start,end=int(it.findtext("TrackItem/Start","0")),int(it.findtext("TrackItem/End"))
        i,o=int(ac.findtext("Clip/InPoint")),int(ac.findtext("Clip/OutPoint"))
        need(end-start==o-i>0 and 0<=i<o<=96*T,"inconsistent source and sequence trims")
        bounds.append((start,end,i,o))
    rows=[]
    for n,trn in enumerate(trans):
        ident=trn.get("ObjectID");left,right=clips[n:n+2];l,r=bounds[n:n+2]
        need([e.get("ObjectRef") for e in left.findall("ClipTrackItem/TailTransition")]==[ident] and
             [e.get("ObjectRef") for e in right.findall("ClipTrackItem/HeadTransition")]==[ident],"wrong adjacent transition edge")
        q=trn.find("TransitionTrackItem");a,b=(int(q.findtext("TrackItem/"+k)) for k in ("Start","End"))
        cut=a+int(q.findtext("Alignment"))
        need(q.findtext("MatchName")==q.findtext("DisplayName")=="Constant Power" and
             q.findtext("HasIncomingClip")==q.findtext("HasOutgoingClip")=="true","wrong transition type")
        need(parent_in<=a<cut<b<=parent_out and l[0]<=a<l[1]==cut==r[0]<b<=r[1],"cut or links are off the witnessed boundary")
        # Only intervals wholly inside their own trim. Do not invent mixer handles
        # beyond the cut or assume how this curve interpolates overlapping sources.
        left_src=(l[3]-(cut-a),l[3]);right_src=(r[2],r[2]+(b-cut))
        rows.append(dict(id=ident,leftClip=left.findtext("ID"),rightClip=right.findtext("ID"),
            startTicks=a,cutTicks=cut,endTicks=b,cutIn44k1Samples=str(F(cut*44100,T)),
            leftSourceTicks=left_src,rightSourceTicks=right_src))
    return rows
def check_before(root):
    uids,follow,track,ordered=read_stage(root);t=track(uids[SEQ],1)
    need(t.get("ObjectUID")==A2 and not root.findall("RemixClip") and not root.findall("AudioTransitionTrackItem") and
         NEST not in uids,"not the early audio lesson")
    names=[follow(i.find("ClipTrackItem"),"SubClip","SubClip").findtext("Name") for i in ordered(t,"ClipItems","AudioClipTrackItem")]
    need(names==["Intro-Boom.wav","Outro audio.wav"] and any(m.findtext("Title")==WAV for m in root.findall("Media")),
         "different early stage or missing bin source")

def probe(a,b,wav):
    old=ET.fromstring(gzip.decompress(pin(a,48995,AUDIO)));new=ET.fromstring(gzip.decompress(pin(b,61763,COLOR)))
    check_before(old);rows=map_joins(new);pin(wav,16947062,WAVSHA)
    with wave.open(str(wav),"rb") as f:
        need(f.getparams()[:4]==(2,2,44100,4233600),"wrong PCM geometry")
        for row in rows:
            for side in ("left","right"):
                lo,hi=row[side+"SourceTicks"];start,end=ceil(F(lo*44100,T)),floor(F(hi*44100,T))
                f.setpos(start);raw=array.array("h");raw.frombytes(f.readframes(end-start))
                if sys.byteorder=="big":raw.byteswap()
                channels=[raw[0::2],raw[1::2]];peaks=[max(abs(x) for x in ch) for ch in channels]
                need(len(raw)==2*(end-start) and min(peaks)>1000 and all(sum(v!=0 for v in ch)>len(ch)//2 for ch in channels),
                     "in-trim side lacks witnessed source signal")
                row[side+"CompleteSourceFrames"]=end-start;row[side+"PeakS16"]=peaks
    return {"scope":"dry source and saved transition adjacency; no rendered or audible-mix equivalence",
            "sameMainSequence":SEQ,"beforeMusicInBinOnlyOnComparedTrack":True,"nestedSequence":NEST,
            "joins":rows,"referenceMixAvailable":False,"nativeRenderVerified":False}

if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    for n in ("before","after","music"):p.add_argument(n,type=Path)
    a=p.parse_args();print(json.dumps(probe(a.before,a.after,a.music),indent=2))
