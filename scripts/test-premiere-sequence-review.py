#!/usr/bin/env python3
"""End-to-end one-file offline review against the independent 312-frame Adobe original."""
import argparse
import array
from fractions import Fraction
import hashlib
import json
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import tempfile
from urllib.request import urlopen

LIB=runpy.run_path(str(Path(__file__).with_name("test-premiere-basic-motion-reference.py")))
C_SHA="4ee70518ddade89519880d01d7e7e54e066d4853ad681e94f069b0e842ccfe3b"


def check(ok,why):
    if not ok:
        raise ValueError(why)


def run(*cmd,refuse=False):
    p=subprocess.run(cmd,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
    if (p.returncode==0)==refuse:
        raise ValueError(p.stdout.decode(errors="replace")[:1600])
    return p.stdout


def media_signature(path):
    p=json.loads(run("ffprobe","-v","error","-show_entries",
       "stream=index,codec_type,codec_name,width,height,sample_rate,channels,time_base,start_pts,duration_ts:frame=stream_index,best_effort_timestamp,nb_samples",
       "-of","json",str(path)))
    v,a=p["streams"]
    check((v["codec_name"],v["width"],v["height"],a["codec_name"],a["channels"],int(a["sample_rate"]))==
          ("h264",1280,720,"aac",2,48000),"unexpected streams")
    stamps=[int(f["best_effort_timestamp"])*Fraction(v["time_base"]) for f in p["frames"] if f["stream_index"]==v["index"]]
    check(stamps==[Fraction(i,24) for i in range(312)],"video frame count or PTS changed")
    count=0
    for f in p["frames"]:
        if f["stream_index"]==a["index"]:
            check(int(f["best_effort_timestamp"])*Fraction(a["time_base"])==Fraction(count,48000),"non-contiguous AAC clock")
            count+=int(f["nb_samples"])
    check(624000<=count<=625024,"AAC sample coverage changed")
    pcm=array.array("f");pcm.frombytes(run("ffmpeg","-nostdin","-v","error","-threads","1","-i",str(path),"-map","0:a:0","-c:a","pcm_f32le","-f","f32le","-"))
    check(len(pcm)==2*count,"audio decoder sample count changed")
    return max(abs(min(pcm)),abs(max(pcm))),count


def scores(out,ref):
    rows=run("ffmpeg","-nostdin","-v","error","-filter_complex_threads","1",
        "-threads","1","-i",str(out),"-threads","1","-i",str(ref),
        "-filter_complex","[0:v][1:v]ssim=stats_file=-[p]","-map","[p]","-an","-f","null","-").decode()
    values=[float(v) for v in re.findall(r"\bAll:([0-9.]+)",rows)]
    check(len(values)==312,"incomplete per-frame comparison")
    return values


def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("vgit",type=Path)
    g=p.add_mutually_exclusive_group(required=True);g.add_argument("--fetch",action="store_true");g.add_argument("--fixture-dir",type=Path)
    args=p.parse_args();exe=str(args.vgit.resolve(strict=True))
    with tempfile.TemporaryDirectory() as wd:
        temp=Path(wd)
        kit=args.fixture_dir.resolve(strict=True) if args.fixture_dir else temp/"kit"
        LIB["assets"](kit,args.fetch); c=kit/"media/clip-c.mp4"
        if args.fetch:
            with urlopen(LIB["BASE"]+"media/clip-c.mp4",timeout=30) as conn:
                dat=conn.read(18145)
            check(len(dat)==18144 and hashlib.sha256(dat).hexdigest()==C_SHA,"wrong clip-c")
            c.write_bytes(dat)
        check(c.stat().st_size==18144 and hashlib.sha256(c.read_bytes()).hexdigest()==C_SHA,"missing/mismatched clip-c")
        doc=temp/"original.xml"; shutil.copyfile(LIB["XML"],doc); original=doc.read_bytes()
        ref=kit/"public-fixture/premiere-synthetic-final.mp4"
        result=temp/"one-review.mp4"
        def render(xml,out,folder=kit/"media",refuse=False):
            return run(exe,"premiere","preview-sequence",str(xml),"-media-dir",str(folder),"-o",str(out),refuse=refuse)
        render(doc,result)
        check(doc.read_bytes()==original,"changed the original XML")
        out_peak,samples=media_signature(result);ref_peak,ref_samples=media_signature(ref)
        check(out_peak==0 and ref_peak<=1/32768 and samples==ref_samples,"output/reference is not the characterized silence")
        values=scores(result,ref)
        check(min(values)>=.991,"at least one picture disagrees with the native reference")
        digest=hashlib.sha256(result.read_bytes()).digest();render(doc,result,refuse=True)
        check(hashlib.sha256(result.read_bytes()).digest()==digest,"overwrote existing output")
        # The original path is never a permitted destination.
        render(doc,doc,refuse=True);check(doc.read_bytes()==original,"clobbered the input")
        changed=temp/"distance.xml"; changed.write_bytes(original.replace(b"<vert>-0.105556</vert>",b"<vert>-0.102778</vert>",1))
        check(changed.read_bytes()!=original,"missing two-pixel control")
        wrong=temp/"wrong-offset.mp4";render(changed,wrong);offset=scores(wrong,ref)
        check(min(offset[48:120])<.985 and min(offset[:48]+offset[120:])>=.991,"wrong location not independently discriminated")
        # Same-format, wrong source illustrates why relinking the right files matters.
        swap=temp/"swap";shutil.copytree(kit/"media",swap);shutil.copyfile(swap/"clip-a.mp4",swap/"clip-c.mp4")
        bad=temp/"wrong-source.mp4";render(doc,bad,swap);source=scores(bad,ref)
        check(max(source[216:288])<.98 and min(source[:216]+source[288:])>=.991,"wrong source not independently discriminated")
        # Unlike a same-duration swap, a 96-frame substitute is distinguishable
        # from the claimed 144-frame file even though the edit only needs 72 frames.
        swap_c=swap/"clip-c.mp4"
        swap_c.unlink()
        run("ffmpeg","-nostdin","-v","error","-threads","1","-i",str(swap/"clip-a.mp4"),"-map","0:v:0",
            "-an","-frames:v","96","-c:v","libx264","-threads:v","1","-pix_fmt","yuv420p","-preset","fast",str(swap_c))
        refused=temp/"relinked-short-source.mp4"
        diagnostic=render(doc,refused,swap,refuse=True)
        check(b"source has 96 frames; declared duration is 144" in diagnostic and not refused.exists(),
              "different-length relink accepted, published, or refused for the wrong reason")
        # Embedded source sound is NOT timeline-authored sound. A loud AAC
        # source track must not leak into a review whose timeline has no edits.
        shutil.copyfile(c,swap/"clip-c.mp4")
        noisy=swap/"with-tone.mp4"
        run("ffmpeg","-nostdin","-v","error","-threads","1","-i",str(swap/"clip-a.mp4"),"-f","lavfi",
            "-i","sine=frequency=880:sample_rate=48000:duration=6","-map","0:v:0","-map","1:a:0",
            "-c:v","copy","-c:a","aac","-threads:a","1","-movflags","+faststart",str(noisy))
        noisy.replace(swap/"clip-a.mp4")
        with_sound=temp/"embedded-source-tone.mp4";render(doc,with_sound,swap)
        leak_peak,_=media_signature(with_sound)
        check(leak_peak==0 and min(scores(with_sound,ref))>=.991,"embedded camera audio leaked or changed the cut")
        audio=temp/"authored.xml";audio.write_bytes(original.replace(b"<numOutputChannels>1",b"<filter/><numOutputChannels>1",1))
        impossible=temp/"should-not-exist.mp4";render(audio,impossible,refuse=True)
        check(not impossible.exists() and not list(temp.glob(".vgit-sequence-*")),"failed run published an artifact or left staging behind")
        print(json.dumps({"single_file_frames":len(values),"min_ssim_all":min(values),"min_ssim_source_open":min(values[:48]),
          "min_ssim_overlay":min(values[48:120]),"min_ssim_remaining_sources":min(values[120:288]),"min_ssim_matte":min(values[288:]),
          "wrong_2px_min_ssim":min(offset[48:120]),"wrong_source_max_ssim":max(source[216:288]),
          "embedded_source_tone_output_peak_float":leak_peak,"output_peak_float":out_peak,"reference_peak_float":ref_peak,"decoded_stereo_sample_frames_including_aac_padding":samples,
          "editability_or_native_execution":False},indent=2))


if __name__=="__main__":
    main()
