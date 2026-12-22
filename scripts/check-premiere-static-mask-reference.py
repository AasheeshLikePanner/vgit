#!/usr/bin/env python3
"""Measure one creator's static nested mask against pixels Premiere exported.

No footage, paths or snapshots are redistributed. Requires NumPy, FFmpeg and
ffprobe. Pass the 遮罩練習 folder at the revision in docs/premiere-mask-reference.md.
"""
import argparse
import base64
from fractions import Fraction
import gzip
import hashlib
import json
from pathlib import Path
import re
import struct
import subprocess
import tempfile
import xml.etree.ElementTree as ET

import numpy as np


PROJECT = "遮罩練習01.prproj"
EXPORT = "遮罩.mp4"
IMAGE = "193011652_4371397142905065_3037577010822698852_n.jpeg"
PINS = {
    PROJECT:(46096,"b31a5cd9a139f4c4529485abdb57c99df83b6546bff072548ebffb01d2fb145f"),
    EXPORT:(32006378,"e9b542cd625e753d32b0265cb8816eafd1e7bea94b14db0b7cf16b6112d991a3"),
    IMAGE:(707614,"a12488e6efd28ae3bf0cc65ba2fc66aff87a1474ccb331b0d1f4fdbdb4f12498"),
}
W,H = 480,270
LO,HI = 235,299


def check(ok, why):
    if not ok:
        raise ValueError(why)


def load(root, name):
    path=root/name
    size,digest=PINS[name]
    check(path.stat().st_size==size,"unexpected size: "+name)
    data=path.read_bytes()
    check(hashlib.sha256(data).hexdigest()==digest,"not the pinned asset: "+name)
    return data


def inspect(root):
    project=ET.fromstring(gzip.decompress(load(root,PROJECT)))
    by={n.get("ObjectID"):n for n in project if n.get("ObjectID")}
    def ref(n,path):
        return by[n.find(path).attrib["ObjectRef"]]
    def children(n):
        return [by[k.attrib["ObjectRef"]] for k in n.findall("./Component/Params/Param")]
    def params(n):
        return {q.findtext("Name"):q for q in children(n) if q.findtext("Name")}
    def scalar(p):
        check(p.findtext("IsTimeVarying")=="false" and p.find("Keyframes") is None,"animated scalar")
        return p.findtext("StartKeyframe").split(",")[1]
    def comps(n):
        chain=ref(n,".//ComponentOwner/Components")
        return [by[k.attrib["ObjectRef"]] for k in chain.findall(".//Component")]
    # Follow real component ownership, not every global ObjectRef (project UI
    # columns also use similarly numbered references).
    clipitems=project.findall("VideoClipTrackItem")
    nested,=[n for n in clipitems if ref(n,".//SubClip").findtext("Name")=="Nested Sequence 01"]
    check((int(nested.findtext(".//Start")),int(nested.findtext(".//End")))==
          (LO*8475667200,HI*8475667200),"nested interval changed")
    matte,=[comp for n in clipitems for comp in comps(n) if comp.findtext("MatchName")=="AE.ADBE Opacity"
            and comp.find("./SubComponents/SubComponent") is not None]
    mask=ref(matte,"./SubComponents/SubComponent")
    check(mask.findtext("MatchName")=="AE.ADBE AEMask","wrong nested component")
    fields=params(mask)
    feather=float(scalar(fields["Mask Feather"]))
    check(feather==42 and float(scalar(fields["Mask Opacity"]))==100 and
          float(scalar(fields["Mask Expansion"]))==0,"unsupported static mask scalar")
    path=fields["Mask Path"]
    check(path.findtext("IsTimeVarying")=="false" and path.find("Keyframes") is None,
          "static mask path not available")
    start=path.find("StartKeyframeValue")
    check(start.get("Encoding")=="base64","unknown mask value encoding")
    blob=base64.b64decode("".join(start.text.split()),validate=True)
    check(len(blob)==176 and struct.unpack_from("<4sIII",blob)==(b"2cin",2,0,5),
          "not the observed five-point path")
    points=[]
    for a,b,c,d,e,f,g,h in struct.iter_unpack("<I6fI",blob[16:]):
        check(a==0 and h==1 and b==d==f and c==e==g and 0<=b<=1 and 0<=c<=1,
              "curved, off-canvas or unknown path record")
        points.append((b,c))
    tracked,=[comp for n in clipitems for comp in comps(n) if comp.findtext("MatchName")=="AE.ADBE Mosaic"]
    other=ref(tracked,"./SubComponents/SubComponent")
    keys=params(other)["Mask Path"].findtext("Keyframes").strip(";").split(";")
    check(other.findtext("MatchName")=="AE.ADBE AEMask" and len(keys)==121,
          "tracked Mosaic must remain separate from the static evidence")
    photo,=[n for n in clipitems if ref(n,".//SubClip").findtext("Name")==IMAGE and
           [q.findtext("MatchName") for q in comps(n)]==["AE.ADBE Motion"]]
    m=params(comps(photo)[0])
    check(float(scalar(m["Rotation"]))==0 and float(scalar(m["Scale"]))==100,"unexpected source geometry")
    pos=np.array([float(v) for v in scalar(m["Position"]).split(":")])
    pivot=np.array([float(v) for v in scalar(m["Anchor Point"]).split(":")])
    offset=(pos-pivot)*[1920,1080]
    check(np.allclose(offset,[760,0],rtol=0,atol=.001),"unexpected lower still transform")
    return np.array(points)*[W,H],int(round(offset[0]/4)),feather


