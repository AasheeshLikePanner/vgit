#!/usr/bin/env python3
"""Check decoded equality for two same-preset review renders. Not a native receipt."""
import argparse
from fractions import Fraction
from itertools import zip_longest
import math
import os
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
AUDIO_FRAME_PROFILE = ("sample_fmt", "channels", "channel_layout", "sample_rate")
PICTURE_PROFILE = ("width height pix_fmt sample_aspect_ratio interlaced_frame top_field_first "
                   "color_range color_space color_transfer color_primaries chroma_location").split()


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
    return [{k: s.get(k) for k in ("codec_type codec_name profile " + TIMING + " " + fields).split()}
            for s, fields in [(vid[0], VIDEO)] + ([(aud[0], AUDIO)] if aud else [])]


def picture_profile(path, timeout):
    """Check observed decoded presentation metadata, not only container headers."""
    command = ["ffprobe", "-v", "error", "-threads", "2", *local_demux(path),
               "-select_streams", "v:0", "-show_frames", "-show_entries",
               "frame=" + ",".join(PICTURE_PROFILE) + ":frame_side_data=side_data_type",
               "-of", "compact=p=1:nk=0", str(path)]
    first = None
    count = 0
    # Keep long frame reports on disk; decoded pictures stay inside FFprobe.
    with tempfile.TemporaryFile(mode="w+t", encoding="utf-8") as output:
        result = subprocess.run(command, stdout=output, stderr=subprocess.PIPE,
                                check=True, timeout=timeout)
        if result.stderr:
            raise ValueError("ffprobe reported errors in decoded picture metadata")
        output.seek(0)
        for line in output:
            if not line.strip():
                continue
            fields = line.strip().split("|")
            if fields[0] != "frame":
                # Some FFprobe versions print nested side data on its own
                # line. Still inspect it, but do not count it as a picture.
                if fields[0] != "side_data":
                    raise ValueError("invalid decoded picture metadata")
                row = None
            else:
                row = {}
            for field in fields[1:]:
                if not field or field == "side_data":
                    continue
                key, sep, value = field.partition("=")
                if key == "side_data_type" or key.endswith(":side_data_type"):
                    # Common encoder-identification SEI is not display data.
                    # Other observed per-frame side data requires review.
                    if value != "H.26[45] User Data Unregistered SEI message":
                        raise ValueError(f"frame {max(count - (row is None), 0)} side data requires separate review: {value}")
                elif row is not None and sep and key in PICTURE_PROFILE and key not in row:
                    row[key] = value
                else:
                    raise ValueError("invalid decoded picture metadata field")
            if row is None:
                continue
            if any(not row.get(k) for k in ("width", "height", "pix_fmt", "color_transfer")):
                raise ValueError("incomplete decoded picture metadata")
            if row["color_transfer"] in {"smpte2084", "arib-std-b67"}:
                raise ValueError(f"frame {count} HDR PQ/HLG requires a separate presentation comparison")
            profile = tuple(row.get(k) for k in PICTURE_PROFILE)
            if first is None:
                first = profile
            elif profile != first:
                raise ValueError(f"frame {count} changes decoded picture profile; requires separate presentation comparison")
            count += 1
    if first is None:
        raise ValueError("picture stream produced no decoded profile observations")
    return first, count


