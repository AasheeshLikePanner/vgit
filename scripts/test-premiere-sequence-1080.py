#!/usr/bin/env python3
"""Independent 1080p offline compositor control, not an Adobe-produced golden.
Requires FFmpeg, FFprobe, Python and NumPy. All generated media are temporary."""
import argparse
from fractions import Fraction
import json
from pathlib import Path
import subprocess
import tempfile
import xml.etree.ElementTree as ET
import numpy as np

W, H = 1920, 1080
XML = Path(__file__).resolve().parents[1] / "xmeml/testdata/workflow-showcase/premiere-synthetic.xml"
SOURCES = ["clip-a", "clip-b", "clip-c", "overlay-d"]
# Independent output schedule; intentionally includes a repeated source, a
# nonzero in-point, a lower cut inside the Overlay and a black generator.
CUTS = [(0,0),(0,1),(0,2),(1,0),(1,1),(1,2),(0,1),(0,2),(0,3),(2,1),(2,2),(2,3)]
def require(ok, what):
    if not ok: raise ValueError(what)

def setv(n, tag, value):
    element = n.find(tag)
    if element is not None: element.text = str(value)

def make_xml():
    tree = ET.parse(XML)
    seq = tree.find("sequence")
    setv(seq, "duration", 15)
    for n in seq.iter("width"): n.text = str(W)
    for n in seq.iter("height"): n.text = str(H)
    for k in ["Width", "Height"]:
        seq.set("MZ.Sequence.PreviewFrameSize"+k, str(W if k=="Width" else H))
    trs = seq.findall("media/video/track")
    for (a,b,i), n in zip([(0,3,0),(3,6,0),(6,9,1),(9,12,1),(2,5,1),(7,8,0)],
                 trs[0].findall("clipitem")+trs[1].findall("clipitem"),strict=True):
        for k,v in dict(start=a,end=b,duration=5,out=i+b-a,pproTicksIn=i*10584000000,pproTicksOut=(i+b-a)*10584000000).items(): setv(n,k,v)
        setv(n,"in",i)
        setv(n.find("file"),"duration",5)
    matte=trs[0].find("generatoritem")
    for k,v in dict(start=12,end=15,out=86403).items():setv(matte,k,v)
    return ET.tostring(tree.getroot(),encoding="utf-8")

def ff(*args):
    return subprocess.check_output(["ffmpeg","-loglevel","error","-nostdin","-threads","1","-filter_threads","1",*args])
