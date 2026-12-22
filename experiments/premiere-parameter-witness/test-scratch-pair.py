import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

CLI=Path(__file__).with_name("check-scratch-pair.py")

@unittest.skipUnless(hasattr(os,"O_NOFOLLOW"),"POSIX only")
class PairTest(unittest.TestCase):
    def setUp(self):
        t=tempfile.TemporaryDirectory();self.addCleanup(t.cleanup)
        self.root=Path(t.name).resolve()
        self.a=self.root/"a.prproj"; self.b=self.root/"VGit-scratch-a.prproj"
        self.a.write_bytes(b"source");self.b.write_bytes(b"source")
        self.h=hashlib.sha256(b"source").hexdigest()
    def runcheck(self, expected, *opts):
        r=subprocess.run([sys.executable,str(CLI),str(self.a),str(self.b),*opts],capture_output=True,text=True)
        self.assertEqual(r.returncode,expected,r.stderr)
        return json.loads(r.stdout) if not expected else None
    def test_pair(self):
        self.assertEqual(self.runcheck(0)["sourceSHA256"],self.h)
        self.b.write_bytes(b"scratch edit")
        self.assertFalse(self.runcheck(0,"--baseline-sha256",self.h)["nativeEditVerified"])
    def test_unchanged_or_changed_source_refused(self):
        self.runcheck(1,"--baseline-sha256",self.h)
        self.a.write_bytes(b"wrong");self.runcheck(1,"--baseline-sha256",self.h);self.runcheck(1)
    def test_aliases(self):
        self.b.unlink();self.b.symlink_to(self.a);self.runcheck(1)
        self.b.unlink();os.link(self.a,self.b);self.runcheck(1)
    def test_linked_source_or_not_disposable(self):
        sibling=self.root/"hidden";os.link(self.a,sibling);self.runcheck(1);sibling.unlink()
        self.b=self.root/"non-scratch.prproj";self.b.write_bytes(b"source");self.runcheck(1)
    def test_not_regular(self):
        self.b.unlink();os.mkfifo(self.b);self.runcheck(1)

if __name__=="__main__":
    unittest.main()
