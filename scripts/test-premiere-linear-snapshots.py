#!/usr/bin/env python3
"""Opt-in exact-recovery test of six public graduated Premiere audio projects."""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import tempfile
import time
import xml.etree.ElementTree as ET

# Publisher-saved project digests from the pinned fixture-result.json. Not generated
# projects, and not a claim about Adobe renderer/effect fidelity.
PINS = {
    1: "ca30fff35d5f39bbddef7fdc03d846a3215bf7c5f00cefca65394f398c4f3584",
    16: "10dd193de03a2d4592306c0f5e00d3a7fd07bcbe4accdc8190d83f2b06224bd5",
    128: "e6530a20cca402e9c3d9478e78a92e29bf00bbc184aaef1e264ece1531768e8e",
    256: "2a55162c52808775af9d790dc17f92fd875d7589ab4009b69b2aca877f3a31e3",
    512: "5128092b22ab13515c0b7bd991850f99b2fdd30808254d14f808af7413a14528",
    1024: "544b63d0e826208df0bbe07f89181f97e4aa495f2110c72ce34d82f758266203",
}
SOURCE = "https://github.com/Chiritsumo-Tsumugi/Premiere-Audio-Routing-Integrity-Doctor/tree/0984c2ee023c816fb6f9d1ea4a096e03a71d1877/reports/lifecycle-qualification-20261029/run-20261031-0828-linear-fixture"
TICKS_PER_SECOND = 254016000000

def require(condition, message):
    if not condition:
        raise RuntimeError(message)

def sha(data):
    return hashlib.sha256(data).hexdigest()

def invoke(exe, wd, *args, success=True):
    before = time.perf_counter_ns()
    r = subprocess.run([str(exe), *map(str, args)], cwd=wd, capture_output=True, timeout=30)
    elapsed = (time.perf_counter_ns() - before) / 1e6
    require((r.returncode == 0) == success, f"{args[0]} returned {r.returncode}: {r.stderr.decode(errors='replace')[:500]}")
    return r, elapsed

def project(n, source):
    path = source / f"stage-{n:04}-30fps.prproj"
    data = path.read_bytes()
    require(sha(data) == PINS[n], f"Unexpected fixture digest for {path.name}")
    decoded = gzip.decompress(data)
    root = ET.fromstring(decoded)
    ids = {node.get("ObjectID"): node for node in root if node.get("ObjectID")}
    tracks = [t.findall("ClipTrack/ClipItems/TrackItems/TrackItem") for t in root.findall("AudioClipTrack")]
    require(sorted(map(len, tracks)) == [0, 0, n], "Expected one populated audio track of three")
    placed = [ids[t.get("ObjectRef")] for t in max(tracks, key=len)]
    ranges = [(int(e.findtext("ClipTrackItem/TrackItem/Start", "0")),
               int(e.findtext("ClipTrackItem/TrackItem/End"))) for e in placed]
    require(len(set(e.get("ObjectID") for e in placed)) == n, "Duplicate clip placement")
    require(ranges == [(i*TICKS_PER_SECOND, (i+1)*TICKS_PER_SECOND) for i in range(n)],
            "Noncontiguous audio placement")
    require(not root.findall("VideoClipTrackItem"), "Fixture must have no video placements")
    return path, data, decoded, root

def unchanged_binding(binding):
    s = binding.stat()
    return s.st_ino, s.st_mtime_ns, sha(binding.read_bytes())

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("vgit", type=Path, help="path to built VGit executable")
    p.add_argument("fixtures", type=Path, help="directory with six pinned .prproj files")
    p.add_argument("--runs", type=int, choices=range(1, 6), default=1)
    p.add_argument("--work", type=Path, help="existing private temp directory; cleaned on exit")
    args = p.parse_args()
    exe, source = args.vgit.resolve(strict=True), args.fixtures.resolve(strict=True)
    require(os.name == "posix", "This test uses POSIX read-only permission controls")
    require(os.geteuid() != 0, "Run as a non-root user for read-only permission controls")
    rows = []
    base_xml = Path(__file__).resolve().parents[1] / "xmeml/testdata/otio-fcp-adapter/premiere_enable_property.xml"
    with tempfile.TemporaryDirectory(prefix="vgit-linear-snapshots-", dir=args.work) as tmp:
        w = Path(tmp)
        seed = w / "seed"; seed.mkdir()
        shutil.copyfile(base_xml, seed / "base.xml")
        invoke(exe, seed, "init", "base.xml")
        invoke(exe, seed, "save", "-m", "neutral revision for opaque snapshot test")
        rev = json.loads(invoke(exe, seed, "log", "-json", "-n", "1")[0].stdout)[0]["hash"]
        for n in PINS:
            f, data, expanded, root = project(n, source)
            timings = []
            for i in range(args.runs):
                wd = w / f"r{n}-{i}"
                shutil.copytree(seed, wd)
                command = ("premiere", "snapshot-project", rev, "-project", f)
                saved, m0 = invoke(exe, wd, *command)
                receipt = json.loads(saved.stdout)
                require(receipt["scope"] == "opaque_local_snapshot_not_an_editable_merge" and receipt["project"]["sha256"] == PINS[n], "Wrong snapshot scope or digest")
                binding_dir = wd / ".vgit/native-premiere"
                binding = binding_dir / (rev + ".snapshot")
                before = unchanged_binding(binding)
                binding.chmod(0o400); binding_dir.chmod(0o500)
                try:
                    retry, m1 = invoke(exe, wd, *command)
                    require(json.loads(retry.stdout) == receipt, "Idempotent receipt changed")
                    require(unchanged_binding(binding) == before, "Read-only capture changed binding")
                    require(list(binding_dir.iterdir()) == [binding], "Capture left staging sidecar")
                finally:
                    binding_dir.chmod(0o700); binding.chmod(0o600)
                _, m2 = invoke(exe, wd, "premiere", "restore-project", rev, "-out", "restored.prproj")
                _, m3 = invoke(exe, wd, "premiere", "verify-project", rev, "-project", "restored.prproj")
                restored = wd / "restored.prproj"
                require(restored.read_bytes() == data, "Restored project differs")
                if i == 0:
                    restored.write_bytes(data[:-1] + bytes([data[-1] ^ 1]))
                    invoke(exe, wd, "premiere", "verify-project", rev, "-project", restored, success=False)
                require(f.read_bytes() == data, "Original source changed")
                require(unchanged_binding(binding) == before, "Binding changed after restore")
                require(not list(wd.rglob(".capture-*")) and not list(wd.rglob(".vgit-project-*")),
                        "Temporary stage leaked")
                timings.append([m0, m1, m2, m3])
            rows.append({"audioPlacements": n, "videoPlacements": 0, "projectBytes": len(data),
                         "expandedXmlBytes": len(expanded), "xmlElements": sum(1 for _ in root.iter()),
                         "sha256": PINS[n], "byteExactPasses": args.runs,
                         "readOnlyDuplicatePasses": args.runs, "corruptionRejected": True,
                         "duplicateCaptureMsMedian": round(statistics.median(t[1] for t in timings),2),
                         "fourProcessTotalMsMedian": round(statistics.median(sum(t) for t in timings),2)})
    print(json.dumps({"source": SOURCE, "scope": "opaque recovery and read-only idempotent retry; not native rendering or editing", "rows": rows}, indent=2))

if __name__ == "__main__":
    main()
