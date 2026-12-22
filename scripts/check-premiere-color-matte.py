#!/usr/bin/env python3
"""Check the published Adobe black-matte boundary at original resolution.

Use the producer's premiere-synthetic-final.mp4 (see docs/premiere-static-overlay.md).
This checks pictures from a paired external Adobe export, not VGit's rendering.
"""
import argparse
from fractions import Fraction
import hashlib
import json
from pathlib import Path
import subprocess
import xml.etree.ElementTree as ET

XML = Path(__file__).resolve().parents[1] / "xmeml/testdata/workflow-showcase/premiere-synthetic.xml"
XML_SHA = "b7c0488817e61d5aba72b2f9f05dfe4c70bc9150b7d420839c9853f2abbc52a1"
MP4_SHA = "d13145f1c50db330161fb5098caa160b9474db02457252e0137962d35db825d8"


def check(ok, why):
    if not ok:
        raise ValueError(why)


def verify(movie):
    check(movie.stat().st_size == 887197 and hashlib.sha256(movie.read_bytes()).hexdigest() == MP4_SHA,
          "not the pinned Premiere export")
    xml = XML.read_bytes()
    check(hashlib.sha256(xml).hexdigest() == XML_SHA, "XML changed")
    tr = ET.fromstring(xml).findall("./sequence/media/video/track")
    g, = tr[0].findall("generatoritem")
    check((g.findtext("start"), g.findtext("end")) == ("288","312"), "matte range changed")
    check(g.findtext("effect/effectid") == "Color" and
          g.findtext("effect/parameter/parameterid") == "fillcolor" and
          [g.findtext("effect/parameter/value/"+k) for k in ("red","green","blue","alpha")] == ["0"] * 4,
          "matte controls changed")
    probe = json.loads(subprocess.check_output(["ffprobe", "-v", "error", "-select_streams", "v:0",
        "-show_entries", "stream=width,height,pix_fmt,time_base:frame=best_effort_timestamp",
        "-of", "json", str(movie)]))
    s, = probe["streams"]
    check((s["width"],s["height"],s["pix_fmt"]) == (1280,720,"yuv420p"),"unexpected native picture format")
    times = [int(f["best_effort_timestamp"])*Fraction(s["time_base"]) for f in probe["frames"]]
    check(times == [Fraction(i,24) for i in range(312)], "unexpected source timestamps")
    n = 1280*720
    black = bytes([16])*n + bytes([128])*(n//2)  # limited-range 8-bit 4:2:0
    fs = len(black)
    # Rebase trimmed timestamps AND request passthrough; otherwise some muxers
    # synthesize hundreds of leading frames instead of returning these 25.
    proc = subprocess.Popen(["ffmpeg","-nostdin","-v","error","-threads","1","-i",str(movie),
         "-map","0:v:0","-vf","trim=start_frame=287:end_frame=312,setpts=PTS-STARTPTS",
         "-pix_fmt","yuv420p","-fps_mode","passthrough","-threads","1","-f","rawvideo","-"],
         stdout=subprocess.PIPE)
    try:
        matches = []
        for frame in range(287,312):
            data = proc.stdout.read(fs)
            check(len(data) == fs, "missing picture at "+str(frame))
            matches.append(data == black)
        check(not proc.stdout.read(1), "unexpected extra picture")
        check(proc.wait() == 0, "native reference decode failed")
    finally:
        proc.stdout.close()
        if proc.poll() is None:
            proc.kill()
            proc.wait()
    check(matches == [False] + [True]*24, "reference does not isolate 24 exact black tail frames")
    print("Adobe reference: 288–311 = 24/24 limited-range black pictures; frame 287 differs.")
    print("Boundary test rejects a matte starting one frame early or late. Alpha over content untested.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("movie", type=Path)
    verify(parser.parse_args().movie)
