#!/usr/bin/env python3
"""Measure a pinned producer's native reference without redistributing their footage.

Run against a local Premiere_materials/轉場 folder. This is a negative calibration
for isolated Motion, not a VGit renderer test. Requires FFmpeg/ffprobe on PATH.
"""
import argparse
import gzip
import hashlib
import json
from fractions import Fraction
from pathlib import Path
import re
import subprocess
import xml.etree.ElementTree as ET

FILES = {
    "Untitled.prproj": (27653, "125a503fbdc026bf672f05ffc0340b75d1be16cbe631ad06aad4b0169faddd02"),
    "result.mp4": (23590553, "c7a3212da8ad4f020526b4ef16ae96564389c19944536ee13ef9308b1821acec"),
    "v4.mp4": (17445368, "7dcd850a9455e6c70cbf5bd9c0171f1c32fbfc62a2ecd57ecdf7ea58056edc57"),
    "v5.mp4": (14972807, "99416c6d414bc0408a7bb41057c9d87fb7494049e48524564723cef09753f596"),
}
RATE = Fraction(30000, 1001)
TICKS = 254016000000
CHECKPOINTS = (67, 80, 100, 120, 137, 217, 222, 229, 273, 280, 290, 300)


def check(ok, message):
    if not ok:
        raise ValueError(message)


def extract(path):
    probe = json.loads(subprocess.check_output(["ffprobe", "-v", "error", "-select_streams", "v:0",
        "-show_entries", "stream=width,height,r_frame_rate,nb_frames", "-of", "json", str(path)]))["streams"]
    check(len(probe) == 1, "expected one picture stream")
    s = probe[0]
    data = subprocess.check_output(["ffmpeg", "-v", "error", "-nostdin", "-threads", "1", "-i", str(path),
        "-map", "0:v:0", "-vf", "scale=64:36:flags=area,format=gray", "-filter_threads", "1", "-an",
        "-threads", "1", "-f", "rawvideo", "-fps_mode", "passthrough", "-"])
    n = 64 * 36
    check(len(data) == int(s["nb_frames"]) * n, "decoded frame count disagrees with header")
    return [data[i:i+n] for i in range(0, len(data), n)], Fraction(s["r_frame_rate"])


def mae(a, b):
    return sum(abs(i-j) for i, j in zip(a, b)) / len(a)


def run(root):
    for name, (size, digest) in FILES.items():
        p = root / name
        check(p.stat().st_size == size and hashlib.sha256(p.read_bytes()).hexdigest() == digest,
              "not the pinned producer file: " + name)
    project = ET.fromstring(gzip.decompress((root / "Untitled.prproj").read_bytes()))
    by = {n.get("ObjectID"): n for n in project if n.get("ObjectID")}
    clips, overlays = [], []
    for n in project.findall("VideoClipTrackItem"):
        sub = by[n.find(".//SubClip").get("ObjectRef")]
        start = Fraction(int(n.findtext(".//Start")) * RATE, TICKS)
        end = Fraction(int(n.findtext(".//End")) * RATE, TICKS)
        check(start.denominator == end.denominator == 1, "off-grid video cut")
        if sub.findtext("Name") in ("v4.mp4", "v5.mp4"):
            clip = by[sub.find(".//Clip").get("ObjectRef")]
            clips.append((int(start), int(end), sub.findtext("Name"), Fraction(int(clip.findtext(".//InPoint")), TICKS)))
        else:
            overlays.append((int(start), int(end)))
    check([(a,b,n) for a,b,n,i in clips] == [(0,144,"v4.mp4"),(144,251,"v5.mp4"),(251,301,"v4.mp4")],
          "source cut layout changed")
    geo = [n for n in project.findall("VideoFilterComponent") if n.findtext("MatchName") == "AE.ADBE Geometry2"]
    check(len(geo) == 1, "no unique Transform")
    ps = [by[v.get("ObjectRef")] for v in geo[0].findall("./Component/Params/Param")]
    ps = {n.findtext("Name"): n for n in ps}
    val = lambda k: float(ps[k].findtext("StartKeyframe").split(",")[1])
    angles = [float(k.split(",")[1]) for k in ps["Rotation"].findtext("Keyframes").split(";") if k]
    check(val("Scale Height") == 300 and val("Shutter Angle") == 214 and len(set(angles)) == 2,
          "Transform no longer matches the producer controls")
    fx = [n.findtext("MatchName") for n in project.findall("VideoFilterComponent")]
    check(fx.count("AE.ADBE Mirror") == 4 and "PR.ADBE Replicate" in fx, "missing compound effects")
    mp4 = (root / "result.mp4").read_bytes()
    paths = re.findall(rb'creatorAtom:(?:posixProjectPath|uncProjectPath)="([^"]+)', mp4)
    check(any(p.replace(b"\\",b"/").endswith(b"/Untitled.prproj") for p in paths)
          and b"Adobe Premiere Pro 2022.0 (Macintosh)" in mp4, "unmatched project name or producer")
    media = {name: extract(root/name) for name in ("v4.mp4", "v5.mp4", "result.mp4")}
    frames, rate = media["result.mp4"]
    check(rate == RATE and len(frames) == 395, "unexpected exported picture stream")
    def bypass_source(t):
        a, _, name, offset = next(c for c in clips if c[0] <= t < c[1])
        src, source_rate = media[name]
        k = round((offset + (t-a)/RATE) * source_rate)
        return src, k

    errors, wrong = [], []
    for t in CHECKPOINTS:
        check(not any(a <= t < b for a,b in overlays), "test point lies in an active effect/graphic")
        source, k = bypass_source(t)
        errors.append(mae(frames[t], source[k]))
        wrong.append(mae(frames[t], source[k+12]))
    check(max(errors) < 1, "source/frame fit failed")
    check(sum(wrong) > sum(errors)*10, "wrong source timing no longer discriminates")
    tail = max(max(frame) for frame in frames[301:])
    check(tail <= 3, "tail no longer near black")
    bypass = []
    for t in range(138,150):
        source, k = bypass_source(t)
        bypass.append(mae(frames[t], source[k]))
    check(max(bypass) > 10, "bypassing the producer's compound transition no longer fails")
    return {"producer":"Adobe Premiere Pro 2022.0 (Macintosh)", "picture_clip_end_frame":301,
            "export_frames":len(frames), "tail_max_gray_64x36":tail,
            "clean_checkpoints":len(errors), "max_clean_luma_mae_255":round(max(errors),4),
            "mean_offset12_negative_luma_mae_255":round(sum(wrong)/len(wrong),4),
            "scale_height_percent":val("Scale Height"), "rotation_keys_deg":angles,
            "effect_window":[138,150], "max_bypass_luma_mae_255":round(max(bypass),4),
            "shutter_angle_deg":val("Shutter Angle"), "isolated_motion_calibration":False}


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("fixture_directory", type=Path)
    print(json.dumps(run(p.parse_args().fixture_directory), indent=2))
