#!/usr/bin/env python3
"""Exercise two real MP4 joins to one destination, paused at the final publish."""
import argparse
import os
from pathlib import Path
import shutil
import subprocess
import time

p = argparse.ArgumentParser(description=__doc__)
p.add_argument("vgit", type=Path)
p.add_argument("timeline_generator", type=Path)
p.add_argument("work", type=Path)
p.add_argument("--expect-legacy", action="store_true")
args = p.parse_args()
vgit, gen, root = (x.resolve() for x in (args.vgit,args.timeline_generator,args.work))
root.mkdir()
case=root/"project"
subprocess.run(["python3",gen,case],check=True)
for c in (["init","base.xml"], ["save"], ["render","-o","warm.mp4"]):
    subprocess.run([vgit,*c],cwd=case,check=True)
ffmpeg=shutil.which("ffmpeg")
assert ffmpeg
fake=root/"ffmpeg"
fake.write_text("""#!/usr/bin/env python3
import os
from pathlib import Path
import subprocess,sys,time
argv = sys.argv[1:]
real = os.environ['VGIT_REAL_FFMPEG']
rc = subprocess.run([real,*argv]).returncode
if rc == 0 and 'concat' in argv and os.environ.get('VGIT_JOIN_ROLE') == 'fail':
    sys.exit(91)
if rc == 0 and 'concat' in argv and os.environ.get('VGIT_JOIN_ROLE') == 'first':
    root=Path(os.environ['VGIT_JOIN_DIR'])
    (root/'join.ready').write_text(argv[-1])
    deadline=time.monotonic()+60
    while not (root/'join.release').exists():
        if time.monotonic()>deadline:
            sys.exit(88)
        time.sleep(.05)
sys.exit(rc)
""")
fake.chmod(0o700)
env=dict(os.environ,PATH=str(root)+os.pathsep+os.environ["PATH"],VGIT_REAL_FFMPEG=ffmpeg,VGIT_JOIN_DIR=str(root))
render=[vgit,"render","-o","same.mp4"]
with (root/"first.stdout").open("wb") as fo,(root/"first.stderr").open("wb") as fe:
    first=subprocess.Popen(render,cwd=case,env=dict(env,VGIT_JOIN_ROLE="first"),stdout=fo,stderr=fe)
    try:
        limit=time.monotonic()+45
        while not (root/"join.ready").exists():
            assert first.poll() is None, (root/"first.stderr").read_text()
            assert time.monotonic()<limit, "first FFmpeg did not reach final publish"
            time.sleep(.05)
        second=subprocess.run(render,cwd=case,env=dict(env,VGIT_JOIN_ROLE="second"),capture_output=True,text=True,timeout=45)
        assert second.returncode==0,second.stderr
        assert (case/"same.mp4").is_file()
        (root/"join.release").touch()
        rc=first.wait(timeout=30)
    finally:
        if first.poll() is None:
            (root/"join.release").touch()
            first.kill()
            first.wait()
if args.expect_legacy:
    assert rc != 0 and "no such file" in (root/"first.stderr").read_text().lower(), (rc,(root/"first.stderr").read_text())
    print("Legacy race reproduced: competing export took shared temp before first rename.")
else:
    assert rc==0,(rc,(root/"first.stderr").read_text())
    assert not list(case.glob(".vgit-export-*")),"leaked a private staging directory"
    print("Both joins published complete files independently; no common temp or leftover.")
    old_bytes=(case/"same.mp4").read_bytes()
    failure=subprocess.run(render,cwd=case,env=dict(env,VGIT_JOIN_ROLE="fail"),capture_output=True,text=True,timeout=45)
    assert failure.returncode!=0 and "joining pieces" in failure.stderr,failure.stderr
    assert (case/"same.mp4").read_bytes()==old_bytes,"failed join replaced the existing MP4"
    assert not list(case.glob(".vgit-export-*")),"failed join leaked private staging"
    print("Injected mux failure preserved destination bytes and cleaned its staging directory.")
b=subprocess.check_output(["ffmpeg","-v","error","-i",case/"same.mp4","-vf","scale=1:1","-f","rawvideo","-pix_fmt","rgb24","-"])
assert len(b)==150 and all(b[i]>240 for i in range(0,75,3)) and all(b[i]>240 for i in range(77,150,3)), len(b)
print("Published result decodes to exact 25 red and 25 blue frames.")
