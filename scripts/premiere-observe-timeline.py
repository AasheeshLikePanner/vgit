#!/usr/bin/env python3
"""Read-only observations of matching stored timing fields in saved Premiere projects."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib

F = runpy.run_path(str(Path(__file__).resolve().with_name("premiere-list-scratch-controls.py")))
UID = re.compile(r"^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$", re.I)
INDEX = re.compile(r"0|[1-9][0-9]{0,9}")
FIELDS = ("Start", "End", "InPoint", "OutPoint")
GROUP = {"VideoTrackGroup":("Video","228cda18-3625-4d2d-951e-348879e4ed93"),
         "AudioTrackGroup":("Audio","80b8e3d5-6dca-4195-aefb-cb5f407ab009")}

def require(condition, message):
    if not condition:
        raise ValueError(message)

def uid(value):
    require(value and UID.fullmatch(value), "invalid stable UID")
    return value.lower()

def one(element, path):
    matches = element.findall(path)
    require(len(matches) == 1, "missing or ambiguous typed field: " + path)
    return matches[0]

def attr(element, path, name):
    value = one(element, path).get(name)
    require(value, "missing reference")
    return value

def indexed(element, path, tag, required=False):
    containers = element.findall(path)
    require(len(containers) <= 1 and (not required or len(containers)==1), "ambiguous indexed collection")
    if not containers:
        return []
    children = list(containers[0])
    slots = [n.get("Index", "") for n in children]
    require(len(set(slots)) == len(slots) and all(n.tag == tag and INDEX.fullmatch(i) for n,i in zip(children,slots)),
            "invalid or duplicate collection slot")
    return children

def tick(element, path, default=None):
    nodes = element.findall(path)
    if not nodes and default is not None:
        return default
    require(len(nodes)==1 and re.fullmatch(r"[0-9]{1,19}", nodes[0].text or ""), "unclassified timing field")
    value = int(nodes[0].text)
    require(value <= 2**63-1, "out-of-range stored ticks")
    return value

def observe(root):
    require(root.tag == "PremiereData" and root.get("Version") == "3", "unsupported saved project graph")
    require(sum(1 for _ in root.iter()) <= 85000, "too many XML elements")
    ids, uids, owned, stable, rows = {}, {}, set(), set(), {}
    for node in root:
        for key, table in (("ObjectID",ids),("ObjectUID",uids)):
            if key in node.attrib:
                value = node.get(key)
                require(value, "empty graph identifier")
                if key == "ObjectUID":
                    value=uid(value)
                require(value not in table, "duplicate graph identifier")
                table[value]=node

    def typed(table, key, tag):
        require(key in table and table[key].tag == tag, "incorrect typed owner or source")
        return table[key]

    def own(node):
        require(node not in owned, "shared placed owner")
        owned.add(node)

    for seq in root.findall("Sequence"):
        sq=uid(seq.get("ObjectUID"))
        kinds=set()
        for gr in indexed(seq,"TrackGroups","TrackGroup",True):
            group=ids.get(attr(gr,"Second","ObjectRef"))
            require(group is not None,"dangling track group")
            if group.tag not in GROUP:
                continue  # other groups remain explicitly unclassified
            kind, group_id=GROUP[group.tag]
            require(uid(one(gr,"First").text)==group_id and kind not in kinds,"ambiguous or wrong track group kind")
            kinds.add(kind); own(group)
            for tr in indexed(group,"TrackGroup/Tracks","Track",True):
                track=typed(uids,uid(tr.get("ObjectURef")),kind+"ClipTrack")
                own(track)
                track_uid=uid(track.get("ObjectUID"))
                for ref in indexed(track,"ClipTrack/ClipItems/TrackItems","TrackItem"):
                    item=typed(ids,ref.get("ObjectRef"),kind+"ClipTrackItem");own(item)
                    sub=typed(ids,attr(item,"ClipTrackItem/SubClip","ObjectRef"),"SubClip");own(sub)
                    clip=typed(ids,attr(sub,"Clip","ObjectRef"),kind+"Clip");own(clip)
                    stable_id=uid(one(clip,"Clip/ClipID").text)
                    require(stable_id not in stable,"ambiguous stable clip identity")
                    stable.add(stable_id)
                    master=uid(attr(sub,"MasterClip","ObjectURef"));typed(uids,master,"MasterClip")
                    source=ids.get(attr(clip,"Clip/Source","ObjectRef"))
                    require(source is not None,"dangling source")
                    if source.tag==kind+"SequenceSource":
                        source_uid=uid(attr(source,"SequenceSource/Sequence","ObjectURef"));typed(uids,source_uid,"Sequence")
                    elif source.tag==kind+"MediaSource":
                        source_uid=uid(attr(source,"MediaSource/Media","ObjectURef"));typed(uids,source_uid,"Media")
                    else:
                        raise ValueError("unclassified source type")
                    placement=one(item,"ClipTrackItem/TrackItem")
                    start=tick(placement,"Start",0 if placement.get("Version")=="4" else None)
                    end=tick(placement,"End")
                    ip=tick(clip,"Clip/InPoint");op=tick(clip,"Clip/OutPoint")
                    require(start<end and ip<op,"invalid stored intervals")
                    rows[(sq,kind,track_uid,stable_id)]=((master,source.tag,source_uid),(start,end,ip,op))
    return rows

def compare_rows(before,after):
    keys=before.keys()|after.keys()
    matched=0;changes=[]
    for key in sorted(keys):
        left,right=before.get(key),after.get(key)
        if left is None or right is None or left[0]!=right[0]:
            continue
        matched+=1
        sq,kind,track,clip=key
        for field,a,b in zip(FIELDS,left[1],right[1]):
            if a!=b:
                changes.append({"sequenceUID":sq,"trackKind":kind,"trackUID":track,
                                "stableClipID":clip,"field":field,"beforeTicks":str(a),"afterTicks":str(b)})
    require(matched>0,"no unambiguous comparable placed clips")
    return {"matchedClipCount":matched,"unclassifiedOwnerCount":len(keys)-matched,"observedChanges":changes}

def compare(before,after):
    report={"status":"unclassified","observedChanges":[],"otherProjectDifferences":"not-classified",
            "nativeReopenVerified":False,"nativeRenderVerified":False}
    try:
        raw_a,xml_a=F["read"](before);raw_b,xml_b=F["read"](after)
        report.update(beforeSHA256=hashlib.sha256(raw_a).hexdigest(),afterSHA256=hashlib.sha256(raw_b).hexdigest())
        require(report["beforeSHA256"]!=report["afterSHA256"],"byte-identical files; no independent saved timing observation")
        result=compare_rows(observe(ET.fromstring(xml_a)),observe(ET.fromstring(xml_b)))
        require(F["read"](before)[0]==raw_a and F["read"](after)[0]==raw_b,"source changed during observation")
        report.update(result,status="observed-scoped-timing")
    except (OSError,ValueError,zlib.error,ET.ParseError):
        # Do not leak local paths or opaque parser/project contents.
        report["reason"]="unsupported, ambiguous, changed, or uncomparable saved project"
    return report

if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("before",type=Path)
    p.add_argument("after",type=Path)
    a=p.parse_args()
    result=compare(a.before,a.after)
    print(json.dumps(result,indent=2))
    sys.exit(0 if result["status"]=="observed-scoped-timing" else 2)
