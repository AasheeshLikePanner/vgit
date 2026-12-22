#!/usr/bin/env python3
"""Independent 1080p offline compositor control, not an Adobe-produced golden.
Requires FFmpeg, FFprobe, Python and NumPy. All generated media are temporary."""
import argparse
from fractions import Fraction
import json
import hashlib
import shutil
from pathlib import Path
import subprocess
import tempfile
import xml.etree.ElementTree as ET
import numpy as np

W, H = 1920, 1080
RATE=Fraction(24)
TICKS_PER_SECOND=254016000000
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
    for r in seq.iter("rate"):
        setv(r,"ntsc","TRUE" if RATE.denominator==1001 else "FALSE")
        setv(r,"timebase",round(RATE))
    ticks=Fraction(TICKS_PER_SECOND)/RATE
    require(ticks.denominator==1,"nonintegral Premiere clock")
    setv(seq, "duration", 15)
    for n in seq.iter("width"): n.text = str(W)
    for n in seq.iter("height"): n.text = str(H)
    for k in ["Width", "Height"]:
        seq.set("MZ.Sequence.PreviewFrameSize"+k, str(W if k=="Width" else H))
    trs = seq.findall("media/video/track")
    for (a,b,i), n in zip([(0,3,0),(3,6,0),(6,9,1),(9,12,1),(2,5,1),(7,8,0)],
                 trs[0].findall("clipitem")+trs[1].findall("clipitem"),strict=True):
        for k,v in dict(start=a,end=b,duration=5,out=i+b-a,pproTicksIn=i*ticks,pproTicksOut=(i+b-a)*ticks).items(): setv(n,k,v)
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
        cmd=["ffmpeg","-loglevel","error","-nostdin","-filter_threads","1","-f","rawvideo","-pix_fmt","rgb24","-s",f"{W}x{H}","-framerate",str(RATE),"-i","pipe:0","-vf","setsar=1","-c:v","libx264","-threads","1","-pix_fmt","yuv420p","-preset","ultrafast","-crf","0","-movie_timescale","240000","-video_track_timescale","120000",str(d/(name+".mp4"))]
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

def check_output(path,d,real_sources=False,public_pattern=None):
    info=json.loads(subprocess.check_output(["ffprobe","-v","error","-show_entries","stream=index,codec_type,width,height,time_base,duration_ts,sample_rate,channels:frame=stream_index,best_effort_timestamp,nb_samples","-of","json",str(path)]))
    video,audio=info["streams"]
    require((video["width"],video["height"],audio["sample_rate"],audio["channels"])==(W,H,"48000",2),"unexpected streams")
    pts=[int(f["best_effort_timestamp"])*Fraction(video["time_base"]) for f in info["frames"] if f["stream_index"]==video["index"]]
    require(pts==[Fraction(i)/RATE for i in range(15)],"wrong picture times")
    samples=0
    for f in info["frames"]:
        if f["stream_index"]!=audio["index"]:continue
        require(int(f["best_effort_timestamp"])*Fraction(audio["time_base"])==Fraction(samples,48000),"audio time discontinuity")
        samples+=int(f["nb_samples"])
    pcm=np.frombuffer(ff("-i",str(path),"-map","0:a:0","-f","f32le","-"),dtype='<f4')
    want=Fraction(15*48000)/RATE
    require(want.denominator==1 and int(audio["duration_ts"])*Fraction(audio["time_base"])==want/48000,"declared AAC range does not end at the exact frame boundary")
    require(want<=samples<want+1024 and pcm.size==2*samples and not np.any(pcm),"missing audio coverage or nonsilence")
    errors=[];wrong=[]
    cuts=CUTS
    if real_sources or public_pattern:
        cuts=[(0,24),(0,25),(0,26),(1,48),(1,49),(1,50),(0,72),(0,73),(0,74),(1,96),(1,97),(1,98)]
    for t in range(15):
        out=rgb(path,t)
        if t>=12:
            require(not np.any(out),"not black");continue
        k,n=cuts[t];base=rgb(public_pattern or d/(SOURCES[k]+".mp4"),n)
        expected=base
        if 2<=t<5:
            up=rgb(public_pattern or d/"clip-a.mp4",120+t-2) if (real_sources or public_pattern) else rgb(d/"overlay-d.mp4",t-1)
            offset=-114 if H==1080 else -76
            expected=overlay(base,up,offset)
            # A two-pixel geometry mistake must not pass as a good render.
            if public_pattern:
                shifted=overlay(rgb(public_pattern,n+100),up,offset)
            elif real_sources:
                shifted=overlay(rgb(d/(SOURCES[1-k]+".mp4"),n),up,offset)
            else:shifted=overlay(base,up,offset+2)
            wrong.append(np.mean(np.abs(out.astype('int16')-shifted)))
        delta=np.abs(out.astype('int16')-expected)
        errors.append(float(delta.mean()))
        require(errors[-1]<4.0, f"frame {t} mean RGB error {errors[-1]:.4f}")
    require(min(wrong)>5.0,"missed wrong Overlay")
    source_kind="published inputs / generated XML" if (real_sources or public_pattern) else "synthetic"
    wrong_kind="100-frame lower slip" if public_pattern else ("lower source swap" if real_sources else "2px shift")
    print(f"{H}p {RATE} {source_kind}: 15/15 frame times; 12 nonblack frames worst RGB MAE {max(errors):.4f}/255; wrong {wrong_kind} min {min(wrong):.4f}; 3 exact black; {want} exact presented stereo samples, {samples} decoded including AAC padding")

