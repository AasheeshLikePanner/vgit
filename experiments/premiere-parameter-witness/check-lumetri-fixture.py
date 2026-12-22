#!/usr/bin/env python3
"""Read-only saved-file check for one authentic pinned project; prints no asset data."""
import argparse
import base64
from collections import Counter
import gzip
import hashlib
import json
from pathlib import Path
import xml.etree.ElementTree as ET

SIZE = 18871
SHA = "d8cd36c51001fa7b4a0a0a8edce4f0999f4ce4394b02df5c430f850d29a796fe"
BLOB_SHA = "fcabcc9058656e1edac80f9e78e750a7001e4561b379470e76cb3273584a9c8f"
SOURCE = ("https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/"
          "samples/models/minimal/67_lumetri_exposure.prproj")

def require(ok, msg):
    if not ok:
        raise ValueError(msg)

def inspect(path):
    with path.open("rb") as stream:
        data = stream.read(SIZE + 1)
    require(len(data) == SIZE and hashlib.sha256(data).hexdigest() == SHA,
            "Expected actual pinned Lumetri .prproj (not an LFS pointer or modified project).")
    root = ET.fromstring(gzip.decompress(data))
    comps = [node for node in root.findall("VideoFilterComponent") if node.findtext(".//MatchName") == "AE.ADBE Lumetri"]
    require(len(comps) == 1, "Expected one Lumetri component.")
    comp = comps[0]
    nodes = {node.get("ObjectID"): node for node in root if node.get("ObjectID")}
    refs = [(r.get("Index"), nodes[r.get("ObjectRef")]) for r in comp.iter("Param")]
    counts = Counter(node.tag for _, node in refs)
    require(counts == {"VideoComponentParam": 106, "ArbVideoComponentParam": 24}, "Unexpected parameter record types.")
    exposed = [(slot, node.findtext(".//ParameterID")) for slot, node in refs if node.findtext(".//Name") == "Exposure"]
    require(exposed == [("19", "11")], "Unexpected exposure slot or parameter ID.")
    records = list(comp.iter("PremiereFilterPrivateData"))
    require(len(records) == 1 and records[0].get("Encoding") == "base64", "Unexpected private record layout.")
    blob = base64.b64decode(records[0].text.strip(), validate=True)
    require(len(blob) == 128 and hashlib.sha256(blob).hexdigest() == BLOB_SHA, "Unexpected private bytes.")
    return {"source": SOURCE, "fixture_sha256": SHA, "component": "AE.ADBE Lumetri",
            "parameter_refs": len(refs), "saved_parameter_record_types": dict(counts), "exposure_slot": 19,
            "exposure_parameter_id": 11, "component_private_bytes": len(blob), "component_private_sha256": BLOB_SHA,
            "scope": "offline saved-file observations only; private data semantics and native UXP behavior unknown"}

if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("project", type=Path)
    try:
        print(json.dumps(inspect(parser.parse_args().project), indent=2))
    except (ValueError, OSError) as err:
        parser.exit(1, str(err) + "\n")
