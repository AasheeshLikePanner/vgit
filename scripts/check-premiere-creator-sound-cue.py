#!/usr/bin/env python3
"""Pinned external cue correlation. Not a Premiere render or a passing native sync gate."""
import argparse
from fractions import Fraction as F
import gzip
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import xml.etree.ElementTree as ET

import numpy as np

# Exact revision and provenance in docs/premiere-creator-sound-cue.md.
FILES = {
    "Untitled.prproj": (27653, "125a503fbdc026bf672f05ffc0340b75d1be16cbe631ad06aad4b0169faddd02"),
    "result.mp4": (23590553, "c7a3212da8ad4f020526b4ef16ae96564389c19944536ee13ef9308b1821acec"),
    "v4.mp4": (17445368, "7dcd850a9455e6c70cbf5bd9c0171f1c32fbfc62a2ecd57ecdf7ea58056edc57"),
    "v5.mp4": (14972807, "99416c6d414bc0408a7bb41057c9d87fb7494049e48524564723cef09753f596"),
    "jump01.mp3": (13029, "9a03d59621d8cdfdf858d377404f8823f391ce76934b78430ac4123e146b2a13"),
}
TICKS = 254016000000
OUT_HZ = 48000
FRAMERATE = F(30000,1001)
N = 18000  # Interior of the 19,219.2-sample authored duration.
SEARCH = 4096

def check(ok,why):
    if not ok: raise ValueError(why)

def one(items):
    items=list(items);check(len(items)==1,"ambiguous producer record");return items[0]

def pcm(path, input_flags=(), output_rate=OUT_HZ):
    meta=json.loads(subprocess.check_output(["ffprobe","-v","error","-select_streams","a","-show_entries",
        "stream=channels,start_pts","-of","json",str(path)]))["streams"]
    check(len(meta)==1 and meta[0]["channels"]==2 and meta[0]["start_pts"]==0,"expected one stereo track at PTS 0")
    raw=subprocess.check_output(["ffmpeg","-nostdin","-v","error","-threads","1",*input_flags,"-i",str(path),"-map","0:a:0",
        "-t","25","-vn","-ar",str(output_rate),"-f","f32le","-"])
    return np.frombuffer(raw,dtype="<f4").reshape(-1,2)

def placement(path):
    root=ET.fromstring(gzip.decompress(path.read_bytes()))
    ids={e.get("ObjectID"):e for e in root if e.get("ObjectID")}
    uids={e.get("ObjectUID"):e for e in root if e.get("ObjectUID")}
    seq=one(root.findall("Sequence"))
    groups=(ids[e.get("ObjectRef")] for e in seq.findall("TrackGroups/TrackGroup/Second"))
    group=one(g for g in groups if g.tag=="AudioTrackGroup")
    rows=[]
    for ref in group.findall("TrackGroup/Tracks/Track"):
        tr=uids[ref.get("ObjectURef")]
        for refitem in tr.findall("ClipTrack/ClipItems/TrackItems/TrackItem"):
            it=ids[refitem.get("ObjectRef")].find("ClipTrackItem"); sub=ids[it.find("SubClip").get("ObjectRef")]
            clip=ids[sub.find("Clip").get("ObjectRef")];name=sub.findtext("Name")
            rows.append(name)
            if name=="jump01.mp3":
                chain=ids[it.find("ComponentOwner/Components").get("ObjectRef")]
                check(chain.findtext("DefaultVol")=="true" and not chain.findall("ComponentChain/Components/Component"),"explicit or changed cue processing")
                source=ids[clip.find("Clip/Source").get("ObjectRef")]
                media=uids[source.find("MediaSource/Media").get("ObjectURef")]
                stream=ids[media.find("AudioStream").get("ObjectRef")]
                ticks_per_sample=int(stream.findtext("FrameRate"))
                source_len=int(source.findtext("OriginalDuration"))
                check(ticks_per_sample==5760000 and source_len==int(stream.findtext("Duration"))==139345920000,
                      "changed source rate/duration")
                start,end=(int(it.findtext("TrackItem/"+v)) for v in ("Start","End"))
                check([int(clip.findtext("Clip/"+v)) for v in ("InPoint","OutPoint")]==[0,end-start],"unexpected source trim")
    check(sorted(rows)==["jump01.mp3","v4.mp4","v4.mp4","v5.mp4"],"changed active sources")
    check([F(t,TICKS)*FRAMERATE for t in (start,end)]==[138,150],"changed cue frame range")
    return F(start*OUT_HZ,TICKS),F(end*OUT_HZ,TICKS),F(source_len,TICKS)

