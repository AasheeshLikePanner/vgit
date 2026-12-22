#!/usr/bin/env python3
"""Check the real VGit review renderer without importing an unsupported Premiere XML transition."""
import argparse
from fractions import Fraction
import importlib.util
import json
from pathlib import Path
import statistics
import subprocess
import tempfile

script = Path(__file__).with_name("premiere-dissolve-fixture.py")
spec = importlib.util.spec_from_file_location("fixture", script)
f = importlib.util.module_from_spec(spec)
spec.loader.exec_module(f)


def otio(fps=30):
    def obj(typ, **k):
        return {"OTIO_SCHEMA":typ, **k}
    def rt(v):
        return obj("RationalTime.1", rate=float(fps), value=v)
    def rng(s,d):
        return obj("TimeRange.1", start_time=rt(s), duration=rt(d))
    def clip(name,start):
        ref = obj("ExternalReference.1", target_url=name+".mov", available_range=rng(0,90))
        return obj("Clip.2", name=name, source_range=rng(start,36), active_media_reference_key="DEFAULT_MEDIA",
                   media_references={"DEFAULT_MEDIA":ref})
    tr = obj("Transition.1", name="Cross Dissolve", transition_type="SMPTE_Dissolve",
             in_offset=rt(12), out_offset=rt(13))
    track = obj("Track.1", name="V1", kind="Video", children=[clip("A",4),tr,clip("B",18)])
    return obj("Timeline.1", name="Independent OTIO dissolve", global_start_time=rt(0),
               tracks=obj("Stack.1",children=[track]))


def measure(path,fps=30):
    probe = json.loads(subprocess.check_output(["ffprobe","-v","error","-threads","1","-select_streams","v",
        "-show_entries","frame=best_effort_timestamp:stream=time_base,width,height","-of","json",str(path)]))
    stream, = probe["streams"]
    if stream["width"]*9 != stream["height"]*16:
        raise ValueError("unexpected aspect ratio")
    pts = [int(z["best_effort_timestamp"])*Fraction(stream["time_base"]) for z in probe["frames"]]
    if pts != [Fraction(t)/fps for t in range(72)]:
        raise ValueError("wrong duration, timing or frame count")
    # Review output is scaled/lossy. Reduce to the authored grid and use the
    # stripe interiors, rather than pretending this is an exact-pixel result.
    b = subprocess.check_output(["ffmpeg","-nostdin","-v","error","-threads","1","-filter_threads","1",
        "-i",str(path),"-map","0:v:0","-vf","scale=320:180:flags=area","-fps_mode","passthrough",
        "-threads","1","-f","rawvideo","-pix_fmt","gray","pipe:1"])
    size = f.W*f.H
    if len(b) != 72*size:
        raise ValueError("wrong decoded frame count")
    worst = 0.0
    for t in range(72):
        i = t*size + f.W*(f.H//2)
        row = b[i:i+f.W]
        v = [statistics.median(row[x+5:x+15]) for x in range(0,f.W,20)]
        if t == 0:
            lo,hi = v[1],v[0]
            if abs(lo-32)>4 or abs(hi-224)>4:
                raise ValueError("invalid reference anchors")
        w = (v[1]-lo)/(hi-lo)
        if abs(w-max(0,min(1,(t-24)/25))) > .02:
            raise ValueError(f"frame {t}: unexpected VGit review fade weight {w}")
        a,bv = f.bands("A",t+4),f.bands("B",t-18)
        for j in range(16):
            predicted = lo+((1-w)*(a[j]-32)+w*(bv[j]-32))*(hi-lo)/192
            err = abs(predicted-v[j])
            if err > 3:
                raise ValueError(f"frame {t}, strip {j}: predicted {predicted:g}, saw {v[j]:g}")
            worst = max(worst,err)
    print(f"VGit OTIO fallback: 72/72 timestamps, 1152/1152 strip probes; worst error {worst:.2f} gray codes")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("vgit", type=Path, help="path to the VGit executable")
    args = p.parse_args()
    exe = str(args.vgit.resolve(strict=True))
    with tempfile.TemporaryDirectory() as temp:
        d = Path(temp) / "test"
        f.create(d)
        (d / "cut.otio").write_text(json.dumps(otio()))
        for cmd in (["init","cut.otio"],["save","-m","OTIO calibration"],["render","-o","review.mp4"]):
            subprocess.run([exe,*cmd],cwd=d,check=True)
        measure(d/"review.mp4")


if __name__ == "__main__":
    main()
