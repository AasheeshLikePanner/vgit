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
