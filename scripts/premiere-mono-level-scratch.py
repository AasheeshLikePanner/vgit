#!/usr/bin/env python3
"""Disposable copy experiment for one characterized static mono clip; not a general writer."""
import argparse
import hashlib
import json
import runpy
import sys
import xml.etree.ElementTree as ET
import zlib
from pathlib import Path

S = runpy.run_path(str(Path(__file__).with_name("premiere-static-opacity.py")))
need = S["valid"]
SOURCE = "2ff3d1f23c7f0ff9e209d8fb92f120db8cd4781491ebc5a5a40e03ba9be689a4"
API_DUMP = "c5fe871505560cfcbfc1286dde9d686ddaff80770bfaba0c2ca3a5d36c26fc8e"
TARGETS = ("0", "0.25", "0.5", "0.75", "1")  # exact in binary; no extrapolated dB law
ORIGINAL = ("0.34999999404", "0.34999999403953552")
PARAM_CLASS = "a714635e-a628-4b27-9d59-77eba47dbc1a"
TICK = S["STATIC_TICK"]
digest = lambda data: hashlib.sha256(data).hexdigest()


def only(items, msg):
    need(len(items) == 1, msg)
    return items[0]


def placement(xml, values):
    root = ET.fromstring(xml)
    ids = {el.get("ObjectID"): el for el in root if el.get("ObjectID")}
    need(len(ids) == sum(el.get("ObjectID") is not None for el in root), "ambiguous object IDs")
    def obj(key, kind):
        el = ids.get(key)
        need(el is not None and el.tag == kind, "missing " + kind)
        return el
    def edge(owner, path, key):
        ref = only(owner.findall(path), "missing or ambiguous " + path)
        need(ref.get("ObjectRef") == key and sum(e.get("ObjectRef") == key for e in root.iter()) == 1,
             "missing, shared or unexpected owner of " + key)
    def text(el, tag, expected):
        child = only(el.findall(tag), "missing or duplicate " + tag)
        need(not child.attrib and not len(child) and child.text == expected, "unexpected " + tag)
    seq = only([s for s in root.findall("Sequence") if s.findtext("Name") == "Seq A"], "sequence")
    group = obj("82", "AudioTrackGroup")
    need(len([n for n in seq.findall("TrackGroups/TrackGroup/Second") if n.get("ObjectRef") == "82"]) == 1, "wrong sequence")
    track_uid = "883f2bfb-7059-4759-955e-86d174309a2d"
    need([n.get("ObjectURef") for n in group.findall("TrackGroup/Tracks/Track") if n.get("Index") == "0"] == [track_uid], "wrong track index")
    track = only([t for t in root.findall("AudioClipTrack") if t.get("ObjectUID") == track_uid], "audio track")
    edge(track, "ClipTrack/ClipItems/TrackItems/TrackItem", "99")
    clip, chain, fx = obj("99", "AudioClipTrackItem"), obj("124", "AudioComponentChain"), obj("151", "AudioFilterComponent")
    edge(clip, "ClipTrackItem/ComponentOwner/Components", "124")
    edge(clip, "ClipTrackItem/SubClip", "125")
    sub, source, channel = obj("125", "SubClip"), obj("152", "AudioClip"), obj("173", "SecondaryContent")
    text(sub, "Name", "tone_440_1s.wav")
    edge(sub, "Clip", "152")
    edge(source, "SecondaryContents/SecondaryContentItem", "173")
    text(channel, "ChannelIndex", "0")
    need(channel.find("Content").get("ObjectRef") == source.find("Clip/Source").get("ObjectRef") == "60", "source channel")
    obj("60", "AudioMediaSource")
    text(source, "AudioChannelLayout", '[{"channellabel":0}]')
    edge(chain, "ComponentChain/Components/Component", "151")
    text(fx, "FilterMatchName", "Internal Volume Mono")
    text(fx, "AudioComponent/Component/Intrinsic", "true")
    text(fx, "AudioComponent/AudioChannelLayout", '[{"channellabel":0}]')
    text(fx, "AudioComponent/ChannelType", "0")
    text(fx, "ChannelConfigData", '{"in":[{"layout":[0],"name":"Mono In","type":0}],"out":[{"layout":[0],"name":"Mono Out","type":0}]}')
    refs = fx.findall("AudioComponent/Component/Params/Param")
    need([n.attrib for n in refs] == [{"Index":"0","ObjectRef":"171"},{"Index":"1","ObjectRef":"172"}], "unknown slots")
    for key in ("171", "172"):
        need(sum(e.get("ObjectRef") == key for e in root.iter()) == 1, "shared parameter")
    mute, level = obj("171", "AudioComponentParam"), obj("172", "AudioComponentParam")
    need([(n.tag, n.text) for n in mute] == [("IsTimeVarying","false"),("Name","Mute"),("RangeLocked","false")], "mute not characterized")
    need(level.attrib == {"ObjectID":"172","ClassID":PARAM_CLASS,"Version":"10"} and
         [n.tag for n in level] == ["StartKeyframe","CurrentValue","IsTimeVarying","Name","UnitsString"], "animated or unknown level")
    for name, val in zip(("StartKeyframe","CurrentValue","IsTimeVarying","Name","UnitsString"),
                         (TICK + "," + values[0] + ",0,0,0,0,0,0", values[1], "false", "Level", "dB")):
        text(level, name, val)