def audio_profile(path, timeout):
    """Validate observed decoded audio presentation before PCM conversion."""
    command = ["ffprobe", "-v", "error", "-threads", "2", *local_demux(path),
               "-select_streams", "a:0", "-show_frames", "-show_entries",
               "frame=" + ",".join(AUDIO_FRAME_PROFILE) + ",nb_samples:frame_side_data=side_data_type",
               "-of", "compact=p=1:nk=0", str(path)]
    first = None
    count = samples = 0
    with tempfile.TemporaryFile(mode="w+t", encoding="utf-8") as output:
        result = subprocess.run(command, stdout=output, stderr=subprocess.PIPE, check=True, timeout=timeout)
        if result.stderr:
            raise ValueError("ffprobe reported errors in decoded audio profile")
        output.seek(0)
        for line in output:
            if not line.strip():
                continue
            fields = line.strip().split("|")
            if fields[0] != "frame":
                raise ValueError("decoded audio profile side data or invalid metadata requires separate review")
            row = {}
            for field in fields[1:]:
                key, sep, value = field.partition("=")
                if not sep or key not in (*AUDIO_FRAME_PROFILE, "nb_samples") or key in row:
                    raise ValueError("decoded audio profile side data or invalid metadata requires separate review")
                row[key] = value
            if not row.get("sample_fmt") or any(not re.fullmatch(r"[1-9][0-9]{0,9}", row.get(k, "")) for k in ("channels", "nb_samples")):
                raise ValueError("incomplete decoded audio profile")
            if "sample_rate" in row and not re.fullmatch(r"[1-9][0-9]{0,9}", row["sample_rate"]):
                raise ValueError("invalid decoded audio profile sample rate")
            profile = tuple(row.get(k) for k in AUDIO_FRAME_PROFILE)
            if first is None:
                first = profile
            elif profile != first:
                raise ValueError(f"audio frame {count} changes decoded audio profile; requires separate presentation comparison")
            count += 1
            samples += int(row["nb_samples"])
    if first is None:
        raise ValueError("no decoded audio profile observations")
    # FFprobe's frame schema can omit sample_rate. ashowinfo reports the
    # actual decoded rate before PCM conversion. Count lines, not n (a filter
    # can be reinitialized), and keep its verbose log on disk.
    command = ["ffmpeg", "-hide_banner", "-nostdin", "-v", "info", "-xerror", "-threads", "2",
               "-copyts", *local_demux(path), "-i", str(path), "-map", "0:a:0",
               "-af", "ashowinfo", "-f", "null", "-"]
    rates = set()
    seen = seen_samples = 0
    with tempfile.TemporaryFile(mode="w+t", encoding="utf-8") as output:
        subprocess.run(command, stdout=subprocess.DEVNULL, stderr=output, check=True, timeout=timeout)
        output.seek(0)
        for line in output:
            if not line.startswith("[Parsed_ashowinfo_"):
                continue
            if not re.search(r"\bn:\d+\b",line):
                continue
            rate = re.search(r"\brate:([1-9][0-9]*)\b",line)
            nb = re.search(r"\bnb_samples:([1-9][0-9]*)\b",line)
            ch = re.search(r"\bchannels:([1-9][0-9]*)\b",line)
            fmt = re.search(r"\bfmt:(\w+)\b",line)
            if not rate or not nb or not ch or not fmt:
                raise ValueError("incomplete decoded audio profile rate observation")
            if ch.group(1) != first[1] or fmt.group(1) != first[0]:
                raise ValueError("decoded audio profile changed before rate observation")
            rates.add(int(rate.group(1)))
            if len(rates) != 1:
                raise ValueError("decoded audio profile changes sample rate; requires separate presentation comparison")
            seen += 1
            seen_samples += int(nb.group(1))
    if seen != count or seen_samples != samples or len(rates) != 1:
        raise ValueError("decoded audio profile rate observations disagree with frame probe")
    rate = next(iter(rates))
    if first[3] is not None and int(first[3]) != rate:
        raise ValueError("decoded audio profile rate observations disagree")
    return (*first[:3], str(rate)), count, samples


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


def reference_signal(path, timeout):
    """Meter decoded reference PCM independently of container metadata / stream presence."""
    # Clear input frame metadata so fields in this channel come from the meter.
    # astats reset=0 yields a cumulative reading at the LAST frame; disk-backed
    # output means large projects need not accumulate one report per frame in RAM.
    filters = ("ametadata=mode=delete,aformat=sample_fmts=dbl,"
               "astats=metadata=1:reset=0:measure_perchannel=none:"
               "measure_overall=Peak_level+RMS_level+Number_of_NaNs+Number_of_Infs+Number_of_samples,"
               "ametadata=mode=print:file=-")
    cmd = ["ffmpeg", "-nostdin", "-v", "error", "-xerror", "-threads", "2",
           *local_demux(path), "-i", str(path), "-map", "0:a:0", "-af", filters,
           "-f", "null", "-"]
    with tempfile.TemporaryFile() as tmp:
        subprocess.run(cmd, stdout=tmp, stderr=subprocess.PIPE, check=True, timeout=timeout)
        length = tmp.tell()
        tmp.seek(max(0, length - 4096), os.SEEK_SET)
        lines = tmp.read().decode("ascii").splitlines()
    starts = [i for i, text in enumerate(lines) if text.startswith("frame:")]
    if not starts:
        raise ValueError("no complete decoded audio measurement")
    fields = {}
    for text in lines[starts[-1]+1:]:
        key, sep, val = text.partition("=")
        if not sep or key in fields:
            raise ValueError("invalid audio meter result")
        fields[key] = float(val)
    peak = fields["lavfi.astats.Overall.Peak_level"]
    rms = fields["lavfi.astats.Overall.RMS_level"]
    samples = fields["lavfi.astats.Overall.Number_of_samples"]
    if (not math.isfinite(samples) or not samples.is_integer() or samples < 1
            or fields["lavfi.astats.Number of NaNs"] != 0 or fields["lavfi.astats.Number of Infs"] != 0
            or any(not math.isfinite(x) and x != -math.inf for x in (peak, rms))):
        raise ValueError("invalid or nonfinite PCM in reference audio")
    # Silence is policy-dependent. This optional check uses a defined whole-track
    # RMS floor, not the subjective audibility of speech or every individual cue.
    return dict(samples_per_channel=int(samples), rms_dbfs=rms if math.isfinite(rms) else None,
                peak_dbfs=peak if math.isfinite(peak) else None, rms_floor_dbfs=-60,
                meets_floor=rms >= -60)


