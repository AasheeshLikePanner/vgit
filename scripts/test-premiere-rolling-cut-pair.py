#!/usr/bin/env python3
import argparse
import gzip
import os
from pathlib import Path
import runpy
import shutil
import tempfile
import xml.etree.ElementTree as ET

M=runpy.run_path(str(Path(__file__).with_name("premiere-rolling-cut-pair.py")))
def bad(fn):
    try:fn()
    except (OSError,ValueError):return
    raise AssertionError("unexpected success")
def tests(pair,work):
    with tempfile.TemporaryDirectory(dir=work) as tmp:
        p=Path(tmp);a,b=[Path(shutil.copy(pair/n,p)) for n in ("35_razor.prproj","52_roll.prproj")]
        for src,donor in ((a,b),(b,a)):
            raw=src.read_bytes();rd=donor.read_bytes();xml=gzip.decompress(raw);pin=M["sha"](raw);old=M["PINS"][pin];new=M["PINS"][M["sha"](rd)]
            out=p/"VGit-scratch-roll.prproj"
            def run(mode,other=donor,cut=old,dig=pin):return M["run"](mode,src,other,out,dig,cut)
            bad(lambda:run("verify"));bad(lambda:run("edit",cut=new));bad(lambda:run("edit",other=src));bad(lambda:run("edit",dig="a"*64));assert not out.exists()
            report=run("edit");saved=out.read_bytes();assert run("verify")==report;actual=gzip.decompress(saved);bad(lambda:run("edit"));assert saved==out.read_bytes()
            before,after=ET.fromstring(xml),ET.fromstring(actual)
            # Independent audit: same order, same object IDs and references for every
            # node across the entire project; a changed timeline field cannot hide a
            # target mistakenly imported from the donor's different local-ID space.
            bn,an=list(before.iter()),list(after.iter());assert len(bn)==len(an)
            assert [(i.tag,i.attrib) for i in bn]==[(i.tag,i.attrib) for i in an]
            changed=[(i.tag,i.text,j.text) for i,j in zip(bn,an) if i.text!=j.text]
            assert sorted(changed)==sorted((name,str(old*M["FRAME"]),str(new*M["FRAME"])) for name in ("End","OutPoint","Start","InPoint"))
            for l,h in M["observed"](actual,new)[0].values():
                out.write_bytes(gzip.compress(actual[:l]+str(old*M["FRAME"]).encode()+actual[h:]));bad(lambda:run("verify"))
            for needle,w in ((b'<ClipID>b4ec34c7-',b'<ClipID>deadbeef-'),
                             (b'<TrackItem Index="1" ObjectRef="96"/>', b'<TrackItem Index="1" ObjectRef="97"/>')):
                assert needle in actual
                altered=actual.replace(needle,w,1);bad(lambda:M["observed"](altered,new))
                out.write_bytes(gzip.compress(altered));bad(lambda:run("verify"))
            out.write_bytes(rd);bad(lambda:run("verify"))
            out.unlink();os.link(src,out);bad(lambda:run("verify"));out.unlink()
            assert raw==src.read_bytes() and rd==donor.read_bytes()
            print(old,"->",new,report["fieldsTransferred"],"fields;",report["unchangedXmlBytesOutsideFields"],"other bytes unchanged")
if __name__=="__main__":
    p=argparse.ArgumentParser();p.add_argument("pair",type=Path);p.add_argument("work",type=Path);a=p.parse_args();tests(a.pair,a.work);print("PASS")
