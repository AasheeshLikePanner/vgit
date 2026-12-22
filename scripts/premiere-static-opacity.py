#!/usr/bin/env python3
"""Experimental, offline native Premiere v45 static opacity copy edit."""

import argparse
from decimal import Decimal
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys
import tempfile
from xml.parsers import expat
import xml.etree.ElementTree as ET
import zlib

MAX_COMPRESSED = 64 << 20
MAX_XML = 256 << 20
SCALAR = re.compile(r"(?:0|[1-9][0-9]{0,2})(?:\.[0-9]{0,6})?\Z")
OBJECT_ID = re.compile(r"[1-9][0-9]{0,9}\Z")
EFFECT_CLASS = "d10da199-beea-4dd1-b941-ed3a78766d50"
PARAM_CLASS = "fe47129e-6c94-4fc0-95d5-c056a517aaf3"
STATIC_TICK = "-91445760000000000"


def valid(condition, message):
    if not condition:
        raise ValueError(message)


def opacity(text):
    valid(SCALAR.fullmatch(text) and Decimal(text) <= 100, "Opacity must be a decimal percentage from 0 to 100")
    return Decimal(text)


def read_project(path):
    valid(path.suffix.lower() == ".prproj" and not path.is_symlink(), "Use a regular saved .prproj file")
    with path.open("rb") as f:
        info = os.fstat(f.fileno())
        valid(stat.S_ISREG(info.st_mode) and info.st_size <= MAX_COMPRESSED, "Project size or type is not supported")
        raw = f.read(MAX_COMPRESSED + 1)
    valid(len(raw) == info.st_size, "The saved project changed while reading")
    decoder = zlib.decompressobj(16 + zlib.MAX_WBITS)
    xml = decoder.decompress(raw, MAX_XML + 1)
    valid(decoder.eof and not decoder.unused_data and len(xml) <= MAX_XML, "Expected one complete bounded gzip project")
    valid(xml.startswith(b'<?xml version="1.0" encoding="UTF-8"') and not re.search(rb"<!\s*(?:DOCTYPE|ENTITY)", xml, re.I),
          "Expected Premiere UTF-8 XML without DTDs")
    return raw, xml


