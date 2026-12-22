import argparse
import gzip
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET

CLI=Path(__file__).resolve().with_name("premiere-list-scratch-controls.py")
REPO=CLI.parent.parent
sha=lambda x:hashlib.sha256(x).hexdigest()


def main():
    p=argparse.ArgumentParser();p.add_argument("creators",type=Path);p.add_argument("models",type=Path);p.add_argument("work",type=Path);a=p.parse_args()
    fixtures=[(a.creators/"震動01/震動效果.prproj","f22582eb831505f86da70d0cb078e62e36f17477055ee3b6eb3615a162d527a2",3),
              (a.creators/"遮罩練習/遮罩練習01.prproj","b31a5cd9a139f4c4529485abdb57c99df83b6546bff072548ebffb01d2fb145f",6),
              (a.creators/"進度條/DEMO.prproj","0d5e9ecfd9818360ad35937b416c854fd26aa6c47d748bee704fe52b7e289e7b",10),
              (a.models/"81_blend_modes.prproj","97f4c0c6ebbdb9c5416c466bda0c4be9531383231d013332cac55b2255c4e69a",25),
              (a.models/"67_lumetri_exposure.prproj","d8cd36c51001fa7b4a0a0a8edce4f0999f4ce4394b02df5c430f850d29a796fe",1),
              (a.models/"10_audio_volume.prproj","2ff3d1f23c7f0ff9e209d8fb92f120db8cd4781491ebc5a5a40e03ba9be689a4",1),
              (a.models/"09_keyframes.prproj","2f344e42fbdddf0ebc495488c84de02c926926ba968b583a1c5af2f0d15d755f",0)]
    with tempfile.TemporaryDirectory(dir=a.work) as t:
        d=Path(t);source=d/"project with spaces.prproj";out=d/"VGit-scratch-control.prproj"
        def scan(pin=None,status=0):
            before=set(d.iterdir()); old=source.read_bytes(); mt=source.stat().st_mtime_ns
            args=[sys.executable,str(CLI),str(source)]
            if pin is not None:args+=["--reviewed-sha256",pin]
            r=subprocess.run(args,capture_output=True,text=True,timeout=20)
            assert r.returncode==status,(r.stdout,r.stderr)
            assert before==set(d.iterdir()) and source.read_bytes()==old and source.stat().st_mtime_ns==mt
            return json.loads(r.stdout) if not status else None
        tested=set()
        for i,(file,pin,count) in enumerate(fixtures):
            shutil.copyfile(file,source);assert sha(source.read_bytes())==pin
            r=scan();rows=r["candidates"];assert len(rows)==count,(file,len(rows))
            assert all("scratchArgvTemplate" not in row and "verifyArgvTemplate" not in row for row in rows)
            assert r["schema"]=="vgit.premiere-scratch-controls.v1"
            assert not r["nativeRenderVerified"] and not r["nativeReopenVerified"]
            rows=scan(pin)["candidates"]
            for row in rows:
                kind=row["parameter"];assert all(row[k] for k in ["sequenceUID","trackUID","clipObjectID","componentObjectID","parameterObjectID"])
                if kind in tested:continue
                def invoke(template,expected=0):
                    cmd=row[template];args=[sys.executable,str(REPO/cmd[1]),*[str(out) if v.startswith("<NEW_SIBLING") else
                          "0.5" if v=="<NEW_RAW_LEVEL>" else
                          ("0.125:0.375" if kind in ("Position","Anchor Point") else "25") if v=="<NEW_VALUE>" else v for v in cmd[2:]]]
                    proc=subprocess.run(args,capture_output=True,text=True,timeout=20)
                    assert proc.returncode==expected,(kind,proc.stderr)
                assert row["savedValueUnit"]
                invoke("verifyArgvTemplate",1);assert not out.exists()
                invoke("scratchArgvTemplate"); assert out.is_file() and sha(source.read_bytes())==pin
                content=out.read_bytes();mt=out.stat().st_mtime_ns
                invoke("verifyArgvTemplate");assert out.read_bytes()==content and out.stat().st_mtime_ns==mt
                unrelated=gzip.decompress(content).replace(b"</PremiereData>",b"<!-- unexpected -->\n</PremiereData>")
                assert unrelated!=gzip.decompress(content)
                out.write_bytes(gzip.compress(unrelated,mtime=0));bad=out.read_bytes()
                invoke("verifyArgvTemplate",1);assert out.read_bytes()==bad and sha(source.read_bytes())==pin
                out.unlink();tested.add(kind)
            if i==0:assert {r["parameter"] for r in rows}=={"Scale","Rotation","Anchor Point"}
            if i==2:assert not any(r["parameter"] in ("Scale","Position") and r["clipObjectID"]=="149" for r in rows)
        assert tested=={"Scale","Rotation","Position","Anchor Point","Opacity","Exposure","Level"}
        scan("b"*64,1)
        for flavor in ("locked","duplicate-slot","unrecognized-private","duplicate-id"):
            root=ET.fromstring(gzip.decompress(fixtures[0][0].read_bytes()))
            if flavor=="locked":root.find("VideoClipTrack/ClipTrack/Track/IsLocked").text="true"
            elif flavor=="duplicate-slot":
                table=root.find("VideoComponentChain[@ObjectID='72']/ComponentChain/Components")
                ET.SubElement(table,"Component",{"Index":table[0].get("Index"),"ObjectRef":"999"})
            elif flavor=="unrecognized-private":root.find("VideoFilterComponent[@ObjectID='85']/PremiereFilterPrivateData").text="AAA="
            else:ET.SubElement(root,"Unrecognized",{"ObjectID":"85"})
            source.write_bytes(gzip.compress(b'<?xml version="1.0" encoding="UTF-8"?>\n'+ET.tostring(root),mtime=0))
            if flavor=="duplicate-id":scan(status=1)
            else:assert not scan()["candidates"],flavor
    print("PASS: 46 candidates in 7 genuine projects; all 7 parameter argument templates parsed and edited disposable copies; stale SHA, unknown, duplicate, locked and animated controls refused. Listing made no writes.")


if __name__=="__main__": main()
