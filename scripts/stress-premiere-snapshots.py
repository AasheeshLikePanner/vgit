#!/usr/bin/env python3
"""Run bounded multi-process CLI races on pinned .prproj inputs. Never open an Adobe host."""
import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
import json
from pathlib import Path
import shutil
import subprocess
from tempfile import TemporaryDirectory
from threading import Barrier

ROOT = Path(__file__).resolve().parents[1]


def sha(path):
    return sha256(path.read_bytes()).hexdigest()


def together(functions):
    # Synchronize subprocess launches, not CLI internals. No assumption about winner.
    barrier = Barrier(len(functions))
    def launch(fn):
        barrier.wait(timeout=10)
        return fn()
    with ThreadPoolExecutor(max_workers=len(functions)) as pool:
        return list(pool.map(launch, functions))


def require(value, description):
    if not value:
        raise RuntimeError(description)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--vgit", type=Path, required=True)
    parser.add_argument("--fixtures", type=Path, required=True)
    parser.add_argument("--creator", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    binary = args.vgit.resolve(strict=True)
    lock = json.loads((ROOT / "scripts/fixtures/premiere-corpus-lock.json").read_text())
    rows = []
    for group in ("fixtures", "creator"):
        for name, record in lock[group]["files"].items():
            source = (getattr(args, group) / name).resolve(strict=True)
            require(source.stat().st_size == record["size"] and sha(source) == record["sha256"], "fixture lock mismatch: " + name)
            rows.append((group, name, source, record["sha256"]))
    require(len(set(r[3] for r in rows)) == len(rows), "distinct immutable fixture bytes required")
    counts = Counter()
    verified = []
    collision_winners = []
    def run(wd, *argv):
        return subprocess.run([binary, *argv], cwd=wd, capture_output=True, timeout=45)
    def ok(cp):
        require(cp.returncode == 0, "unexpected CLI failure: " + cp.stderr.decode(errors="replace"))
        return cp.stdout
    with TemporaryDirectory(prefix="vgit-snapshot-races-") as wd:
        root = Path(wd)
        seed = root / "seed"
        seed.mkdir()
        shutil.copyfile(ROOT / "xmeml/testdata/otio-fcp-adapter/premiere_enable_property.xml", seed / "base.xml")
        ok(run(seed, "init", "base.xml"))
        ok(run(seed, "save", "-m", "immutable seed revision for opaque capture races"))
        rev = json.loads(ok(run(seed, "log", "-json", "-n", "1")))[0]["hash"]
        def call(repo, verb, path):
            return run(repo, "premiere", verb + "-project", rev, "-out" if verb == "restore" else "-project", path)
        def check(cp, digest):
            j = json.loads(ok(cp))
            require(j["commit"] == rev and j["project"]["sha256"] == digest and
                    j["scope"] == "opaque_local_snapshot_not_an_editable_merge", "wrong receipt")
        def clean(repo):
            require(not list(repo.rglob(".capture-*")) and not list(repo.rglob(".vgit-project-*")), "leftover staging files")
        def isolated(pair):
            n, (g, name, src, digest) = pair
            repo = root / ("single-%03d" % n)
            shutil.copytree(seed, repo)
            dest = repo / "result.prproj"
            check(call(repo, "snapshot", src), digest)
            check(call(repo, "restore", dest), digest)
            check(call(repo, "verify", dest), digest)
            require(sha(dest) == digest, "restored bytes differ: " + name)
            clean(repo)
            return {"group":g, "file":name, "sha256":digest}
        with ThreadPoolExecutor(max_workers=4) as pool:
            verified.extend(pool.map(isolated, enumerate(rows)))
        counts["independent_byte_exact_capture_restore_verify"] += len(verified)
        for i in range(0, len(rows), 4):
            part = rows[i:i+4]
            repo = root / ("shared-%03d" % i)
            shutil.copytree(seed, repo)
            race = together([lambda p=r[2]: call(repo, "snapshot", p) for r in part])
            winners = [k for k, cp in enumerate(race) if cp.returncode == 0]
            require(len(winners) == 1, "one and only one distinct snapshot must publish")
            k = winners[0]
            digest, src = part[k][3], part[k][2]
            check(race[k], digest)
            counts["first_distinct_capture_published"] += 1
            for j, cp in enumerate(race):
                if j != k:
                    require(cp.returncode != 0 and b"already has a different" in cp.stderr, "unexpected conflict error")
                    counts["different_capture_refused"] += 1
            # Readers, a same-byte retry and one other writer now share this revision.
            dest = repo / "result.prproj"
            calls = [lambda:call(repo, "snapshot", src), lambda:call(repo, "verify", src), lambda:call(repo, "restore", dest)]
            if len(part) > 1:
                other = part[(k+1)%len(part)][2]
                calls.append(lambda:call(repo, "snapshot", other))
            mix = together(calls)
            for cp in mix[:3]:
                check(cp, digest)
            counts["same_byte_retry_during_reads"] += 1
            counts["verify_during_other_operations"] += 1
            counts["restore_during_other_operations"] += 1
            if len(mix) == 4:
                require(mix[-1].returncode != 0 and b"already has a different" in mix[-1].stderr, "binding changed")
                counts["different_retry_during_reads_refused"] += 1
            require(sha(dest) == digest, "mixed reader got incorrect bytes")
            check(call(repo,"verify",dest),digest)
            # Each process reads a DIFFERENT valid local binding, but all ask for the same new output.
            out = repo / "collision.prproj"
            pubs = together([lambda j=j: call(root / ("single-%03d" % (i+j)), "restore", out) for j in range(len(part))])
            won = [j for j, cp in enumerate(pubs) if cp.returncode == 0]
            require(len(won) == 1 and sha(out) == part[won[0]][3], "restore collision returned wrong bytes or winner count")
            check(pubs[won[0]], part[won[0]][3])
            counts["same_destination_restore_published"] += 1
            for j, cp in enumerate(pubs):
                if j != won[0]:
                    require(cp.returncode != 0 and (b"must not exist" in cp.stderr or b"file exists" in cp.stderr), "unexpected restore collision failure")
                    counts["same_destination_overwrite_refused"] += 1
            clean(repo)
            collision_winners.append({"batch":i//4,"snapshot":part[k][3],"common_output":part[won[0]][3]})
    with args.out.open("x") as f:
        json.dump({"scope":"normal process completion on local filesystem; no power-loss, distributed filesystem or native Adobe proof",
                   "binary_sha256":sha(binary), "max_parallel_subprocesses":4, "counts":dict(counts),
                   "byte_exact":verified,"collision_winners":collision_winners}, f, indent=2, ensure_ascii=False)
        f.write("\n")
    print(json.dumps(dict(counts),sort_keys=True))


if __name__ == "__main__":
    main()
