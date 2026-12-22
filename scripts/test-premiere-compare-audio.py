#!/usr/bin/env python3
"""Pass model 10, Barbershop Audio, Barbershop Color; all edits are disposable."""
import gzip, json, runpy, subprocess, sys, tempfile
from pathlib import Path

here=Path(__file__).resolve().parent
tool=here/"premiere-list-scratch-controls.py"
lib=runpy.run_path(str(tool));A,B=lib["A"],lib["B"]
mono,audio,color=map(Path,sys.argv[1:])
assert B["sha"](color.read_bytes())==B["OTHER_STAGE"]
with tempfile.TemporaryDirectory() as work:
    d=Path(work)
    src=d/"restored before.prproj"; peer=d/"restored after.prproj"
    def compare(pin,status=0):
        def observe():
            return {f.name:(f.lstat().st_mtime_ns,f.read_bytes()) for f in d.iterdir()}
        before=observe()
        r=subprocess.run([sys.executable,"-B",str(tool),str(src),"--compare-audio",str(peer),"--reviewed-sha256",pin],
                         capture_output=True,text=True,timeout=30)
        assert r.returncode==status,(r.returncode,r.stdout,r.stderr)
        assert before==observe(),"comparison wrote to directory or inputs"
        return json.loads(r.stdout) if status in (0,2) else {}
    for orig,app in ((mono,A),(audio,B)):
        original=orig.read_bytes(); pin=app["SOURCE"]; src.write_bytes(original); peer.write_bytes(original)
        same=compare(pin); assert same["savedField"]=="unchanged" and same["decodedXMLBytesEqual"] and same["containerBytesEqual"]
        peer.write_bytes(gzip.compress(gzip.decompress(original),mtime=0))
        repack=compare(pin); assert repack["fullyAccountedFor"] and not repack["containerBytesEqual"] and repack["decodedXMLBytesEqual"]
        for target in app["TARGETS"]:
            scratch=d/"VGit-scratch-experiment.prproj"
            args=(target,) if app is A else (B["TRACK"],"0.5",target)
            app["run"]("edit",src,scratch,*args)
            app["run"]("verify",src,scratch,*args)
            scratch.rename(peer)
            actual=compare(pin)
            assert actual["savedField"]=="changed" and actual["afterRaw"]=={"startValue":target,"currentValue":target}
            assert actual["otherDecodedXML"]=="unchanged" and actual["fullyAccountedFor"]
            assert not actual["nativeRenderVerified"] and not actual["nativeReopenVerified"]
        changed=gzip.decompress(peer.read_bytes())
        peer.write_bytes(gzip.compress(changed.replace(b"</PremiereData>",b"<!--unrelated--></PremiereData>"),mtime=0))
        extra=compare(pin,2);assert extra["savedField"]=="changed" and extra["otherDecodedXML"]=="changed_unclassified" and not extra["fullyAccountedFor"]
        sourcexml=gzip.decompress(original)
        peer.write_bytes(gzip.compress(sourcexml.replace(b"</PremiereData>",b"<!--unrelated--></PremiereData>"),mtime=0))
        extra=compare(pin,2);assert extra["savedField"]=="unchanged" and extra["otherDecodedXML"]=="changed_unclassified"
        old,new=(b'<Component Index="0" ObjectRef="151"/>',b'<Component Index="0" ObjectRef="150"/>') if app is A else (b'<Panner ObjectRef="420"/>',b'<Panner ObjectRef="416"/>')
        assert changed.count(old)==1
        peer.write_bytes(gzip.compress(changed.replace(old,new),mtime=0))
        bad=compare(pin,2);assert bad["savedField"]=="unclassified" and bad["afterRaw"] is None
        peer.write_bytes(color.read_bytes())
        adjacent=compare(pin,2);assert adjacent["afterRaw"] is None and not adjacent["fullyAccountedFor"]
        compare("0"*64,1)
        peer.write_bytes(b"bad gzip");compare(pin,1)
    src.write_bytes(color.read_bytes());peer.write_bytes(audio.read_bytes());compare(B["OTHER_STAGE"],1)
print("PASS: 7 levels/balances on renamed authentic project copies; exact and repacked originals; unrelated edits with/without known change, wrong owners, unrelated stages, stale pins, corrupt containers and unknown source refused; read-only.")
