#!/usr/bin/env python3
"""Experimental offline writer for characterized static Motion scalar or XY fields, never in-place."""
import argparse
from decimal import Decimal
import hashlib
import json
from pathlib import Path
import re
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib
from xml.parsers import expat

S = runpy.run_path(str(Path(__file__).with_name("premiere-static-opacity.py")))
need = S["valid"]
TICK = S["STATIC_TICK"]
PRIVATE_HASH = "3805854c-243a-c4be-bd40-a8a40000000e"
LABELS = ["Position","Scale","Scale Width"," ","Rotation","Anchor Point","Anti-flicker Filter"]
SPEC = {"Scale":(1,"2","0","10000",0,200), "Rotation":(4,"3","-32768","32767",-360,360)}
POINT_SLOTS = {"Position": 0, "Anchor Point": 5}
POINT_SUFFIX = "0,0,0,0,0,0,5,4,0,0,0,0"
POINT_NUMBER = re.compile(r"(?:0(?:\.[0-9]{1,17})?|1(?:\.0{1,17})?)\Z")
NUMBER = re.compile(r"-?(?:0|[1-9][0-9]{0,2})(?:\.[0-9]{0,3})?\Z")
DIGEST = lambda b: hashlib.sha256(b).hexdigest()


def decimal_value(value, label):
    if label in POINT_SLOTS:
        parts=value.split(":")
        need(len(parts)==2 and all(POINT_NUMBER.fullmatch(x) for x in parts),
             "expected two explicit decimal coordinates x:y in [0,1], no exponents")
        return tuple(map(Decimal,parts))
    need(isinstance(value,str) and NUMBER.fullmatch(value), "expected bounded decimal without exponent")
    num=Decimal(value)
    need(SPEC[label][4] <= num <= SPEC[label][5], "outside experimental scalar range")
    return num


def one(items, msg):
    items=list(items)
    need(len(items)==1,msg)
    return items[0]


def point_span(xml, param_id, field):
    # Locate the selected object by XML nesting, never by the first matching XY.
    parser=expat.ParserCreate()
    stack=[]; starts=[]
    def start(tag,attrs):
        if len(stack)==2 and stack[-1]==("PointComponentParam",param_id) and tag=="StartKeyframe" and not attrs:
            starts.append(parser.CurrentByteIndex)
        stack.append((tag,attrs.get("ObjectID")))
    parser.StartElementHandler=start
    parser.EndElementHandler=lambda _: stack.pop()
    parser.Parse(xml,True)
    pos=one(starts,"ambiguous point key")
    prefix=("<StartKeyframe>"+TICK+",").encode("ascii")
    literal=prefix+field.encode("ascii")+(","+POINT_SUFFIX+"</StartKeyframe>").encode("ascii")
    need(xml.startswith(literal,pos),"not an exact literal static XY key")
    pos+=len(prefix)
    return pos,pos+len(field)