def altered(xml, target):
    need(target in TARGETS, "unsupported raw scalar")
    placement(xml, ORIGINAL)
    # Restrict lexical match to the reviewed parameter's literal XML record.
    header = ('<AudioComponentParam ObjectID="172" ClassID="' + PARAM_CLASS + '" Version="10">').encode()
    need(xml.count(header) == 1, "ambiguous lexical parameter")
    lo = xml.index(header) + len(header)
    end = xml.index(b"</AudioComponentParam>", lo)
    spans = []
    for prefix, value, suffix in ((b"<StartKeyframe>" + TICK.encode() + b",", ORIGINAL[0], b",0,0,0,0,0,0</StartKeyframe>"),
                                  (b"<CurrentValue>", ORIGINAL[1], b"</CurrentValue>")):
        field = prefix + value.encode() + suffix
        need(xml.count(field, lo, end) == 1, "ambiguous parameter literal")
        start = xml.index(field, lo, end) + len(prefix)
        spans.append((start, start + len(value)))
    (a,b),(c,d) = spans
    need(a < b < c < d, "scalar offsets")
    delta = target.encode("ascii")
    result = xml[:a] + delta + xml[b:c] + delta + xml[d:]
    placement(result, (target, target))
    return result, [(len(s), digest(s)) for s in (xml[:a], xml[b:c], xml[d:])]


def run(mode, source, out, target):
    need(mode in ("edit","verify"), "unknown operation")
    need(out.name.startswith("VGit-scratch-") and out.suffix == ".prproj" and out.parent.resolve() == source.parent.resolve(),
         "use a disposable VGit-scratch-*.prproj beside the original")
    raw, xml = S["read_project"](source)
    need(digest(raw) == SOURCE, "not the reviewed immutable source fixture")
    changed, retained = altered(xml, target)
    if mode == "edit":
        S["publish_copy"](source, out, raw, changed)
    rendered, actual = S["read_project"](out)
    need(actual == changed and S["read_project"](source)[0] == raw, "source or edited bytes differ from expectation")
    return {"clip":99,"effect":151,"parameter":172,"scope":"fixture-only-offline-mono","rawScalar":target,
            "untouchedRegionsLengthSHA256":retained,"sourceSHA256":SOURCE,"scratchSHA256":digest(rendered),
            "nativeReopenVerified":False,"nativeRenderVerified":False}


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("mode", choices=("edit","verify"))
    p.add_argument("source", type=Path)
    p.add_argument("--scratch", required=True, type=Path)
    p.add_argument("--set", required=True, choices=TARGETS)
    args = p.parse_args()
    try:
        print(json.dumps(run(args.mode, args.source, args.scratch, args.set), indent=2))
    except (OSError, ValueError, ET.ParseError, zlib.error) as err:
        sys.exit(str(err))
