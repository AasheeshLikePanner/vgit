#!/usr/bin/env python3
"""Read-only witness for the exact public Transitions.prproj lesson; no media recopy."""
import argparse
from fractions import Fraction
import gzip
import hashlib
import json
from pathlib import Path
import xml.etree.ElementTree as ET

SIZE=40855
SHA="6d774947308bab4d8e5ef8476b76a1a3d9fb94c6e418053d9e6e9032d7541469"
TICKS_PER_SECOND=254016000000

def inspect(path):
    with path.open("rb") as f:
        data=f.read(SIZE+1)
    if len(data)!=SIZE or hashlib.sha256(data).hexdigest()!=SHA:
        raise ValueError("not the pinned Transitions.prproj lesson file")
    doc=ET.fromstring(gzip.decompress(data))
    rows=doc.findall("AudioTransitionTrackItem")
    if len(rows)!=1:
        raise ValueError("unexpected transition inventory")
    a=rows[0]
    tr=a.find("TransitionTrackItem")
    if tr.findtext("MatchName")!="Constant Power":
        raise ValueError("unexpected transition family")
    st=int(tr.findtext("TrackItem/Start")); en=int(tr.findtext("TrackItem/End"))
    clock=int(a.findtext("FrameRate")); width=Fraction(en-st,clock)
    return {
        "project_sha256":SHA,"project_name":"Transitions.prproj",
        "audio_transition_count":len(rows),"match_name":tr.findtext("MatchName"),
        "start_ticks":st,"end_ticks":en,"alignment_ticks":int(tr.findtext("Alignment")),
        "sample_rate_hz":str(Fraction(TICKS_PER_SECOND,clock)),
        "start_sample_exact":str(Fraction(st,clock)),"end_sample_exact":str(Fraction(en,clock)),
        "duration_samples_exact":str(width),"whole_sample_duration":width.denominator==1,
        "fade_shape_type":a.findtext("FadeShapeType"),"fade_shape_value":a.findtext("FadeShapeValue"),
        "crossfade_symmetry":a.findtext("CrossfadeSymmetry"),
        "native_audio_reference_verified":False,
        "decision":"do_not_round_or_infer_Adobe_curve"
    }

if __name__=="__main__":
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument("project",type=Path)
    try:print(json.dumps(inspect(p.parse_args().project),indent=2))
    except (OSError,ValueError) as e:p.exit(2,str(e)+"\n")