def locate(xml, clip_id, fx_id, param_id, label):
    root=ET.fromstring(xml)
    ids = {}
    uids = {}
    for el in root:
        for attr,tab in (("ObjectID",ids),("ObjectUID",uids)):
            if attr in el.attrib:
                key=el.get(attr);need(key not in tab,"duplicate top-level ID");tab[key]=el
    need(root.tag=="PremiereData" and root.get("Version")=="3" and
         one((e for e in root.findall("Project") if e.get("ObjectID")),"ambiguous project").get("Version") in ("38","40"),
         "uncharacterized project version")
    # The project's saved list-view UI owns a separate table of column indices.
    # Only that exact known column reference path is not a graph ownership edge.
    ui=set(root.findall("Project/Node/Properties/ProjectViewState.List/ColumnList/Columns/Column"))
    def owners(attr,key):
        return [k for k in root.iter() if k not in ui and k.get(attr)==key]
    def attached(path,attr,key):
        ref=one(owners(attr,key),"ambiguous or absent graph reference for "+key)
        return one((obj for obj in root if ref in obj.findall(path)),"wrong owner for "+key)
    def check_slots(owner, table_path, item_tag):
        # A unique ObjectRef does not suffice: two DISTINCT references can
        # still claim the same serialized owner slot. Do not choose one by XML order.
        table=one(owner.findall(table_path),"ambiguous or missing owner list")
        seen=set()
        for item in table:
            slot=item.get("Index","")
            need(item.tag==item_tag and re.fullmatch(r"(?:0|[1-9][0-9]{0,9})",slot) and slot not in seen,
                 "duplicate or unrecognized indexed owner slot in "+table_path)
            seen.add(slot)
    for key in (clip_id,fx_id,param_id):
        need(re.fullmatch("[1-9][0-9]{0,9}",key) and key in ids,"unknown object ID")
    clip,fx,param=(ids[i] for i in (clip_id,fx_id,param_id))
    need(clip.tag=="VideoClipTrackItem" and fx.tag=="VideoFilterComponent" and fx.get("Version")=="8" and
         fx.get("ClassID")==S["EFFECT_CLASS"],"not a characterized Motion component")
    chain=attached("ComponentChain/Components/Component","ObjectRef",fx_id)
    need(chain.tag=="VideoComponentChain" and
         attached("ClipTrackItem/ComponentOwner/Components","ObjectRef",chain.get("ObjectID")) is clip,"wrong clip owns effect")
    track=attached("ClipTrack/ClipItems/TrackItems/TrackItem","ObjectRef",clip_id)
    need(track.tag=="VideoClipTrack" and bool(track.get("ObjectUID")), "clip is not on a video track")
    group=attached("TrackGroup/Tracks/Track","ObjectURef",track.get("ObjectUID"))
    need(group.tag=="VideoTrackGroup","track not on a video track group")
    sequence=attached("TrackGroups/TrackGroup/Second","ObjectRef",group.get("ObjectID"))
    need(sequence.tag=="Sequence","track not on unique native sequence")
    check_slots(chain,"ComponentChain/Components","Component")
    check_slots(track,"ClipTrack/ClipItems/TrackItems","TrackItem")
    check_slots(group,"TrackGroup/Tracks","Track")
    check_slots(sequence,"TrackGroups","TrackGroup")
    resolved=[ids.get(i.get("ObjectRef")) for i in chain.findall("ComponentChain/Components/Component")]
    need(all(i is not None for i in resolved) and sum(i.findtext("MatchName")=="AE.ADBE Motion" for i in resolved)==1,
         "ambiguous or unresolved Motion chain")
    need([n.tag for n in fx]==["Component","PremiereFilterPrivateData","MatchName","VideoFilterType"] and
         fx.findtext("MatchName")=="AE.ADBE Motion" and fx.findtext("VideoFilterType")=="2" and
         fx.findtext("Component/DisplayName")=="Motion" and fx.findtext("Component/Bypass")=="false" and
         fx.findtext("Component/Intrinsic")=="true", "unexpected/bypassed/nonintrinsic Motion")
    comp=fx.find("Component")
    shape=[e.tag for e in comp]
    need(comp.attrib=={"Version":"6"} and shape in (["Params","ID","DisplayName","Bypass","Intrinsic","ArchivedType"],
         ["Params","ID","DisplayName","InstanceName","Bypass","Intrinsic","ArchivedType"]) and
         comp.findtext("ArchivedType")=="0","uncharacterized component state")
    private=fx.find("PremiereFilterPrivateData")
    blobs=[n for n in root.iter() if n.get("BinaryHash")==PRIVATE_HASH]
    need(all(n.tag=="PremiereFilterPrivateData" and n.get("Encoding")=="base64" for n in blobs),"unknown private alias")
    tokens={(n.text or "").strip() for n in blobs}
    need(private.attrib=={"Encoding":"base64","BinaryHash":PRIVATE_HASH} and "AQA=" in tokens and
         tokens<= {"AQA=",""}, "unknown/missing Motion private record")
    params_node=comp.find("Params")
    need(params_node.attrib=={"Version":"1"} and [r.tag for r in params_node]==["Param"]*7 and
         all(set(r.attrib)=={"Index","ObjectRef"} and not len(r) for r in params_node),"unknown parameter table")
    refs=comp.findall("Params/Param")
    need([r.get("Index") for r in refs]==list(map(str,range(7))) and
         len(set(r.get("ObjectRef") for r in refs))==7 and
         all(r.get("ObjectRef") in ids for r in refs),"unrecognized Motion slots")
    params=[ids[r.get("ObjectRef")] for r in refs]
    need([p.findtext("Name") for p in params]==LABELS and
         [p.findtext("ParameterID") for p in params]==list(map(str,range(1,8))),"unknown/localized Motion labels or IDs")
    if label in POINT_SLOTS:
        slot=POINT_SLOTS[label]
        need(params[slot] is param and one(owners("ObjectRef",param_id),"shared parameter") is refs[slot],"wrong point parameter")
        need(param.tag=="PointComponentParam" and param.attrib=={"ObjectID":param_id,"Version":"3","ClassID":"ca81d347-309b-44d2-acc7-1c572efb973c"} and
             [n.tag for n in param]==["Name","IsTimeVarying","ParameterControlType","StartKeyframe","ParameterID"] and
             all(not n.attrib and not len(n) for n in param) and param.findtext("IsTimeVarying")=="false" and
             param.findtext("ParameterControlType")=="6","animated, cached or unknown static point")
        fields=param.findtext("StartKeyframe","").split(",")
        need(len(fields)==14 and fields[0]==TICK and ",".join(fields[2:])==POINT_SUFFIX,"unknown saved point suffix")
        decimal_value(fields[1],label)
        return fields[1],point_span(xml,param_id,fields[1])
    slot,control,lo,hi,_,_=SPEC[label]
    need(params[slot] is param and one(owners("ObjectRef",param_id),"shared parameter") is refs[slot],"wrong parameter")
    tags=["Name","IsTimeVarying","ParameterControlType","StartKeyframe","LowerBound","UpperBound","ParameterID"]
    if label=="Scale":
        tags.append("UpperUIBound")
        need(params[3].tag=="VideoComponentParam" and params[3].get("ClassID")=="cc12343e-f113-4d3b-ae05-b287db77d461" and
             [n.tag for n in params[3]]==["Name","IsTimeVarying","ParameterControlType","StartKeyframe","LowerBound","UpperBound","ParameterID"] and
             [params[3].findtext(k) for k in ("ParameterControlType","LowerBound","UpperBound")]==["4","false","true"],"unknown uniform Scale flag")
        need(param.findtext("UpperUIBound")=="200" and params[3].findtext("IsTimeVarying")=="false" and
             params[3].findtext("StartKeyframe")==TICK+",true,0,0,0,0,0,0" and params[3].find("Keyframes") is None and
             params[3].find("CurrentValue") is None,"non-uniform/cached Scale configuration")
    need(param.tag=="VideoComponentParam" and param.attrib=={"ObjectID":param_id,"ClassID":S["PARAM_CLASS"],"Version":"9"} and
         [n.tag for n in param]==tags and all(not n.attrib and not len(n) for n in param) and
         [param.findtext(k) for k in ("IsTimeVarying","ParameterControlType","LowerBound","UpperBound")]==["false",control,lo,hi],
         "animated, cached or uncharacterized scalar")
    fields=param.findtext("StartKeyframe","").split(",")
    need(len(fields)==8 and fields[0]==TICK and fields[2:]==["0"]*6,"unexpected static key")
    decimal_value(fields[1],label)
    return fields[1],S["value_span"](xml,param_id,fields[1])


