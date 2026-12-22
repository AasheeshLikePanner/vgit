#!/usr/bin/env python3
"""Read-only staged-input snapshot. Print JSON to stdout; never search a project or relink media."""
import argparse
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path, PurePosixPath, PureWindowsPath
import re
import stat
import sys
import unicodedata

SCHEMA = "vgit.premiere.explicit-media-lock.v1"
MAX_FILES = 4096
MAX_MANIFEST = 12 << 20


def require(ok, msg):
    if not ok:
        raise ValueError(msg)


def names(raw):
    require(0 < len(raw) <= MAX_FILES, "supply 1–4096 explicit files")
    seen = set()
    for name in raw:
        parts = name.split("/")
        require(name and len(name) <= 1024 and not PurePosixPath(name).is_absolute() and not PureWindowsPath(name).drive
                and "\\" not in name and ":" not in name and all(p not in ("", ".", "..") for p in parts)
                and not any(ord(c) < 32 or ord(c) == 127 for c in name), "use clean relative file paths")
        normalized = unicodedata.normalize("NFC", name).casefold()
        require(normalized not in seen, "duplicate or cross-platform ambiguous file name")
        seen.add(normalized)
    return sorted(raw)


def stamp(s):
    return s.st_dev, s.st_ino, s.st_size, s.st_mtime_ns, s.st_ctime_ns


@contextmanager
def member(rootfd, name):
    # Resolve each path component relative to an already-open directory, never following links.
    # Fail closed, rather than a check-then-open fallback, on unsupported platforms.
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    fd = os.dup(rootfd)
    try:
        parts = name.split("/")
        for i, part in enumerate(parts):
            nxt = os.open(part, flags | (os.O_DIRECTORY if i < len(parts)-1 else 0), dir_fd=fd)
            os.close(fd)
            fd = nxt
        require(stat.S_ISREG(os.fstat(fd).st_mode), "expected a regular file: "+name)
        yield fd
    finally:
        os.close(fd)


def snapshot(root, paths):
    ordered = names(paths)
    require(os.open in os.supports_dir_fd and all(hasattr(os, key) for key in ("O_NOFOLLOW","O_DIRECTORY","O_NONBLOCK")),
            "safe descriptor-relative input locks require a POSIX host")
    flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
    fd = os.open(root, flags)
    try:
        records, stamps, aliases = [], {}, set()
        root_id = stamp(os.fstat(fd))[:2]
        for name in ordered:
            with member(fd, name) as file:
                before = stamp(os.fstat(file))
                require(before[:2] not in aliases, "two staged paths refer to the same file")
                aliases.add(before[:2])
                h = hashlib.sha256()
                size = 0
                while True:
                    data = os.read(file, min(1 << 20, before[2] - size + 1))
                    if not data:
                        break
                    size += len(data)
                    require(size <= before[2], "staged input grew while hashing: "+name)
                    h.update(data)
                require(size == before[2] and stamp(os.fstat(file)) == before, "staged input changed while hashing: "+name)
                records.append(dict(path=name, bytes=size, sha256=h.hexdigest()))
                stamps[name] = before
        # Confirm all file path bindings again, including ones read early in the batch.
        for name in ordered:
            with member(fd,name) as file:
                require(stamp(os.fstat(file)) == stamps[name], "staged input changed during capture: "+name)
        fresh = os.open(root,flags)
        try:
            require(stamp(os.fstat(fresh))[:2] == root_id, "staging root changed during capture")
        finally:
            os.close(fresh)
        return {"schema":SCHEMA, "files":records}
    finally:
        os.close(fd)


def no_dupes(pairs):
    obj = {}
    for k,v in pairs:
        require(k not in obj,"duplicate JSON field")
        obj[k] = v
    return obj


def read_locked(path, selected):
    flags = os.O_RDONLY | getattr(os, "O_NONBLOCK", 0) | getattr(os, "O_NOFOLLOW", 0)
    with os.fdopen(os.open(path,flags), "rb") as f:
        before = os.fstat(f.fileno())
        require(stat.S_ISREG(before.st_mode), "lock manifest must be a regular file")
        blob = f.read(MAX_MANIFEST+1)
        require(stamp(os.fstat(f.fileno()))==stamp(before), "lock manifest changed during read")
    require(len(blob) <= MAX_MANIFEST, "lock exceeds size limit")
    data = json.loads(blob,object_pairs_hook=no_dupes)
    require(isinstance(data,dict) and set(data)=={"schema","files"} and data["schema"]==SCHEMA, "invalid lock schema")
    rows=data["files"]
    require(type(rows) is list and len(rows)==len(selected),"explicit selection differs from manifest")
    for row in rows:
        require(type(row) is dict and set(row)=={"path","bytes","sha256"} and type(row["path"]) is str
                and type(row["bytes"]) is int and row["bytes"]>=0 and type(row["sha256"]) is str
                and re.fullmatch(r"[0-9a-f]{64}",row["sha256"]), "invalid lock record")
    require([row["path"] for row in rows]==selected,"explicit selection differs from manifest")
    return data


def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("--root",required=True,type=Path)
    p.add_argument("--file",action="append",required=True,help="repeat for each exact staged input; slash-separated, relative to root")
    p.add_argument("--verify",type=Path,help="compare to trusted manifest; requires the same explicit file list")
    args=p.parse_args()
    try:
        selected=names(args.file)
        base=read_locked(args.verify,selected) if args.verify else None
        result=snapshot(args.root,selected)
        if base is not None:
            changed=[x["path"] for x,y in zip(base["files"],result["files"]) if x!=y]
            print(json.dumps({"equal":not changed,"count":len(selected),"changed":changed,"scope":"explicit_staged_bytes_only"}))
            return 1 if changed else 0
        print(json.dumps(result,indent=2))
        return 0
    except (OSError,TypeError,ValueError,RecursionError) as exc:
        print("No verified media lock: "+str(exc),file=sys.stderr)
        return 2


if __name__=="__main__":
    sys.exit(main())
