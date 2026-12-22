#!/usr/bin/env python3
"""Read-only comparison against one identified creator project, not a general PRPROJ reader."""
import argparse
import base64
import gzip
import hashlib
import json
from pathlib import Path
import sys
import xml.etree.ElementTree as ET

PIN = "948c4c874dba0ca4553f8d508a5fbf5b2c536ea061707c229b12aca9ffb29aa7"
LIMIT = 8 * 1024 * 1024
MATCH = "AE.ADBE Text"


def need(ok, message):
    if not ok:
        raise ValueError(message)


def only(parent, path):
    seq = parent.findall(path)
    need(len(seq) == 1, "ambiguous or missing " + path)
    return seq[0]


def unique(pairs):
    result = {}
    for key, value in pairs:
        need(key not in result, "duplicate JSON field")
        result[key] = value
    return result


def digest(obj):
    return hashlib.sha256(obj).hexdigest()


def normalized(value):
    return json.dumps(value, sort_keys=True, ensure_ascii=True, allow_nan=False,
                      separators=(",", ":")).encode("ascii")


def load(path, pinned=False, edit_audit=None):
    with Path(path).open("rb") as stream:
        packed = stream.read(LIMIT + 1)
    need(len(packed) <= LIMIT, "compressed input exceeds diagnostic limit")
    if pinned:
        need(digest(packed) == PIN, "incorrect reference fixture")
    import io
    with gzip.GzipFile(fileobj=io.BytesIO(packed)) as stream:
        xml = stream.read(LIMIT + 1)
    need(len(xml) <= LIMIT, "decompressed input exceeds diagnostic limit")
    need(xml.lstrip().startswith((b"<?xml", b"<PremiereData")), "unsupported XML encoding")
    need(b"\x00" not in xml and b"<!DOCTYPE" not in xml and b"<!ENTITY" not in xml, "unsupported XML declaration")
    root = ET.fromstring(xml)
    need(root.tag == "PremiereData", "not a PremiereData graph")
    index = {}
    for obj in root:
        key = obj.get("ObjectID")
        if key is not None:
            need(key not in index, "duplicate object ID")
            index[key] = obj
    result = {}
    for comp in root:
        if comp.tag != "VideoFilterComponent" or not any(x.text == MATCH for x in comp.findall("MatchName")):
            continue
        only(comp, "MatchName")
        slot = only(comp, "./Component/Params/Param[@Index='0']")
        oid, pid = comp.get("ObjectID"), slot.get("ObjectRef")
        need(oid and pid in index, "missing source-text linkage")
        param = index[pid]
        need(param.tag == "ArbVideoComponentParam" and only(param, "ParameterID").text == "1" and
             only(param, "ParameterControlType").text == "9" and only(param, "IsTimeVarying").text == "false"
             and param.find("Keyframes") is None, "unsupported or animated source text")
        value = only(param, "StartKeyframeValue")
        need(value.get("Encoding") == "base64", "unsupported source encoding")
        raw = base64.b64decode("".join((value.text or "").split()), validate=True)
        need(8 <= len(raw) <= LIMIT and int.from_bytes(raw[:8], "little") == len(raw)-8
             and raw[8:10] == b"{\0", "unsupported source-text payload")
        doc = json.loads(raw[8:].decode("utf-16le"), object_pairs_hook=unique,
                         parse_constant=lambda _: need(False, "nonfinite JSON"))
        need(type(doc) is dict and type(doc.get("mVersion")) is int and doc["mVersion"] == 1,
             "unsupported saved text version")
        params = doc.get("mTextParam")
        need(type(params) is dict and type(params.get("mStyleSheet")) is dict, "missing style sheet")
        sheet = params["mStyleSheet"]
        need(type(sheet.get("mText")) is str and type(params.get("mDefaultRun")) is list, "missing text/default runs")
        result[oid] = {
            "sourceParameter": pid,
            "text": digest(normalized(sheet["mText"])),
            "stylesAndDefaultRuns": digest(normalized([[k, sheet[k]] for k in sorted(sheet) if k != "mText"] + [["default", params["mDefaultRun"]]])),
            "textLayoutAndProperties": digest(normalized({k: v for k, v in params.items() if k not in ("mStyleSheet", "mDefaultRun")})),
            "documentProperties": digest(normalized({k: v for k, v in doc.items() if k != "mTextParam"})),
            "sourcePayloadBytes": digest(raw),
        }
        if edit_audit is not None:
            # Describe only the pinned author's baseline, not arbitrary candidate title text.
            need(pinned, "edit audit only supports the pinned reference")
            text = sheet["mText"]
            families = sheet["mFontName"]["mParamValues"]
            sizes = sheet["mFontSize"]["mParamValues"]
            blockers = ["unverified-source-payload-storage-metadata"]
            if not text:
                blockers.append("empty-text-cannot-take-a-different-equal-length-replacement")
            if text and comp.findtext("Component/InstanceName") == text:
                blockers.append("instance-name-also-contains-exact-source-text")
            if len(families)>1 or len(sizes)>1:
                blockers.append("multiple-indexed-style-entries")
            edit_audit[oid] = {
                "sourceParameter": pid, "utf16CodeUnits": len(text.encode("utf-16le"))//2,
                "fontEntries":len(families), "fontSizeEntries":len(sizes),
                "shadowMapEntries":len(doc.get("mShadowFontMap", [])),
                "payloadHasBinaryHash":bool(value.get("BinaryHash")),
                "verdict":"no-supported-offline-substitution", "blockers":blockers,
            }
        # Compare the payload via its actual bytes above. Retain *all* attributes here:
        # especially BinaryHash, whose maintenance semantics have not been established.
        value.text = "source-payload-compared-separately"
    need(result, "no identified text components")
    return result, digest(ET.tostring(root))


def compare(reference, candidate):
    edit_audit = {}
    before, rest = load(reference, True, edit_audit)
    after, other = load(candidate)
    need(set(before) == set(after), "text component IDs changed; cannot pair by label or order")
    changes = {}
    for key in before:
        need(before[key]["sourceParameter"] == after[key]["sourceParameter"], "source text binding changed")
        delta = [name for name in before[key] if before[key][name] != after[key][name]]
        if delta:
            changes[key] = delta
    rest_changed = rest != other
    return {"scope": "pinned-creator-source-text-records", "sourceRecordsCompared": len(before),
            "referenceEditAudit":edit_audit,"differencesByComponent": changes, "otherParsedXmlChanged": rest_changed,
            "status": "drift" if changes or rest_changed else "matched-saved-state",
            "nativeRenderVerified": False, "nativeEditabilityVerified": False}


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("reference")
    p.add_argument("candidate")
    args = p.parse_args()
    try:
        report = compare(args.reference, args.candidate)
    except (ValueError, OSError, EOFError, ET.ParseError, RecursionError) as err:
        print(json.dumps({"status": "inconclusive", "reason": str(err)}))
        sys.exit(2)
    print(json.dumps(report, indent=2))
    sys.exit(0 if report["status"] == "matched-saved-state" else 1)
