#!/usr/bin/env python3
"""Read-only inspection of one pinned public creator camera-shake .prproj."""
import argparse
import gzip
import hashlib
import json
import math
from pathlib import Path
import xml.etree.ElementTree as ET

SHA="f22582eb831505f86da70d0cb078e62e36f17477055ee3b6eb3615a162d527a2"
SOURCE="https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092/%E9%9C%87%E5%8B%9501"
def insist(v,msg):
    if not v:raise ValueError(msg)
def inspect(path,include_points=False):
    with path.open("rb") as stream: raw=stream.read((4<<20)+1)
    insist(hashlib.sha256(raw).hexdigest()==SHA,"expected pinned creator shake project")
    r=ET.fromstring(gzip.decompress(raw));effects=r.findall("VideoFilterComponent[@ObjectID='85']")
    insist(len(effects)==1 and effects[0].findtext("MatchName")=="AE.ADBE Motion","unexpected Motion identity")
    refs=effects[0].findall("Component/Params/Param");idx={e.get("ObjectID"):e for e in r if e.get("ObjectID")}
    labels=[idx[z.get("ObjectRef")].findtext("Name") for z in refs]
    insist(labels==["Position","Scale","Scale Width"," ","Rotation","Anchor Point","Anti-flicker Filter"],"unexpected Motion signature")
    pos=idx[refs[0].get("ObjectRef")]
    insist(refs[0].get("Index")=="0" and pos.get("ObjectID")=="95" and pos.tag=="PointComponentParam"
           and pos.findtext("ParameterID")=="1" and pos.findtext("ParameterControlType")=="6","unexpected selected Position")
    rows=[row.split(",") for row in pos.findtext("Keyframes").strip(";").split(";")]
    insist(len(rows)==64 and all(len(row)==14 for row in rows),"unexpected saved key rows")
    ticks=[row[0] for row in rows];insist(all(int(a)<int(b) for a,b in zip(ticks,ticks[1:])),"non-increasing key timing")
    points=[]
    for row in rows:
        xy=[float(x) for x in row[1].split(":")]
        insist(len(xy)==2 and all(math.isfinite(n) for n in xy),"invalid saved XY")
        points.append(xy)
    out={"source":SOURCE,"fixture_sha256":SHA,"component":"AE.ADBE Motion","effect_object":"85","position_object":"95",
         "saved_keys":len(rows),"fields_per_key":14,"first_tick":ticks[0],"last_tick":ticks[-1],
         "scope":"pinned saved-file structure only; saved coordinate units, tangents and native UXP presentation not inferred"}
    if include_points:out.update(ticks=ticks,xy=points)
    return out
if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("path",type=Path)
    p.add_argument("--include-points",action="store_true",help="emit only exact ticks and numeric coordinates for fixture-assisted tests")
    a=p.parse_args()
    try: print(json.dumps(inspect(a.path,a.include_points),indent=2))
    except (ValueError,OSError,ET.ParseError) as e:p.exit(2,str(e)+"\n")