def public_case(exe,folder,d):
    """Independently published sources, NOT an independently rendered Premiere timeline."""
    digests=["15d9b774c57291040f0449558df5bcde74efbf0ecb166824a99b2020351a22e2",
        "dabc15d8c7c2a905ae3ee0f9d31d7d6d2bbfd54bdc7dad131a9e84b4011cb5d8"]
    for n,digest in zip(SOURCES[:2],digests):
        source=folder/(n+".mp4")
        require(source.stat().st_size<5_000_000 and hashlib.sha256(source.read_bytes()).hexdigest()==digest,"published source changed: "+n)
        shutil.copyfile(source,d/source.name)
        # Ensure this is not a test where accidentally leaking camera audio
        # is unobservable. Sample the first timeline clip's one-second beep.
        signal=ff("-ss","1.005","-i",str(source),"-t","0.05","-map","0:a:0","-f","f32le","-")
        require(np.abs(np.frombuffer(signal,dtype="<f4")).max()>.02,"missing source beep")
    root=ET.fromstring(make_xml()); tracks=root.findall("sequence/media/video/track")
    clips=tracks[0].findall("clipitem")+tracks[1].findall("clipitem")
    ticks=10594584000
    for j,(c,i) in enumerate(zip(clips,[24,48,72,96,120,0],strict=True)):
        if j==5:continue # disabled synthetic source never used
        n=int(c.findtext("end"))-int(c.findtext("start"))
        for key,val in (("in",i),("out",i+n),("pproTicksIn",i*ticks),("pproTicksOut",(i+n)*ticks),("duration",479)):
            setv(c,key,val)
        f=c.find("file")
        if j in (3,4):
            f.clear(); f.set("id","file-8" if j==3 else "file-7")
            setv(c,"name","clip-b.mp4" if j==3 else "clip-a.mp4")
        else:setv(f,"duration",479)
    path=d/"generated-control.xml";path.write_bytes(ET.tostring(root,encoding="utf-8"))
    out=d/"control.mp4"
    subprocess.run([exe,"premiere","preview-sequence",str(path),"-media-dir",str(d),"-o",str(out)],check=True)
    check_output(out,d,real_sources=True)

def public_2997_case(exe,source,d):
    """Repeated cuts use different frames from the ONE actual, pinned 300-frame file."""
    require(source.stat().st_size==1232752 and hashlib.sha256(source.read_bytes()).hexdigest()=="71f9f9e5d889bcf2c5bca91cbfef998bdb3ba03b312de51f3a49c517787f5dae","wrong public 720p/2997 input")
    name="clip-c-720p2997.mp4";target=d/name;shutil.copyfile(source,target)
    root=ET.fromstring(make_xml());tracks=root.findall("sequence/media/video/track")
    clips=tracks[0].findall("clipitem")+tracks[1].findall("clipitem")
    for j,(c,i) in enumerate(zip(clips,[24,48,72,96,120,0],strict=True)):
        if j==5:continue
        n=int(c.findtext("end"))-int(c.findtext("start"))
        for key,val in (("in",i),("out",i+n),("pproTicksIn",i*8475667200),("pproTicksOut",(i+n)*8475667200),("duration",300),("name",name)):setv(c,key,val)
        f=c.find("file")
        if j==0:
            setv(f,"duration",300);setv(f,"name",name);setv(f,"pathurl","file://localhost/public/"+name)
        else:f.clear();f.set("id","file-7")
    path=d/"generated.xml";path.write_bytes(ET.tostring(root));out=d/"control.mp4"
    subprocess.run([exe,"premiere","preview-sequence",str(path),"-media-dir",str(d),"-o",str(out)],check=True)
    check_output(out,d,public_pattern=target)

