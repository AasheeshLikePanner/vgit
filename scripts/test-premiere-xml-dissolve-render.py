#!/usr/bin/env python3
"""Full VGit XML/OTIO renders against an independently composited FFmpeg oracle; not a native Adobe run."""
import argparse
from fractions import Fraction
import importlib.util
import json
from pathlib import Path
import statistics
import subprocess
import tempfile
import xml.etree.ElementTree as ET


def load(name):
    path = Path(__file__).with_name(name + ".py")
    spec = importlib.util.spec_from_file_location("calibration", path)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


f = load("premiere-dissolve-fixture")
ot = load("test-vgit-dissolve-preview")


def run(*args, cwd=None):
    return subprocess.check_output(args, cwd=cwd, stderr=subprocess.STDOUT)


def frames(path,fps=30):
    p = json.loads(run("ffprobe", "-v", "error", "-select_streams", "v", "-show_entries",
                       "stream=width,height,time_base:frame=best_effort_timestamp", "-of", "json", str(path)))
    st, = p["streams"]
    if [int(x["best_effort_timestamp"])*Fraction(st["time_base"]) for x in p["frames"]] != [Fraction(i)/fps for i in range(72)]:
        raise ValueError("wrong frame schedule")
    # Compare all native-size decoded preview pixels separately; strip comparison is at fixture geometry.
    return run("ffmpeg", "-nostdin", "-v", "error", "-threads", "1", "-i", str(path), "-map", "0:v:0", "-threads", "1",
               "-fps_mode", "passthrough", "-f", "framemd5", "-hash", "sha256", "pipe:1")


def strips(path):
    b = run("ffmpeg","-v","error","-threads","1","-i",str(path),"-filter_threads","1","-vf",
            "scale=320:180:flags=area","-map","0:v:0","-fps_mode","passthrough","-f","rawvideo",
            "-threads","1","-pix_fmt","gray","pipe:1")
    size=f.W*f.H
    if len(b)!=size*f.N:
        raise ValueError("wrong number of decoded strips")
    return [[statistics.median(b[t*size+size//2+x+5:t*size+size//2+x+15]) for x in range(0,320,20)] for t in range(72)]


def check_case(exe, base, w, h, fps=30):
    src=base/"source"
    f.create(src,fps)
    tree=ET.parse(src/"center.xml")
    for width in tree.findall(".//width"):
        width.text=str(w)
    for height in tree.findall(".//height"):
        height.text=str(h)
    if (w,h)!=(f.W,f.H):
        for side in ("A","B"):
            orig=src/(side+".mov")
            new=src/(side+"-scaled.mov")
            run("ffmpeg","-nostdin","-v","error","-threads","1","-i",str(orig),"-filter_threads","1","-vf",
                f"scale={w}:{h}:flags=neighbor","-threads","1","-c:v","png","-pix_fmt","rgb24","-an",str(new))
            new.replace(orig)
    # Clock and transfer curve are intentionally fixed. This is an independently
    # authored preview oracle from source media, not a claim about Adobe pixels.
    ref=base/"ref.mov"
    run("ffmpeg","-nostdin","-v","error","-threads","1","-i",str(src/"A.mov"),"-threads","1","-i",str(src/"B.mov"),
        "-filter_complex_threads","1","-filter_complex",
        "[0:v]scale=320:180:flags=area,trim=start_frame=4,setpts=PTS-STARTPTS,format=gray[a];"
        "[1:v]scale=320:180:flags=area,tpad=start=18:start_mode=clone,format=gray[b];"
        "[a][b]blend=all_expr='A*(1-clip((N-25)/25,0,1))+B*clip((N-25)/25,0,1)',format=rgb24[v]",
        "-map","[v]","-frames:v","72","-an","-c:v","png","-threads","1",str(ref))
    refbands=strips(ref)
    f.check(f.decoded(ref,fps))
    xml=base/"xml";xml.mkdir()
    doc=xml/"cut.xml";tree.write(doc,encoding="utf-8",xml_declaration=True)
    oti=base/"otio";oti.mkdir()
    control=ot.otio(fps)
    for c in control["tracks"]["children"][0]["children"]:
        if c["OTIO_SCHEMA"]=="Clip.2":
            c["media_references"]["DEFAULT_MEDIA"]["target_url"]=(src/(c["name"]+".mov")).as_uri()
    (oti/"cut.otio").write_text(json.dumps(control))
    re=base/"restored";re.mkdir()
    hashes=[]
    for d,cut in [(xml,"cut.xml"),(re,"restored.xml"),(oti,"cut.otio")]:
        run(exe,"init",cut,cwd=d)
        run(exe,"save","-m","calibrated fixture",cwd=d)
        run(exe,"render","-o","review.mp4",cwd=d)
        if d==xml:
            run(exe,"checkout","HEAD",str(re/"restored.xml"),cwd=d)
        movie=d/"review.mp4"
        hashes.append(frames(movie,fps))
        ot.measure(movie,fps)
        seen=strips(movie)
        worst=max(abs(x-y) for a,b in zip(seen,refbands) for x,y in zip(a,b))
        if worst>4:
            raise ValueError(f"{w}x{h} @{fps} {d.name}: reference difference {worst}")
        print(f"{w}x{h} @{fps} {d.name}: independent source blend worst strip difference {worst:g}/255")
    if hashes[0]!=hashes[1] or hashes[0]!=hashes[2]:
        raise ValueError("XML/checked-out XML/independent OTIO complete decoded pictures or times differ")
    print(f"{w}x{h} @{fps}: 72/72 complete decoded frames match across all three VGit renders")


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("vgit",type=Path)
    p.add_argument("--fps", type=Fraction, default=Fraction(30), choices=(24,30,Fraction(24000,1001)))
    p.add_argument("--quick", action="store_true")
    args=p.parse_args()
    exe=str(args.vgit.resolve(strict=True))
    for wh in ([(320,180)] if args.quick else [(320,180),(1280,720),(1920,1080)]):
        with tempfile.TemporaryDirectory() as tmp:
            check_case(exe,Path(tmp),*wh,args.fps)
