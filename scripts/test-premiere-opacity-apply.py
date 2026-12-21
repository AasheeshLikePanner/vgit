#!/usr/bin/env python3
"""Offline genuine-fixture test; pass the pinned py-premiere blend-mode file."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile

MERGE = Path(__file__).with_name("premiere-opacity-merge-plan.py")
PINNED = "97f4c0c6ebbdb9c5416c466bda0c4be9531383231d013332cac55b2255c4e69a"
PINNED_ANIMATED = "2f344e42fbdddf0ebc495488c84de02c926926ba968b583a1c5af2f0d15d755f"


def cli(source, left, right, out):
    return subprocess.run([sys.executable, MERGE, source, left, right, "--out", out],
                          text=True, capture_output=True, timeout=10)


def write_intent(path, digest, *edits):
    path.write_text(json.dumps({"base_sha256": digest, "edits": [
        dict(clip_id=clip, effect_id=effect, old="100", new=new) for clip, effect, new in edits
    ]}))
    return path


def run(fixture):
    data = fixture.read_bytes()
    assert hashlib.sha256(data).hexdigest() == PINNED, "Unexpected fixture"
    with tempfile.TemporaryDirectory(prefix="vgit-opacity-acceptance-") as work:
        d = Path(work)
        source = d / "source.prproj"
        source.write_bytes(data)
        def intent(name, *edits):
            return write_intent(d / (name + ".json"), PINNED, *edits)

        left = intent("left", ("69","170","40"))
        right = intent("right", ("70","172","0"))
        conflict = intent("conflict", ("69","170","70"), ("70","172","0"))
        target, swapped, refused = (d/f"{n}.prproj" for n in ("out","swapped","refused"))
        def merge(a,b,out):
            return cli(source, a, b, out)

        for a,b,out in [(left,right,target),(right,left,swapped)]:
            result = merge(a,b,out)
            assert result.returncode == 0, result.stderr
            assert json.loads(result.stdout)["output_sha256"] == hashlib.sha256(out.read_bytes()).hexdigest()
        assert target.read_bytes() == swapped.read_bytes()
        failure = merge(left,conflict,refused)
        assert failure.returncode == 2 and not refused.exists()
        decision = json.loads(failure.stdout)
        assert decision["conflicts"] == [dict(clip_id="69", effect_id="170",
                                              old="100", left="40", right="70")]
        assert decision["edits"] == [dict(clip_id="70", effect_id="172", old="100", new="0")]
        assert "output_sha256" not in decision
        assert merge(left,right,target).returncode == 1 and target.read_bytes() == swapped.read_bytes()

        # The two fixture clips each have a legitimate 100% opacity effect. A
        # copied intent from the adjacent occurrence must not target its effect.
        mismatched = intent("wrong-clip-effect-pair", ("70", "170", "30"))
        failure = merge(left, mismatched, refused)
        assert failure.returncode == 1 and not refused.exists()
        assert "selected timeline clip does not uniquely own this effect" in failure.stderr

        # Save between planning and apply: leave every decompressed XML byte
        # (including both original opacity values) unchanged but rewrite gzip.
        # A plan is pinned to the exact reviewed file, not an equivalent parse.
        api = runpy.run_path(str(MERGE))
        ready = api["plan"](source, json.loads(left.read_text()), json.loads(right.read_text()))
        rewritten = gzip.compress(gzip.decompress(data), mtime=1)
        assert rewritten != data
        source.write_bytes(rewritten)
        try:
            api["apply"](source, refused, ready)
        except ValueError as error:
            assert str(error) == "Saved base changed after planning"
        else:
            raise AssertionError("A stale plan published a project")
        assert not refused.exists() and source.read_bytes() == rewritten
        source.write_bytes(data)
        raw = gzip.decompress(data)
        expected = raw
        for oid,val in [("230","40"),("233","0")]:
            a = expected.index(f'<VideoComponentParam ObjectID="{oid}"'.encode())
            b = expected.index(b'</VideoComponentParam>',a)
            before = b'<StartKeyframe>-91445760000000000,100.,0,0,0,0,0,0</StartKeyframe>'
            after = before.replace(b',100.,',f',{val},'.encode())
            assert expected[a:b].count(before) == 1
            expected = expected[:a]+expected[a:b].replace(before,after)+expected[b:]
        assert gzip.decompress(target.read_bytes()) == expected
        assert source.read_bytes() == data
        print("PASS: only two opacity scalars change; reversed inputs match; conflict, "
              "stale base, mismatched clip and existing target are refused.")


def reject_animated_fixture(fixture):
    data = fixture.read_bytes()
    assert hashlib.sha256(data).hexdigest() == PINNED_ANIMATED, "Unexpected animation fixture"
    with tempfile.TemporaryDirectory(prefix="vgit-opacity-animated-") as work:
        d = Path(work)
        source, out = d / "source.prproj", d / "refused.prproj"
        source.write_bytes(data)
        left = write_intent(d / "left.json", PINNED_ANIMATED, ("98", "150", "40"))
        right = write_intent(d / "right.json", PINNED_ANIMATED)
        failed = cli(source, left, right, out)
        assert failed.returncode == 1, failed.stdout + failed.stderr
        assert "Animated, cached, or unrecognized opacity parameter layout" in failed.stderr
        assert not out.exists() and source.read_bytes() == data
        print("PASS: genuine keyframed Opacity (with a 100% start value) was refused without writing.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("fixture", type=Path)
    parser.add_argument("--animated-fixture", type=Path)
    args = parser.parse_args()
    run(args.fixture)
    if args.animated_fixture:
        reject_animated_fixture(args.animated_fixture)
