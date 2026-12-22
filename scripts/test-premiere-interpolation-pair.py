#!/usr/bin/env python3
import argparse
import gzip
import os
from pathlib import Path
import runpy
import shutil
import tempfile

M=runpy.run_path(str(Path(__file__).with_name("premiere-interpolation-pair.py")))
def refuse(f):
    try:f()
    except (ValueError,OSError):return
    raise AssertionError("unexpected success")

def test(pair,work):
    with tempfile.TemporaryDirectory(dir=work) as tmp:
        root=Path(tmp)
        a,b=[Path(shutil.copy(pair/n,root)) for n in ("41_interp_blending.prproj","42_interp_sampling.prproj")]
        for source,donor in ((a,b),(b,a)):
            original=source.read_bytes();reference=donor.read_bytes()
            xml=gzip.decompress(original);pin=M["sha"](original);old,counter=M["PINS"][pin]
            out=root/"VGit-scratch-interp.prproj"
            def run(mode,src=source,ref=donor,output=out,sha=pin,initial=old):
                return M["run"](mode,src,ref,output,sha,initial)
            refuse(lambda:run("verify"));refuse(lambda:run("edit",ref=source))
            refuse(lambda:run("edit",sha="0"*64));refuse(lambda:run("edit",initial="other"))
            assert not out.exists(); r=run("edit"); assert r==run("verify")
            edited=out.read_bytes();actual=gzip.decompress(edited);line=M["ELEMENT"]
            if old=="blending":assert actual==xml.replace(line,b"",1)
            else: assert actual.replace(line,b"",1)==xml and actual.count(line)==1
            refuse(lambda:run("edit"));assert edited==out.read_bytes()
            out.write_bytes(reference);refuse(lambda:run("verify"))
            out.write_bytes(gzip.compress(actual.replace(b"<Name>Seq B</Name>",b"<Name>BAD</Name>",1)))
            refuse(lambda:run("verify"));out.unlink();os.link(donor,out);refuse(lambda:run("verify"));out.unlink()
            bad=root/"bad.prproj";bad.write_bytes(gzip.compress(xml.replace(b"<Name>Seq B</Name>",b"<Name>BAD</Name>",1)))
            refuse(lambda:run("edit",ref=bad));assert not out.exists()
            assert original==source.read_bytes() and reference==donor.read_bytes()
            print(r["before"],"->",r["after"],r["removedXmlBytes"],"removed,",r["addedXmlBytes"],"added; retained revision",counter)
if __name__=="__main__":
    p=argparse.ArgumentParser();p.add_argument("pair",type=Path);p.add_argument("work",type=Path)
    a=p.parse_args();test(a.pair,a.work);print("PASS")
