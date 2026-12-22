#!/usr/bin/env python3
"""Copy one actually observed static Tint value between a known pair of Premiere saves."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib

F = runpy.run_path(str(Path(__file__).with_name("premiere-list-scratch-controls.py")))
S = F["O"]
need = S["valid"]
sha = lambda b: hashlib.sha256(b).hexdigest()
VALUES = {
    "4283904938c2cf7a6cf3389b28c8be742926a784989eac993e118eabaf4c7d73": "0",
    "b7002031dc1da28be5bee434ca2c73c72f5e508599a3928bdfaca1374c613b9a": "18374966857418407936",
}
OWNER = dict(sequenceUID="aa2443f9-40e9-4463-ae38-fb44acc677c3", sequenceName="Seq B",
             trackUID="6ebedbf5-b08f-44cc-97d5-de8bb43bc837", trackIndex=0, clipSlot=0,
             clipObjectID="94", chainObjectID="109", componentObjectID="137")


def witness(xml, value):
    root = ET.fromstring(xml)
    ids = {x.get("ObjectID"): x for x in root if "ObjectID" in x.attrib}
    need(all(k in ids for k in ("137","161","162","163")), "missing reviewed component or parameters")
    fx = ids["137"]
    need(F["index_graph"](root)(fx)==OWNER and fx.tag=="VideoFilterComponent", "not the reviewed Seq B clip")
    need(fx.findtext("MatchName")=="AE.ADBE Tint" and fx.findtext("Component/DisplayName")=="Tint" and
         [n.tag for n in fx]==["Component","MatchName","VideoFilterType"] and
         [n.tag for n in fx.find("Component")]==["Params","ID","DisplayName"], "unknown or private effect state")
    refs = fx.findall("Component/Params/Param")
    need([r.attrib for r in refs]==[{"Index":str(i),"ObjectRef":str(161+i)} for i in range(3)],
         "unrecognized parameter table")
    p = ids["161"]
    need(p.attrib=={"ObjectID":"161","ClassID":"0fde4e9f-f895-4ba3-b0fe-9a6feafda583","Version":"10"} and
         [e.tag for e in p]==["Name","ParameterID","StartKeyframe"] and all(not e.attrib and not len(e) for e in p)
         and p.findtext("Name")=="Map Black To" and p.findtext("ParameterID")=="1" and
         p.findtext("StartKeyframe")==S["STATIC_TICK"]+","+value+",0,0,0,0,0,0", "not the reviewed single static color field")
    need(sum(e.get("ObjectRef")=="161" for e in root.iter())==1, "ambiguous parameter owner")
    # Distinct from merely finding a matching decimal: require the whole effect and all
    # three parameter records to equal the independently authored donor after splicing.
    graph = tuple(ET.tostring(ids[i], encoding="utf-8") for i in ("137","161","162","163"))
    return S["value_span"](xml,"161",value), graph


def run(mode, src, donor, scratch, reviewed, expect):
    need(mode in ("edit","verify") and src.parent.resolve()==scratch.parent.resolve() and
         scratch.name.startswith("VGit-scratch-") and scratch.suffix==".prproj", "must use disposable sibling path")
    raw, xml = F["read"](src)
    ref, refxml = F["read"](donor)
    pin, other = sha(raw), sha(ref)
    need(pin==reviewed and pin in VALUES and other in VALUES and other!=pin, "requires two distinct exact reviewed saves")
    old, new = VALUES[pin], VALUES[other]
    need(expect==old, "stale expected field value")
    (a,b), _ = witness(xml,old)
    _, target_graph = witness(refxml,new)
    expected = xml[:a]+new.encode("ascii")+xml[b:]
    span, changed_graph = witness(expected,new)
    need(span==(a,a+len(new)) and changed_graph==target_graph, "edited graph does not equal donor effect")
    if mode=="edit":
        S["publish_copy"](src,scratch,raw,expected)
    need(scratch.is_file() and not scratch.is_symlink() and not os.path.samefile(src,scratch)
         and not os.path.samefile(donor,scratch), "output must be independent from both input files")
    out, actual = F["read"](scratch)
    need(actual==expected and F["read"](src)[0]==raw and F["read"](donor)[0]==ref,
         "output is not the exact expected splice or an input changed")
    return {"scope":"pinned offline Tint transfer only", "owner":OWNER, "parameterObjectID":"161",
            "parameter":"Map Black To", "oldSavedToken":old, "newSavedToken":new, "sourceSHA256":pin,
            "referenceSHA256":other,"scratchSHA256":sha(out),"otherDecodedBytesUnchanged":a+len(xml)-b,
            "independentSavedEffectGraphMatches":True,"nativeReopenVerified":False,"nativeRenderVerified":False}


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode",choices=("edit","verify")); p.add_argument("source",type=Path)
    p.add_argument("--reference",type=Path,required=True); p.add_argument("--scratch",type=Path,required=True)
    p.add_argument("--reviewed-sha256",required=True); p.add_argument("--expect",required=True)
    a=p.parse_args()
    try: print(json.dumps(run(a.mode,a.source,a.reference,a.scratch,a.reviewed_sha256,a.expect),indent=2))
    except (ValueError,OSError,ET.ParseError,zlib.error) as ex: sys.exit(str(ex))
