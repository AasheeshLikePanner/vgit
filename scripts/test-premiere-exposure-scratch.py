import gzip
from concurrent.futures import ThreadPoolExecutor
import json
import os
import runpy
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock
import xml.etree.ElementTree as ET

@unittest.skipUnless(os.environ.get("VGIT_LUMETRI_FIXTURE"),"set VGIT_LUMETRI_FIXTURE to pinned real project")
class Exposure(unittest.TestCase):
    def setUp(self):
        tmp=tempfile.TemporaryDirectory();self.addCleanup(tmp.cleanup)
        self.src=Path(tmp.name,"original.prproj")
        self.out=Path(tmp.name,"VGit-scratch-grade.prproj")
        shutil.copyfile(os.environ["VGIT_LUMETRI_FIXTURE"],self.src)
        self.raw=self.src.read_bytes()
    def invoke(self,mode="edit",expected=0,old="1",new="0"):
        p=subprocess.run([sys.executable,str(Path(__file__).with_name("premiere-exposure-scratch.py")),
            mode,str(self.src),"--scratch",str(self.out),"--expect",old,"--set",new],capture_output=True,text=True)
        self.assertEqual(p.returncode,expected,p.stderr)
        return json.loads(p.stdout) if not expected else None
    def test_one_byte_and_semantic_tree(self):
        r=self.invoke();self.assertEqual(self.invoke("verify"),r)
        a,b=map(gzip.decompress,(self.raw,self.out.read_bytes()))
        self.assertEqual(len(a),len(b));self.assertEqual([(i,x,y) for i,(x,y) in enumerate(zip(a,b)) if x!=y],[(135871,49,48)])
        orig,copy=map(ET.fromstring,(a,b));node=lambda x:x.find("VideoComponentParam[@ObjectID='190']/StartKeyframe")
        self.assertEqual(node(copy).text.split(",")[1],"0.")
        node(copy).text=node(orig).text;self.assertEqual(ET.tostring(orig),ET.tostring(copy))
        self.assertEqual(self.raw,self.src.read_bytes())
    def test_no_clobber(self):
        self.out.write_bytes(b"keep");self.invoke(expected=1);self.assertEqual(self.out.read_bytes(),b"keep")
        self.out.unlink();self.out.symlink_to(self.src);self.invoke(expected=1);self.assertEqual(self.src.read_bytes(),self.raw)
    def test_existing_hardlink_and_source_itself_are_never_destinations(self):
        os.link(self.src, self.out)
        self.invoke(expected=1)
        self.assertTrue(self.src.samefile(self.out))
        self.assertEqual(self.out.read_bytes(), self.raw)
        self.out.unlink()
        self.src.rename(self.out)
        self.src = self.out
        self.invoke(expected=1)
        self.assertEqual(self.src.read_bytes(), self.raw)

    def test_editor_resave_before_publication_refuses_without_clobber(self):
        # Model a normal editor Save As/replacement while the outgoing copy is
        # being flushed. A semantically identical file has a different byte pin.
        impl = runpy.run_path(str(Path(__file__).with_name("premiere-exposure-scratch.py")))
        dec = gzip.decompress(self.raw)
        offset = impl["confirm"](dec, "1.")
        changed = dec[:offset] + b"0" + dec[offset+1:]
        replacement = self.src.with_name("resave.prproj")
        replacement.write_bytes(gzip.compress(dec, mtime=1))
        saved_bytes = replacement.read_bytes()
        self.assertNotEqual(saved_bytes, self.raw)
        real_fsync = os.fsync
        def save_during_flush(fd):
            real_fsync(fd)
            os.replace(replacement, self.src)
        with mock.patch.object(os, "fsync", side_effect=save_during_flush):
            with self.assertRaisesRegex(ValueError, "Source changed"):
                impl["SHARED"]["publish_copy"](self.src, self.out, self.raw, changed)
        self.assertEqual(self.src.read_bytes(), saved_bytes)
        self.assertFalse(self.out.exists())
        self.assertEqual(list(self.src.parent.glob(".vgit-opacity-*")), [])

    def test_recompressed_new_scratch_verifies_xml_not_container_identity(self):
        report = self.invoke()
        decoded = gzip.decompress(self.out.read_bytes())
        self.out.write_bytes(gzip.compress(decoded, mtime=1))
        second = self.invoke("verify")
        self.assertNotEqual(report["scratchSHA256"], second["scratchSHA256"])
        self.assertEqual(report["maskedXmlSHA256"], second["maskedXmlSHA256"])
        self.assertEqual(second["changedXmlBytes"], 1)
        self.assertEqual(self.src.read_bytes(), self.raw)

    def test_unknown_source_or_stale_request(self):
        self.invoke(old="0",expected=2);self.invoke(new="2",expected=2)
        self.src.write_bytes(gzip.compress(gzip.decompress(self.raw),mtime=0));self.invoke(expected=1);self.assertFalse(self.out.exists())
    def test_external_candidate_drift(self):
        self.invoke();base=gzip.decompress(self.out.read_bytes())
        for before,after in [(b"<MatchName>AE.ADBE Lumetri",b"<MatchName>AE.ADBE LUMETRI"),
                             (b">dG11bAM",b">eG11bAM"),(b"<Name>Contrast",b"<Name>CONTRAST"),
                             (b"<StartKeyframe>",b"<MoreKeyframes>")]:
            self.assertIn(before,base)
            self.out.write_bytes(gzip.compress(base.replace(before,after,1),mtime=0));self.invoke("verify",expected=1)
    def test_concurrent_writers_exactly_one_wins(self):
        cmd=[sys.executable,str(Path(__file__).with_name("premiere-exposure-scratch.py")),
             "edit",str(self.src),"--scratch",str(self.out),"--expect","1","--set","0"]
        with ThreadPoolExecutor(max_workers=4) as pool:
            codes=list(pool.map(lambda _: subprocess.run(cmd,capture_output=True).returncode,range(4)))
        self.assertEqual(sorted(codes),[0,1,1,1]);self.invoke("verify")
        self.assertEqual(self.src.read_bytes(),self.raw)
    def test_unchanged_candidate_not_edit(self):
        self.out.write_bytes(self.raw);self.invoke("verify",expected=1)
    def test_no_wrong_destination(self):
        self.out=self.out.with_name("overwrite.prproj");self.invoke(expected=1);self.assertFalse(self.out.exists())

if __name__=="__main__":
    unittest.main()
