#!/usr/bin/env python3
"""Inspect one pinned, saved Premiere temporal Opacity curve; optional narrow A/B comparison."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys
import xml.etree.ElementTree as ET
import zlib

SHA = "2f344e42fbdddf0ebc495488c84de02c926926ba968b583a1c5af2f0d15d755f"
KNOTS = ["127008000000", "381024000000", "635040000000", "889056000000"]
VALUES = ["25.", "75.", "50.", "90."]
MODES = ["0", "4", "5", "5"]
SCOPE = "saved fixture row evidence only; native editability, rendered pixels and opaque field semantics not verified"


def require(ok,msg):
    if not ok:
        raise ValueError(msg)


def load(path, expected=None):
    require(path.suffix.lower()==".prproj" and not path.is_symlink(), "expected regular saved project")
    with os.fdopen(os.open(path,os.O_RDONLY|getattr(os,"O_NONBLOCK",0)|getattr(os,"O_NOFOLLOW",0)), "rb") as f:
        st=os.fstat(f.fileno())
        require(stat.S_ISREG(st.st_mode) and 0<st.st_size<=4<<20, "invalid project size/type")
        raw=f.read((4<<20)+1)
        final=os.fstat(f.fileno())
        require(len(raw)==st.st_size==final.st_size and st.st_mtime_ns==final.st_mtime_ns, "changed project during read")
    if expected:
        require(hashlib.sha256(raw).hexdigest()==expected, "reference is not the pinned genuine temporal keyframes fixture")
    dec=zlib.decompressobj(31);xml=dec.decompress(raw, (8<<20)+1)
    require(dec.eof and not dec.unused_data and len(xml)<=8<<20 and not re.search(rb"<!\s*(?:DOCTYPE|ENTITY)",xml,re.I)
            and xml.startswith(b'<?xml version="1.0" encoding="UTF-8"'), "invalid or unsupported gzip/XML")
    root=ET.fromstring(xml)
    # Object IDs below are anchored by the pinned reference and immutable structure
    # comparison, not exposed as generic cross-project identifiers.
    pars=root.findall("VideoComponentParam[@ObjectID='171']")
    require(len(pars)==1 and pars[0].findtext("Name")=="Opacity" and pars[0].findtext("IsTimeVarying")=="true",
            "missing characterized animated Opacity")
    nodes=pars[0].findall("Keyframes")
    require(len(nodes)==1 and nodes[0].text and not list(nodes[0]),"missing saved curve rows")
    text=nodes[0].text;require(text.endswith(";") and len(text)<=64000, "unrecognized curve record")
    rows=[row.split(",") for row in text[:-1].split(";")]
    require(0<len(rows)<=256 and all(len(row)==8 and len(row[0])<=24 and re.fullmatch(r"-?(?:0|[1-9]\d*)",row[0])
                                  and all(re.fullmatch(r"-?\d{1,24}(?:\.\d{0,24})?",v) for v in row[1:])
                                  for row in rows), "unrecognized saved keyframe layout")
    ticks=[int(row[0]) for row in rows];require(all(a<b for a,b in zip(ticks,ticks[1:])), "ambiguous or unordered ticks")
    # Keep it conservative: no ID remapping, selected-clip inference or migration
    # heuristics. A resave outside this field is inconclusive, not proof of damage.
    nodes[0].text="__VGIT_CHARACTERIZED_KEYFRAME_FIELD__"
    skeleton=hashlib.sha256(ET.tostring(root,encoding="utf-8")).hexdigest()
    return rows,skeleton


def inspect(reference,candidate=None):
    ref,root=load(reference,SHA)
    require([r[0] for r in ref]==KNOTS and [r[1] for r in ref]==VALUES and [r[2] for r in ref]==MODES,
            "unknown reference row signature")
    report={"scope":SCOPE,"reference_sha256":SHA,"clip_object":"98","effect_object":"150","parameter_object":"171",
            "reference_key_ticks":KNOTS,"reference_values":VALUES,"saved_mode_tokens":MODES,
            "uninterpreted_tokens_per_key":5}
    if candidate is None:return report
    other,other_root=load(candidate)
    require(root==other_root,"project structure outside the pinned temporal record differs; comparison inconclusive")
    differences=[]
    if len(ref)!=len(other):differences.append({"field":"key count"})
    for i,(a,b) in enumerate(zip(ref,other)):
        fields=[label for label,j in [("tick",0),("value",1),("saved mode token",2)] if a[j]!=b[j]]
        if a[3:]!=b[3:]:fields.append("uninterpreted curve tokens")
        if fields:differences.append({"key_index":i,"fields":fields})
    return {**report,"saved_rows_equal":not differences,"differences":differences}


if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__);p.add_argument("reference",type=Path)
    p.add_argument("--candidate",type=Path);a=p.parse_args()
    try:
        out=inspect(a.reference,a.candidate);print(json.dumps(out,indent=2));sys.exit(0 if out.get("saved_rows_equal",True) else 1)
    except (OSError,ValueError,ET.ParseError,zlib.error) as err:
        print("No verified curve comparison: "+str(err),file=sys.stderr);sys.exit(2)
