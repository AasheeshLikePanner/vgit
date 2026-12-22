#!/usr/bin/env python3
"""Compare all picture intervals without pretending the original XML was supported.

The deliberate lower-track projection, specialized Overlay preview and missing
matte object are reported separately. No artifact is an editable full sequence.
"""
import argparse
from fractions import Fraction
import hashlib
import json
from pathlib import Path
import re
import runpy
import subprocess
import tempfile
from urllib.request import urlopen
import xml.etree.ElementTree as ET

LIB = runpy.run_path(str(Path(__file__).with_name("test-premiere-basic-motion-reference.py")))
CHECK_MATTE = runpy.run_path(str(Path(__file__).with_name("check-premiere-color-matte.py")))["verify"]
C_SHA = "4ee70518ddade89519880d01d7e7e54e066d4853ad681e94f069b0e842ccfe3b"


def check(ok, message):
    if not ok:
        raise ValueError(message)


def execute(*args, cwd=None, refuse=False):
    p = subprocess.run(args,cwd=cwd,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
    if (p.returncode == 0) == refuse:
        raise RuntimeError(p.stdout.decode(errors="replace")[:1200])
    return p.stdout


def main():
    arg = argparse.ArgumentParser(description=__doc__)
    arg.add_argument("vgit",type=Path)
    group = arg.add_mutually_exclusive_group(required=True)
    group.add_argument("--fixture-dir",type=Path)
    group.add_argument("--fetch",action="store_true")
    args = arg.parse_args()
    exe = str(args.vgit.resolve(strict=True))
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        kit = args.fixture_dir.resolve() if args.fixture_dir else work/"kit"
        LIB["assets"](kit,args.fetch)
        c = kit/"media/clip-c.mp4"
        if args.fetch:
            with urlopen(LIB["BASE"]+"media/clip-c.mp4",timeout=30) as response:
                data = response.read(18145)
            check(len(data)==18144 and hashlib.sha256(data).hexdigest()==C_SHA,"wrong upstream clip-c")
            c.write_bytes(data)
        check(c.stat().st_size==18144 and hashlib.sha256(c.read_bytes()).hexdigest()==C_SHA,"wrong clip-c")
        xml,ref = LIB["XML"],kit/"public-fixture/premiere-synthetic-final.mp4"
        original=json.loads(execute(exe,"premiere","inspect",str(xml),"-json"))
        blockers={(b["feature"],b["detail"]) for b in original["blockers"]}
        check(not original["compatible"] and blockers=={("generatoritem","Color"),("compositemode","texturize"),
              ("filter","basic"),("filter","opacity")}, "unexpected original admission or blockers")
        reject=work/"reject";reject.mkdir();execute(exe,"init",str(xml),cwd=reject)
        execute(exe,"save","-m","original",cwd=reject,refuse=True)

        base=work/"base";base.mkdir()
        doc=ET.parse(xml)
        video=doc.find("./sequence/media/video")
        lower,*others=video.findall("track")
        for t in others:
            video.remove(t)
        lower.remove(lower.find("generatoritem"))
        for url in doc.iter("pathurl"):
            url.text=(kit/"media"/url.text.rsplit("/",1)[1]).as_uri()
        source=base/"explicit-lower-only.xml"
        doc.write(source,encoding="utf-8")
        check(json.loads(execute(exe,"premiere","inspect",str(source),"-json"))["compatible"],
              "ordinary projected cut refused")
        execute(exe,"init",str(source),cwd=base)
        execute(exe,"save","-m","diagnostic: source track only; no overlay or generator",cwd=base)
        execute(exe,"checkout","HEAD","returned.xml",cwd=base)
        returned=ET.parse(base/"returned.xml")
        check(returned.findtext("./sequence/duration")=="312" and not list(returned.iter("generatoritem")),
              "ordinary spacing unexpectedly retained an editable generator")
        lower_mp4=base/"lower.mp4"
        execute(exe,"render","HEAD","-o",str(lower_mp4),cwd=base)
        p=json.loads(execute("ffprobe","-v","error","-select_streams","v:0","-show_entries",
             "stream=width,height,time_base:frame=best_effort_timestamp","-of","json",str(lower_mp4)))
        s,=p["streams"]
        check((s["width"],s["height"])==(960,540),"normal review proxy size changed")
        pts=[int(f["best_effort_timestamp"])*Fraction(s["time_base"]) for f in p["frames"]]
        check(pts==[Fraction(i,24) for i in range(312)],"wrong projected frame count or timestamps")
        metrics=execute("ffmpeg","-nostdin","-v","error","-filter_complex_threads","1",
            "-threads","1","-i",str(lower_mp4),"-threads","1","-i",str(ref),"-filter_complex",
            "[1:v]scale=960:540:flags=bicubic[r];[0:v][r]ssim=stats_file=-[v]","-map","[v]",
            "-an","-f","null","-").decode()
        scores=[float(i) for i in re.findall(r"\bAll:([0-9.]+)",metrics)]
        check(len(scores)==312,"incomplete source-track comparison")
        clean=scores[:48]+scores[120:288]
        check(len(clean)==216 and min(clean)>=.99,"ordinary source cut mismatch")
        check(max(scores[48:120])<.99,"removing the upper layer did not discriminate throughout")
        check(min(scores[288:])==1,"ordinary gap is not visually equivalent to this bottom black tail")
        dest=work/"overlay.mp4"
        execute(exe,"premiere","preview-overlay",str(xml),"-media-dir",str(kit/"media"),
            "-start-frame","48","-end-frame","120","-o",str(dest))
        upper=LIB["min_ssim"](dest,ref,48,120)
        check(upper>=.991,"specialized Overlay preview mismatch")
        # A plain gap looks right on black, but native XML has no gap object.
        # Prove that checkout cannot quietly lose a surviving OTIO annotation.
        execute(exe,"checkout","HEAD","control.otio",cwd=base)
        otio=json.loads((base/"control.otio").read_bytes())
        gap=otio["tracks"]["children"][0]["children"][-1]
        check(gap["OTIO_SCHEMA"]=="Gap.1","missing control gap")
        gap.setdefault("metadata",{})["diagnostic_generator"]={"effectid":"Color",
            "raw_fill_color":{"red":0,"green":0,"blue":0,"alpha":0}}
        (base/"annotated.otio").write_text(json.dumps(otio))
        execute(exe,"save","annotated.otio","-m","negative control: annotated gap",cwd=base)
        out=execute(exe,"checkout","HEAD","must-not-exist.xml",cwd=base,refuse=True)
        check(b"would discard" in out and not (base/"must-not-exist.xml").exists(),
              "did not fail safely on the annotated gap")
        CHECK_MATTE(ref)
        print(json.dumps({"sequence_frames":312,"original_ordinary_import":False,
              "unaffected_normal_review_frames":len(clean),"min_normal_review_ssim":min(clean),
              "normal_review_raster":[960,540],"separate_overlay_review_frames":72,
              "min_separate_overlay_ssim":upper,"max_omitted_overlay_ssim":max(scores[48:120]),
              "native_black_tail_frames":24,"plain_gap_comparison_ssim":min(scores[288:]),
              "projection_preserves_editable_generator":False,"audio_compared":False},indent=2))


if __name__=="__main__":
    main()
