#!/usr/bin/env python3
"""One-fixture, one-byte native-file Exposure edit. Never calls Premiere or modifies the input."""
import argparse
import base64
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import runpy
import stat
import sys
import xml.etree.ElementTree as ET
import zlib

PIN = "d8cd36c51001fa7b4a0a0a8edce4f0999f4ce4394b02df5c430f850d29a796fe"
MASK_HASH = "1ac72ebb3a9c02519a8d1f7b9be5ea1955247bbd0150525c29fdb968c4ce1f99"
BLOB_HASH = "fcabcc9058656e1edac80f9e78e750a7001e4561b379470e76cb3273584a9c8f"
XML_SIZE = 178114
SHARED = runpy.run_path(str(Path(__file__).with_name("premiere-static-opacity.py")))
need = SHARED["valid"]


def sha(data):
    return hashlib.sha256(data).hexdigest()


def read_small(path, original):
    need(path.suffix.lower() == ".prproj" and not path.is_symlink() and path.is_file(),
         "regular .prproj file required")
    with path.open("rb") as f:
        info = os.fstat(f.fileno())
        need(stat.S_ISREG(info.st_mode) and 0 < info.st_size <= 32768, "outside pinned fixture envelope")
        raw = f.read(32769)
    need(len(raw) == info.st_size, "source size changed during read")
    if original:
        need(len(raw) == 18871 and sha(raw) == PIN, "not the exact pinned grade project")
    decoder = zlib.decompressobj(16 + zlib.MAX_WBITS)
    xml = decoder.decompress(raw, XML_SIZE + 1)
    need(len(xml) == XML_SIZE and decoder.eof and not decoder.unused_data,
         "expected one bounded gzip file")
    # Check the complete byte context BEFORE parsing a user-provided candidate.
    need(sha(xml[:135871] + b"@EXPOSURE@" + xml[135873:]) == MASK_HASH,
         "non-target XML changed; not the pinned saved-state layout")
    return raw, xml


def confirm(xml, saved):
    root = ET.fromstring(xml)
    nodes = {e.get("ObjectID"):e for e in root if e.get("ObjectID")}
    clip, chain, fx, param = [nodes[k] for k in ("98","122","150","190")]
    need(clip.tag == "VideoClipTrackItem" and clip.find("ClipTrackItem/ComponentOwner/Components").get("ObjectRef") == "122" and
         chain.find("ComponentChain/Components/Component").get("ObjectRef") == "150" and fx.findtext("MatchName") == "AE.ADBE Lumetri",
         "clip/chain/effect mismatch")
    refs = fx.findall("Component/Params/Param")
    need(len(refs) == 130 and refs[19].attrib == {"Index":"19","ObjectRef":"190"} and
         Counter(nodes[p.get("ObjectRef")].tag for p in refs) == {"VideoComponentParam":106, "ArbVideoComponentParam":24},
         "unexpected grade layout")
    need([x.tag for x in param] == ["Name","LowerUIBound","UpperUIBound","ParameterID","StartKeyframe","LowerBound","UpperBound"] and
         [param.findtext(x) for x in ("Name","ParameterID","LowerUIBound","UpperUIBound")] == ["Exposure","11","-5","5"] and
         param.findtext("StartKeyframe") == "-91445760000000000,"+saved+",0,0,0,0,0,0",
         "not the exact static Exposure parameter/value")
    private = base64.b64decode(fx.findtext("PremiereFilterPrivateData").strip(),validate=True)
    need(len(private) == 128 and sha(private) == BLOB_HASH, "private grade bytes changed")
    start, end = SHARED["value_span"](xml,"190",saved)
    need((start,end)==(135871,135873) and sha(xml[:start]+b"@EXPOSURE@"+xml[end:])==MASK_HASH,
         "non-target decompressed bytes differ")
    return start


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode",choices=["edit","verify"])
    p.add_argument("source",type=Path)
    p.add_argument("--scratch",required=True,type=Path)
    p.add_argument("--expect",choices=["1"],required=True,help="only the pinned +1 baseline")
    p.add_argument("--set",choices=["0"],required=True,help="only a neutral Exposure target")
    a=p.parse_args()
    try:
        need(a.scratch.name.lower().startswith("vgit-scratch-") and a.scratch.suffix.lower()==".prproj" and
             a.scratch.parent.resolve()==a.source.parent.resolve(), "use a disposable VGit-scratch-*.prproj beside the source")
        raw, src = read_small(a.source,True)
        offset = confirm(src,a.expect+".")
        expected = src[:offset]+b"0"+src[offset+1:]
        confirm(expected,a.set+".")
        if a.mode=="edit":
            SHARED["publish_copy"](a.source,a.scratch,raw,expected)
        scratch, actual = read_small(a.scratch,False)
        confirm(actual,a.set+".")
        need(actual == expected and sum(x!=y for x,y in zip(src,actual))==1,
             "expected precisely one changed XML byte")
        need(read_small(a.source,True)[0] == raw, "source no longer matches reviewed original")
        print(json.dumps({"scope":"one saved static Exposure field; not native-render or reopen evidence",
              "clipObjectId":"98","effectObjectId":"150","parameterObjectId":"190","from":1,"to":0,
              "xmlByteOffset":offset,"changedXmlBytes":1,"unchangedXmlBytes":XML_SIZE-1,
              "sourceSHA256":PIN,"scratchSHA256":sha(scratch),"maskedXmlSHA256":MASK_HASH,
              "privateGradeBytesSHA256":BLOB_HASH,"arbitraryRecordsPreserved":24},indent=2))
    except (ValueError,OSError,zlib.error,ET.ParseError) as err:
        print(str(err),file=sys.stderr)
        return 1
    return 0


if __name__=="__main__":
    sys.exit(main())
