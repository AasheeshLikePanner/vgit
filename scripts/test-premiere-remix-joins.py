#!/usr/bin/env python3
"""Supply earlier Adobe audio project, later Color project, music WAV, and Pouf minimal directory."""
from fractions import Fraction
import gzip
from pathlib import Path
import runpy
import sys
import xml.etree.ElementTree as ET

M=runpy.run_path(str(Path(__file__).with_name("check-premiere-remix-joins.py")))
def fail(fn):
    try:fn()
    except (ValueError,KeyError):return
    raise AssertionError("bad owner, placement, or timing was accepted")
def check_negative(p):
    # Same public source family, but THIS transition cannot measure gain. No
    # inferred timing: the two saved nested sequences have identity time mapping.
    for n in ("06_api","31_audio_crossfade"):
        raw=(p/(n+".prproj")).read_bytes()
        import hashlib
        expected=("0fa81e713c2403620bce7e9f647604817db55bf3e9b02a751269e34370fd43f2" if n=="06_api" else "8e68dd94f889976f9f6603042aaff76e31ac4c4d8ce9986b1d9cb8baeba3579c")
        assert hashlib.sha256(raw).hexdigest()==expected
        root=ET.fromstring(gzip.decompress(raw));u,follow,track,items=M["read_stage"](root)
        seq={s.findtext("Name"):s for s in root.findall("Sequence")}
        tone=items(track(seq["Seq A"],0),"ClipItems","AudioClipTrackItem")
        nested=items(track(seq["Seq B"],0),"ClipItems","AudioClipTrackItem")
        assert len(tone)==len(nested)==1 and len(root.findall("AudioClipTrackItem"))==2
        src=follow(nested[0].find("ClipTrackItem"),"SubClip","SubClip")
        ac=follow(src,"Clip","AudioClip");aseq=follow(ac,"Clip/Source","AudioSequenceSource")
        assert follow(aseq,"SequenceSource/Sequence","Sequence",True) is seq["Seq A"]
        assert nested[0].findtext("ClipTrackItem/TrackItem/Start","0")==ac.findtext("Clip/InPoint","0")=="0"
        assert nested[0].findtext("ClipTrackItem/TrackItem/End")==ac.findtext("Clip/OutPoint")=="1508668761600"
        aud=tone[0].find("ClipTrackItem")
        assert follow(aud,"SubClip","SubClip").findtext("Name")=="tone_440_1s.wav" and aud.findtext("TrackItem/Start")=="1262874412800"
        trans=items(track(seq["Seq B"],0),"TransitionItems","AudioTransitionTrackItem")
        if n=="06_api":assert not trans
        else:
            t,=trans;assert t.findtext("TransitionTrackItem/MatchName")=="Constant Power"
            assert len(nested[0].findall("ClipTrackItem/HeadTransition[@ObjectRef='"+t.get("ObjectID")+"']"))==1
            assert t.findtext("TransitionTrackItem/TrackItem/Start","0")=="0"
            assert int(t.findtext("TransitionTrackItem/TrackItem/End"))==508540032000<int(aud.findtext("TrackItem/Start"))
def run(a,b,w,p):
    report=M["probe"](a,b,w);rows=report["joins"]
    assert [(r["id"],r["cutTicks"]) for r in rows]==list(zip(("681","682","683","684","685"),
       (769720320000,2674851840000,2865070079999,3435724799999,4190699519998)))
    assert sum(Fraction(r["cutIn44k1Samples"]).denominator!=1 for r in rows)==3
    assert [(r["leftCompleteSourceFrames"],r["rightCompleteSourceFrames"]) for r in rows]==[
        (16522,16522),(16522,16522),(16500,16522),(16522,16522),(16521,16522)]
    for adverse in ("unlink tail","link wrong head","one tick cut","swap track ordering","detach nested parent","wrong media","change duration"):
        root=ET.fromstring(gzip.decompress(b.read_bytes()));ids={x.get("ObjectID"):x for x in root}
        if adverse=="unlink tail":ids["675"].find("ClipTrackItem").remove(ids["675"].find("ClipTrackItem/TailTransition"))
        elif adverse=="link wrong head":ids["676"].find("ClipTrackItem/HeadTransition").set("ObjectRef","682")
        elif adverse=="one tick cut":
            delta=ids["683"].find("TransitionTrackItem/Alignment");delta.text=str(int(delta.text)+1)
        elif adverse=="swap track ordering":
            tr=root.find("AudioClipTrack[@ObjectUID='"+M["TR"]+"']");r=tr.find("ClipTrack/ClipItems/TrackItems/TrackItem");r.set("Index","1")
        elif adverse=="detach nested parent":ids["639"].find("SequenceSource/Sequence").set("ObjectURef",M["SEQ"])
        elif adverse=="wrong media":ids["711"].find("Clip/Source").set("ObjectRef","639")
        else:ids["714"].find("Clip/OutPoint").text="13343293440001"
        fail(lambda:M["map_joins"](root))
    check_negative(p)
    print("PASS: 5 nested two-sided Constant Power joins, 10 in-trim dry stereo windows, 3 nonintegral source-rate cut positions, 7 adverse controls; independent 06→31 head fade proved outside the nested tone.")
if __name__=="__main__":run(*map(Path,sys.argv[1:]))
