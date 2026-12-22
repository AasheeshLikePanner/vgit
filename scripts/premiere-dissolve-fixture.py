#!/usr/bin/env python3
"""Create a portable centered-dissolve test case and measure source-frame handles."""
import argparse
import copy
from fractions import Fraction
import json
from pathlib import Path
import statistics
import subprocess
import xml.etree.ElementTree as ET

W, H, FPS, N, FIRST, END = 320, 180, 30, 72, 24, 49
TEMPLATE = Path(__file__).resolve().parents[1] / "xmeml/testdata/otio-fcp-adapter/premiere_example.xml"


def bands(side, frame):
    bits = [224 if frame & (1 << i) else 32 for i in range(7)]
    return ([224, 32] + bits + [32]*7 if side == "A" else
            [32, 224] + [32]*7 + bits)


def raw(values):
    return b"".join(bytes([v]) * (W // 16) for v in values) * H


def encode(path, frames, fps=FPS):
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-filter_threads", "1", "-n",
                    "-f", "rawvideo", "-pixel_format", "gray", "-video_size", f"{W}x{H}",
                    "-framerate", str(fps), "-i", "pipe:0", "-an", "-c:v", "png", "-threads", "1",
                    "-pix_fmt", "rgb24", str(path)], input=b"".join(raw(f) for f in frames), check=True)


def create(out, fps=FPS):
    fps = Fraction(fps)
    if fps not in (24, 30, Fraction(24000,1001)): raise ValueError("unsupported fixture rate")
    timebase, ntsc = (24, "TRUE") if fps.denominator != 1 else (fps.numerator, "FALSE")
    out.mkdir(parents=True, exist_ok=False)
    tree = ET.parse(TEMPLATE)
    trans = copy.deepcopy(next(n for n in tree.findall(".//transitionitem") if n.findtext("alignment") == "center"))
    if (trans.findtext("effect/effectid"), trans.findtext("cutPointTicks"), trans.findtext("start"),
        trans.findtext("end")) != ("Cross Dissolve", "101606400000", "1152", "1177"):
        raise ValueError("unexpected Adobe fixture")
    trans.find("start").text, trans.find("end").text = str(FIRST), str(END)

    trans.find("rate/timebase").text = str(timebase)
    trans.find("rate/ntsc").text = ntsc
    trans.find("cutPointTicks").text = str(12*254016000000/fps)

    def field(parent, name, value):
        ET.SubElement(parent, name).text = str(value)

    def rate(node):
        r = ET.SubElement(node, "rate")
        field(r, "timebase", timebase)
        field(r, "ntsc", ntsc)

    def format_(node):
        sc = ET.SubElement(node, "samplecharacteristics")
        rate(sc)
        for k, v in [("width", W), ("height", H), ("anamorphic", "FALSE"),
                     ("pixelaspectratio", "square"), ("fielddominance", "none")]:
            field(sc, k, v)

    root = ET.Element("xmeml", version="4")
    seq = ET.SubElement(root, "sequence", id="seq")
    field(seq, "name", "VGit centered dissolve barcode")
    field(seq, "duration", N)
    rate(seq)
    video = ET.SubElement(ET.SubElement(seq, "media"), "video")
    format_(ET.SubElement(video, "format"))
    track = ET.SubElement(video, "track")
    for side, start, end, first, last in [("A", 0, -1, 4, 53), ("B", -1, N, 6, 54)]:
        if side == "B":
            track.append(trans)
        asset = out / (side + ".mov")
        encode(asset, [bands(side, t) for t in range(90)], fps)
        clip = ET.SubElement(track, "clipitem", id="clip-" + side)
        field(clip, "name", asset.name)
        field(clip, "duration", 90)
        rate(clip)
        for k, v in [("start", start), ("end", end), ("in", first), ("out", last)]:
            field(clip, k, v)
        f = ET.SubElement(clip, "file", id="file-" + side)
        field(f, "name", asset.name)
        field(f, "pathurl", asset.resolve().as_uri())
        rate(f)
        field(f, "duration", 90)
        format_(ET.SubElement(ET.SubElement(f, "media"), "video"))
    ET.indent(root)
    ET.ElementTree(root).write(out / "center.xml", encoding="utf-8", xml_declaration=True)


