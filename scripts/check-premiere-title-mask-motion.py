#!/usr/bin/env python3
"""Check native masked motion of a baked glyph plate, not font rendering or editability."""
import argparse
import base64
from fractions import Fraction
import gzip
import importlib.util
import json
from pathlib import Path
import struct
import subprocess
import tempfile
import xml.etree.ElementTree as ET

import numpy as np

spec=importlib.util.spec_from_file_location("fields",Path(__file__).with_name("check-premiere-graphic-fields.py"))
fields=importlib.util.module_from_spec(spec)
spec.loader.exec_module(fields)
check=fields.check
W,H=fields.W,fields.H


def native(data):
    fields.geometry(data)  # exact pinned parent shape, raster, PAR, fields and source trim
    doc=ET.fromstring(gzip.decompress(data))
    by={q.get("ObjectID"):q for q in doc if q.get("ObjectID")}
    def ref(n,path):
        return by[n.find(path).attrib["ObjectRef"]]
    item,=doc.findall("VideoClipTrackItem")
    clip=ref(ref(item,".//SubClip"),"Clip")
    origin=int(clip.findtext("Clip/InPoint"))
    group,=doc.findall("VideoTrackGroup")
    tpf=int(group.findtext("TrackGroup/FrameRate"))
    owner=ref(item,".//ComponentOwner/Components")
    layers=[by[k.get("ObjectRef")] for k in owner.findall(".//Components/Component")]
    layer=layers[0]
    check(layer.findtext("MatchName")=="AE.ADBE Text","wrong layer")
    pars=lambda m:[by[k.get("ObjectRef")] for k in m.findall("Component/Params/Param")]
    params={int(q.findtext("ParameterID")):q for q in pars(layer)}
    def blob(p):
        check(p.find("Keyframes") is None,"animated path/text")
        return base64.b64decode("".join(p.findtext("StartKeyframeValue").split()),validate=True)
    textdata=blob(params[1])
    check(struct.unpack_from("<Q",textdata)[0]==len(textdata)-8,"unrecognized text record")
    sheet=json.loads(textdata[8:].decode("utf-16le").rstrip("\0"))["mTextParam"]["mStyleSheet"]
    check(sheet["mText"]=="EP.01 這次來點..." and sheet["mFontName"]["mParamValues"][0][1]=="Consolas-Bold",
          "wrong subtitle plate")
    keys=[k.split(",") for k in params[3].findtext("Keyframes").strip(";").split(";")]
    check(len(keys)==2 and all(len(k)==14 and k[2:4]==["0","0"] for k in keys),"unrecognized motion")
    times=[Fraction(int(k[0])-origin,tpf) for k in keys]
    pts=[np.array([float(z) for z in k[1].split(":")])*[W,H] for k in keys]
    check(0<times[0]<times[1]<fields.N and abs(pts[0][0]-pts[1][0])<.01
          and pts[1][1]>pts[0][1],"not the observed vertical movement")
    sub=ref(layer,"SubComponents/SubComponent")
    check(sub.findtext("MatchName")=="AE.ADBE AEMask" and sub.findtext("Component/Bypass")=="false"
          and layer.findtext("Component/Bypass")=="false","no active native text mask")
    mp={int(q.findtext("ParameterID")):q for q in pars(sub)}
    def scalar(p):
        check(p.find("Keyframes") is None,"animated mask scalar")
        return p.findtext("StartKeyframe").split(",")[1]
    feather=float(scalar(mp[7]))
    check(feather==10 and float(scalar(mp[8]))==100 and float(scalar(mp[9]))==0
          and scalar(mp[10])=="false","unsupported mask scalar")
    d=blob(mp[6]);check(len(d)==144 and struct.unpack_from("<4sIII",d)==(b"2cin",2,0,4),
                         "unrecognized mask path")
    poly=[]
    for kind,x,y,ax,ay,bx,by_,end in struct.iter_unpack("<I6fI",d[16:]):
        check(kind==0 and end==1 and (x,y)==(ax,ay)==(bx,by_),"not a straight edge")
        poly.append((x*W,y*H))
    return times,pts,np.array(poly),feather


def distances(points,x,y):
    inside=np.zeros(x.shape,bool);dist=np.full(x.shape,np.inf)
    for (x0,y0),(x1,y1) in zip(points,np.roll(points,-1,axis=0)):
        dx,dy=x1-x0,y1-y0;length=dx*dx+dy*dy
        check(length>0,"degenerate mask")
        t=np.clip(((x-x0)*dx+(y-y0)*dy)/length,0,1)
        dist=np.minimum(dist,np.hypot(x-(x0+t*dx),y-(y0+t*dy)))
        if dy:
            inside ^= ((y0>y)!=(y1>y)) & (x<x0+dx*(y-y0)/dy)
    return np.where(inside,dist,-dist)


