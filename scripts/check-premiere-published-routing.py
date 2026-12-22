#!/usr/bin/env python3
"""Re-read one public diagnostic producer's files; this never runs Premiere or VGit rendering."""
import array
import gzip
import hashlib
import io
import json
import runpy
import sys
import wave
import xml.etree.ElementTree as ET
from pathlib import Path

FILES = {
    "Layout_Test_Copy.prproj": "f243358de98eb0024a0364eb6f8a90a7d8ef1b5250db2169ae2ec1d973e82a8e",
    "Positive_Signal_Test.prproj": "7bfc2f703ec78c5592f4150986a4635270feb6e197806f11d02d61f478d723ec",
    "active-sequence-baseline.wav": "55a3281e8a38c54bbcde0be843c4664f510bcf3c49167745b88c91b8f93e395d",
    "positive-centered.wav": "f1ca70c9ad83dafa82ee0c55e45a314c16bde598a8aac1e5329b4e4f2b3fecb5",
    "positive-signal.wav": "f5d956ec852e07ba8f200a5548344e1ef3b63b4b7531a8471a128c9ce731714f",
    "extended-validation-summary.json": "cd9e82c20fc1d37cf49eacb8089aedd8ff29cbaa5bb7716c82dce99aee3a17ba",
}

def require(condition, reason):
    if not condition:
        raise ValueError(reason)

def pcm(raw):
    with wave.open(io.BytesIO(raw)) as w:
        shape = w.getnchannels(), w.getsampwidth(), w.getframerate(), w.getnframes()
        require(shape == (2, 2, 48000, 288288), "reference WAV dimensions mismatch")
        samples = array.array("h")
        samples.frombytes(w.readframes(shape[-1]))
    if sys.byteorder != "little":
        samples.byteswap()
    require(len(samples) == 576576, "incomplete PCM")
    return samples

def analyze(path):
    data = {}
    for name, digest in FILES.items():
        with (path/name).open("rb") as f:
            data[name] = f.read(1200001)
        require(hashlib.sha256(data[name]).hexdigest() == digest, "wrong fixture: "+name)
    root = ET.fromstring(gzip.decompress(data["Layout_Test_Copy.prproj"]))
    inv = runpy.run_path(str(Path(__file__).with_name("inventory-premiere-corpus.py")))
    require(inv["track_fader_mutes"](root) == [{
        "sequence_uid": "06a6a407-a666-40bd-b196-ebd09a74fc7f", "track_index": 0,
        "track_uid": "13b45e0e-fac6-42dc-b06c-608fb2e12bea", "fader_id": "255",
        "parameter_id": "316", "placements": 1}], "baseline A1 fader not located")
    by_id = {o.get("ObjectID"): o for o in root if o.get("ObjectID")}
    item_path = "ClipTrack/ClipItems/TrackItems/TrackItem"
    for index, item, start, end, mute in [(0,"199","0","762810048000",None),
                                          (1,"202","762810048000","1525620096000","true")]:
        tracks = [t for t in root.findall("AudioClipTrack")
                  if t.findtext("ClipTrack/Track/Index") == str(index)
                  and [p.get("ObjectRef") for p in t.findall(item_path)] == [item]]
        require(len(tracks) == 1, "baseline placement mismatch")
        clip = by_id[item].find("ClipTrackItem")
        require((clip.findtext("TrackItem/Start", "0"),clip.findtext("TrackItem/End"),
                 clip.findtext("IsMuted")) == (start,end,mute), "baseline timing/mute mismatch")
    require(not any(pcm(data["active-sequence-baseline.wav"])), "baseline not silent")
    hard, center = [pcm(data[n]) for n in ("positive-signal.wav","positive-centered.wav")]
    split = len(hard)//2  # interleaved elements; cut is exactly 144144 stereo frames
    deltas = [sum(a != b for a,b in zip(hard[c:split:2],center[c:split:2])) for c in (0,1)]
    require(deltas == [143760,0] and not any(hard[:split:2]) and hard[split:]==center[split:],
            "wrong positive channel or time window")
    require(json.loads(data["extended-validation-summary.json"])["fixtureSHA256"].lower() !=
            FILES["Positive_Signal_Test.prproj"], "fixture identity mismatch no longer applies")
    return {"baseline_zero_sample_values":576576,"first_segment_different_samples_lr":deltas,
            "second_segment_different_samples_lr":[0,0],"positive_save_matches_report":False,
            "native_render_executed_here":False}

if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("usage: check-premiere-published-routing.py PANEL_LAYOUT_FIXTURE_DIRECTORY")
    print(json.dumps(analyze(Path(sys.argv[1])), indent=2))
