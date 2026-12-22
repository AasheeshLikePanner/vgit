#!/usr/bin/env python3
import argparse
import gzip
import os
from pathlib import Path
import runpy
import shutil
import tempfile
import xml.etree.ElementTree as ET

M=runpy.run_path(str(Path(__file__).with_name("premiere-dissolve-edge-pair.py")))
def refuse(fn):
    try:fn()
    except (OSError,ValueError):return
    raise AssertionError("unexpected success")
def test(pair,work):
    with tempfile.TemporaryDirectory(dir=work) as tmp:
        p=Path(tmp)
        a,b=[Path(shutil.copy(pair/n,p)) for n in ("07_transitions.prproj","27_transition_tail.prproj")]
        def objs(xml):
            r=ET.fromstring(xml);return [ET.tostring(n) for n in r]
        for src,donor in ((a,b),(b,a)):
            raw=src.read_bytes();ref=donor.read_bytes();pin=M["sha"](raw);state=M["PINS"][pin]
            out=p/"VGit-scratch-transition.prproj"
            def run(mode,other=donor,expected=state,digest=pin):return M["run"](mode,src,other,out,digest,expected)
            refuse(lambda:run("verify"));refuse(lambda:run("edit",other=src));refuse(lambda:run("edit",expected="middle"))
            refuse(lambda:run("edit",digest="f"*64));assert not out.exists()
            report=run("edit");saved=out.read_bytes();actual=gzip.decompress(saved)
            assert report==run("verify") and out.read_bytes()==saved
            graph0,graph1,graph2=map(objs,(gzip.decompress(raw),actual,gzip.decompress(ref)))
            # Independent of writer: exactly two top-level XML records change; each
            # matches the independently saved donor in its entirety, including IDs.
            assert len(graph0)==len(graph1)==len(graph2)
            changed=[i for i,(before,after) in enumerate(zip(graph0,graph1)) if before!=after]
            assert [ET.fromstring(graph1[i]).get("ObjectID") for i in changed]==["98","99"]
            assert all(graph1[i]==graph2[i] for i in changed)
            refuse(lambda:run("edit"));assert out.read_bytes()==saved
            # Flip both attachment and the incoming/outgoing flags in separate controls;
            # neither a plausible one-sided transition nor a donor copy may pass.
            flag=b"true" if report["after"]=="tail" else b"false"
            align=b"245794348800" if report["after"]=="tail" else b"0"
            for needle,wrong in ((b"<HasOutgoingClip>"+flag+b"</HasOutgoingClip>",
                                   b"<HasOutgoingClip>"+(b"true" if flag==b"false" else b"false")+b"</HasOutgoingClip>"),
                                  (b"Transition ObjectRef=\"99\"",b"Transition ObjectRef=\"98\""),
                                  (b"<Name>Seq A</Name>",b"<Name>Seq Z</Name>"),
                                  (b"<Alignment>"+align+b"</Alignment>",b"<Alignment>42</Alignment>")):
                assert needle in actual
                out.write_bytes(gzip.compress(actual.replace(needle,wrong,1)));refuse(lambda:run("verify"))
            out.write_bytes(ref);refuse(lambda:run("verify"));out.unlink();os.link(src,out);refuse(lambda:run("verify"));out.unlink()
            assert src.read_bytes()==raw and donor.read_bytes()==ref
            print(state,"to",report["after"],"unchanged XML bytes outside fields",report["unchangedXmlBytesOutsideFields"])
if __name__=="__main__":
    p=argparse.ArgumentParser();p.add_argument("pair",type=Path);p.add_argument("work",type=Path)
    a=p.parse_args();test(a.pair,a.work);print("PASS")
