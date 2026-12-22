#!/usr/bin/env python3
"""Offline, actual fixture controls. Pass model 10 project, matching API JSON, and model 63."""
import gzip
import json
from pathlib import Path
import runpy
import sys
import tempfile

M = runpy.run_path(str(Path(__file__).with_name("premiere-mono-level-scratch.py")))
files = [Path(p) for p in sys.argv[1:]]
if len(files) != 3:
    sys.exit(__doc__)
raw, api, animated = [p.read_bytes() for p in files]
assert M["digest"](raw) == M["SOURCE"] and M["digest"](api) == M["API_DUMP"]
assert M["digest"](animated) == "bea6f5656304081739cbb3becbdcb0c7dad2308558178f37dc8e37ece2ac9ea2"
seq, = [s for s in json.loads(api)["sequences"] if s["name"] == "Seq A"]
track, = [t for t in seq["audioTracks"] if t["name"] == "Audio 1"]
clip, = track["clips"]
fx, = clip["components"]
mute, level = fx["params"]
assert clip["name"] == "tone_440_1s.wav" and clip["start"]["ticks"] == "1262874412800"
assert fx["matchName"] == "Internal Volume Mono" and mute["value"] is False and mute["isTimeVarying"] is False
assert level == {"displayName":"Level", "value":0.34999999403954, "isTimeVarying":False}
xml = gzip.decompress(raw)
old1, old2 = M["ORIGINAL"]
def rejected(call, reason):
    try:
        call()
    except (ValueError, FileExistsError) as err:
        assert reason in str(err), (reason, str(err))
    else:
        raise AssertionError(reason + " should have failed")

with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    src = root / "original.prproj"
    src.write_bytes(raw)
    for n, t in enumerate(M["TARGETS"]):
        out = root / ("VGit-scratch-" + str(n) + ".prproj")
        receipt = M["run"]("edit", src, out, t)
        assert M["run"]("verify", src, out, t) == receipt
        key = ("<StartKeyframe>" + M["TICK"] + "," + old1 + ",").encode()
        current = ("<CurrentValue>" + old2 + "</CurrentValue>").encode()
        assert xml.count(key) == xml.count(current) == 1
        expected = xml.replace(key, key.replace(old1.encode(), t.encode())).replace(current, current.replace(old2.encode(), t.encode()))
        assert gzip.decompress(out.read_bytes()) == expected
        assert src.read_bytes() == raw
        rejected(lambda: M["run"]("edit", src, out, t), "not exist")
        rejected(lambda: M["run"]("verify", src, out, "0.25" if t != "0.25" else "0.5"), "bytes differ")
    out = root / "VGit-scratch-refuse.prproj"
    rejected(lambda: M["run"]("edit",src,src,"0.5"), "disposable")
    rejected(lambda: M["run"]("edit",src,out,"-6"), "unsupported raw scalar")
    src.write_bytes(animated)
    rejected(lambda: M["run"]("edit",src,out,"0.5"), "immutable")
    assert not out.exists()

def single(before, after):
    assert xml.count(before) == 1, before
    return xml.replace(before, after)
for before, after, why in [
    (b'<Component Index="0" ObjectRef="151"/>', b'<Component Index="0" ObjectRef="150"/>', "unexpected owner"),
    (b'<Param Index="0" ObjectRef="171"/>', b'<Param Index="0" ObjectRef="172"/>', "unknown slots"),
    (b'<FilterMatchName>Internal Volume Mono</FilterMatchName>', b'<FilterMatchName>Internal Volume Stereo</FilterMatchName>', "FilterMatchName"),
    (b'<CurrentValue>0.34999999403953552</CurrentValue>', b'<CurrentValue>0.25</CurrentValue>', "CurrentValue"),
    (b'<CurrentValue>0.34999999403953552</CurrentValue>', b'<CurrentValue>0.34999999403953552</CurrentValue><Keyframes>1,0.2</Keyframes>', "animated"),
    (b'<CurrentValue>0.34999999403953552</CurrentValue>', b'<CurrentValue>0.34999999403953552</CurrentValue><CurrentValue>0.25</CurrentValue>', "animated"),
    (b'<SecondaryContentItem Index="0" ObjectRef="173"/>', b'<SecondaryContentItem Index="0" ObjectRef="172"/>', "unexpected owner"),
]:
    rejected(lambda: M["altered"](single(before,after),"0.5"), why)
