#!/usr/bin/env python3
"""Disposable copy experiment: only the second track in the reviewed Barbershop lesson."""
import argparse
import hashlib
import json
from pathlib import Path
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib

S = runpy.run_path(str(Path(__file__).with_name("premiere-static-opacity.py")))
need = S["valid"]
SOURCE = "0f84de1069e7d0f3d7cc73f95739c0a6094dfc58303aa4e4cba7a1965831bb4b"
OTHER_STAGE = "935a0b9e9ad0c63e7dc20a9c14b8ca5571db290c6a2219e065e6d3c079d115ca"
TRACK = "9d2edb31-b9b7-4c8f-81c0-845103ecfd36"
SEQ = "c64d82cd-533d-4aa7-8847-c8d8d906a92e"
CLASS = "a714635e-a628-4b27-9d59-77eba47dbc1a"
STEREO = '[{"channellabel":100},{"channellabel":101}]'
TARGETS = ("0.25","0.75")
sha = lambda b: hashlib.sha256(b).hexdigest()


def one(items, label):
    need(len(items) == 1, "missing or ambiguous "+label)
    return items[0]


def check(xml, track_uid, value):
    need(track_uid == TRACK, "only the reviewed second audio track is characterized")
    root = ET.fromstring(xml)
    def obj(tag, key, val):
        return one([e for e in root if e.get(key)==val and e.tag==tag],tag)
    def o(tag, oid):
        return obj(tag,"ObjectID",oid)
    def leaf(node, path, val):
        e = one(node.findall(path),path)
        need(not e.attrib and not len(e) and e.text==val, "unexpected "+path)
    def ref(node, path, attr, val):
        need(one(node.findall(path),path).get(attr)==val, "wrong "+path)
    seq, group = obj("Sequence","ObjectUID",SEQ),o("AudioTrackGroup","319")
    leaf(seq,"Name","Barbershop Promo")
    ref(seq,"TrackGroups/TrackGroup[@Index='1']/Second","ObjectRef","319")
    ref(group,"TrackGroup/Tracks/Track[@Index='1']","ObjectURef",TRACK)
    ref(group,"MasterTrack","ObjectRef","354")
    ref(o("AudioMixTrack","354"),"Inlet","ObjectRef","425")
    inlet = o("AudioTrackInlet","425")
    ref(inlet,"Sources/Source[@Index='1']","ObjectURef",TRACK)
    leaf(inlet,"AudioChannelLayout",STEREO)
    track = obj("AudioClipTrack","ObjectUID",TRACK)
    leaf(track,"ClipTrack/Track/Index","1")
    for tag, val in (("ChannelType","1"),("FrameRate","5292000"),("Assign","1"),("Solo","0"),("MutedBySolo","0"),("AutomationMode","1")):
        leaf(track,"AudioTrack/"+tag,val)
    ref(track,"AudioTrack/Panner","ObjectRef","420")
    ref(track,"AudioTrack/ComponentOwner/Components","ObjectRef","419")
    chain = o("AudioComponentChain","419")
    need([c.attrib for c in chain.findall("ComponentChain/Components/Component")] ==
         [{"Index":"0","ObjectRef":"463"},{"Index":"1","ObjectRef":"464"}],"unknown track chain")
    o("AudioFader","463"); o("AudioMeter","464")
    leaf(chain,"AudioChannelLayout",STEREO)
    pan, param = o("StereoToStereoPanProcessor","420"),o("AudioComponentParam","465")
    for oid in ("420","465"):
        need(sum(n.get("ObjectRef")==oid for n in root.iter())==1, "shared panner or parameter")
    need(pan.get("ClassID")=="7bf86a01-efbe-11d5-abc4-c1ce2b1e9090" and pan.get("Version")=="1", "unknown panner")
    comp = one(pan.findall("PanProcessor/AudioComponent"),"panner component")
    leaf(comp,"AudioChannelLayout",STEREO); leaf(comp,"ChannelType","1"); leaf(comp,"Component/Bypass","false")
    need([n.attrib for n in comp.findall("Component/Params/Param")]==[{"Index":"0","ObjectRef":"465"}],"wrong slot")
    need(not root.findall(".//Keyframes") and
         [e.tag for e in pan.iter()]==["StereoToStereoPanProcessor","PanProcessor","AudioComponent","Component","Params","Param",
         "ID","Bypass","Intrinsic","ArchivedType","AudioChannelLayout","ChannelType","FrameRate","AudioComponentType"],
         "automation or unknown processor state")
    fields = ["StartKeyframe","CurrentValue","ParameterControlType","RangeLocked","IsInverted","Timestamp","Name"]
    need(param.attrib=={"ObjectID":"465","ClassID":CLASS,"Version":"9"} and [e.tag for e in param]==fields,"unknown Balance fields")
    for name,val in zip(fields,(S["STATIC_TICK"]+","+value+",0,0,0,0,0,0",value,"2","true","true","331854108523083","Balance")):
        leaf(param,name,val)


def changed(xml, track, expected, new):
    need(expected=="0.5" and new in TARGETS,"stale expected balance or unsupported raw target")
    check(xml,track,expected)
    header = ('<AudioComponentParam ObjectID="465" ClassID="'+CLASS+'" Version="9">').encode()
    need(xml.count(header)==1,"ambiguous literal object")
    start = xml.index(header)+len(header)
    stop = xml.index(b"</AudioComponentParam>",start)
    fields = []
    for prefix,suffix in ((b"<StartKeyframe>"+S["STATIC_TICK"].encode()+b",",b",0,0,0,0,0,0</StartKeyframe>"),(b"<CurrentValue>",b"</CurrentValue>")):
        literal = prefix+expected.encode()+suffix
        need(xml.count(literal,start,stop)==1,"unexpected literal field")
        fields.append(xml.index(literal,start,stop)+len(prefix))
    a,b = fields; n = len(expected)
    need(a+n<b,"wrong field order")
    keep=[xml[:a],xml[a+n:b],xml[b+n:]]
    out=new.encode().join(keep)
    check(out,track,new)
    return out, [(len(x),sha(x)) for x in keep]


def run(mode,source,scratch,track,expected,target):
    need(mode in ("edit","verify") and scratch.parent.resolve()==source.parent.resolve() and
         scratch.name.startswith("VGit-scratch-") and scratch.suffix==".prproj","use disposable sibling output")
    raw,xml=S["read_project"](source)
    need(sha(raw)==SOURCE,"not the reviewed Audio lesson fixture")
    out,retained=changed(xml,track,expected,target)
    if mode=="edit":
        S["publish_copy"](source,scratch,raw,out)
    stored,actual=S["read_project"](scratch)
    need(actual==out and S["read_project"](source)[0]==raw,"source or output differs")
    return {"scope":"offline-fixture-only","trackUID":track,"processor":420,"parameter":465,"from":expected,"to":target,
            "sourceSHA256":SOURCE,"outputSHA256":sha(stored),"untouchedRegionsLengthSHA256":retained,
            "nativeReopenVerified":False,"nativeRenderVerified":False}


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode",choices=("edit","verify"));p.add_argument("source",type=Path)
    p.add_argument("--scratch",required=True,type=Path);p.add_argument("--track-uid",required=True)
    p.add_argument("--expect",required=True);p.add_argument("--set",required=True,choices=TARGETS)
    a=p.parse_args()
    try: print(json.dumps(run(a.mode,a.source,a.scratch,a.track_uid,a.expect,a.set),indent=2))
    except (OSError,ValueError,ET.ParseError,zlib.error) as e: sys.exit(str(e))