def make_media(d):
    x=np.arange(W)[None,:]; y=np.arange(H)[:,None]
    for k,name in enumerate(SOURCES):
        cmd=["ffmpeg","-loglevel","error","-nostdin","-filter_threads","1","-f","rawvideo","-pix_fmt","rgb24","-s",f"{W}x{H}","-framerate","24","-i","pipe:0","-vf","setsar=1","-c:v","libx264","-threads","1","-pix_fmt","yuv420p","-preset","ultrafast","-crf","0",str(d/(name+".mp4"))]
        with subprocess.Popen(cmd,stdin=subprocess.PIPE) as p:
            for n in range(5):
                # Both Overlay branches, colored edges, frame-specific texture.
                a=(x//80 + 3*(y//(12 if k==3 else 96)) + k*3 + n*5) % 8
                rgb=np.stack([24+((a+j*3)%8)*27 for j in range(3)],axis=2).astype('uint8')
                p.stdin.write(rgb.tobytes())
            p.stdin.close()
            require(p.wait()==0, "could not encode source")

def rgb(path,frame):
    raw=ff("-i",str(path),"-vf",f"select=eq(n\\,{frame})","-frames:v","1","-fps_mode","passthrough","-pix_fmt","rgb24","-c:v","rawvideo","-threads","1","-f","rawvideo","-")
    return np.frombuffer(raw,np.uint8).reshape(H,W,3)

def overlay(base,top,dy):
    # RGB Overlay algebra, independently computed from decoded inputs. Do not
    # call FFmpeg crop, blend or overlay to manufacture a reference picture.
    result=base.copy()
    i=max(0,dy);j=max(0,-dy);n=H-abs(dy)
    a=base[i:i+n].astype(np.float32);b=top[j:j+n].astype(np.float32)
    v=np.where(a<128,(2/255)*a*b,255-(2/255)*(255-a)*(255-b))
    result[i:i+n]=np.round(v).clip(0,255).astype(np.uint8)
    return result

def check_output(path,d):
    info=json.loads(subprocess.check_output(["ffprobe","-v","error","-show_entries","stream=index,codec_type,width,height,time_base,sample_rate,channels:frame=stream_index,best_effort_timestamp,nb_samples","-of","json",str(path)]))
    video,audio=info["streams"]
    require((video["width"],video["height"],audio["sample_rate"],audio["channels"])==(W,H,"48000",2),"unexpected streams")
    pts=[int(f["best_effort_timestamp"])*Fraction(video["time_base"]) for f in info["frames"] if f["stream_index"]==video["index"]]
    require(pts==[Fraction(i,24) for i in range(15)],"wrong picture times")
    samples=0
    for f in info["frames"]:
        if f["stream_index"]!=audio["index"]:continue
        require(int(f["best_effort_timestamp"])*Fraction(audio["time_base"])==Fraction(samples,48000),"audio time discontinuity")
        samples+=int(f["nb_samples"])
    pcm=np.frombuffer(ff("-i",str(path),"-map","0:a:0","-f","f32le","-"),dtype='<f4')
    require(30000<=samples<=31024 and pcm.size==2*samples and not np.any(pcm),"missing audio coverage or nonsilence")
    errors=[];wrong=[]
    for t in range(15):
        out=rgb(path,t)
        if t>=12:
            require(not np.any(out),"not black");continue
        k,n=CUTS[t];base=rgb(d/(SOURCES[k]+".mp4"),n)
        expected=base
        if 2<=t<5:
            up=rgb(d/"overlay-d.mp4",t-1)
            expected=overlay(base,up,-114)
            # A two-pixel geometry mistake must not pass as a good render.
            shifted=overlay(base,up,-112)
            wrong.append(np.mean(np.abs(out.astype('int16')-shifted)))
        delta=np.abs(out.astype('int16')-expected)
        errors.append(float(delta.mean()))
        require(errors[-1]<4.0, f"frame {t} mean RGB error {errors[-1]:.4f}")
    require(min(wrong)>5.0,"missed incorrect two-pixel position")
    print(f"1080p synthetic: 15/15 frame times; 12 nonblack frames worst RGB MAE {max(errors):.4f}/255; wrong 2px shift min {min(wrong):.4f}; 3 exact black; {samples} silent stereo samples")

def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("vgit",type=Path)
    exe=str(p.parse_args().vgit.resolve(strict=True))
    with tempfile.TemporaryDirectory() as tmp:
        d=Path(tmp);make_media(d);xml=make_xml()
        def run(doc,name,ok):
            source=d/(name+".xml");out=d/(name+".mp4");source.write_bytes(doc)
            result=subprocess.run([exe,"premiere","preview-sequence",str(source),"-media-dir",tmp,"-o",str(out)],capture_output=True)
            require((result.returncode==0)==ok and out.exists()==ok and source.read_bytes()==doc,name+": "+result.stderr.decode())
            return out
        out=run(xml,"good",True);check_output(out,d)
        for old,new in [(b"<width>1920</width>",b"<width>1280</width>"),(b"<vert>-0.105556</vert>",b"<vert>-0.104630</vert>")]:
            require(old in xml,"control mutation absent")
            run(xml.replace(old,new,1),"bad-"+str(len(new)),False)
        # Claim 720p throughout the XML although the actual sources are 1080p.
        run(xml.replace(b"<width>1920</width>",b"<width>1280</width>").replace(b"<height>1080</height>",b"<height>720</height>"),"media-mismatch",False)
        print("Rejected mixed XML sizes, odd-pixel offset and same-rate wrong-size decoded source.")
if __name__=="__main__":main()
