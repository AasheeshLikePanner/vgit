#!/usr/bin/env python3
"""Build local VGit CLI development-preview ZIPs from a clean Git checkout."""

import argparse
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import subprocess
import sys
import tempfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo


ROOT = Path(__file__).resolve().parents[1]
TARGETS = ("darwin/arm64", "darwin/amd64", "windows/amd64", "linux/amd64")
LICENSE_FILES = ("LICENSE", "LICENSE.txt", "NOTICE", "NOTICE.txt", "PATENTS")
BUILD = ("go", "build", "-mod=readonly", "-buildvcs=true", "-trimpath")
SETTINGS = {
    "GOENV": "off", "GOWORK": "off", "GOFLAGS": "", "GOEXPERIMENT": "",
    "GOTOOLCHAIN": "local", "CGO_ENABLED": "0", "GOAMD64": "v1", "GOARM64": "v8.0",
}


def run(*command, env=None):
    return subprocess.check_output(command, cwd=ROOT, env=env, text=True).strip()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def license_files(source, prefix):
    notices = {}
    for name in LICENSE_FILES:
        path = source / name
        if path.is_file():
            notices[f"{prefix}/{name}"] = path.read_bytes()
    if not any(name.rsplit("/", 1)[-1].startswith("LICENSE") for name in notices):
        raise ValueError(f"No license found for {prefix}")
    return notices


def go_licenses(env):
    goroot = Path(run("go", "env", "GOROOT", env=env))
    notices = license_files(goroot, "licenses/go")
    # The standard library can link vendored packages not listed in build info.
    vendor = goroot / "src" / "vendor"
    for source in sorted(vendor.rglob("LICENSE")):
        prefix = f"licenses/go/vendor/{source.parent.relative_to(vendor).as_posix()}"
        notices.update(license_files(source.parent, prefix))
    return notices


def module_licenses(info, env, cache):
    notices = {}
    for dep in info.get("Deps", []):
        name, version = dep["Path"], dep["Version"]
        module_path = PurePosixPath(name)
        if dep.get("Replace") or module_path.is_absolute() or ".." in module_path.parts or "\\" in name:
            raise ValueError(f"Replacement or unsupported dependency path: {name}")
        key = (name, version)
        if key not in cache:
            module = json.loads(run("go", "list", "-mod=readonly", "-m", "-json", name, env=env))
            if module.get("Replace") or module.get("Version") != version or not module.get("Dir"):
                raise ValueError(f"Cannot match license to linked module {name}@{version}")
            cache[key] = license_files(Path(module["Dir"]), f"licenses/modules/{name}@{version}")
        notices.update(cache[key])
    return notices


def package(target, commit, stage, hostenv, shared, cache):
    goos, goarch = target.split("/")
    targetenv = {**hostenv, "GOOS": goos, "GOARCH": goarch}
    binary = "vgit.exe" if goos == "windows" else "vgit"
    executable = stage / binary
    subprocess.run([*BUILD, "-o", str(executable), "./cmd/vgit"], cwd=ROOT, env=targetenv, check=True)
    info = json.loads(run("go", "version", "-m", "-json", str(executable), env=hostenv))
    build_settings = {setting["Key"]: setting["Value"] for setting in info.get("Settings", [])}
    expected = {"GOOS": goos, "GOARCH": goarch, "CGO_ENABLED": "0",
                "-trimpath": "true", "vcs.revision": commit, "vcs.modified": "false"}
    if (info.get("Path") != "github.com/AasheeshLikePanner/vgit/cmd/vgit"
            or any(build_settings.get(k) != v for k, v in expected.items())):
        raise ValueError(f"Unexpected executable build metadata for {target}")
    payload = executable.read_bytes()
    record = {
        "source_commit": commit, "target": target, "go_build_info": info,
        "binary": binary, "binary_bytes": len(payload), "binary_sha256": digest(payload),
        "validation": "cross-build and metadata checked; no target runtime asserted",
    }
    files = {
        **shared, **module_licenses(info, targetenv, cache), binary: payload,
        "BUILDINFO.json": (json.dumps(record, indent=2, sort_keys=True) + "\n").encode(),
    }
    stem = f"vgit-{goos}-{goarch}"
    output = stage / f"{stem}.zip"
    with ZipFile(output, "w", compression=ZIP_DEFLATED) as archive:
        for name, data in sorted(files.items()):
            entry = ZipInfo(f"{stem}/{name}", (1980, 1, 1, 0, 0, 0))
            entry.create_system = 3
            entry.external_attr = (0o100755 if name == binary else 0o100644) << 16
            archive.writestr(entry, data, compress_type=ZIP_DEFLATED, compresslevel=9)
    print(f"{target} {info['GoVersion']} CGO_ENABLED=0 {record['binary_sha256']} {len(payload)} bytes", flush=True)
    return output


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new output directory outside the checkout")
    parser.add_argument("--target", action="append", choices=TARGETS, help="select one or more; default: all")
    args = parser.parse_args()
    output = args.output.resolve()
    try:
        if output.is_relative_to(ROOT) or output.exists() or not output.parent.is_dir():
            raise ValueError("Use a new output directory outside the checkout whose parent already exists")
        if run("git", "status", "--porcelain", "--untracked-files=all"):
            raise ValueError("Build from a clean checkout so the embedded source commit is accurate")
        commit = run("git", "rev-parse", "HEAD")
        hostenv = {**os.environ, **SETTINGS}
        for key in ("GOOS", "GOARCH"):
            hostenv.pop(key, None)
        shared = {
            "LICENSE": (ROOT / "LICENSE").read_bytes(),
            "README.md": (ROOT / "docs" / "premiere-cli-preview.md").read_bytes(),
            "premiere-sequence-review.md": (ROOT / "docs" / "premiere-sequence-review.md").read_bytes(),
            "premiere-static-overlay.md": (ROOT / "docs" / "premiere-static-overlay.md").read_bytes(),
            "premiere-project-snapshot.md": (ROOT / "docs" / "premiere-project-snapshot.md").read_bytes(),
            "premiere-native-mono-level-experiment.md": (ROOT / "docs" / "premiere-native-mono-level-experiment.md").read_bytes(),
            "premiere-track-balance-experiment.md": (ROOT / "docs" / "premiere-track-balance-experiment.md").read_bytes(),
            "scripts/premiere-xml-demo.py": (ROOT / "scripts" / "premiere-xml-demo.py").read_bytes(),
            "scripts/compare-premiere-review.py": (ROOT / "scripts" / "compare-premiere-review.py").read_bytes(),
            **go_licenses(hostenv),
        }
        # Do not create the deliverable directory until all builds succeed.
        with tempfile.TemporaryDirectory(dir=output.parent, prefix=".vgit-cli-build-") as tmp:
            stage = Path(tmp)
            cache = {}
            targets = set(args.target or TARGETS)
            packages = [package(target, commit, stage, hostenv, shared, cache)
                        for target in TARGETS if target in targets]
            sums = "".join(f"{digest(path.read_bytes())}  {path.name}\n" for path in packages)
            output.mkdir(exist_ok=False)
            for path in packages:
                path.replace(output / path.name)
            (output / "SHA256SUMS.txt").write_text(sums, encoding="utf-8", newline="\n")
        print(sums, end="")
        print("Local development preview only; macOS, Windows, Premiere and AME runtime not verified by this tool.")
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"VGit CLI packaging failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