def run(a):
    need(a.scratch.name.lower().startswith("vgit-scratch-") and a.scratch.suffix.lower()==".prproj" and
         a.scratch.parent.resolve()==a.source.parent.resolve(),"use new VGit-scratch-*.prproj beside source")
    old,new=decimal_value(a.expect,a.parameter),decimal_value(a.target,a.parameter)
    need(old!=new,"no change requested")
    raw,xml=S["read_project"](a.source)
    need(DIGEST(raw)==a.sha256,"source no longer matches reviewed digest")
    key=(a.clip_id,a.effect_id,a.param_id,a.parameter)
    field,(start,end)=locate(xml,*key)
    need(decimal_value(field,a.parameter)==old,"stale expected scalar")
    if a.parameter in POINT_SLOTS:
        # Do not rewrite an unchanged axis just because the supplied formatting differed.
        prev=field.split(":")
        newfield=":".join(prev[i] if old[i]==new[i] else format(new[i],"f") for i in range(2))
    else:
        newfield=format(new,"f")
        if "." not in newfield: newfield+="."
    replacement=xml[:start]+newfield.encode("ascii")+xml[end:]
    need(locate(replacement,*key)[0]==newfield,"cannot resolve target after change")
    if a.mode=="edit":S["publish_copy"](a.source,a.scratch,raw,replacement)
    out,data=S["read_project"](a.scratch)
    need(data==replacement and S["read_project"](a.source)[0]==raw,"saved target or source differs from reviewed state")
    print(json.dumps({"scope":"experimental-offline-only","parameter":a.parameter,"clip":a.clip_id,"effect":a.effect_id,
          "parameterObjectID":a.param_id,"from":field,"to":newfield,"sourceSHA256":a.sha256,"outputSHA256":DIGEST(out),
          "untouchedPrefixBytes":start,"untouchedSuffixBytes":len(xml)-end,"untouchedPrefixSHA256":DIGEST(xml[:start]),
          "untouchedSuffixSHA256":DIGEST(xml[end:]),"nativeReopenVerified":False},indent=2))


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("mode",choices=["edit","verify"]);p.add_argument("source",type=Path)
    p.add_argument("--scratch",type=Path,required=True);p.add_argument("--parameter",choices=[*SPEC,*POINT_SLOTS],required=True)
    for arg in ("clip-id","effect-id","param-id","sha256","expect"):
        p.add_argument("--"+arg,required=True)
    p.add_argument("--set",dest="target",required=True)
    try:run(p.parse_args())
    except (OSError,ValueError,zlib.error,ET.ParseError) as e:
        print(str(e),file=sys.stderr);sys.exit(1)
