"""Contract tests using three independent projects from the pinned public creator collection."""
import gzip
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET

SOURCE=os.environ.get("VGIT_CREATOR_MOTION_ROOT")
SAMPLES=[
 ("震動01/震動效果.prproj","f22582eb831505f86da70d0cb078e62e36f17477055ee3b6eb3615a162d527a2","62","85","96","99"),
 ("遮罩練習/遮罩練習01.prproj","b31a5cd9a139f4c4529485abdb57c99df83b6546bff072548ebffb01d2fb145f","137","349","464","467"),
 ("進度條/DEMO.prproj","0d5e9ecfd9818360ad35937b416c854fd26aa6c47d748bee704fe52b7e289e7b","161","248","325","328")]
sha=lambda b:hashlib.sha256(b).hexdigest()
CLI=Path(__file__).with_name("premiere-motion-scalar-scratch.py")


@unittest.skipUnless(SOURCE,"set VGIT_CREATOR_MOTION_ROOT to pinned creator fixture root")
class Motion(unittest.TestCase):
    def setUp(self):
        t=tempfile.TemporaryDirectory();self.addCleanup(t.cleanup)
        self.base=Path(t.name);self.src=self.base/"source.prproj";self.out=self.base/"VGit-scratch-output.prproj"
        self.load(0)
    def load(self,i):
        fn,h,clip,fx,param,rot=SAMPLES[i]
        shutil.copyfile(Path(SOURCE)/fn,self.src);self.orig=self.src.read_bytes(); self.assertEqual(sha(self.orig),h)
        self.args={"clip-id":clip,"effect-id":fx,"param-id":param,"parameter":"Scale","expect":"100","set":"75","sha256":h}
        self.rot=rot
    def invoke(self,status=0,mode="edit",**change):
        opts=self.args|change;cmd=[sys.executable,str(CLI),mode,str(self.src),"--scratch",str(self.out)]
        for k,v in opts.items():cmd+=["--"+k,v]
        p=subprocess.run(cmd,capture_output=True,text=True)
        self.assertEqual(p.returncode,status,p.stderr)
        return json.loads(p.stdout) if not status else None
    def test_six_real_edits_exact_bytes_and_independent_tree_diff(self):
        for i in range(3):
            self.load(i)
            for label,pid,expected,target in [("Scale",self.args["param-id"],"100","75"),("Rotation",self.rot,"0","-12.5")]:
                with self.subTest(project=i,parameter=label):
                    req={"parameter":label,"param-id":pid,"expect":expected,"set":target}
                    r=self.invoke(**req);self.assertEqual(self.invoke(mode="verify",**req),r)
                    a,b=map(gzip.decompress,(self.orig,self.out.read_bytes()))
                    first,last=r["untouchedPrefixBytes"],r["untouchedSuffixBytes"]
                    self.assertEqual(a[:first],b[:first]);self.assertEqual(a[-last:],b[-last:])
                    ra,rb=map(ET.fromstring,(a,b)); sel=f"VideoComponentParam[@ObjectID='{pid}']/StartKeyframe"
                    orig,copy=ra.find(sel),rb.find(sel)
                    self.assertEqual(float(copy.text.split(",")[1]),float(target))
                    copy.text=orig.text;self.assertEqual(ET.tostring(ra),ET.tostring(rb));self.out.unlink()
                    self.assertEqual(self.src.read_bytes(),self.orig)
    def test_actual_animated_scale_and_cached_scalar(self):
        self.load(1);self.invoke(1,**{"clip-id":"117","effect-id":"327","param-id":"427","expect":"166"})
        self.load(2);self.invoke(1,**{"clip-id":"149","effect-id":"235","param-id":"301","expect":"60"})
        self.assertFalse(self.out.exists())
    def test_bad_pin_or_target(self):
        for change in [{"sha256":"bad"},{"expect":"99"},{"param-id":self.rot},{"clip-id":"1"},{"effect-id":"1"},
                       {"set":"201"},{"set":"1e2"},{"set":"100"}]:
            self.invoke(1,**change);self.assertFalse(self.out.exists())
    def test_no_clobber_and_different_destination(self):
        self.out.write_bytes(b"keep");self.invoke(1);self.assertEqual(self.out.read_bytes(),b"keep")
        self.out.unlink();self.out.symlink_to(self.src);self.invoke(1);self.assertEqual(self.src.read_bytes(),self.orig)
    def mutate(self,fn):
        root=ET.fromstring(gzip.decompress(self.orig));fn(root)
        raw=gzip.compress(b'<?xml version="1.0" encoding="UTF-8"?>\n'+ET.tostring(root),mtime=0)
        self.src.write_bytes(raw);self.args["sha256"]=sha(raw)
    def test_input_is_not_a_hardcoded_fixture_digest(self):
        def rename(r):
            seq=next(q for q in r.findall("Sequence") if q.find(".//Name") is not None)
            seq.find(".//Name").text="Distinct scratch sequence name"
        self.mutate(rename);self.invoke();self.invoke(mode="verify")
    def test_new_sha_does_not_authorize_unknown_structure(self):
        from copy import deepcopy
        def extra_owner(r):
            e=r.find("VideoFilterComponent[@ObjectID='85']/Component/Params")
            e.append(deepcopy(e.find("Param[@Index='1']")))
        def wrong_blob(r):
            r.find("VideoFilterComponent[@ObjectID='85']/PremiereFilterPrivateData").text="AAA="
        def animation(r):
            ET.SubElement(r.find("VideoComponentParam[@ObjectID='96']"),"Keyframes").text="1,1."
        def unknown(r):
            ET.SubElement(r.find("VideoComponentParam[@ObjectID='96']"),"UnknownPrivate")
        for f in (extra_owner,wrong_blob,animation,unknown):
            self.mutate(f);self.invoke(1);self.assertFalse(self.out.exists())
    def test_same_number_elsewhere_does_not_validate_tampered_candidate(self):
        self.invoke();raw=gzip.decompress(self.out.read_bytes());path=raw.index(b"<TrackItem ");i=raw.index(b"Index=",path)+7
        self.out.write_bytes(gzip.compress(raw[:i]+b"9"+raw[i+1:],mtime=0));self.invoke(1,mode="verify")

if __name__=="__main__":
    unittest.main()
