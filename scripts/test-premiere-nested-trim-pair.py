#!/usr/bin/env python3
import argparse
import gzip
import os
from pathlib import Path
import runpy
import shutil
import tempfile
import xml.etree.ElementTree as ET

M=runpy.run_path(str(Path(__file__).with_name("premiere-nested-trim-pair.py")))
def bad(f):
    try:f()
    except (ValueError,OSError):return
    raise AssertionError("expected rejection")
def test(pair,work):
    with tempfile.TemporaryDirectory(dir=work) as tmp:
        p=Path(tmp);a,b=[Path(shutil.copy(pair/n,p)) for n in ("44_slide.prproj","45_move.prproj")]
        for s,ref in ((a,b),(b,a)):
            raw=s.read_bytes();rd=ref.read_bytes();pin=M["sha"](raw);old=M["PINS"][pin];new=M["PINS"][M["sha"](rd)]
            out=p/"VGit-scratch-trim.prproj"
            def run(mode,donor=ref,digest=pin,frame=old):return M["run"](mode,s,donor,out,digest,frame)
            bad(lambda:run("verify"));bad(lambda:run("edit",donor=s));bad(lambda:run("edit",frame=new));bad(lambda:run("edit",digest="f"*64))
            assert not out.exists();report=run("edit");saved=out.read_bytes();assert run("verify")==report
            act=gzip.decompress(saved);before=gzip.decompress(raw);desk=gzip.decompress(rd)
            roots=[ET.fromstring(xx) for xx in (before,act,desk)]
            changes=[i for i,(oldobj,newobj) in enumerate(zip(*roots[:2])) if ET.tostring(oldobj)!=ET.tostring(newobj)]
            assert [roots[1][i].get("ObjectID") for i in changes]==["95","144"] and all(ET.tostring(roots[1][i])==ET.tostring(roots[2][i]) for i in changes)
            assert report["gapAfterFrames"]==70-new
            bad(lambda:run("edit"));assert out.read_bytes()==saved
            # Revert either half of the trim while allowing the other in a valid XML file.
            spans,_=M["locate"](act,new)
            for l,h in spans:
                out.write_bytes(gzip.compress(act[:l]+str(old*M["FRAME"]).encode()+act[h:]));bad(lambda:run("verify"))
            for oldval,w in ((b'<SubClip ObjectRef="113"/>',b'<SubClip ObjectRef="119"/>'),(b'<Name>Seq B</Name>',b'<Name>OTHER</Name>')):
                assert oldval in act;out.write_bytes(gzip.compress(act.replace(oldval,w,1)));bad(lambda:run("verify"))
            for oid,tag,field in (("96","AudioClipTrackItem","End"),("98","VideoClipTrackItem","Start")):
                obj=act.index(('<'+tag+' ObjectID="'+oid+'"').encode()); stop=act.index(("</"+tag+">").encode(),obj)
                i=act.index(("<"+field+">").encode(),obj,stop)+len(field)+2; j=act.index(("</"+field+">").encode(),i,stop)
                out.write_bytes(gzip.compress(act[:i]+str(int(act[i:j])+M["FRAME"]).encode()+act[j:]));bad(lambda:run("verify"))
            out.write_bytes(rd);bad(lambda:run("verify"));out.unlink();os.link(s,out);bad(lambda:run("verify"));out.unlink()
            assert s.read_bytes()==raw and ref.read_bytes()==rd
            print(old,"->",new,"next",report["nextClipStartFrame"],"linked audio end",report["linkedAudioEndFrame"],"unchanged XML bytes",report["unchangedXmlBytesOutsideTwoValues"])
if __name__=="__main__":
    p=argparse.ArgumentParser();p.add_argument("pair",type=Path);p.add_argument("work",type=Path);a=p.parse_args();test(a.pair,a.work);print("PASS")
