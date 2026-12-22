#!/usr/bin/env python3
"""Read-only classified timing differences between two independently saved, pinned native-project pairs."""
import argparse
import json
from pathlib import Path
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib

SCRIPTS = Path(__file__).resolve().parent
ROLL = runpy.run_path(str(SCRIPTS / "premiere-rolling-cut-pair.py"))
TRIM = runpy.run_path(str(SCRIPTS / "premiere-nested-trim-pair.py"))
read = ROLL["F"]["read"]
sha = ROLL["sha"]
need = ROLL["need"]
FRAME = ROLL["FRAME"]


def project_in_memory(before, after, left, right):
    """Build only the witness's timing projection; never publish a file."""
    need(left.keys() == right.keys(), "different timing witness fields")
    out = []
    pos = 0
    for key, (lo, hi) in sorted(left.items(), key=lambda kv: kv[1]):
        x, y = right[key]
        need(pos <= lo < hi <= len(before) and 0 <= x < y <= len(after),
             "ambiguous timing span")
        out.extend((before[pos:lo], after[x:y]))
        pos = hi
    out.append(before[pos:])
    return b"".join(out)


def row(kind, uid, stable, field, a, b):
    return {"trackKind":kind, "trackUID":uid, "stableClipID":stable,
            "field":field, "beforeFrame":a, "afterFrame":b,
            "beforeTicks":str(a * FRAME), "afterTicks":str(b * FRAME)}


def classify_roll(a, b, old, new):
    left, _ = ROLL["observed"](a, old)
    right, independent = ROLL["observed"](b, new)
    projected = project_in_memory(a, b, left, right)
    need(ROLL["observed"](projected, new)[1] == independent,
         "affected/linked records differ from independent save")
    v, audio = ROLL["KEYS"]
    v_uid, a_uid = (t[1] for t in ROLL["TRACKS"])
    changes = [row("Video", v_uid, v[slot], field, old, new)
               for slot, field in ((0,"End"),(0,"OutPoint"),(1,"Start"),(1,"InPoint"))]
    unchanged = [row("Audio", a_uid, audio[slot], field, frame, frame)
                 for slot, field, frame in ((0,"End",60),(0,"OutPoint",60),
                                             (1,"Start",60),(1,"InPoint",60))]
    return {"operation":"video-rolling-cut", "sequenceUID":ROLL["SEQ"],
            "nestedSourceSequenceUID":ROLL["NEST"], "changes":changes,
            "observedUnchanged":unchanged,
            "links": [{"videoStableClipID":v[i], "audioStableClipID":audio[i]}
                      for i in (0,1)],
            "scope":"two adjacent nested video items and their independently validated linked-audio timing records"}


def classify_trim(a, b, old, new):
    left, _ = TRIM["locate"](a, old)
    right, independent = TRIM["locate"](b, new)
    projected = project_in_memory(a, b, dict(enumerate(left)), dict(enumerate(right)))
    need(TRIM["locate"](projected, new)[1] == independent,
         "timeline or linked media graph differs from independent save")
    v, audio = ROLL["KEYS"]
    v_uid, a_uid = TRIM["V1"], TRIM["A1"]
    return {"operation":"video-nested-tail-trim", "sequenceUID":TRIM["SEQ"],
            "nestedSourceSequenceUID":TRIM["NEST"],
            "changes":[row("Video",v_uid,v[0],field,old,new)
                       for field in ("End","OutPoint")],
            "observedUnchanged":[row("Audio",a_uid,audio[0],"End",60,60),
                                 row("Video",v_uid,v[1],"Start",70,70)],
            "links":[{"videoStableClipID":v[0], "audioStableClipID":audio[0]}],
            "gapAfterVideoBeforeFrames":70-old,
            "gapAfterVideoAfterFrames":70-new,
            "scope":"one nested video tail, linked-audio end, and neighboring-video start"}


def compare(before, after):
    report = {"status":"unclassified", "changes":[], "observedUnchanged":[],
              "otherProjectDifferences":"not-classified",
              "nativeReopenVerified":False, "nativeRenderVerified":False}
    try:
        raw_a, a = read(before)
        raw_b, b = read(after)
        pa, pb = sha(raw_a), sha(raw_b)
        report.update(beforeSHA256=pa, afterSHA256=pb)
        if pa == pb:
            report["reason"] = "byte-identical inputs; no independent saved edit to classify"
            return report
        if pa in ROLL["PINS"] and pb in ROLL["PINS"]:
            result = classify_roll(a,b,ROLL["PINS"][pa],ROLL["PINS"][pb])
        elif pa in TRIM["PINS"] and pb in TRIM["PINS"]:
            result = classify_trim(a,b,TRIM["PINS"][pa],TRIM["PINS"][pb])
        else:
            report["reason"] = "inputs do not match either independently saved reviewed pair"
            return report
        need(read(before)[0] == raw_a and read(after)[0] == raw_b,
             "source input changed during comparison")
        report.update(result, status="classified-reviewed-pair", ticksPerFrame=str(FRAME))
    except (OSError, ValueError, zlib.error, ET.ParseError) as exc:
        report["reason"] = str(exc)
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("before", type=Path)
    parser.add_argument("after", type=Path)
    args = parser.parse_args()
    report = compare(args.before,args.after)
    print(json.dumps(report, indent=2))
    sys.exit(0 if report["status"] == "classified-reviewed-pair" else 2)
