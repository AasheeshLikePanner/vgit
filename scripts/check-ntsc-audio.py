#!/usr/bin/env python3
from array import array
import argparse
import math
from pathlib import Path
import subprocess
from xml.etree import ElementTree as ET

parser=argparse.ArgumentParser()
parser.add_argument("binary", type=Path)
parser.add_argument("directory", type=Path)
parser.add_argument("--expected", type=int, required=True)
args=parser.parse_args()
folder=args.directory.resolve()
folder.mkdir()
bin=args.binary.resolve()
wav=folder/"cue.wav"
subprocess.run(["ffmpeg","-v","error","-f","lavfi","-i","anoisesrc=color=white:amplitude=0.22:r=48000:seed=123:d=1","-af","lowpass=f=9000","-c:a","pcm_s16le",str(wav)],check=True)
def put(node, key, value):
    out=ET.SubElement(node,key)
    out.text=str(value)
    return out
def rate(node):
    r=ET.SubElement(node,"rate")
    put(r,"timebase",24)
    put(r,"ntsc","TRUE")
root=ET.Element("xmeml",version="4")
seq=ET.SubElement(root,"sequence")
put(seq,"name","NTSC sample alignment")
put(seq,"duration",96)
rate(seq)
media=ET.SubElement(seq,"media")
track=ET.SubElement(ET.SubElement(media,"audio"),"track")
for idx, first in enumerate([29,77]):
    clip=ET.SubElement(track,"clipitem",id=f"c{idx}")
    for tag,value in [("name","Cue"),("start",first),("end",first+12),("in",0),("out",12)]:
        put(clip,tag,value)
    rate(clip)
    f=ET.SubElement(clip,"file",id="cue")
    if not idx:
        put(f,"name","cue.wav");put(f,"pathurl",wav.as_uri());put(f,"duration",24);rate(f)
        ET.SubElement(ET.SubElement(f,"media"),"audio")
xml=folder/"cut.xml"
xml.write_bytes(ET.tostring(root))
for cmd in [[bin,"init","cut.xml"],[bin,"save"],[bin,"render","-o","mix.mp4"]]:
    subprocess.run(cmd,cwd=folder,check=True)
def pcm(path):
    b=subprocess.check_output(["ffmpeg","-v","error","-i",str(path),"-vn","-ar","48000","-ac","1","-f","s16le","-"])
    return array("h", b)
source=pcm(wav); result=pcm(folder/"mix.mp4")
assert 192192 <= len(result) <= 193216, len(result)
x=source[960:12000]
nx=sum(v*v for v in x)
for frame in [29,77]:
    begin=frame*2002
    def score(d):
        y=result[begin+960+d:begin+12000+d]
        return sum(a*b for a,b in zip(x,y))/math.sqrt(nx*sum(v*v for v in y))
    scores=[(score(d),d) for d in range(-48,49)]
    s,offset=max(scores)
    print(f"frame={frame} samples={begin} offset={offset} corr={s:.6f}",flush=True)
    assert offset==args.expected and s>.90,(frame,offset,s)
