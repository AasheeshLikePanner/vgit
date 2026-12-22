#!/usr/bin/env python3
"""Negative controls for the isolated two-field shape experiment (not native integration)."""
import argparse
import base64
import copy
import gzip
import importlib.util
from pathlib import Path
import struct
import tempfile
import xml.etree.ElementTree as ET

spec=importlib.util.spec_from_file_location("layer",Path(__file__).with_name("check-premiere-graphic-fields.py"))
layer=importlib.util.module_from_spec(spec);spec.loader.exec_module(layer)
parser=argparse.ArgumentParser(description=__doc__);parser.add_argument("fixture_dir",type=Path)
root=parser.parse_args().fixture_dir
doc=ET.fromstring(gzip.decompress(layer.load(root,"fade-in.prproj")))

def check_rejected(tag, mutate):
    bad=copy.deepcopy(doc)
    mutate(bad)
    try:
        layer.geometry(gzip.compress(ET.tostring(bad)))
    except ValueError:
        print("rejected",tag)
    else:
        raise RuntimeError("accepted "+tag)


def settext(doc,path,value):
    doc.find(path).text=value


def curved(doc):
    path=doc.find("./ArbVideoComponentParam[@ObjectID='113']/StartKeyframeValue")
    blob=bytearray(base64.b64decode(path.text));struct.pack_into("<f",blob,24,100)
    path.text=base64.b64encode(blob).decode()


def change_key(doc):
    k=doc.find("./VideoComponentParam[@ObjectID='118']/Keyframes")
    rows=k.text.split(";");vals=rows[0].split(",");vals[6]="1";rows[0]=",".join(vals);k.text=";".join(rows)


for name,path,value in [
    ("upper-field order","./VideoTrackGroup/FieldType","1"),
    ("square-pixel source","./VideoTrackGroup/PixelAspectRatio","1,1"),
    ("rotated vector","./VideoComponentParam[@ObjectID='120']/StartKeyframe","0,5.,0,0,0,0,0,0"),
    ("shape disabled","./VideoFilterComponent[@ObjectID='79']/Component/Bypass","true"),
    ("changed layer stack","./VideoFilterComponent[@ObjectID='79']/MatchName","AE.ADBE Text"),
    ("animated path","./ArbVideoComponentParam[@ObjectID='113']/IsTimeVarying","true"),
]:
    check_rejected(name,lambda d,p=path,v=value:settext(d,p,v))
check_rejected("curved vertex",curved)
check_rejected("unsupported temporal tangent",change_key)
with tempfile.TemporaryDirectory() as wd:
    p=Path(wd)/"output.nut";p.write_bytes(b"prior")
    try:
        layer.run(root,p)
    except FileExistsError:
        assert p.read_bytes()==b"prior"
        print("rejected existing output")
    else:
        raise RuntimeError("overwrote output")
