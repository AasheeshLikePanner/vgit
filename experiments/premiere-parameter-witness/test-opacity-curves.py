"""Real saved project + in-memory isolated negative controls. Never modifies source."""
import gzip
import importlib.util
import os
import sys
import tempfile
import unittest
from pathlib import Path

sys.dont_write_bytecode=True
spec=importlib.util.spec_from_file_location("curvecheck",Path(__file__).with_name("check-opacity-curves.py"))
C=importlib.util.module_from_spec(spec);spec.loader.exec_module(C)

@unittest.skipUnless(os.getenv("VGIT_OPACITY_KEYFRAME_FIXTURE"),"pinned .prproj not supplied")
class Controls(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.src=Path(os.environ["VGIT_OPACITY_KEYFRAME_FIXTURE"])
        C.inspect(cls.src);cls.xml=gzip.decompress(cls.src.read_bytes())
    def candidate(self,before=None,after=None):
        data=self.xml
        if before is not None:
            self.assertEqual(data.count(before),1);data=data.replace(before,after)
        tmp=tempfile.TemporaryDirectory();self.addCleanup(tmp.cleanup)
        out=Path(tmp.name)/"negative.prproj";out.write_bytes(gzip.compress(data,mtime=123));return out
    def test_repacked_gzip_preserves_rows(self):
        r=C.inspect(self.src,self.candidate());self.assertTrue(r["saved_rows_equal"]);self.assertEqual(r["reference_key_ticks"],C.KNOTS)
    def test_one_tick_value_mode_and_hidden_curve_changes_are_independent(self):
        row=b"381024000000,75.,4,0,50,0.16666666666666666,0,0.33333333333333331;"
        for index,val,label in [(0,b"381024000001","tick"),(1,b"74.","value"),(2,b"5","saved mode token"),(5,b"0.15625","uninterpreted curve tokens")]:
            with self.subTest(i=index):
                fields=row.split(b",");fields[index]=val
                r=C.inspect(self.src,self.candidate(row,b",".join(fields)))
                self.assertEqual(r["differences"],[{"key_index":1,"fields":[label]}]);self.assertFalse(r["saved_rows_equal"])
    def test_source_slot_retarget_is_inconclusive_not_a_comparison(self):
        x=b'<Param Index="0" ObjectRef="171"/>';p=self.candidate(x,x.replace(b'171',b'172'))
        with self.assertRaisesRegex(ValueError,"structure outside"): C.inspect(self.src,p)
    def test_duplicate_tick_or_changed_reference_refused(self):
        p=self.candidate(b"381024000000,75.,4,",b"127008000000,75.,4,")
        with self.assertRaisesRegex(ValueError,"unordered"):C.inspect(self.src,p)
        with self.assertRaisesRegex(ValueError,"not the pinned"):C.inspect(p)

if __name__=="__main__":unittest.main(verbosity=2)
