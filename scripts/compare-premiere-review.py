#!/usr/bin/env python3
"""Check decoded equality for two same-preset review renders. Not a native receipt."""
import argparse
from itertools import zip_longest
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

VIDEO = "width height pix_fmt sample_aspect_ratio field_order color_range color_space color_transfer color_primaries chroma_location"
AUDIO = "sample_rate channels channel_layout"
TIMING = "time_base start_pts duration_ts"


def local_demux(path):
    # Force only single-file formats. In particular, never auto-probe an
    # image, playlist, or untrusted sequence of paths as a review render.
    ext = path.suffix.lower()
    if ext in (".mp4", ".mov", ".m4v"):
        args = ["-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0"]
    elif ext == ".mkv":
        args = ["-f", "matroska"]
    else:
        raise ValueError("review input must be a local MP4, MOV, M4V, or MKV")
    return ["-protocol_whitelist", "file", *args]


def metadata(path, timeout=60):
    cmd = ["ffprobe", "-v", "error", *local_demux(path), "-show_streams", "-of", "json", str(path)]
    info = json.loads(subprocess.run(cmd, capture_output=True, check=True, timeout=timeout).stdout)
    streams = info["streams"]
    vid = [s for s in streams if s["codec_type"] == "video" and not s.get("disposition", {}).get("attached_pic")]
    aud = [s for s in streams if s["codec_type"] == "audio"]
    if len(vid) != 1 or len(aud) > 1 or len(streams) != len(vid) + len(aud):
        raise ValueError("expected one picture stream and at most one audio stream")
    if any(s.get("side_data_list") for s in vid + aud):
        raise ValueError("display transform or other stream side data requires separate review")
    # Raw decoded frame hashes omit display instructions carried in per-frame
    # SEI. In PQ/HLG, identical samples may be presented differently. A header
    # match cannot make an HDR pair safe for this SDR-oriented preview screen.
    if vid[0].get("color_transfer") in {"smpte2084", "arib-std-b67"}:
        raise ValueError("HDR PQ/HLG requires a separate presentation comparison")
    return [{k: s.get(k) for k in ("codec_type " + TIMING + " " + fields).split()}
            for s, fields in [(vid[0], VIDEO)] + ([(aud[0], AUDIO)] if aud else [])]


def hash_packets(path, decoded, kind, timeout, video_limit=None):
    command = ["ffmpeg", "-nostdin", "-v", "error", "-xerror", "-threads", "2",
               "-noautorotate", "-copyts", *local_demux(path), "-i", str(path), "-map", f"0:{kind}:0"]
    if kind == "v":
        command += ["-c:v", "rawvideo", "-pix_fmt", decoded[0]["pix_fmt"], "-threads:v", "1",
                    "-fps_mode", "passthrough", "-enc_time_base:v", "demux"]
        if video_limit is not None:
            command += ["-frames:v", str(video_limit)]
    else:
        command += ["-c:a", "pcm_f64le", "-enc_time_base:a", "demux"]
    command += ["-f", "framehash", "-hash", "sha256", "-"]
    file = tempfile.TemporaryFile(mode="w+t", encoding="ascii")
    try:
        subprocess.run(command, stdout=file, stderr=subprocess.PIPE, check=True, timeout=timeout)
        file.seek(0)
        return file
    except BaseException:
        file.close()
        raise


def records(file):
    for line in file:
        if line.startswith("#software:"):
            continue
        if line.startswith("#"):
            yield line.strip()
        elif line.strip():
            fields = tuple(x.strip() for x in line.split(","))
            if len(fields) != 6 or not re.fullmatch("[0-9a-f]{64}", fields[5]):
                raise ValueError("invalid FFmpeg frame hash record")
            yield fields


