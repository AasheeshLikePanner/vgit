#!/usr/bin/env python3
"""Measure a native rectangle layer against an independent interlaced Premiere export.

No fonts, media paths, application callbacks or private project data are needed.
Only the pinned producer's layer is accepted. Not a renderer for the whole title.
"""
import argparse
import base64
from fractions import Fraction
import gzip
import hashlib
import json
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import xml.etree.ElementTree as ET

import numpy as np


W, H, N = 720, 480, 149
RATE = Fraction(30000,1001)
PINS = {
    "fade-in.prproj":(19751,"948c4c874dba0ca4553f8d508a5fbf5b2c536ea061707c229b12aca9ffb29aa7"),
    "fade-in.mp4":(634259,"94b2da45d2df3d15686d9f239f34e5294c3d829e7abd6a040fe68c9cf19210e8"),
}


def check(value, message):
    if not value:
        raise ValueError(message)


def load(root, name):
    p=root/name
    size, digest=PINS[name]
    check(p.stat().st_size==size,"fixture size mismatch: "+name)
    data=p.read_bytes()
    check(hashlib.sha256(data).hexdigest()==digest,"not the producer fixture: "+name)
    return data


def geometry(project):
    doc=ET.fromstring(gzip.decompress(project))
    by={q.get("ObjectID"):q for q in doc if q.get("ObjectID")}
    def ref(n,key):
        return by[n.find(key).attrib["ObjectRef"]]
    track,=doc.findall("VideoTrackGroup")
    check(track.findtext("FrameRect")=="0,0,720,480" and track.findtext("FieldType")=="2"
          and track.findtext("PixelAspectRatio")=="10,11", "unsupported raster/field order/PAR")
    ticks=int(track.findtext("TrackGroup/FrameRate"))
    check(ticks*RATE==254016000000,"unsupported time base")
    item,=doc.findall("VideoClipTrackItem")
    check(item.findtext(".//TrackItem/Start")=="0" and int(item.findtext(".//TrackItem/End"))==N*ticks,
          "not the complete graphic")
    clip=ref(ref(item,".//SubClip"),"Clip")
    origin=int(clip.findtext("Clip/InPoint"))
    check(int(clip.findtext("Clip/OutPoint"))-origin==N*ticks,"clip slip/retime")
    chain=ref(item,".//ComponentOwner/Components")
    comps=[by[k.get("ObjectRef")] for k in chain.findall(".//Components/Component")]
    names=[q.findtext("MatchName") for q in comps]
    check(names==["AE.ADBE Text","AE.ADBE Shape","AE.ADBE Text","AE.ADBE Text"],"unrecognized parent")
    shape=comps[1]
    check(shape.findtext("Component/Bypass")=="false" and shape.find("SubComponents") is None,
          "disabled or compound shape")
    params=[by[k.get("ObjectRef")] for k in shape.findall("Component/Params/Param")]
    p={int(q.findtext("ParameterID")):q for q in params}
    def scalar(i):
        check(p[i].find("Keyframes") is None,"unexpected animated property")
        return p[i].findtext("StartKeyframe").split(",")[1]
    def blob(i):
        check(p[i].find("Keyframes") is None and p[i].findtext("IsTimeVarying")=="false",
              "animated vector/appearance")
        return base64.b64decode("".join(p[i].findtext("StartKeyframeValue").split()),validate=True)
    d=blob(1)
    check(len(d)==121 and struct.unpack_from("<II",d)==(2,4) and d[-1]==1,"unknown shape path")
    points=[]
    for typ,x,y,ax,ay,bx,by_ in struct.iter_unpack("<I6f",d[8:-1]):
        check(typ==0 and (x,y)==(ax,ay)==(bx,by_),"not a straight vertex")
        points.append((x,y))
    x0,y0=points[0]; x1,y1=points[2]
    check(points==[(x0,y0),(x1,y0),(x1,y1),(x0,y1)] and x1>x0 and y1>y0,"not a rect")
    d=blob(2)
    check(struct.unpack_from("<Q",d)[0]==len(d)-8,"unknown appearance length")
    style=json.loads(d[8:].decode("utf-16le").rstrip("\0"))["mStyle"]
    check(style["mFillColor"]==0xffffff and style["mFillVisible"] and style["mFillColorType"]==0
          and not any(style[k] for k in ("mStrokeVisible","mShadowVisible","mIsMask","mAdditionalStrokes")),
          "not a simple white fill")
    xy=lambda i:tuple(float(j) for j in scalar(i).split(":"))
    pos=xy(4); anchor=xy(10)
    check(float(scalar(8))==0 and float(scalar(9))==100 and scalar(7)=="false","unsupported transform")
    keys=[row.split(",") for row in p[6].findtext("Keyframes").strip(";").split(";")]
    check(float(scalar(5))>0,"unsupported vertical scale")
    check(len(keys)==2 and all(len(k)==8 and k[2:5]==["5","0","0"] and k[6]=="0" for k in keys)
          and float(keys[0][1])==0 and float(keys[1][1])>0
          and abs(float(keys[0][7])-1/3)<1e-12 and abs(float(keys[1][5])-1/3)<1e-12,
          "not the calibrated zero-slope cubic")
    a,b=[Fraction(int(k[0])-origin,ticks) for k in keys]
    check(0<a<b<N,"keys outside bounded shot")
    return (x0,y0,x1,y1),pos,anchor,float(scalar(5))/100,float(keys[1][1])/100,a,b


