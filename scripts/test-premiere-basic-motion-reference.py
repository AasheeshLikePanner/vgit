#!/usr/bin/env python3
"""Calibrate VGit's bounded Overlay/Basic Motion preview against a pinned published Adobe render."""
import argparse
from fractions import Fraction
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tempfile
from urllib.request import urlopen

BASE="https://raw.githubusercontent.com/ch5p/workflow-showcase/b273c0df763c91b02d4b53d20601ae4504af0fed/fixtures/premiere-export-kit/"
HASHES={
    "media/clip-a.mp4":"7efd6a469c60c13c73d56a97eae36cfe0a77b7eab2339d30d8392bf62e66a7aa",
    "media/clip-b.mp4":"9fb3a3049d10b989d1749bb7648d66e01210c92d991d9e68cd80a3151cb2e826",
    "media/overlay-d.mp4":"803f7455503749a2c69760c0caa1751dc7af1938a06aa98b0917f70f1a5cf4e9",
    "public-fixture/premiere-synthetic-final.mp4":"d13145f1c50db330161fb5098caa160b9474db02457252e0137962d35db825d8",
}
XML=Path(__file__).resolve().parents[1]/"xmeml/testdata/workflow-showcase/premiere-synthetic.xml"
XML_HASH="b7c0488817e61d5aba72b2f9f05dfe4c70bc9150b7d420839c9853f2abbc52a1"


def run(*cmd):
    return subprocess.check_output(cmd,stderr=subprocess.STDOUT)


def assets(directory,fetch):
    for name,digest in HASHES.items():
        path=directory/name
        if fetch:
            path.parent.mkdir(parents=True,exist_ok=True)
            with urlopen(BASE+name,timeout=30) as src:
                data=src.read(1_500_001)
            if len(data)>1_500_000 or hashlib.sha256(data).hexdigest()!=digest:
                raise ValueError("unexpected upstream asset: "+name)
            path.write_bytes(data)
        elif not path.is_file() or path.stat().st_size>1_500_000 or hashlib.sha256(path.read_bytes()).hexdigest()!=digest:
            raise ValueError("missing or mismatched pinned asset: "+name)
    if hashlib.sha256(XML.read_bytes()).hexdigest()!=XML_HASH:
        raise ValueError("unexpected producer XML")


def min_ssim(candidate,reference,start,end):
    count=end-start
    p=json.loads(run("ffprobe","-v","error","-show_entries","stream=codec_type,width,height,time_base:frame=best_effort_timestamp",
                     "-of","json",str(candidate)))
    stream,=p["streams"]
    if stream["codec_type"]!="video" or (stream["width"],stream["height"])!=(1280,720):
        raise ValueError("expected a picture-only 1280x720 preview")
    if [int(q["best_effort_timestamp"])*Fraction(stream["time_base"]) for q in p["frames"]]!=[Fraction(i,24) for i in range(count)]:
        raise ValueError("incorrect number/location of presentation timestamps")
    result=run("ffmpeg","-v","error","-filter_complex_threads","1","-threads","1","-i",str(candidate),
        "-threads","1","-i",str(reference),"-filter_complex",
        f"[1:v]trim=start_frame={start}:end_frame={end},setpts=PTS-STARTPTS[r];[0:v][r]ssim=stats_file=-[v]",
        "-map","[v]","-an","-f","null","-").decode()
    scores=[float(v) for v in re.findall(r"\bAll:([0-9.]+)",result)]
    if len(scores)!=count:
        raise ValueError("incomplete reference comparison")
    return min(scores)


def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("vgit",type=Path)
    g=p.add_mutually_exclusive_group(required=True)
    g.add_argument("--fixture-dir",type=Path,help="existing pinned premiere-export-kit directory")
    g.add_argument("--fetch",action="store_true",help="download 4 digest-verified assets to temporary storage (under 1 MB total)")
    args=p.parse_args();exe=str(args.vgit.resolve(strict=True))
    with tempfile.TemporaryDirectory() as tmp:
        out=Path(tmp);kit=args.fixture_dir if args.fixture_dir else out/"kit"
        assets(kit,args.fetch);ref=kit/"public-fixture/premiere-synthetic-final.mp4"
        def preview(xml,lo,hi,name):
            dest=out/(name+".mp4")
            run(exe,"premiere","preview-overlay",str(xml),"-media-dir",str(kit/"media"),
                "-start-frame",str(lo),"-end-frame",str(hi),"-o",str(dest))
            return dest
        for lo,hi in [(48,120),(48,49),(70,75),(92,103),(119,120)]:
            movie=preview(XML,lo,hi,f"positive-{lo}-{hi}")
            score=min_ssim(movie,ref,lo,hi)
            if score<.991:raise ValueError(f"reference mismatch [{lo},{hi}): {score}")
            print(f"Premiere reference [{lo},{hi}): all {hi-lo} frame times match; minimum frame SSIM {score:.6f}")
            if (lo,hi)==(70,75):
                shifted=min_ssim(movie,ref,lo+1,hi+1)
                if shifted>=.991:raise ValueError("missed cut one frame late")
                print(f"one-frame wrong reference alignment rejected ({shifted:.6f})")
        source=XML.read_text()
        for title,new in [("zero","0"),("two-pixels","-0.102778")]:
            old="<vert>-0.105556</vert>"
            if source.count(old)!=1:raise ValueError("motion origin missing")
            doc=out/(title+".xml");doc.write_text(source.replace(old,"<vert>"+new+"</vert>"))
            score=min_ssim(preview(doc,70,75,title),ref,70,75)
            if score>=.991:raise ValueError(f"failed to reject wrong position: {title}")
            print(f"{title} wrong position rejected ({score:.6f})")


if __name__=="__main__":
    main()