def locate(xml, object_id, clip_id):
    valid(OBJECT_ID.fullmatch(object_id) and OBJECT_ID.fullmatch(clip_id), "Expected exact numeric effect and clip object IDs")
    root = ET.fromstring(xml)
    valid(root.tag == "PremiereData" and root.get("Version") == "3", "Unsupported Premiere document version")
    projects = [e for e in root.findall("Project") if "ObjectID" in e.attrib]
    valid(len(projects) == 1 and projects[0].get("Version") == "45", "Only saved project version 45 was characterized")
    nodes = [e for e in root.iter() if e.get("ObjectID") == object_id]
    valid(len(nodes) == 1, "Missing or ambiguous effect object ID")
    effect = nodes[0]
    valid(effect.tag == "VideoFilterComponent" and effect.get("ClassID") == EFFECT_CLASS and effect.get("Version") == "9"
          and effect.findtext("MatchName") == "AE.ADBE Opacity" and effect.findtext("Component/Intrinsic") == "true",
          "Target is not a supported intrinsic video Opacity component")
    component = effect.find("Component")
    valid([e.tag for e in effect] == ["Component", "MatchName", "VideoFilterType"]
          and [e.tag for e in component] == ["Params", "ID", "DisplayName", "Intrinsic"]
          and effect.findtext("VideoFilterType") == "2", "Unrecognized or bypassed opacity effect state")
    owners = [n for n in root.iter() if n.get("ObjectRef") == object_id]
    valid(len(owners) == 1 and owners[0].tag == "Component"
          and any(owners[0] is ref for ref in root.findall("VideoComponentChain/ComponentChain/Components/Component")),
          "Opacity component must be owned by exactly one video component chain")
    chains = [e for e in root.findall("VideoComponentChain")
              if any(owners[0] is ref for ref in e.findall("ComponentChain/Components/Component"))]
    valid(len(chains) == 1, "Missing or ambiguous video component chain")
    chain_id = chains[0].get("ObjectID", "")
    clips = [e for e in root.iter() if e.get("ObjectID") == clip_id]
    valid(OBJECT_ID.fullmatch(chain_id) and len(clips) == 1 and clips[0].tag == "VideoClipTrackItem",
          "Expected one exact video timeline clip")
    tracks = [track for track in root.findall("VideoClipTrack")
              if sum(ref.get("ObjectRef") == clip_id for ref in track.findall("ClipTrack/ClipItems/TrackItems/TrackItem")) == 1]
    valid(len(tracks) == 1 and sum(e.get("ObjectRef") == clip_id for e in root.iter()) == 1,
          "The selected clip is not uniquely placed on a saved video track")
    track_uid = tracks[0].get("ObjectUID")
    valid(track_uid and sum(e.get("ObjectUID") == track_uid for e in root.iter()) == 1
          and sum(e.get("ObjectURef") == track_uid for e in root.iter()) == 1,
          "The saved video track has missing or ambiguous ownership")
    groups = [group for group in root.findall("VideoTrackGroup") if any(
        ref.get("ObjectURef") == track_uid for ref in group.findall("TrackGroup/Tracks/Track"))]
    valid(len(groups) == 1 and OBJECT_ID.fullmatch(groups[0].get("ObjectID", "")), "Missing saved sequence track group")
    group_id = groups[0].get("ObjectID")
    parents = [item for item in root.findall("Sequence/TrackGroups/TrackGroup/Second") if item.get("ObjectRef") == group_id]
    valid(len(parents) == 1,
          "The saved video track group is not uniquely attached to a sequence")
    clip_refs = clips[0].findall("ClipTrackItem/ComponentOwner/Components")
    valid(len(clip_refs) == 1 and clip_refs[0].get("ObjectRef") == chain_id
          and sum(e.get("ObjectRef") == chain_id for e in root.iter()) == 1,
          "The selected timeline clip does not uniquely own this effect")
    refs = [e for e in effect.findall("Component/Params/Param") if e.get("Index") == "0"]
    valid(len(refs) == 1 and OBJECT_ID.fullmatch(refs[0].get("ObjectRef", "")), "Missing or ambiguous opacity parameter reference")
    param_id = refs[0].get("ObjectRef")
    valid(sum(e.get("ObjectRef") == param_id for e in root.iter()) == 1, "Shared opacity parameter is not supported")
    params = [e for e in root.iter() if e.get("ObjectID") == param_id]
    valid(len(params) == 1, "Missing or ambiguous opacity parameter object")
    param = params[0]
    valid(param.tag == "VideoComponentParam" and param.get("ClassID") == PARAM_CLASS and param.get("Version") == "10",
          "Unrecognized opacity parameter type")
    valid([e.tag for e in param] == ["Name", "ParameterID", "StartKeyframe", "LowerBound", "UpperBound"]
          and param.findtext("Name") == "Opacity" and param.findtext("ParameterID") == "1"
          and param.findtext("LowerBound") == "0" and param.findtext("UpperBound") == "100",
          "Animated, cached, or unrecognized opacity parameter layout; no edit")
    key = param.findtext("StartKeyframe", "").split(",")
    valid(len(key) == 8 and key[0] == STATIC_TICK and key[2:] == ["0"] * 6, "Unrecognized static opacity encoding")
    opacity(key[1])
    return param_id, key[1]


