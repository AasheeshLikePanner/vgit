#!/usr/bin/env python3
"""Offline inventory of known saved-project fixtures; no media or native Adobe execution."""
import argparse
from collections import Counter
import gzip
from hashlib import sha256
import io
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[1]
LOCK = ROOT / "scripts/fixtures/premiere-corpus-lock.json"
CONTROL = ROOT / "xmeml/testdata/otio-fcp-adapter/premiere_enable_property.xml"


def pinned_bytes(path, record):
    if path.stat().st_size != record["size"]:
        raise ValueError(f"{path.name}: size differs from fixture lock (Git LFS pointer?)")
    data = path.read_bytes()
    if sha256(data).hexdigest() != record["sha256"]:
        raise ValueError(f"{path.name}: SHA-256 differs from fixture lock")
    return data


def inspect(data):
    with gzip.GzipFile(fileobj=io.BytesIO(data)) as stream:
        xml = stream.read((32 << 20) + 1)
    if len(xml) > 32 << 20:
        raise ValueError("expanded project exceeds fixture budget")
    root = ET.fromstring(xml)
    if root.tag != "PremiereData":
        raise ValueError("not a PremiereData document")
    objects = Counter(e.tag for e in root.iter() if "ObjectID" in e.attrib or "ObjectUID" in e.attrib)
    names = Counter(e.text for e in root.iter("MatchName") if e.text)
    filters = Counter(e.text for e in root.iter("FilterMatchName") if e.text)

    def has(tag, predicate):
        return any(e.text is not None and predicate(e.text.strip()) for e in root.iter(tag))

    yes = lambda v: v.lower() == "true"
    features = {
        "picture transition track items": bool(objects["VideoTransitionTrackItem"]),
        "sound transition track items": bool(objects["AudioTransitionTrackItem"]),
        "filled keyframe records": has("Keyframes", bool),
        "audio filter match names": bool(filters),
        "caption track items": bool(objects["CaptionDataClipTrackItem"]),
        "explicit adjustment-layer flag": has("IsAdjustmentLayer", yes),
        "time remap or non-unit playback speed": bool(objects["TimeRemapping"]) or has("PlaybackSpeed", lambda v: float(v) != 1),
        "explicit interpolation mode": has("TimeInterpolationType", bool),
        "explicit merged-clip sequence flag": has("BE.Sequence.IsMergedClip", yes),
    }
    for name in ("mask", "Lumetri", "Motion", "Opacity"):
        features[name + " effect match names"] = any(name.lower() in key.lower() for key in names)
    return {"object_tags": dict(objects), "effect_match_names": dict(names),
            "filter_match_names": dict(filters), "features": sorted(k for k, v in features.items() if v)}


def run(binary, wd, *args):
    cp = subprocess.run([binary, *args], cwd=wd, capture_output=True, timeout=60)
    if cp.returncode:
        raise ValueError(f"vgit {args[0]}: {cp.stderr.decode(errors='replace').strip()}")
    return cp.stdout


def snapshot(binary, seed, rev, source, data):
    with tempfile.TemporaryDirectory() as d:
        wd = Path(d) / "work"
        shutil.copytree(seed, wd)
        dest = wd / "restored.prproj"
        def call(verb, *args):
            return json.loads(run(binary, wd, "premiere", verb, rev, *args))
        cap = call("snapshot-project", "-project", source)
        call("restore-project", "-out", dest)
        call("verify-project", "-project", dest)
        if cap["scope"] != "opaque_local_snapshot_not_an_editable_merge" or dest.read_bytes() != data:
            raise ValueError(f"{source.name}: snapshot did not restore original file")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--vgit", type=Path, required=True)
    parser.add_argument("--fixtures", type=Path, required=True, help="py-premiere checkout with real LFS project files")
    parser.add_argument("--creator", type=Path, required=True, help="Premiere_materials checkout (only pinned .prproj files used)")
    parser.add_argument("--out", type=Path, required=True, help="new report path")
    args = parser.parse_args()
    lock = json.loads(LOCK.read_text())
    binary = args.vgit.resolve(strict=True)
    rows, totals = [], {}
    with tempfile.TemporaryDirectory() as d:
        seed = Path(d) / "seed"
        seed.mkdir()
        shutil.copyfile(CONTROL, seed / "base.xml")
        run(binary, seed, "init", "base.xml")
        run(binary, seed, "save", "-m", "neutral revision for opaque snapshot check")
        revision = json.loads(run(binary, seed, "log", "-json", "-n", "1"))[0]["hash"]
        for group, folder in (("fixtures", args.fixtures), ("creator", args.creator)):
            matches, features = Counter(), Counter()
            for rel, record in lock[group]["files"].items():
                path = (folder / rel).resolve(strict=True)
                data = pinned_bytes(path, record)
                item = inspect(data)
                snapshot(binary, seed, revision, path, data)
                matches.update(set(item["effect_match_names"]) | set(item["filter_match_names"]))
                features.update(item["features"])
                rows.append({"group": group, "file": rel, **record, **item, "byte_exact_cli_restore": True})
            totals[group] = {"projects_restored": len(lock[group]["files"]),
                             "features_by_project": dict(sorted(features.items())),
                             "match_names_by_project": dict(sorted(matches.items()))}
    with args.out.open("x") as f:
        json.dump({"scope": "saved records and opaque restore; not active effects, edits or renders",
                   "totals": totals, "rows": rows}, f, indent=2, ensure_ascii=False)
        f.write("\n")


if __name__ == "__main__":
    main()
