#!/usr/bin/env python3
"""Pass the pinned model 10 project/JSON, model 63 project/JSON and a scratch directory."""
import gzip
import json
import math
import os
from pathlib import Path
import re
import runpy
import sys
import tempfile

M=runpy.run_path(str(Path(__file__).with_name("premiere-level-automation-pair.py")))
def reject(f):
    try:f()
    except (ValueError,OSError):return
    raise AssertionError("accepted unsupported input")
def observed(path,sha):
    data=path.read_bytes();assert M["sha"](data)==sha
    seq,=[s for s in json.loads(data)["sequences"] if s["name"]=="Seq A"]
    track,=[t for t in seq["audioTracks"] if t["name"]=="Audio 1"]
    clip,=track["clips"];fx,=clip["components"];p,=[p for p in fx["params"] if p["displayName"]=="Level"]
    assert fx["matchName"]=="Internal Volume Mono" and clip["name"]=="tone_440_1s.wav"
    return clip,p
def run(static,sapi,keyed,kapi,work):
    cs,ps=observed(sapi,M["A"]["API_DUMP"])
    ck,pk=observed(kapi,"411601815969493950bdf5373d835c170fd94b1648437f6f3bc05530f0aa5e5b")
    assert ps["isTimeVarying"] is False and pk["isTimeVarying"] is True and ps["value"]==pk["value"]
    assert len(pk["keys"])==2 and "keys" not in ps and cs["inPoint"]==ck["inPoint"] and cs["outPoint"]==ck["outPoint"]
    assert all(int(k["time"]["ticks"])>int(ck["outPoint"]["ticks"]) for k in pk["keys"])
    with tempfile.TemporaryDirectory(dir=work) as temp:
        root=Path(temp);s=root/"static.prproj";k=root/"keyed.prproj";out=root/"VGit-scratch-static.prproj"
        ss=static.read_bytes();kk=keyed.read_bytes();s.write_bytes(ss);k.write_bytes(kk)
        for src,ref,pin in ((s,k,M["STATIC"]),(k,s,M["KEYED"])):
            files=set(root.iterdir());r=M["run"]("compare",src,ref,pin)
            assert files==set(root.iterdir()) and r["otherDecodedXMLIdentical"] is False
            keys=(r["beforeKeys"] or r["afterReferenceKeys"]); assert len(keys)==2
            for saved,key in zip(keys,pk["keys"]):
                assert saved["rawTicks"]==key["time"]["ticks"] and math.isclose(float(saved["rawValue"]),key["value"],abs_tol=1e-11)
                assert len(saved["remainingRawFields"])==6
        reject(lambda:M["run"]("restore-static",s,k,M["STATIC"],out))
        reject(lambda:M["run"]("restore-static",k,s,"0"*64,out))
        reject(lambda:M["run"]("restore-static",k,k,M["KEYED"],out))
        reject(lambda:M["run"]("compare",s,k,M["STATIC"],out))
        reject(lambda:M["run"]("restore-static",k,s,M["KEYED"],s));assert not out.exists()
        r=M["run"]("restore-static",k,s,M["KEYED"],out)
        assert r==M["run"]("verify-static",k,s,M["KEYED"],out)
        xml=gzip.decompress(kk);donor=gzip.decompress(ss);actual=gzip.decompress(out.read_bytes())
        pat=rb'<AudioComponentParam ObjectID="172" [^>]+>.*?</AudioComponentParam>'
        before,=re.findall(pat,xml,re.S);after,=re.findall(pat,donor,re.S)
        assert actual==xml.replace(before,after,1) and actual!=donor
        assert b"<Keyframes>" in before and b"<Timestamp>" in before
        assert b"<IsTimeVarying>false</IsTimeVarying>" in after and b"<Timestamp>" not in after
        n=r["untouchedPrefixBytes"]+r["untouchedSuffixBytes"]
        assert n==len(xml)-len(before)
        reject(lambda:M["run"]("restore-static",k,s,M["KEYED"],out))
        out.write_bytes(ss);reject(lambda:M["run"]("verify-static",k,s,M["KEYED"],out));out.unlink()
        os.link(s,out);reject(lambda:M["run"]("verify-static",k,s,M["KEYED"],out));out.unlink()
        altered=root/"alternate.prproj";altered.write_bytes(gzip.compress(xml.replace(b"0.20000000298,",b"0.20000000299,",1)))
        reject(lambda:M["run"]("restore-static",altered,s,M["KEYED"],out))
        assert not out.exists() and s.read_bytes()==ss and k.read_bytes()==kk
        print("PASS: two independent producer API dumps; bidirectional comparison; static rollback; 9 refusals; preserved",n,"XML bytes outside target. Neither key lies inside the trimmed source.")
if __name__=="__main__":run(*map(Path,sys.argv[1:]))