def main():
    global W,H,RATE
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("vgit",type=Path)
    p.add_argument("--base",type=int,choices=(24,25,30,50,60),default=24);p.add_argument("--ntsc",action="store_true");p.add_argument("--720p",action="store_true",dest="small")
    p.add_argument("--public-2997-file",type=Path,help="optional 300-frame public 720p 29.97 source")
    p.add_argument("--public-ntsc-media",type=Path,help="optional local directory with the two verified KyleTryon source clips")
    args=p.parse_args();exe=str(args.vgit.resolve(strict=True))
    require(not args.ntsc or args.base in (24,30,60),"only 24, 30 and 60 have supported fractional modes")
    RATE=Fraction(args.base*1000,1001) if args.ntsc else Fraction(args.base)
    if args.small: W,H=1280,720
    with tempfile.TemporaryDirectory() as tmp:
        d=Path(tmp)
        if args.public_2997_file:
            require(RATE==Fraction(30000,1001) and args.small and not args.public_ntsc_media,"public 29.97 file requires --720p --base 30 --ntsc")
            public_2997_case(exe,args.public_2997_file,d);return
        if args.public_ntsc_media:
            require(RATE==Fraction(24000,1001) and not args.small,"public inputs require --ntsc and 1080p")
            public_case(exe,args.public_ntsc_media,d);return
        make_media(d);xml=make_xml()
        def run(doc,name,ok,needle=None):
            source=d/(name+".xml");out=d/(name+".mp4");source.write_bytes(doc)
            result=subprocess.run([exe,"premiere","preview-sequence",str(source),"-media-dir",tmp,"-o",str(out)],capture_output=True)
            require((result.returncode==0)==ok and out.exists()==ok and source.read_bytes()==doc,name+": "+result.stderr.decode())
            if needle is not None:require(needle in result.stderr, name+": wrong refusal: "+result.stderr.decode())
            return out
        out=run(xml,"good",True);check_output(out,d)
        other_w,other_h=(1280,720) if W==1920 else (1920,1080)
        width=f"<width>{W}</width>".encode();height=f"<height>{H}</height>".encode()
        altw=f"<width>{other_w}</width>".encode();alth=f"<height>{other_h}</height>".encode()
        odd=b"<vert>-0.104630</vert>" if H==1080 else b"<vert>-0.104167</vert>"
        for label,old,new in [("mixed-size",width,altw),("odd-position",b"<vert>-0.105556</vert>",odd)]:
            require(old in xml,"control mutation absent")
            run(xml.replace(old,new,1),label,False)
        run(xml.replace(width,altw).replace(height,alth),"media-mismatch",False)
        if args.ntsc or args.base!=24:
            ticks=int(Fraction(TICKS_PER_SECOND)/RATE)
            other_rate=(Fraction(args.base) if args.ntsc else Fraction(50 if args.base==25 else 25) if args.base in (25,50) else Fraction(args.base*1000,1001))
            ticks_other=int(Fraction(TICKS_PER_SECOND)/other_rate)
            old_ntsc=b"<ntsc>TRUE</ntsc>" if args.ntsc else b"<ntsc>FALSE</ntsc>"
            new_ntsc=b"<ntsc>FALSE</ntsc>" if args.ntsc else b"<ntsc>TRUE</ntsc>"
            for label,old,new in [("mixed-clock",old_ntsc,new_ntsc),
                                ("incorrect-timecode",b"<displayformat>NDF</displayformat>",b"<displayformat>DF</displayformat>"),
                                ("wrong-tick",f"<pproTicksOut>{3*ticks}</pproTicksOut>".encode(),f"<pproTicksOut>{3*ticks-1}</pproTicksOut>".encode())]:
                require(old in xml,"missing bad-clock control")
                run(xml.replace(old,new,1),label,False)
            # A coherent but incorrect description must get far enough to be
            # refused by actual input probing, not by an inconsistent XML field.
            if args.base in (25,50):
                doc=xml.replace(f"<timebase>{args.base}</timebase>".encode(),f"<timebase>{other_rate}</timebase>".encode())
            else:doc=xml.replace(old_ntsc,new_ntsc)
            other_xml=ET.fromstring(doc)
            for tag in ("pproTicksIn","pproTicksOut"):
                for offset in other_xml.iter(tag):
                    value=int(offset.text)
                    require(value%ticks==0,"invalid source-clock test input")
                    offset.text=str((value//ticks)*ticks_other)
            run(ET.tostring(other_xml),"wrong-physical-clock",False,f"video average frame rate {RATE.numerator}/{RATE.denominator}, expected {other_rate}".encode())
            print("Rejected a one-tick discrepancy, mixed XML clocks, drop-frame metadata and incorrect physical rate.")
        if RATE in (Fraction(30000,1001),Fraction(60000,1001)):
            # Shorten just the tail: no edit, frame rate or source changes.
            odd=ET.fromstring(xml);seq=odd.find("sequence");setv(seq,"duration",14)
            matte=seq.find("media/video/track/generatoritem");setv(matte,"end",14);setv(matte,"out",86402)
            run(ET.tostring(odd),"fractional-audio-endpoint",False,b"not an integral 48 kHz sample boundary")
            print(f"Refused 14 frames ({Fraction(14*48000)/RATE} presented samples); no output file.")
        print("Rejected mixed XML sizes, odd-pixel offset and same-rate wrong-size decoded source.")
if __name__=="__main__":main()
