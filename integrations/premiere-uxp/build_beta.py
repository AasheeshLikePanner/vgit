#!/usr/bin/env python3
"""Verify the Premiere UXP sources and optionally produce a development ZIP."""

import argparse
import hashlib
import io
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path
from zipfile import ZIP_STORED, ZipFile, ZipInfo


PLUGIN = Path(__file__).resolve().parent
ROOT = PLUGIN.parent.parent
ARCHIVE_ROOT = "vgit-premiere-uxp"
RUNTIME = ("effects.js", "index.html", "manifest.json", "offline-media-preflight.js", "panel.css", "panel.js", "preset.js", "render-direct.js", "render.js", "workflow.js")
DOCS = ("README.md", "SMOKE.md")
TESTS = ("effects.test.js", "offline-media-preflight.test.js", "render.test.js", "workflow.test.js")


def source(path):
    if not path.is_file() or path.is_symlink():
        raise ValueError(f"Missing or symlinked packaging input: {path.name}")
    data = path.read_bytes()
    if not data:
        raise ValueError(f"Empty packaging input: {path.name}")
    return data


def verify(files, test_files, fixture):
    manifest = json.loads(files["manifest.json"])
    host = manifest.get("host", {})
    if (manifest.get("manifestVersion") != 5
            or manifest.get("id") != "com.vgit.premiere-interchange"
            or not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", manifest.get("version", ""))
            or manifest.get("main") != "index.html"
            or host.get("app") != "premierepro"
            or host.get("minVersion") != "26.2.0"
            or manifest.get("requiredPermissions") != {"localFileSystem": "request"}):
        raise ValueError("Unexpected manifest identity, Premiere version, entry file or permissions")
    entrypoints = manifest.get("entrypoints", [])
    if len(entrypoints) != 1 or entrypoints[0].get("type") != "panel" or entrypoints[0].get("id") != "vgitInterchange":
        raise ValueError("Expected the single VGit Interchange panel")
    html = files["index.html"].decode("utf-8")
    refs = re.findall(r'<(?:script|link)\b[^>]*\b(?:src|href)="([^"]+)"', html)
    if sorted(refs) != ["panel.css", "panel.js"]:
        raise ValueError("Expected index.html to load only the packaged stylesheet and entrypoint")

    env = os.environ.copy()
    env.pop("VGIT_PREMIERE_XML_FIXTURE", None)
    if fixture is not None:
        fixture = fixture.resolve(strict=True)
        if not fixture.is_file():
            raise ValueError("--fixture must be an approved Premiere XML file")
        env["VGIT_PREMIERE_XML_FIXTURE"] = str(fixture)
    with tempfile.TemporaryDirectory(prefix="vgit-premiere-build-") as temp:
        stage = Path(temp)
        for name, data in {**files, **test_files}.items():
            target = stage / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
        for name in RUNTIME:
            if name.endswith(".js"):
                subprocess.run(["node", "--check", name], cwd=stage, check=True)
        subprocess.run(["node", "--test", *test_files], cwd=stage, env=env, check=True)
    print("Manifest, packaged JavaScript syntax and the Linux host-mock contracts passed.")
    print("External XML fixture preflight: " + ("passed." if fixture else "not supplied."))


def create_archive(files, output):
    # Fixed order, uncompressed members, fixed timestamps and modes make the
    # bytes independent of source mtimes, timezone, ZIP utility and umask.
    stream = io.BytesIO()
    with ZipFile(stream, "w", compression=ZIP_STORED) as archive:
        for name in sorted(files):
            item = ZipInfo(f"{ARCHIVE_ROOT}/{name}", (1980, 1, 1, 0, 0, 0))
            item.create_system = 3
            item.external_attr = 0o100644 << 16
            archive.writestr(item, files[name])
    data = stream.getvalue()
    # Do not leave a corrupt final ZIP if writing fails, or replace a
    # concurrent successful package. Publish only a fully closed sibling.
    with tempfile.TemporaryDirectory(prefix=".vgit-panel-", dir=output.parent) as directory:
        staging = Path(directory) / "complete.zip"
        with staging.open("xb") as handle:
            if handle.write(data) != len(data):
                raise OSError("Incomplete Premiere ZIP write")
            handle.flush()
            os.fsync(handle.fileno())
        os.link(staging, output)
    print(f"{hashlib.sha256(data).hexdigest()}  {output.name}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, help="new development .zip path (omit for check only)")
    parser.add_argument("--fixture", type=Path, help="path to an approved external Premiere XML fixture; never packaged")
    args = parser.parse_args()
    try:
        if args.output is not None and args.output.suffix.lower() != ".zip":
            raise ValueError("--output must be a .zip; this tool does not build .ccx installers")
        files = {name: source(PLUGIN / name) for name in (*RUNTIME, *DOCS)}
        files["LICENSE"] = source(ROOT / "LICENSE")
        test_files = {f"test/{name}": source(PLUGIN / "test" / name) for name in TESTS}
        verify(files, test_files, args.fixture)
        if args.output is not None:
            create_archive(files, args.output)
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"Premiere package failed: {error}", file=sys.stderr)
        return 1
    print("Native Premiere/Adobe Media Encoder was not verified by this check.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
