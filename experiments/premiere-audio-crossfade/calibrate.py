#!/usr/bin/env python3
"""Compare an isolated stereo PCM render against explicit crossfade hypotheses.

No media is re-encoded, resampled, shifted, normalized or written. A match is
a measurement on three user-selected files, not proof of Adobe provenance.
"""
import argparse
import array
import hashlib
import json
import math
from pathlib import Path
import sys
import wave

RATE = 48000
MAX_FRAMES = RATE * 10
TOLERANCE = 2  # signed-16 LSBs, fixed; not a user-tunable pass threshold


def read_pcm(path):
    # Bound both decoded frames and bytes (WAV may contain unrelated chunks).
    if path.stat().st_size > 3_000_000:
        raise ValueError("WAV exceeds the ten-second calibration envelope")
    with wave.open(str(path), "rb") as w:
        if (w.getcomptype(), w.getframerate(), w.getsampwidth(), w.getnchannels()) != ("NONE", RATE, 2, 2):
            raise ValueError("require uncompressed 48 kHz stereo signed-16 PCM")
        length = w.getnframes()
        if not 1 <= length <= MAX_FRAMES:
            raise ValueError("WAV outside the ten-second calibration envelope")
        b = w.readframes(length)
    if len(b) != length * 4:
        raise ValueError("truncated WAV")
    a = array.array("h")
    a.frombytes(b)
    if sys.byteorder != "little":
        a.byteswap()
    return a, hashlib.sha256(b).hexdigest()


def analyze(left_path, right_path, mix_path, n):
    a, ah = read_pcm(left_path)
    b, bh = read_pcm(right_path)
    m, mh = read_pcm(mix_path)
    if not 480 <= n <= 2 * RATE or len(m) != len(a) + len(b) - 2*n:
        raise ValueError("invalid overlap length or reference duration")
    start, stop = len(a)-2*n, len(a)
    if min(start, len(b)-2*n) < 960:
        raise ValueError("need at least ten milliseconds of dry material on each side")
    # Do not align a different export to make it pass.
    for dry, ref in ((a[:start], m[:start]), (b[2*n:], m[stop:])):
        if max(map(abs, dry)) < 256:
            raise ValueError("dry alignment window has insufficient signal")
        if max(abs(x-y) for x, y in zip(dry, ref)) > TOLERANCE:
            raise ValueError("dry samples do not match: timing, gain or channel routing differs")
    left, right, wet = a[start:], b[:2*n], m[start:stop]
    if any(abs(x) >= 32767 for x in wet):
        raise ValueError("clipped/saturated reference is not an isolated linear mix")
    for ch in (0, 1):
        l, r = left[ch::2], right[ch::2]
        ll, rr = sum(x*x for x in l), sum(y*y for y in r)
        lr = sum(x*y for x,y in zip(l,r))
        if min(ll,rr) < n*128**2 or lr*lr >= .98**2*ll*rr:
            raise ValueError("stems are quiet or too similar to distinguish on both channels")

    # Test common endpoint conventions rather than assume which one a host
    # uses. The FFmpeg half-open model may sum to 1 - 1/N rather than unity.
    errors = {law:{edge:0 for edge in ("inclusive","left_edge","right_edge","both_exclusive")}
              for law in ("linear","sine_cosine","square_root")}
    for i in range(n):
        for edge, (u,v) in (("inclusive",((n-1-i)/(n-1), i/(n-1))),
                              ("left_edge",((n-i)/n, i/n)),
                              ("right_edge",((n-1-i)/n,(i+1)/n)),
                              ("both_exclusive",((n-1-i)/n,i/n))):
            for law, (x,y) in (("linear",(u,v)),
                               ("sine_cosine",(math.sin(u*math.pi/2), math.sin(v*math.pi/2))),
                               ("square_root",(math.sqrt(u), math.sqrt(v)))):
                for j in (2*i,2*i+1):
                    expected = round(x*left[j]+y*right[j])
                    err = abs(expected-wet[j])
                    if err > errors[law][edge]:
                        errors[law][edge] = err
    fits={k:[e for e,v in models.items() if v<=TOLERANCE] for k,models in errors.items()}
    fits={k:v for k,v in fits.items() if v}
    return {"status":"matched_one_family" if len(fits)==1 else "no_unique_match",
            "adobe_verified": False, "sample_rate":RATE, "overlap_stereo_frames":n,
            "overlap_interleaved_samples":2*n, "fixed_max_error_s16":TOLERANCE,
            "sample_data_sha256":{"left":ah,"right":bh,"reference":mh},
            "matches":fits,"max_error_s16":errors}


def main():
    p=argparse.ArgumentParser(description=__doc__)
    for name in ("left", "right", "reference"):
        p.add_argument(name,type=Path)
    p.add_argument("--overlap-samples",required=True,type=int,
                   help="samples per channel, not interleaved samples")
    a=p.parse_args()
    try:
        report=analyze(a.left,a.right,a.reference,a.overlap_samples)
    except (OSError,ValueError,wave.Error,EOFError) as exc:
        print(json.dumps({"status":"refused","adobe_verified":False,"reason":str(exc)}))
        return 2
    print(json.dumps(report,sort_keys=True,indent=2))
    return 0 if report["status"]=="matched_one_family" else 1


if __name__ == "__main__":
    sys.exit(main())