def compare(stem, output, at):
    # Fixed timing is scored first. Diagnostic lag search does NOT replace it.
    base=round(at); check(base>=0 and len(stem)>=N and len(output)>=base+N,"short reference")
    score=[]
    for c in range(2):
        src=stem[:N,c].astype("d")
        corr=lambda a,b: float(np.corrcoef(a,b)[0,1])
        fixed=corr(src,output[base:base+N,c])
        lo=max(0,base-SEARCH);hi=min(len(output),base+N+SEARCH)
        window=output[lo:hi,c].astype("d")
        size=1<<(len(window)+len(src)-2).bit_length()
        cross=np.fft.irfft(np.fft.rfft(window,size)*np.fft.rfft(src[::-1],size),size)
        best=lo+int(np.argmax(cross[N-1:len(window)]))
        sample=output[best:best+N,c]
        score.append({"fixed_corr":fixed,"diagnostic_lag_samples":best-base,
                      "diagnostic_corr":corr(src,sample),"wrong_channel_corr":corr(stem[:N,1-c],sample)})
    return score

def render(vgit, cue, tmp):
    seq=ET.Element("sequence");ET.SubElement(seq,"name").text="only the creator's jump cue";ET.SubElement(seq,"duration").text="150"
    def rate(parent):
        r=ET.SubElement(parent,"rate");ET.SubElement(r,"timebase").text="30";ET.SubElement(r,"ntsc").text="TRUE"
    rate(seq);m=ET.SubElement(seq,"media");ET.SubElement(ET.SubElement(m,"video"),"track");track=ET.SubElement(ET.SubElement(m,"audio"),"track")
    it=ET.SubElement(track,"clipitem",id="cue")
    for tag,val in [("name","jump01.mp3"),("start","138"),("end","150"),("in","0"),("out","12")]:
        ET.SubElement(it,tag).text=val
    rate(it);f=ET.SubElement(it,"file",id="cue-file");ET.SubElement(f,"pathurl").text=cue.resolve().as_uri();rate(f)
    a=ET.SubElement(ET.SubElement(f,"media"),"audio");ET.SubElement(a,"channelcount").text="2"
    doc=ET.Element("xmeml",version="4");doc.append(seq);ET.ElementTree(doc).write(tmp/"cue.xml",encoding="utf-8")
    for args in (["init","cue.xml"],["save","-m","isolated cue"],["render","HEAD","-o","candidate.mp4"]):
        subprocess.run([str(vgit.resolve()),*args],cwd=tmp,check=True,stdout=subprocess.DEVNULL)
    return pcm(tmp/"candidate.mp4")

