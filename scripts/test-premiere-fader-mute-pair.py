#!/usr/bin/env python3
"""Public py-premiere minimal native saves; exercises both donor directions."""
import gzip
import hashlib
import os
from pathlib import Path
import re
import runpy
import sys
import tempfile
import xml.etree.ElementTree as ET

M=runpy.run_path(str(Path(__file__).with_name("premiere-fader-mute-pair.py")))
def reject(f):
    try:f()
    except (ValueError,OSError):return
    raise AssertionError("unexpected acceptance")

def main(folder,work):
    names=("06_api.prproj","17_audio_mute.prproj")
    records=[(folder/n).read_bytes() for n in names]
    for si in (0,1):
        with tempfile.TemporaryDirectory(dir=work) as temp:
            tmp=Path(temp);src,ref,out=tmp/"source.prproj",tmp/"reference.prproj",tmp/"VGit-scratch-test.prproj"
            raw,peer=records[si],records[1-si];src.write_bytes(raw);ref.write_bytes(peer)
            pin=hashlib.sha256(raw).hexdigest();old=M["PINS"][pin]
            def run(mode="edit",source=src,donor=ref,dest=out,h=pin,state=old,uid=M["TRACK"]):
                return M["run"](mode,source,donor,dest,h,state,uid)
            reject(lambda:run("verify"));reject(lambda:run(h="0"*64));reject(lambda:run(state=M["PINS"][M["sha"](peer)]))
            reject(lambda:run(uid="different"));reject(lambda:run(donor=src));reject(lambda:run(dest=src))
            reject(lambda:run(donor=folder/"13_track_mute.prproj"));assert not out.exists()
            result=run();assert run("verify")==result
            original=gzip.decompress(raw);donorxml=gzip.decompress(peer);actual=gzip.decompress(out.read_bytes())
            # Independent field-level proof: replace the *whole* parameter record independently
            # of the implementation's insertion point and graph resolver.
            pat=rb'<AudioComponentParam ObjectID="153"\s[^>]+>.*?</AudioComponentParam>'
            before,=re.findall(pat,original,re.S);after,=re.findall(pat,donorxml,re.S)
            assert actual==original.replace(before,after,1) and abs(len(before)-len(after))==105
            assert abs(len(actual)-len(original))==105 and actual!=donorxml and not result["absoluteXMLMatchesDonor"]
            # Unrelated UI state and all revision counters remain those of the source,
            # despite collateral differences in the two real Premiere saves.
            def counters(data):
                return [(m.get("ObjectUID"),m.findtext("MasterClipChangeVersion")) for m in ET.fromstring(data).findall("MasterClip")]
            assert counters(actual)==counters(original)!=counters(donorxml)
            reject(lambda:run());out.write_bytes(peer);reject(lambda:run("verify"));out.unlink()
            os.link(ref,out);reject(lambda:run("verify"));out.unlink()
            out.write_bytes(gzip.compress(actual.replace(b"</PremiereData>",b"<!--extra--></PremiereData>")));reject(lambda:run("verify"))
            assert src.read_bytes()==raw and ref.read_bytes()==peer
            print(result["before"],"->",result["after"],"non-target XML preserved:",
                  result["untouchedPrefixBytes"]+result["untouchedSuffixBytes"],"bytes")
    print("PASS: 2 genuine donor states, opposite direction, full independent record replacement check, 11 refusal controls each.")
if __name__=="__main__":main(*map(Path,sys.argv[1:]))