def decoded(path, fps=FPS):
    p = json.loads(subprocess.check_output(["ffprobe", "-v", "error", "-threads", "1", "-select_streams", "v",
        "-read_intervals", "%+#75", "-show_entries", "stream=width,height,time_base:frame=best_effort_timestamp",
        "-of", "json", str(path)]))
    if len(p["streams"]) != 1:
        raise ValueError("expected one video stream")
    s = p["streams"][0]
    pts = [int(frame["best_effort_timestamp"]) * Fraction(s["time_base"]) for frame in p["frames"]]
    if (s["width"], s["height"]) != (W, H) or pts != [Fraction(i)/fps for i in range(N)]:
        raise ValueError("wrong dimensions, frame count, timestamps or rate")
    data = subprocess.check_output(["ffmpeg", "-nostdin", "-v", "error", "-threads", "1", "-filter_threads", "1",
        "-i", str(path), "-map", "0:v:0", "-fps_mode", "passthrough", "-frames:v", str(N+1), "-f", "rawvideo",
        "-pix_fmt", "rgb24", "-threads", "1", "pipe:1"])
    size = W*H*3
    if len(data) != N*size:
        raise ValueError("wrong decoded length")
    return [data[i:i+size] for i in range(0,len(data),size)]


def check(frames):
    weights = []
    for t, frame in enumerate(frames):
        row_rgb = frame[W*3*(H//2):W*3*(H//2+1)]
        row = row_rgb[0::3]
        if row != row_rgb[1::3] or row != row_rgb[2::3]:
            raise ValueError(f"frame {t}: non-neutral barcode")
        v = [statistics.median(row[x+5:x+15]) for x in range(0, W, W//16)]
        a, b = bands("A", t+4), bands("B", t-FIRST+6)
        weight = (v[1]-32)/192
        if abs((v[0]+v[1])-256) > 5 or not -0.02 <= weight <= 1.02:
            raise ValueError(f"frame {t}: anchor mismatch (nonlinear blend/color transform?)")
        if (t < FIRST and abs(weight) > 0.02) or (t >= END and abs(1-weight) > 0.02):
            raise ValueError(f"frame {t}: transition outside declared interval")
        if any(abs(z-((1-weight)*x+weight*y)) > 5 for x,y,z in zip(a,b,v)):
            raise ValueError(f"frame {t}: source handle or strip mismatch")
        weights.append(weight)
    ramp = weights[FIRST:END]
    if sum(0.02 < w < 0.98 for w in ramp) < 12 or any(y < x-0.01 for x,y in zip(ramp,ramp[1:])):
        raise ValueError("missing or non-monotone dissolve")
    return weights


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    subs = ap.add_subparsers(dest="op", required=True)
    creator = subs.add_parser("create")
    creator.add_argument("directory", type=Path)
    p = subs.add_parser("check")
    p.add_argument("movie", type=Path)
    p.add_argument("--reference", type=Path, help="independent same-preset lossless export")
    for cmd in (creator, p):
        cmd.add_argument("--fps", type=Fraction, choices=(24, 30, Fraction(24000,1001)), default=Fraction(30))
    args = ap.parse_args()
    if args.op == "create":
        create(args.directory,args.fps)
        return
    frames = decoded(args.movie,args.fps)
    weights = check(frames)
    print("fixture source/timing markers passed; incoming weights:", [round(w,3) for w in weights[FIRST:END]])
    if args.reference:
        if args.movie.samefile(args.reference):
            raise ValueError("candidate and reference designate the same file")
        ref = decoded(args.reference,args.fps)
        check(ref)
        bad = [i for i in range(N) if frames[i] != ref[i]]
        if bad:
            raise ValueError(f"lossless RGB picture mismatch at frames {bad}")
        print("72/72 decoded RGB frames matched reference; not a native certification")


if __name__ == "__main__":
    main()
