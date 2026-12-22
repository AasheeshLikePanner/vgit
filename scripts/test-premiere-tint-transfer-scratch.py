#!/usr/bin/env python3
"""Run with the pinned upstream 61 and 61b files; writes only in a fresh caller-selected work directory."""
import argparse
import gzip
from pathlib import Path
import runpy
import shutil
import tempfile

T=runpy.run_path(str(Path(__file__).with_name("premiere-tint-transfer-scratch.py")))

def refuse(fn):
    try: fn()
    except (ValueError,OSError): return
    raise AssertionError("expected rejection")

def tests(pair, work):
    with tempfile.TemporaryDirectory(dir=work) as d:
        folder=Path(d)
        a,b=[Path(shutil.copy(f,folder)) for f in (pair/"61_tint.prproj",pair/"61b_tint_color.prproj")]
        for src,ref in ((a,b),(b,a)):
            out=folder/"VGit-scratch-pair.prproj"
            raw,xml=T["F"]["read"](src); other=ref.read_bytes(); pin=T["sha"](raw); old=T["VALUES"][pin]
            def proc(mode,source=src,donor=ref,scratch=out,expected=old,reviewed=pin):
                return T["run"](mode,source,donor,scratch,reviewed,expected)
            refuse(lambda:proc("verify")); assert not out.exists()
            refuse(lambda:proc("edit",expected="7")); refuse(lambda:proc("edit",donor=src))
            refuse(lambda:proc("edit",reviewed="0"*64)); assert not out.exists()
            r=proc("edit"); assert r["nativeRenderVerified"] is False and r["independentSavedEffectGraphMatches"]
            saved=out.read_bytes(); assert r==proc("verify") and out.read_bytes()==saved
            actual=gzip.decompress(saved); (l,h),_=T["witness"](xml,old)
            assert actual==xml[:l]+T["VALUES"][T["sha"](other)].encode()+xml[h:]
            refuse(lambda:proc("edit")); assert out.read_bytes()==saved
            # The donor's effect graph matches, but the donor also contains unrelated changes.
            out.write_bytes(other); refuse(lambda:proc("verify"))
            out.write_bytes(gzip.compress(actual.replace(b"<Name>Seq B</Name>",b"<Name>Seq X</Name>",1)))
            refuse(lambda:proc("verify"))
            out.unlink(); out.symlink_to(src); refuse(lambda:proc("verify")); refuse(lambda:proc("edit")); out.unlink()
            broken=folder/"unknown.prproj"; broken.write_bytes(gzip.compress(xml.replace(b"<Name>Map Black To</Name>",b"<Name>Map Black To!</Name>")))
            refuse(lambda:proc("edit",donor=broken)); assert not out.exists()
            assert src.read_bytes()==raw and ref.read_bytes()==other
        print("PASS: two independent saves, bidirectional whole-effect equality and full XML splice, stale/alias/unknown/unrelated-change refusals")

if __name__=="__main__":
    p=argparse.ArgumentParser();p.add_argument("pair",type=Path);p.add_argument("work",type=Path)
    a=p.parse_args();tests(a.pair,a.work)
