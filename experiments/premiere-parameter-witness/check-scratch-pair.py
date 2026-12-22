#!/usr/bin/env python3
"""Read-only, POSIX regular-file guard for the manual Opacity exercise. Not a filesystem lock."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys

LIMIT = 512 << 20


def require(ok, message):
    if not ok:
        raise ValueError(message)


def ident(info):
    return (info.st_dev, info.st_ino, info.st_mode, info.st_nlink, info.st_size,
            info.st_mtime_ns, info.st_ctime_ns)


def read_regular(filename):
    path = Path(filename)
    require(path.is_absolute() and path == path.resolve(strict=True) and path.suffix.lower() == ".prproj",
            "use a canonical absolute project path without aliases")
    require(hasattr(os, "O_NOFOLLOW") and hasattr(os, "O_NONBLOCK"), "POSIX no-follow access required")
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        before = os.fstat(stream.fileno())
        require(stat.S_ISREG(before.st_mode) and before.st_ino > 0 and before.st_nlink == 1,
                "expected a single-link regular project file")
        require(0 < before.st_size <= LIMIT, "file exceeds guard size range")
        original = ident(before)
        h = hashlib.sha256()
        n = 0
        while n < before.st_size:
            data = stream.read(min(1 << 20, before.st_size - n))
            require(data, "project changed during read")
            h.update(data)
            n += len(data)
        require(not stream.read(1) and original == ident(os.fstat(stream.fileno())),
                "project changed during read")
    return (path, original, h.hexdigest())


def check(source, scratch, baseline):
    a, b = read_regular(source), read_regular(scratch)
    require(not a[0].name.lower().startswith("vgit-scratch-") and
            re.fullmatch(r"vgit-scratch-.+\.prproj", b[0].name, flags=re.I),
            "source and disposable VGit-scratch filename required")
    require(a[1][:2] != b[1][:2], "source and scratch are the same file")
    for path, stamp, _ in (a,b):
        require(path == path.resolve(strict=True) and ident(path.lstat()) == stamp,
                "path changed while comparing files")
    if baseline is None:
        require(a[2] == b[2], "scratch is not a byte-identical copy")
    else:
        require(re.fullmatch("[0-9a-f]{64}",baseline) and a[2] == baseline, "original bytes do not match baseline")
        require(b[2] != baseline, "scratch saved bytes have not changed")
    return {"scope":"files-at-observation-only", "phase":"after" if baseline else "before",
            "sourceSHA256":a[2],"scratchSHA256":b[2],"nativeEditVerified":False}


if __name__ == "__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("source")
    p.add_argument("scratch")
    p.add_argument("--baseline-sha256", help="after exercise: source hash printed by before check")
    args=p.parse_args()
    try:
        print(json.dumps(check(args.source,args.scratch,args.baseline_sha256)))
    except (OSError, ValueError, RuntimeError) as err:
        print(str(err),file=sys.stderr)
        sys.exit(1)
