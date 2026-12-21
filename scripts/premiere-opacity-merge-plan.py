#!/usr/bin/env python3
"""Plan conflicts for explicit static-opacity intents on the same saved base."""
import argparse
import hashlib
import json
from pathlib import Path
import runpy
import sys

OPA = runpy.run_path(str(Path(__file__).with_name("premiere-static-opacity.py")))


def load(path):
    with path.open("rb") as f:
        data = f.read(65537)
    if len(data) > 65536:
        raise ValueError("Opacity intent exceeds the input limit")
    def strict(pairs):
        out = dict(pairs)
        if len(out) != len(pairs):
            raise ValueError("Duplicate field in opacity intent")
        return out
    return json.loads(data, object_pairs_hook=strict)


def checked(document, digest, xml):
    if not isinstance(document, dict) or set(document) != {"base_sha256", "edits"} or document["base_sha256"] != digest:
        raise ValueError("Both intent lists must use this exact saved base")
    rows = document["edits"]
    if not isinstance(rows, list) or len(rows) > 32:
        raise ValueError("Expected at most 32 explicit opacity intents")
    changes = {}
    for row in rows:
        if not isinstance(row, dict) or set(row) != {"clip_id", "effect_id", "old", "new"} or any(type(v) is not str for v in row.values()):
            raise ValueError("Invalid opacity intent")
        key = (row["clip_id"], row["effect_id"])
        if key in changes:
            raise ValueError("Duplicate clip effect target")
        old = OPA["opacity"](row["old"])
        new = OPA["opacity"](row["new"])
        _, actual = OPA["locate"](xml, key[1], key[0])
        if OPA["opacity"](actual) != old:
            raise ValueError("Opacity intent has an incorrect old value")
        changes[key] = old, new
    return changes


def normalize(number):
    return format(number.normalize(), "f") if number else "0"


def plan(path, left_doc, right_doc):
    raw, xml = OPA["read_project"](path)
    digest = hashlib.sha256(raw).hexdigest()
    left = checked(left_doc, digest, xml)
    right = checked(right_doc, digest, xml)
    edits, conflicts = [], []
    for key in sorted(left.keys() | right.keys()):
        base = (left.get(key) or right[key])[0]
        lval = left.get(key, (base,base))[1]
        rval = right.get(key, (base,base))[1]
        row = {"clip_id":key[0], "effect_id":key[1], "old":normalize(base)}
        if lval != base and rval != base and lval != rval:
            conflicts.append(dict(row, left=normalize(lval), right=normalize(rval)))
        else:
            new = lval if lval != base else rval
            if new != base:
                edits.append(dict(row,new=normalize(new)))
    return {"base_sha256":digest, "edits":edits, "conflicts":conflicts,
            "scope":"offline plan only; no project written"}


def apply(source, out, result):
    if result["conflicts"]:
        raise ValueError("Conflicting edits: no project written")
    if not result["edits"]:
        raise ValueError("No opacity changes requested")
    raw, xml = OPA["read_project"](source)
    if hashlib.sha256(raw).hexdigest() != result["base_sha256"]:
        raise ValueError("Saved base changed after planning")
    replacements = []
    for row in result["edits"]:
        ident = (row["effect_id"], row["clip_id"])
        parameter, old = OPA["locate"](xml, *ident)
        if OPA["opacity"](old) != OPA["opacity"](row["old"]):
            raise ValueError("Saved opacity changed after planning")
        start, end = OPA["value_span"](xml, parameter, old)
        new = row["new"]
        OPA["opacity"](new)
        replacements.append((start, end, new.encode(), ident))
    ordered = sorted(replacements)
    if any(a[1] > b[0] for a, b in zip(ordered, ordered[1:])):
        raise ValueError("Overlapping saved fields")
    chunks = []
    previous = 0
    for start, end, new, _ in ordered:
        chunks.extend((xml[previous:start], new))
        previous = end
    chunks.append(xml[previous:])
    changed = b"".join(chunks)
    for _start, _end, new, ident in ordered:
        if OPA["locate"](changed, *ident)[1].encode() != new:
            raise ValueError("Merged field failed readback")
    output = OPA["publish_copy"](source, out, raw, changed)
    return {**result, "output_sha256": hashlib.sha256(output).hexdigest(),
            "scope": "offline experimental static opacity edit; Premiere reopen and render unverified"}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("source",type=Path)
    p.add_argument("left",type=Path)
    p.add_argument("right",type=Path)
    p.add_argument("--out",type=Path,help="write a new sibling project only if the plan is conflict-free")
    args=p.parse_args()
    try:
        result=plan(args.source,load(args.left),load(args.right))
        if args.out is not None and not result["conflicts"]:
            result=apply(args.source,args.out,result)
        print(json.dumps(result,indent=2))
        return 2 if result["conflicts"] else 0
    except (OSError, ValueError, OPA["ET"].ParseError, OPA["zlib"].error) as e:
        print(f"vgit experimental opacity merge: {e}",file=sys.stderr)
        return 1


if __name__=="__main__":
    raise SystemExit(main())
