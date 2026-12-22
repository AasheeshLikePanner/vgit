#!/usr/bin/env python3
"""VGit end-black XML regression against an independent blend of actual source frames."""
import argparse
import copy
from fractions import Fraction
import importlib.util
import json
from pathlib import Path
import statistics
import subprocess
import tempfile
import xml.etree.ElementTree as ET

def load(name):
    s=importlib.util.spec_from_file_location("fixture",Path(__file__).with_name(name+".py"))
    m=importlib.util.module_from_spec(s);s.loader.exec_module(m);return m
f=load("premiere-dissolve-fixture")
ot=load("test-vgit-dissolve-preview")
N=90


def run(*args,cwd=None):
    return subprocess.check_output(args, cwd=cwd, stderr=subprocess.STDOUT)


def arrange(d, wh):
    src=d/"source";f.create(src)
    tr=next(n for n in ET.parse(f.TEMPLATE).findall(".//transitionitem") if n.findtext("alignment")=="end-black")
    if [tr.findtext(k) for k in ("start","end","cutPointTicks","effect/effectid","rate/timebase","rate/ntsc")]!=[
        "538","557","160876800000","Cross Dissolve","30","FALSE"]:
        raise ValueError("source Premiere transition shape changed")
    tree=ET.parse(src/"center.xml")
    tree.find("./sequence/name").text="VGit fade to black and next cut"
    tree.find("./sequence/duration").text=str(N)
    track=tree.find("./sequence/media/video/track")
    track.remove(track.find("transitionitem"))
    tr=copy.deepcopy(tr);tr.find("start").text="43";tr.find("end").text="62";track.insert(1,tr)
    a,b=track.findall("clipitem")
    a.find("out").text="66"  # [4,66): actual outgoing source (no overlapping incoming source)
    for key,val in dict(start=68,end=90,out=28).items(): b.find(key).text=str(val)
    w,h=wh
    for n in tree.findall(".//width"): n.text=str(w)
    for n in tree.findall(".//height"): n.text=str(h)
    for side in ("A","B"):
        if (w,h)!=(320,180):
            old=src/(side+".mov");new=src/(side+"-scaled.mov")
            run("ffmpeg","-nostdin","-v","error","-threads","1","-i",str(old),"-filter_threads","1","-vf",
                f"scale={w}:{h}:flags=neighbor","-threads","1","-c:v","png","-pix_fmt","rgb24","-an",str(new))
            new.replace(old)
    return src,tree


def otio_control(src):
    doc=ot.otio()
    a,tr,b=doc["tracks"]["children"][0]["children"]
    def adjust(clip,start,duration):
        clip["source_range"]["start_time"]["value"]=start;clip["source_range"]["duration"]["value"]=duration
        clip["media_references"]["DEFAULT_MEDIA"]["target_url"]=(src/(clip["name"]+".mov")).as_uri()
    adjust(a,4,62);adjust(b,6,22)
    tr["in_offset"]["value"]=19;tr["out_offset"]["value"]=0
    gap=copy.deepcopy(a["source_range"]);gap["start_time"]["value"]=0;gap["duration"]["value"]=6
    doc["tracks"]["children"][0]["children"]=[a,tr,{"OTIO_SCHEMA":"Gap.1","source_range":gap},b]
    return doc


def reference(src,path):
    # Concatenate the independently faded A, six wholly black frames, B.
    # Compute fade with per-frame algebra (FFmpeg framesync N begins at 1);
    # deliberately DO NOT reuse the VGit fade filter.
    run("ffmpeg","-v","error","-nostdin","-threads","1","-i",str(src/"A.mov"),"-threads","1","-i",str(src/"B.mov"),
        "-filter_complex_threads","1","-filter_complex",
        "[0:v]scale=320:180:flags=area,format=gray,trim=start_frame=4:end_frame=66,setpts=PTS-STARTPTS[a];"
        "nullsrc=s=320x180:r=30,format=gray,trim=end_frame=62,setpts=PTS-STARTPTS[c];"
        "[a][c]blend=all_expr='A*(1-clip((N-44)/19,0,1))':shortest=1[x];"
        "nullsrc=s=320x180:r=30,format=gray,lut=y=0,trim=end_frame=6,setpts=PTS-STARTPTS[g];"
        "[1:v]scale=320:180:flags=area,format=gray,trim=start_frame=6:end_frame=28,setpts=PTS-STARTPTS[b];"
        "[x][g][b]concat=n=3:v=1:a=0,format=rgb24[v]","-map","[v]","-frames:v","90","-an",
        "-r","30","-c:v","png","-threads","1",str(path))