def reject_first_frame(reference, candidate, timeout, require_audio=False):
    """Return only a confirmed first-frame difference, otherwise retry in full."""
    budget = min(timeout, 10)
    deadline = time.monotonic() + budget

    def remaining():
        seconds = deadline - time.monotonic()
        if seconds <= 0:
            raise subprocess.TimeoutExpired("first-frame comparison", budget)
        return seconds

    try:
        a, b = metadata(reference, remaining()), metadata(candidate, remaining())
        if a != b or (require_audio and len(a) != 2):
            return None
        with hash_packets(reference, a, "v", remaining(), video_limit=1) as f, \
             hash_packets(candidate, b, "v", remaining(), video_limit=1) as g:
            left, right = list(records(f)), list(records(g))
        # Only one complete picture record on each side, preceded by identical
        # output headers. Never infer a mismatch from an incomplete prefix.
        if (not left or not right or left[:-1] != right[:-1]
                or any(not isinstance(row, str) for row in left[:-1])
                or not isinstance(left[-1], tuple) or not isinstance(right[-1], tuple)
                or left[-1] == right[-1]):
            return None
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError):
        return None
    return dict(equal=False, reason="decoded packet difference", stream="picture", packet_index=0,
                reference=left[-1], candidate=right[-1])


def compare(reference, candidate, timeout, require_audio=False):
    a, b = metadata(reference), metadata(candidate)
    if require_audio and (len(a) != 2 or len(b) != 2):
        return dict(equal=False, reason="an audio stream is required in both exports",
                    reference_has_audio=len(a) == 2, candidate_has_audio=len(b) == 2)
    if a != b:
        return dict(equal=False, reason="stream geometry, color, layout, or timing differs",
                    reference=a, candidate=b)
    matches = {}
    for kind, label in [("v", "picture"), ("a", "audio")][:len(a)]:
        with hash_packets(reference, a, kind, timeout) as f, \
             hash_packets(candidate, b, kind, timeout) as g:
            n = 0
            for x, y in zip_longest(records(f), records(g)):
                if x != y:
                    return dict(equal=False, reason="decoded packet difference", stream=label, packet_index=n,
                                reference=x, candidate=y)
                n += isinstance(x, tuple)
            if not n:
                raise ValueError(f"{label} stream produced no decoded packets")
            matches[label] = n
    return dict(equal=True, decoded_packets=matches,
                scope="strict_same_profile_check_not_native_provenance_or_effect_coverage")


def stamp(path):
    s = path.stat()
    return s.st_dev, s.st_ino, s.st_size, s.st_mtime_ns


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("candidate", type=Path)
    parser.add_argument("--timeout", type=int, default=1800, help="seconds allowed for each decode")
    parser.add_argument("--require-audio", action="store_true",
                        help="reject picture-only exports, even if both match")
    parser.add_argument("--distinct-files", action="store_true",
                        help="reject the same file used as both inputs, including aliases")
    parser.add_argument("--fast-reject", action="store_true",
                        help="can report a first-picture-frame mismatch without checking later data; never skips validation on a match")
    args = parser.parse_args()
    if args.timeout < 1:
        parser.error("timeout must be positive")
    try:
        for p in (args.reference, args.candidate):
            if not p.is_file():
                raise ValueError(f"not a readable local file: {p.name}")
        paths = (args.reference.absolute(), args.candidate.absolute())
        before = [stamp(p) for p in paths]
        if args.distinct_files and before[0][:2] == before[1][:2]:
            raise ValueError("reference and candidate point to the same file; use separate exports")
        out = None
        if args.fast_reject:
            out = reject_first_frame(*paths, args.timeout, require_audio=args.require_audio)
        if out is None:
            out = compare(*paths, args.timeout, require_audio=args.require_audio)
        if [stamp(p) for p in paths] != before:
            raise ValueError("a render changed during comparison; wait for the export to finish")
    except (OSError, TypeError, ValueError, subprocess.SubprocessError) as exc:
        print(f"review comparison could not complete: {exc}", file=sys.stderr)
        return 2
    print(json.dumps(out, indent=2))
    return 0 if out["equal"] else 1


if __name__ == "__main__":
    sys.exit(main())