def matte(model,i,mode="actual",rows=None):
    (x0,y0,x1,y1),(px,py),(ax,ay),sy,sx,a,b=model
    par=1.0 if mode=="square" else 10/11
    rows=np.arange(H) if rows is None else rows
    col=np.arange(W)
    ya=py*H+(y0-ay*H)*sy; yb=py*H+(y1-ay*H)*sy
    yc=np.clip(np.minimum(rows+1,yb)-np.maximum(rows,ya),0,1)[:,None]
    out=np.zeros((len(rows),W),np.uint8)
    for parity in (0,1):
        phase=0 if mode=="progressive" else (parity if mode=="upper" else 1-parity)/2
        u=np.clip(float((Fraction(i+(1 if mode=="slip" else 0))+Fraction(phase)-a)/(b-a)),0,1)
        f=sx*(u if mode=="linear" else u*u*(3-2*u))
        xa=px*W+(x0/par-ax*W)*f; xb=px*W+(x1/par-ax*W)*f
        xc=np.clip(np.minimum(col+1,xb)-np.maximum(col,xa),0,1)
        sel=rows%2==parity
        out[sel]=np.rint(255*yc[sel]*xc).astype(np.uint8)
    return out


def timestamps(path):
    probe=json.loads(subprocess.check_output(["ffprobe","-v","error","-select_streams","v:0",
        "-show_entries","stream=width,height,time_base:frame=best_effort_timestamp","-of","json",str(path)]))
    stream,=probe["streams"]
    check((stream["width"],stream["height"])==(W,H),"raster mismatch")
    check([Fraction(int(f["best_effort_timestamp"]))*Fraction(stream["time_base"]) for f in probe["frames"]]
          ==[i/RATE for i in range(N)],"wrong picture clock")


def materialize(model,out):
    # The verified layer only, expressed as lossless field-woven coverage pixels.
    # Encode in temp and exclusively link after validation so failures leave no file.
    with tempfile.TemporaryDirectory(dir=out.parent) as tmp:
        p=Path(tmp)/"layer.nut"
        with subprocess.Popen(["ffmpeg","-nostdin","-v","error","-f","rawvideo","-pixel_format","gray",
                 "-video_size","720x480","-framerate",str(RATE),"-i","-","-vf","setsar=10/11",
                 "-c:v","ffv1","-threads","1","-f","nut",str(p)],stdin=subprocess.PIPE) as enc:
            for i in range(N):
                enc.stdin.write(matte(model,i).tobytes())
            enc.stdin.close()
            check(enc.wait()==0,"layer encode failed")
        timestamps(p)
        # Verify every decoded pixel actually delivered, not just the in-memory model.
        with subprocess.Popen(["ffmpeg","-v","error","-i",str(p),"-f","rawvideo","-pix_fmt","gray",
                   "-threads","1","-fps_mode","passthrough","-"],stdout=subprocess.PIPE) as dec:
            for i in range(N):
                check(dec.stdout.read(W*H)==matte(model,i).tobytes(),"lossless matte changed")
            check(dec.stdout.read(1)==b"" and dec.wait()==0,"bad matte stream")
        os.link(p,out)


def run(root,out):
    if out is not None and os.path.lexists(out):
        raise FileExistsError("refusing existing output: "+str(out))
    project=load(root,"fade-in.prproj"); raw=load(root,"fade-in.mp4")
    check(b'Adobe Premiere Pro 2020.0 (Windows)' in raw and b'xmpDM:videoFieldOrder="Lower"' in raw
          and b'xmpDM:videoPixelAspectRatio="10/11"' in raw,"producer metadata mismatch")
    m=geometry(project)
    # Use the pinned movie bytes, not a separately reopened user-controlled path.
    with tempfile.TemporaryDirectory() as tmp:
        movie=Path(tmp)/"reference.mp4"
        movie.write_bytes(raw)
        timestamps(movie)
        measure(m,movie,out)


def measure(m,movie,out):
    # The reference composite has three text layers; only these 8 non-text rows
    # are admissible evidence for the rectangle, including two guard rows per side.
    rows=np.arange(204,212)
    decoded=subprocess.check_output(["ffmpeg","-v","error","-threads","1","-i",str(movie),"-map","0:v:0",
        "-vf","crop=720:8:0:204,format=gray","-an","-filter_threads","1","-threads","1",
        "-fps_mode","passthrough","-f","rawvideo","-"])
    v=np.frombuffer(decoded,np.uint8).reshape(N,len(rows),W)
    actual=v>160
    counts={}
    for mode in ["actual","upper","progressive","linear","slip","square"]:
        pred=np.stack([matte(m,i,mode,rows)>160 for i in range(N)])
        diff=np.count_nonzero(pred!=actual,axis=2)
        counts[mode]=int(diff.max())
        if mode=="actual":
            check(counts[mode]<=3,"wrong independent graphic geometry or timing")
            check(not np.any(actual[:,[0,1,6,7],:]),"other titles overlap measurement")
    for mode,minimum in {"upper":24,"progressive":24,"linear":30,"slip":46,"square":35}.items():
        check(counts[mode]>=minimum,"negative not discriminated: "+mode)
    if out:
        materialize(m,out)
    print(json.dumps({"frames":N,"field_samples":2*N,"max_misclassified_pixels_per_scanline_of_720":counts,
                      "scope":"single shape; independent Adobe composite compared only in rows 204:212"},indent=2))


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__);parser.add_argument("fixture_dir",type=Path)
    parser.add_argument("--layer-matte",type=Path,help="write a NEW lossless FFV1/NUT shape matte, not the final title")
    a=parser.parse_args();run(a.fixture_dir,a.layer_matte)