def value_span(xml, param_id, raw_value):
    parser = expat.ParserCreate()
    stack = []
    offsets = []

    def start(tag, attrs):
        if (len(stack) == 2 and stack[-1] == ("VideoComponentParam", param_id)
                and tag == "StartKeyframe" and not attrs):
            offsets.append(parser.CurrentByteIndex)
        stack.append((tag, attrs.get("ObjectID")))

    def end(_):
        stack.pop()

    parser.StartElementHandler = start
    parser.EndElementHandler = end
    parser.Parse(xml, True)
    prefix = b"<StartKeyframe>" + STATIC_TICK.encode() + b","
    old = raw_value.encode()
    valid(len(offsets) == 1 and xml.startswith(prefix + old + b",0,0,0,0,0,0</StartKeyframe>", offsets[0]),
          "Cannot identify the exact literal bytes to edit")
    first = offsets[0] + len(prefix)
    return first, first + len(old)


def publish_copy(source, out, raw, changed):
    valid(out.suffix.lower() == ".prproj" and source.parent.resolve() == out.parent.resolve(),
          "Write a new .prproj filename beside the source to preserve relative media references")
    valid(not os.path.lexists(out), "The output file must not exist")
    output = gzip.compress(changed, mtime=0)
    valid(gzip.decompress(output) == changed, "Output container readback failed")
    fd, tmp = tempfile.mkstemp(prefix=".vgit-opacity-", dir=out.parent)
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(output)
            f.flush()
            os.fsync(f.fileno())
        valid(read_project(source)[0] == raw, "Source changed while preparing the edited copy")
        os.link(tmp, out)    # Same-directory atomic publication, never overwrites.
    finally:
        os.unlink(tmp)
    return output


def edit(source, out, object_id, clip_id, expected, target, expected_sha, verify_only=False):
    expected, target = opacity(expected), opacity(target)
    valid(expected != target, "No opacity change requested")
    valid(out.suffix.lower() == ".prproj" and source.parent.resolve() == out.parent.resolve(),
          "Write a new .prproj filename beside the source to preserve relative media references")
    if verify_only:
        valid(not out.is_symlink() and out.is_file() and not os.path.samefile(source, out),
              "Verification requires an existing separate regular scratch copy")
    else:
        valid(not os.path.lexists(out), "The output file must not exist")
    raw, xml = read_project(source)
    before = hashlib.sha256(raw).hexdigest()
    valid(before == expected_sha, "Saved project digest does not match the reviewed source")
    param_id, old = locate(xml, object_id, clip_id)
    valid(opacity(old) == expected, "Opacity does not match the expected value")
    start, end = value_span(xml, param_id, old)
    new = format(target, "f")
    changed = xml[:start] + new.encode() + xml[end:]
    valid(locate(changed, object_id, clip_id) == (param_id, new), "Native parameter readback did not match")
    if verify_only:
        output, actual = read_project(out)
        valid(actual == changed and read_project(source)[0] == raw,
              "Scratch bytes or original do not match the expected single scalar edit")
    else:
        output = publish_copy(source, out, raw, changed)
    return {"effect_object_id": object_id, "clip_object_id": clip_id, "old_opacity": old, "new_opacity": new,
            "input_sha256": before, "output_sha256": hashlib.sha256(output).hexdigest(),
            "scope": "experimental_saved_project_edit_not_native_reopen_or_render"}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("source", type=Path)
    p.add_argument("--effect-id", required=True, help="exact intrinsic VideoFilterComponent ObjectID")
    p.add_argument("--clip-id", required=True, help="exact VideoClipTrackItem ObjectID")
    p.add_argument("--expect", required=True, help="known old opacity percentage")
    p.add_argument("--set", dest="target", required=True, help="new opacity percentage")
    p.add_argument("--sha256", required=True, help="SHA-256 of the explicitly selected saved project")
    p.add_argument("--out", required=True, type=Path)
    p.add_argument("--verify-only", action="store_true", help="compare an existing copy; never create or write it")
    args = p.parse_args()
    try:
        print(json.dumps(edit(args.source, args.out, args.effect_id, args.clip_id, args.expect, args.target, args.sha256, args.verify_only), indent=2))
    except (OSError, ValueError, ET.ParseError, expat.ExpatError, zlib.error) as e:
        print(f"vgit experimental opacity: {e}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
