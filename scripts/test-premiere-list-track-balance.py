"""Supply the pinned Audio and Color lesson projects and an existing scratch directory."""
import argparse
import gzip
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET

LIST=Path(__file__).resolve().with_name("premiere-list-scratch-controls.py")
TRACK="9d2edb31-b9b7-4c8f-81c0-845103ecfd36"
AUDIO="0f84de1069e7d0f3d7cc73f95739c0a6094dfc58303aa4e4cba7a1965831bb4b"
COLOR="935a0b9e9ad0c63e7dc20a9c14b8ca5571db290c6a2219e065e6d3c079d115ca"
sha=lambda b:hashlib.sha256(b).hexdigest()


def main():
    p=argparse.ArgumentParser();p.add_argument("audio",type=Path);p.add_argument("color",type=Path);p.add_argument("work",type=Path);a=p.parse_args()
    raw,other=a.audio.read_bytes(),a.color.read_bytes()
    assert sha(raw)==AUDIO and sha(other)==COLOR
    with tempfile.TemporaryDirectory(dir=a.work) as tmp:
        d=Path(tmp);source=d/"lesson with spaces.prproj";out=d/"VGit-scratch-A2.prproj"
        def scan(pin=None,status=0):
            files=set(d.iterdir());stamp=source.stat().st_mtime_ns;b=source.read_bytes()
            cmd=[sys.executable,str(LIST),str(source)]+(["--reviewed-sha256",pin] if pin else [])
            r=subprocess.run(cmd,capture_output=True,text=True,timeout=20);assert r.returncode==status,r.stderr
            assert files==set(d.iterdir()) and source.read_bytes()==b and source.stat().st_mtime_ns==stamp
            return json.loads(r.stdout)["candidates"] if not status else None
        source.write_bytes(raw)
        baseline=scan();assert len(baseline)==1 and "scratchArgvTemplate" not in baseline[0] and "verifyArgvTemplate" not in baseline[0]
        rows=scan(AUDIO);assert len(rows)==1;r=rows[0]
        assert (r["ownerKind"],r["trackUID"],r["trackIndex"],r["componentObjectID"],r["parameterObjectID"])==("track",TRACK,1,"420","465")
        assert r["parameter"]=="Balance" and r["savedValue"]==r["savedCurrentValue"]=="0.5"
        assert r["allowedTargets"]==["0.25","0.75"] and "clipObjectID" not in r and "clipSlot" not in r and "chainObjectID" not in r
        cmd=r["scratchArgvTemplate"];exe=LIST.parent/cmd[1].split("/")[-1]
        for target in r["allowedTargets"]:
            args=[sys.executable,str(exe),*[str(out) if v.startswith("<NEW_SIBLING") else target if v=="<NEW_RAW_BALANCE>" else v for v in cmd[2:]]]
            w=subprocess.run(args,capture_output=True,text=True);assert w.returncode==0,w.stderr
            verify=r["verifyArgvTemplate"]
            v_args=[sys.executable,str(exe),*[str(out) if x.startswith("<NEW_SIBLING") else target if x=="<NEW_RAW_BALANCE>" else x for x in verify[2:]]]
            mt=out.stat().st_mtime_ns
            v=subprocess.run(v_args,capture_output=True,text=True);assert v.returncode==0 and out.stat().st_mtime_ns==mt,v.stderr
            assert json.loads(w.stdout)==json.loads(v.stdout) and source.read_bytes()==raw
            out.unlink()
        args[2]="edit";args[args.index("--track-uid")+1]="another-track";w=subprocess.run(args,capture_output=True,text=True)
        assert w.returncode!=0 and not out.exists()
        source.write_bytes(other)
        tree=ET.fromstring(gzip.decompress(other))
        assert any(n.findtext("Name")=="Left" and n.findtext("Keyframes") for n in tree.findall("AudioComponentParam"))
        assert not [r for r in scan(COLOR) if r["parameter"] in {"Left","Balance"}]
        scan(AUDIO,1)
        source.write_bytes(gzip.compress(gzip.decompress(raw),mtime=0))
        assert sha(source.read_bytes())!=AUDIO
        assert not [r for r in scan(sha(source.read_bytes())) if r["parameter"]=="Balance"]
    print("PASS: A2 track-only discovery; both allowed raw targets edited and verified separately; adjacent A2 Color stage with animated Left, other track, stale or repacked source refused; listing wrote nothing.")

if __name__=="__main__":main()