def decode(path):
    st=json.loads(run("ffprobe","-v","error","-select_streams","v","-show_entries",
        "frame=best_effort_timestamp:stream=time_base","-of","json",str(path)))
    if [int(x["best_effort_timestamp"])*Fraction(st["streams"][0]["time_base"]) for x in st["frames"]] != [Fraction(i,30) for i in range(N)]:
        raise ValueError(f"wrong presentation timeline: {path}")
    raw=run("ffmpeg","-v","error","-threads","1","-i",str(path),"-map","0:v:0","-filter_threads","1","-vf",
        "scale=320:180:flags=area","-fps_mode","passthrough","-f","rawvideo","-threads","1","-pix_fmt","gray","pipe:1")
    size=320*180
    if len(raw)!=size*N:raise ValueError("wrong frame count")
    return [[statistics.median(raw[t*size+size//2+x+5:t*size+size//2+x+15]) for x in range(0,320,20)] for t in range(N)]


def check(exe,d,wh):
    src,tree=arrange(d,wh)
    x=d/"x";x.mkdir();re=d/"re";re.mkdir();o=d/"o";o.mkdir()
    tree.write(x/"cut.xml",encoding="utf-8",xml_declaration=True)
    (o/"cut.otio").write_text(json.dumps(otio_control(src)))
    ref=d/"reference.mov";reference(src,ref);want=decode(ref)
    for i, probes in enumerate(want):
        if i<62:
            vals=[round(v*(1-min(1,max(0,(i-43)/19)))) for v in f.bands("A",i+4)]
        elif i<68:vals=[0]*16
        else:vals=f.bands("B",i-68+6)
        if max(abs(a-b) for a,b in zip(vals,probes))>2:
            raise ValueError(f"independent fixture has wrong source markers on frame {i}")
    hashes=[]
    for folder,cut in [(x,"cut.xml"),(re,"returned.xml"),(o,"cut.otio")]:
        run(exe,"init",cut,cwd=folder);run(exe,"save","-m","end-black calibration",cwd=folder)
        if folder==x: run(exe,"checkout","HEAD",str(re/"returned.xml"),cwd=folder)
        run(exe,"render","-o","review.mp4",cwd=folder)
        movie=folder/"review.mp4"; got=decode(movie)
        errs=[max(abs(a-b) for a,b in zip(ra,rb)) for ra,rb in zip(want,got)]
        if max(errs)>4:raise ValueError(f"{folder.name} reference error {max(errs)} on frame {errs.index(max(errs))}")
        hashes.append(run("ffmpeg","-v","error","-threads","1","-i",str(movie),"-map","0:v:0","-threads","1",
            "-fps_mode","passthrough","-f","framemd5","-hash","sha256","pipe:1"))
        print(f"{wh}, {folder.name}: 90 timestamps, 1440 probes, max gray error {max(errs):g}")
    if len(set(hashes))!=1:raise ValueError("original XML, returned XML and OTIO output disagree on decoded frames")


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("vgit",type=Path);p.add_argument("--quick",action="store_true")
    args=p.parse_args()
    for wh in ([(320,180)] if args.quick else [(320,180),(1280,720),(1920,1080)]):
        with tempfile.TemporaryDirectory() as t:check(str(args.vgit.resolve()),Path(t),wh)