print("PASS: author API record; 5 raw scalar scratch edits + independent complete XML equality + exact verification; 10 no-overwrite/wrong-target controls; animated model, 7 malformed shapes, source alias and invalid range rejected")

# Independent controls for the small saved-fixture command; no audio law assumed.
from concurrent.futures import ThreadPoolExecutor
import os
import struct
import subprocess
from threading import Barrier
from unittest.mock import patch

fp32 = lambda x: struct.pack(">f", float(x))
assert fp32(old1) == fp32(old2) == fp32(level["value"])

with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    src, out = root / "original.prproj", root / "VGit-scratch-audio.prproj"
    src.write_bytes(raw)
    targets = M["TARGETS"][:4]
    start = Barrier(len(targets))
    def competing(target):
        start.wait(timeout=10)
        return subprocess.run([sys.executable, str(Path(__file__).with_name("premiere-mono-level-scratch.py")),
                               "edit", str(src), "--scratch", str(out), "--set", target],
                              capture_output=True, text=True, timeout=15)
    with ThreadPoolExecutor(max_workers=len(targets)) as pool:
        results = list(pool.map(competing, targets))
    winners = [i for i,r in enumerate(results) if r.returncode == 0]
    assert len(winners) == 1 and all(r.returncode in (0,1) for r in results)
    winner = targets[winners[0]]
    good = out.read_bytes()
    assert json.loads(json.dumps(M["run"]("verify", src, out, winner))) == json.loads(results[winners[0]].stdout)
    for target in targets:
        if target != winner:
            rejected(lambda: M["run"]("verify", src, out, target), "bytes differ")
    assert src.read_bytes() == raw and out.read_bytes() == good

    # Restore only the cached value, then only the starting value, within 172.
    data = gzip.decompress(good)
    lo = data.index(b'<AudioComponentParam ObjectID="172"')
    hi = data.index(b"</AudioComponentParam>", lo)
    for prefix, suffix, old in (("<StartKeyframe>"+M["TICK"]+",", ",", old1),
                                ("<CurrentValue>", "</CurrentValue>", old2)):
        part = data[lo:hi]
        before, after = [(prefix+x+suffix).encode() for x in (winner,old)]
        assert part.count(before) == 1
        out.write_bytes(gzip.compress(data[:lo]+part.replace(before,after)+data[hi:],mtime=1))
        rejected(lambda: M["run"]("verify", src, out, winner), "bytes differ")
    out.unlink()
    lo = xml.index(b'<AudioFilterComponent ObjectID="151"')
    hi = xml.index(b"</AudioFilterComponent>",lo)
    for before, after, why in (
        (b'<Param Index="1" ObjectRef="172"/>', b'<Param Index="0" ObjectRef="172"/>', "unknown slots"),
        (b'"name":"Mono Out","type":0', b'"name":"Stereo Out","type":0', "ChannelConfigData")):
        part = xml[lo:hi]; assert part.count(before) == 1
        change = xml[:lo]+part.replace(before,after)+xml[hi:]
        rejected(lambda: M["altered"](change,"0.5"),why)
        src.write_bytes(gzip.compress(change,mtime=1))
        rejected(lambda: M["run"]("edit",src,out,"0.5"),"immutable")
        assert not out.exists()
    src.write_bytes(raw)
    os.link(src,out)
    rejected(lambda: M["run"]("edit",src,out,"0.5"),"not exist")
    assert src.samefile(out) and src.read_bytes()==raw
    out.unlink()
    resave = root/"editor.prproj"
    new = gzip.compress(xml,mtime=1)
    assert new!=raw
    resave.write_bytes(new)
    fsync = os.fsync
    def editor_save(fd):
        fsync(fd)
        os.replace(resave,src)
    with patch.object(os,"fsync",side_effect=editor_save):
        rejected(lambda: M["run"]("edit",src,out,"0.5"),"Source changed")
    assert src.read_bytes()==new and not out.exists() and not list(root.glob(".vgit-opacity-*"))
print("PASS: scalar/API binary32 equality, both stale-field variants, slot/route, hard-link/resave refusal, and exactly one verified concurrent winner")