def run(root):
    times,pts,poly,feather=native(fields.load(root,"fade-in.prproj"))
    raw=fields.load(root,"fade-in.mp4")
    # Use only the one frame after all animation as the *source*: no fitting
    # timings, transforms or mask boundaries to any moving frame.
    left,top=184,212
    width,height=352,50
    with tempfile.TemporaryDirectory() as d:
        movie=Path(d)/"reference.mp4";movie.write_bytes(raw);fields.timestamps(movie)
        s=subprocess.check_output(["ffmpeg","-v","error","-threads","1","-i",str(movie),"-map","0:v:0","-an",
            "-vf",f"crop={width}:{height}:{left}:{top},format=gray","-filter_threads","1","-threads","1",
            "-fps_mode","passthrough","-f","rawvideo","-"])
    v=np.frombuffer(s,np.uint8).reshape(fields.N,height,width).astype(np.float32)
    plate=v[-1]
    yy,xx=np.mgrid[:height,:width]
    sd=distances(poly,xx+left+.5,yy+top+.5)
    a,b=times
    # Clearly identify informative terminal glyph pixels inside the mask; no
    # multiplication by a recovered alpha or fabricated substitute font.
    check(float(plate[:10].max())<16 and not np.any(plate[:,:10]>48)
          and not np.any(plate[:,-10:]>48),"terminal glyph plate is clipped/overlapped")
    def get(i,mode):
        t=i+np.where((yy+top)%2==0,.5,0)
        if mode=="progressive":
            t=np.full(yy.shape,float(i))
        if mode=="upper":
            t=i+np.where((yy+top)%2==1,.5,0)
        if mode=="late":
            t=t-1
        f=np.clip((t-float(a))/float(b-a),0,1)
        if mode=="eased":
            f=f*f*(3-2*f)
        # Sample the final pose at the inverse translation (subpixel bilinear).
        dx,dy=pts[0]-pts[1]
        x=xx-dx*(1-f); y=yy-dy*(1-f)
        x0=np.floor(x).astype(int);y0=np.floor(y).astype(int)
        out=np.zeros(x.shape)
        for ex in (0,1):
            for ey in (0,1):
                X=x0+ex;Y=y0+ey;sel=(X>=0)&(X<width)&(Y>=0)&(Y<height)
                w=(1-abs(x-X))*(1-abs(y-Y))
                out[sel]+=w[sel]*plate[Y[sel],X[sel]]
        return out
    modes=("actual","progressive","upper","late","eased")
    errs={k:[] for k in modes}; ratios=[[] for _ in range(3)];edge_error=[];outside=[];counts=[]
    for i in range(int(a),int(np.ceil(float(b)))+1):
        actual=v[i];correct=get(i,"actual")
        # Use identical pixels for all timing controls; distant, high-contrast
        # vision, not the large uninformative black canvas.
        deep=(sd>feather)&((actual>30)|(correct>30))
        if deep.sum()>=80:
            counts.append((i,int(deep.sum())))
            for mode in modes:
                errs[mode].extend(np.abs(actual-get(i,mode))[deep].tolist())
        out=(sd< -feather*.5)&(correct>120)
        if out.sum()>=20:
            outside.extend(np.column_stack([actual[out], correct[out]]).tolist())
        salient=(correct>160)
        for j,z in enumerate((-feather/2,0,feather/2)):
            sel=salient&(abs(sd-z)<1.5)
            ratios[j].extend((actual[sel]/correct[sel]).tolist())
        roi=salient&(abs(sd)<feather)
        edge_error.extend(abs(actual-np.where(sd>=0,correct,0))[roi].tolist())
    check(len(counts)>=4 and min(map(len,ratios))>=30 and len(outside)>=30,"not enough informative samples")
    result={k:round(float(np.mean(z)),3) for k,z in errs.items()}
    out=np.mean(outside,axis=0)
    edge=[round(float(np.median(r)),3) for r in ratios]
    check(result["actual"]<8 and result["progressive"]>35 and result["upper"]>65
          and result["late"]>90 and result["eased"]>50,"timing or interpolation not discriminated")
    check(out[0]<18 and out[1]>190,"absent mask not discriminated")
    check(.03<edge[0]<.2 and .38<edge[1]<.62 and .8<edge[2]<.99
          and float(np.mean(edge_error))>25,"continuous edge not distinguished from a hard cut")
    print(json.dumps({"held_out_motion_frames":[int(a),int(np.ceil(float(b)))+1],"terminal_plate_frame":148,
        "deep_glyph_timing_mae_255":result,"deep_glyph_samples":sum(n for _,n in counts),"deep_glyph_frames":[i for i,_ in counts],
        "masked_outside_measured_vs_unmasked_255":np.round(out,2).tolist(),
        "median_alpha_proxy_at_minus5_zero_plus5_px":edge,
        "edge_hard_mask_mae_255":round(float(np.mean(edge_error)),3),
        "scope":"baked glyph source; no font rasterization, feather kernel or full-title render"},indent=2))
    return result,out,edge,np.mean(edge_error)


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("folder",type=Path)
    run(p.parse_args().folder)