def timing_diagnosis(source, producer, rendered, dry, native, candidate, at, tmp):
    # The primary fixed-time comparison is never changed. SHA checks already
    # ran: these offsets are observations of this exact file only.
    data=source.read_bytes()
    check(data[:5]==b"ID3\x03\x00" and data[2094:2098]==b"Info" and data[2214:2223]==b"SIT4.50.0",
          "unexpected pinned MP3 tags")
    check(data[2098:2106]==bytes.fromhex("0000000f00000014"),"unexpected Info flags/frame count")
    packed=int.from_bytes(data[2235:2238],"big")
    check((packed>>12, packed&4095)==(576,1681),"unexpected extension bytes")
    # Test counting the MPEG frame containing Info as audio, without changing
    # any compressed audio frame or the user's asset.
    variant=tmp/"info-as-audio.mp3"
    variant.write_bytes(data[:2094]+b"Junk"+data[2098:])
    counts=[len(pcm(p,output_rate=44100)) for p in (source,variant)]
    check(counts==[23040,24192],"source demux frame treatment changed")
    def lag(src, target, pos):
        channels=compare(src,target,pos)
        shifts=[r["diagnostic_lag_samples"] for r in channels]
        check(shifts[0]==shifts[1] and min(r["diagnostic_corr"] for r in channels)>.99,
              "hypothesis did not reproduce the cue in both channels")
        return shifts[0]
    frame_shift=lag(dry,pcm(variant),0)
    flags=("-ignore_editlist","1")
    native_raw=pcm(producer,flags);candidate_raw=pcm(rendered,flags)
    pos=round(at)
    native_delta=lag(native[pos:],native_raw,at)
    vgit_delta=lag(candidate[pos:],candidate_raw,at)
    raw_diff=lag(candidate_raw[pos:],native_raw,at)
    check((frame_shift,native_delta,vgit_delta,raw_diff)==(1254,0,1024,1252),"codec/container diagnostic changed")
    return {"ffmpeg_source_frames_info_skipped_vs_counted":counts,
            "source_info_frame_waveform_shift_at_48k":frame_shift,
            "ignore_edit_list_shift_producer":native_delta,"ignore_edit_list_shift_vgit":vgit_delta,
            "both_without_edit_lists_residual":raw_diff,
            "remaining_vs_counted_info_frame":raw_diff-frame_shift,"correction_established":False}

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("transition_folder",type=Path);p.add_argument("jump_mp3",type=Path);p.add_argument("--vgit",type=Path,required=True)
    p.add_argument("--timing-diagnosis", action="store_true", help="separate Info-frame and edit-list observations without correcting the comparison")
    args=p.parse_args()
    paths={n:args.transition_folder/n for n in FILES};paths["jump01.mp3"]=args.jump_mp3
    for n,(size,digest) in FILES.items():
        path=paths[n]
        check(path.stat().st_size==size and hashlib.sha256(path.read_bytes()).hexdigest()==digest,"wrong producer asset: "+n)
    start,end,native_source_duration=placement(paths["Untitled.prproj"])
    track=one(json.loads(subprocess.check_output(["ffprobe","-v","error","-select_streams","a:0",
        "-show_entries","stream=duration_ts,time_base,sample_rate","-of","json",str(args.jump_mp3)]))["streams"])
    reported_duration=int(track["duration_ts"])*F(track["time_base"])
    delta=(native_source_duration-reported_duration)*int(track["sample_rate"])
    check(delta==1152,"changed MP3 duration interpretation")
    check(all(np.max(np.abs(pcm(paths[name]))) < 1e-7 for name in ("v4.mp4","v5.mp4")),"additional audible camera track")
    dry=pcm(args.jump_mp3);native=pcm(paths["result.mp4"])
    # No other loud edit is present outside a narrow allowance at both boundaries.
    check(np.max(np.abs(native[:round(start)-SEARCH])) < 1e-6 and
          np.max(np.abs(native[round(end)+SEARCH:])) < 1e-6,"another audible item in mix")
    extra={}
    with tempfile.TemporaryDirectory() as d:
        tmp=Path(d)
        candidate=render(args.vgit,args.jump_mp3,tmp)
        if args.timing_diagnosis:
            extra["timing_diagnosis"]=timing_diagnosis(args.jump_mp3,paths["result.mp4"],tmp/"candidate.mp4",
                                                       dry,native,candidate,start,tmp)
    prod=compare(dry,native,start);vgit=compare(dry,candidate,start)
    direct=compare(candidate[round(start):],native,start)
    for x in prod+direct:
        check(abs(x["fixed_corr"])<.1 and x["diagnostic_corr"]>.99 and
              x["diagnostic_lag_samples"]==2276 and x["wrong_channel_corr"]<x["diagnostic_corr"]-.01,
              "published cue discrepancy/control changed; investigate, do not accept a new shift")
    for x in vgit:
        check(x["diagnostic_lag_samples"]==0 and x["fixed_corr"]>.99,"isolated VGit cue missed the declared nearest sample")
    print(json.dumps({**extra,"start_sample_exact":str(start),"end_sample_exact":str(end),"stereo_samples_compared_per_channel":N,
        "source_duration_delta_at_44100_samples":int(delta),
        "source_vs_producer":prod,"source_vs_vgit":vgit,"vgit_vs_producer":direct,
        "producer_sample_alignment_matches":False,"native_render_gate_passed":False},indent=2))

if __name__=="__main__": main()