def decoded_start(pts, timebase):
    if not re.fullmatch(r"-?[0-9]+", pts) or not timebase or timebase <= 0:
        raise ValueError("no exact presentation timestamp for decoded payload")
    return int(pts) * timebase


def compare(reference, candidate, timeout, require_audio=False, require_audible=False):
    require_audio = require_audio or require_audible
    a, b = metadata(reference, timeout), metadata(candidate, timeout)
    if require_audio and (len(a) != 2 or len(b) != 2):
        return dict(equal=False, reason="an audio stream is required in both exports",
                    reference_has_audio=len(a) == 2, candidate_has_audio=len(b) == 2)
    if a != b:
        return dict(equal=False, reason="stream codec, profile, geometry, color, layout, or timing differs",
                    reference=a, candidate=b)
    left_profile, left_count = picture_profile(reference, timeout)
    right_profile, right_count = picture_profile(candidate, timeout)
    if left_profile != right_profile or left_count != right_count:
        return dict(equal=False, reason="decoded picture profile or picture count differs",
                    reference=dict(zip(PICTURE_PROFILE, left_profile)), reference_frames=left_count,
                    candidate=dict(zip(PICTURE_PROFILE, right_profile)), candidate_frames=right_count)
    if len(a) == 2:
        left_audio, right_audio = audio_profile(reference, timeout), audio_profile(candidate, timeout)
        if left_audio != right_audio:
            return dict(equal=False, reason="decoded audio profile or sample count differs",
                        reference=left_audio, candidate=right_audio)
        if left_audio[0][1] != str(a[1]["channels"]) or left_audio[0][3] != str(a[1]["sample_rate"]):
            raise ValueError("decoded audio profile disagrees with stream header")
    matches = {}
    starts = {}
    for kind, label in [("v", "picture"), ("a", "audio")][:len(a)]:
        with hash_packets(reference, a, kind, timeout) as f, \
             hash_packets(candidate, b, kind, timeout) as g:
            n = 0
            pcm_bytes = 0
            tb = None
            for x, y in zip_longest(records(f), records(g)):
                if x != y:
                    return dict(equal=False, reason="decoded packet difference", stream=label, packet_index=n,
                                reference=x, candidate=y)
                if require_audible:
                    if isinstance(x, str) and x.startswith("#tb 0: "):
                        tb = Fraction(x[len("#tb 0: "):])
                    elif isinstance(x, tuple) and n == 0:
                        starts[label] = decoded_start(x[2], tb)
                n += isinstance(x, tuple)
                if kind == "a" and isinstance(x, tuple):
                    size = int(x[4])
                    if size <= 0:
                        raise ValueError("invalid decoded PCM packet size")
                    pcm_bytes += size
            if not n:
                raise ValueError(f"{label} stream produced no decoded packets")
            if kind == "v" and n != left_count:
                raise ValueError("decoded picture profile count disagrees with picture hashes")
            if kind == "a" and pcm_bytes != left_audio[2] * int(left_audio[0][1]) * 8:
                raise ValueError("decoded audio sample count disagrees with PCM hashes")
            matches[label] = n
    measured = {}
    if require_audible:
        signal = reference_signal(reference, timeout)
        # We already required byte-identical PCM packets, timestamps and layouts.
        # Do not label mere stream presence, silence or inaudibly low levels as passing.
        delta = starts["audio"] - starts["picture"]
        measured = dict(reference_audio=signal, audio_minus_picture_start_seconds=str(delta),
                        audio_minus_picture_start_samples=str(delta * int(a[1]["sample_rate"])))
        if not signal["meets_floor"]:
            return dict(equal=False, reason="reference decoded audio below required RMS floor", **measured)
    return dict(equal=True, decoded_packets=matches, **measured,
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
    parser.add_argument("--require-audible", "--require-audible-audio", action="store_true",
                        help="require identical decoded audio with reference whole-track RMS >= -60 dBFS")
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
            out = reject_first_frame(*paths, args.timeout, require_audio=args.require_audio or args.require_audible)
        if out is None:
            out = compare(*paths, args.timeout, require_audio=args.require_audio, require_audible=args.require_audible)
        if [stamp(p) for p in paths] != before:
            raise ValueError("a render changed during comparison; wait for the export to finish")
    except (OSError, KeyError, TypeError, ValueError, ZeroDivisionError, subprocess.SubprocessError) as exc:
        print(f"review comparison could not complete: {exc}", file=sys.stderr)
        return 2
    print(json.dumps(out, indent=2))
    return 0 if out["equal"] else 1


if __name__ == "__main__":
    sys.exit(main())