def raster(points):
    x,y=np.meshgrid(np.arange(W)+.5,np.arange(H)+.5)
    inside=np.zeros((H,W),bool)
    distance=np.full((H,W),np.inf)
    for (x0,y0),(x1,y1) in zip(points,np.roll(points,-1,axis=0)):
        dx,dy=x1-x0,y1-y0
        check(dx*dx+dy*dy>0,"degenerate segment")
        if dy!=0:
            inside ^= ((y0>y)!=(y1>y)) & (x<x0+dx*(y-y0)/dy)
        t=np.clip(((x-x0)*dx+(y-y0)*dy)/(dx*dx+dy*dy),0,1)
        distance=np.minimum(distance,np.hypot(x-(x0+t*dx),y-(y0+t*dy)))
    box=(x>=points[:,0].min())&(x<=points[:,0].max())&(y>=points[:,1].min())&(y<=points[:,1].max())
    return inside,np.where(inside,distance,-distance)*4,box


def decode(path,frames,trim=""):
    raw=subprocess.check_output(["ffmpeg","-nostdin","-v","error","-threads","1","-i",str(path),
          "-map","0:v:0","-an","-vf",trim+"scale=480:270:flags=area,format=gray",
          "-filter_threads","1","-threads","1","-fps_mode","passthrough","-f","rawvideo","-"])
    check(len(raw)==frames*W*H,"missing or synthesized picture")
    return np.frombuffer(raw,np.uint8).reshape(frames,H,W)


