#!/usr/bin/env python3
"""Two actual source projects, author API records, and creator master; no reconstruction or Adobe execution."""
import argparse, array, gzip, hashlib, json, math, runpy, subprocess, sys
from fractions import Fraction as F
from pathlib import Path
import xml.etree.ElementTree as ET

api=runpy.run_path(str(Path(__file__).with_name("inventory-premiere-corpus.py")))
def check(ok,why):
    if not ok: raise ValueError(why)
def pinned(path,h):
    check(path.stat().st_size<=32_100_000,"input outside fixture budget")
    raw=path.read_bytes()
    check(hashlib.sha256(raw).hexdigest()==h,"wrong input: "+path.name)
    return raw
def decode(path,codec,fmt,typecode):
    data=subprocess.check_output(["ffmpeg","-nostdin","-v","error","-threads","1","-i",str(path),"-map","0:a:0",
                                  "-vn","-t","15","-c:a",codec,"-f",fmt,"-"],timeout=35)
    vals=array.array(typecode);vals.frombytes(data)
    if sys.byteorder=="big":vals.byteswap()
    return vals
def streams(path):
    return json.loads(subprocess.check_output(["ffprobe","-v","error","-select_streams","a","-show_entries",
        "stream=codec_name,channels,sample_rate,start_pts","-of","json",str(path)],timeout=15))["streams"]

def main():
    p=argparse.ArgumentParser(description=__doc__)
    for name in ("minimal_projects","api_dumps","creator_project","camera","export"):p.add_argument(name,type=Path)
    a=p.parse_args()
    for name,proj,api_sha,expected in (
        ("17_audio_mute","c39ce082bb3e1df1140521dbc5f1d55d9ea357f78af9db20cd0ec0cd20944544","dd1b3fdb1ff987caa1b55f9bae102d060d5dccf6f1172d266df507b2a7ac0374",True),
        ("13_track_mute","11583c16c55a475d180b9e1e932a15b2f12b13d3a5c7dbfd4ca9197f80a20b1f","3145d22027188b8e7d752d5e34634269c82755c8da820157317808edc9eb0024",False)):
        original=pinned(a.minimal_projects/(name+".prproj"),proj)
        record=json.loads(pinned(a.api_dumps/(name+".json"),api_sha))
        seq,=[s for s in record["sequences"] if s["name"]=="Seq A"]
        check([t["isMuted"] for t in seq["audioTracks"]]==[expected,False,False] and
              [t["isMuted"] for t in seq["videoTracks"]]==[not expected,False,False],"author mute record mismatch")
        rows=api["inspect"](original)["track_fader_mutes"]
        check(([(r["track_index"],r["fader_id"],r["parameter_id"],r["placements"]) for r in rows])==
              ([(0,"126","153",1)] if expected else []),"author vs inspected mute mismatch")

    packed=pinned(a.creator_project,"b31a5cd9a139f4c4529485abdb57c99df83b6546bff072548ebffb01d2fb145f")
    pinned(a.camera,"932d98fd653cb0c3397116a285698e8d4315b71ac610c16ab4b2e9b131785f9b")
    pinned(a.export,"e9b542cd625e753d32b0265cb8816eafd1e7bea94b14db0b7cf16b6112d991a3")
    xml=gzip.decompress(packed);r=ET.fromstring(xml)
    row,=api["track_fader_mutes"](r)
    check((row["track_index"],row["fader_id"],row["parameter_id"],row["placements"])==(0,"156","332",1),"creator mute row")
    ids={e.get("ObjectID"):e for e in r if e.get("ObjectID")}
    tr=r.find("AudioClipTrack[@ObjectUID='"+row["track_uid"]+"']")
    track_item,=tr.findall("ClipTrack/ClipItems/TrackItems/TrackItem")
    it=ids[track_item.get("ObjectRef")].find("ClipTrackItem");sub=ids[it.find("SubClip").get("ObjectRef")];clip=ids[sub.find("Clip").get("ObjectRef")]
    check(sub.findtext("Name")=="IMG_8445.MOV","wrong camera placement")
    ticks=254016000000
    s,e=(int(it.findtext("TrackItem/"+tag)) for tag in ("Start","End"))
    i,o=(int(clip.findtext("Clip/"+tag)) for tag in ("InPoint","OutPoint"))
    check(i==0 and e-s==o and [F(n,ticks)*F(30000,1001) for n in (s,e)]==[299,387],"source/placement timings")
    dry_info,=streams(a.camera);wet_info,=streams(a.export)
    check((dry_info["codec_name"],dry_info["sample_rate"],dry_info["channels"],dry_info["start_pts"])==("pcm_s16le","44100",1,0) and
          (wet_info["codec_name"],wet_info["sample_rate"],wet_info["channels"],wet_info["start_pts"])==("aac","48000",2,0),"audio topology")
    n=int(F(o*44100,ticks));first=math.ceil(F(s*48000,ticks));last=math.floor(F(e*48000,ticks))
    dry=decode(a.camera,"pcm_s16le","s16le","h")[:n]
    wet=decode(a.export,"pcm_f32le","f32le","f")[2*first:2*last]
    check(len(dry)==n==129489 and sum(x!=0 for x in dry)==125994 and max(abs(x) for x in dry)==476,"source not the witnessed signal")
    check(len(wet)==(last-first)*2==281880 and all(x==0 for x in wet),"published mix not exactly silent in chosen window")
    # Break specific owner edges or contradict the boolean. These negatives are mutations,
    # not additional authentic authored mutes. The exact final remains read-only.
    for edit in ("wrong_owner","split_boolean","animated","wrong_slot","duplicate_owner","video_not_audio"):
        root=ET.fromstring(xml); by={x.get("ObjectID"):x for x in root if x.get("ObjectID")}
        ch=root.find("AudioClipTrack[@ObjectUID='"+row["track_uid"]+"']/AudioTrack/ComponentOwner/Components")
        par=by["332"];f=by["156"]
        if edit=="wrong_owner":ch.set("ObjectRef","missing")
        elif edit=="split_boolean":par.find("CurrentValue").text="false"
        elif edit=="animated":ET.SubElement(par,"Keyframes").text="1,true"
        elif edit=="wrong_slot":f.find(".//Param[@Index='1']").set("Index","0")
        elif edit=="duplicate_owner":by["159"].find(".//Param[@Index='1']").set("ObjectRef","332")
        else:root.find("AudioClipTrack[@ObjectUID='"+row["track_uid"]+"']").tag="VideoClipTrack"
        check(not api["track_fader_mutes"](root),"false mute from "+edit)
    print("PASS: two author API states, one real creator muted A1; 125994/129489 dry samples nonzero (peak 476 s16); 281880/281880 published stereo f32 samples exactly zero in [299,387) interior; six adverse graph controls.")

if __name__=="__main__":main()