def snapshot(exe, root):
    # Native snapshots bind opaque bytes to an existing revision. This one-frame
    # GAP is an unrelated handle created just for this test, not a derived edit.
    with tempfile.TemporaryDirectory() as wd:
        tmp=Path(wd)
        rt=lambda value:{"OTIO_SCHEMA":"RationalTime.1","rate":24,"value":value}
        gap={"OTIO_SCHEMA":"Gap.1","source_range":{"OTIO_SCHEMA":"TimeRange.1","start_time":rt(0),"duration":rt(1)}}
        otio={"OTIO_SCHEMA":"Timeline.1","name":"snapshot binding control",
              "tracks":{"OTIO_SCHEMA":"Stack.1","children":[{"OTIO_SCHEMA":"Track.1","kind":"Video","children":[gap]}]}}
        (tmp/"control.otio").write_text(json.dumps(otio))
        def cli(*args):
            return subprocess.check_output([str(exe),*args],cwd=tmp,stderr=subprocess.STDOUT)
        cli("init","control.otio");cli("save","-m","unrelated snapshot binding control")
        rev=json.loads(cli("log","-json"))[0]["hash"]
        cli("premiere","snapshot-project",rev,"-project",str(root/PROJECT))
        out=tmp/"restored.prproj"
        cli("premiere","restore-project",rev,"-out",str(out))
        cli("premiere","verify-project",rev,"-project",str(out))
        check(out.read_bytes()==(root/PROJECT).read_bytes(),"opaque mask project changed")
        refusal=subprocess.run([str(exe),"premiere","inspect",str(out)],cwd=tmp,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
        check(refusal.returncode!=0 and b"not editable interchange" in refusal.stdout,"native edit claim not rejected")
        return out.stat().st_size


def run(root, exe):
    pts,shift,feather=inspect(root)
    load(root,IMAGE)
    video=load(root,EXPORT)
    paths=re.findall(rb'creatorAtom:(?:posixProjectPath|uncProjectPath)="([^"]+)',video)
    check(any(p.replace(b"\\",b"/").rsplit(b"/",1)[-1]==PROJECT.encode() for p in paths)
          and b"Adobe Premiere Pro 2022.0 (Macintosh)" in video,"unverified producer and project")
    del video
    probed=json.loads(subprocess.check_output(["ffprobe","-v","error","-select_streams","v:0",
        "-show_entries","stream=width,height,time_base:frame=best_effort_timestamp","-of","json",str(root/EXPORT)]))
    s,=probed["streams"]
    check((s["width"],s["height"])==(1920,1080) and
          [int(f["best_effort_timestamp"])*Fraction(s["time_base"]) for f in probed["frames"]]
          ==[Fraction(i*1001,30000) for i in range(421)],"incorrect exported frame times or dimensions")
    src=decode(root/IMAGE,1)[0].astype(np.float32)
    lower=np.zeros_like(src);lower[:,shift:]=src[:,:-shift]
    inside,sd,box=raster(pts)
    valid=abs(src-lower)>48
    hard=np.where(inside,lower,src)
    deep_in=inside&(sd>60)
    deep_out=(~inside)&(sd< -60)
    def mean(arr,roi):
        check(int(roi.sum())>=100,"too few independent test pixels")
        return float(arr[roi].mean())
    rows=[]
    for f in decode(root/EXPORT,HI-LO,"trim=start_frame=235:end_frame=299,setpts=PTS-STARTPTS,"):
        data=f.astype(np.float32)
        a=mean(abs(data-lower),deep_in);b=mean(abs(data-src),deep_out)
        check(a<4 and b<4,"clean independent still mismatch")
        check(mean(abs(data-src),deep_in)>35 and mean(abs(data-lower),deep_out)>80,"inversion not discriminated")
        negative={}
        for name,wrong,limit in [("box",box,20),("shift_24px",np.roll(inside,6,axis=1),15)]:
            roi=valid&(inside!=wrong)
            if name=="box":roi &= abs(sd)>32
            advantage=mean(abs(data-np.where(wrong,lower,src)),roi)-mean(abs(data-hard),roi)
            check(advantage>limit,name+" negative not discriminated")
            negative[name]=advantage
        # This estimates the empirical blend only where sources differ.
        # Do not equate it with physical alpha: compression/color handling
        # can change the measured value, as can curves/other blend modes.
        mix=(data-src)/np.where(valid,lower-src,1)
        samples=[]
        for z in (-feather/2,0,feather/2):
            roi=valid&(abs(sd-z)<3)
            check(int(roi.sum())>=100,"too few informative feather pixels")
            samples.append(float(np.median(mix[roi])))
        check(.02<samples[0]<.25 and .35<samples[1]<.70 and .80<samples[2]<.99,
              "no measured smooth transition at the authored edge")
        binary=mean(abs(data-hard),valid&(abs(sd)<30))
        check(binary>8,"hard-edge negative not discriminated")
        rows.append((a,b,negative["box"],negative["shift_24px"],binary,*samples))
    results=np.array(rows)
    return {"interval":[LO,HI],"native_pictures_checked":len(rows),"raster":[W,H],
       "static_vertices":len(pts),"authored_feather":feather,"tracked_mosaic_keys_excluded":121,
       "worst_deep_inside_outside_mae_255":np.round(results[:,:2].max(axis=0),3).tolist(),
       "smallest_box_shift_negative_advantage_255":np.round(results[:,2:4].min(axis=0),3).tolist(),
       "smallest_hard_edge_mae_255":round(float(results[:,4].min()),3),
       "native_median_blend_ranges_minus21_center_plus21":np.round(
           np.stack((results[:,5:].min(axis=0),results[:,5:].max(axis=0)),axis=1),3).tolist(),
       "native_saved_project_bytes_restored":snapshot(exe,root),
       "general_mask_kernel_or_editability_proven":False}


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("vgit",type=Path);p.add_argument("fixture_directory",type=Path)
    args=p.parse_args();print(json.dumps(run(args.fixture_directory.resolve(),args.vgit.resolve(strict=True)),indent=2))
