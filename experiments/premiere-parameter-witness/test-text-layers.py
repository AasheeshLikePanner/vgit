"""External public creator input required: VGIT_TEXT_PROJECT; no project data bundled."""
import base64
import gzip
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET

REF = os.environ.get("VGIT_TEXT_PROJECT")
CLI = Path(__file__).with_name("check-text-layers.py")


@unittest.skipUnless(REF, "set VGIT_TEXT_PROJECT to the pinned fade-in.prproj")
class TextLayers(unittest.TestCase):
    def setUp(self):
        self.t = tempfile.TemporaryDirectory()
        self.addCleanup(self.t.cleanup)
        self.path = Path(self.t.name, "candidate.prproj")
        self.root = ET.fromstring(gzip.decompress(Path(REF).read_bytes()))
        self.idx = {o.get("ObjectID"): o for o in self.root}

    def check(self, expected):
        self.path.write_bytes(gzip.compress(ET.tostring(self.root), mtime=0))
        p = subprocess.run([sys.executable, str(CLI), REF, str(self.path)], capture_output=True, text=True)
        self.assertEqual(p.returncode, expected, p.stdout + p.stderr)
        return json.loads(p.stdout)

    def change(self, fn, comp="78"):
        pid = self.idx[comp].find("Component/Params/Param[@Index='0']").get("ObjectRef")
        val = self.idx[pid].find("StartKeyframeValue")
        raw = base64.b64decode(val.text)
        doc = json.loads(raw[8:].decode("utf-16le"))
        fn(doc["mTextParam"])
        payload = json.dumps(doc, ensure_ascii=False, separators=(",", ":")).encode("utf-16le")
        val.text = base64.b64encode(len(payload).to_bytes(8, "little")+payload).decode("ascii")
        return self.check(1)

    def test_repack(self):
        r = self.check(0)
        self.assertEqual(r["sourceRecordsCompared"], 3)
        self.assertFalse(r["nativeRenderVerified"])
        self.assertFalse(r["nativeEditabilityVerified"])

    def test_changed_unicode_text_with_unmodified_label(self):
        r = self.change(lambda p: p["mStyleSheet"].update(mText="new title"))
        self.assertEqual(r["differencesByComponent"], {"78": ["text", "sourcePayloadBytes"]})
        self.assertFalse(r["otherParsedXmlChanged"])

    def test_empty_layer_still_compared(self):
        self.assertIn("81", self.change(lambda p: p["mStyleSheet"].update(mText="x"), "81")["differencesByComponent"])

    def test_run_size_only(self):
        r = self.change(lambda p: p["mStyleSheet"]["mFontSize"]["mParamValues"][2].__setitem__(1,30))
        self.assertEqual(r["differencesByComponent"]["78"], ["stylesAndDefaultRuns", "sourcePayloadBytes"])

    def test_box_width_only(self):
        r = self.change(lambda p: p.update(mWidth=423), "80")
        self.assertEqual(r["differencesByComponent"]["80"], ["textLayoutAndProperties", "sourcePayloadBytes"])

    def test_private_data(self):
        self.idx["78"].find("PremiereFilterPrivateData").text = "AQ=="
        r = self.check(1)
        self.assertFalse(r["differencesByComponent"])
        self.assertTrue(r["otherParsedXmlChanged"])

    def test_redirect(self):
        self.idx["78"].find("Component/Params/Param").set("ObjectRef", self.idx["80"].find("Component/Params/Param").get("ObjectRef"))
        self.check(2)

    def test_unrecognized_binary(self):
        raw = (4).to_bytes(8,"little")+b"abcd"
        self.idx["91"].find("StartKeyframeValue").text = base64.b64encode(raw).decode()
        self.check(2)

    def test_animated(self):
        self.idx["91"].find("IsTimeVarying").text = "true"
        self.check(2)

    def test_duplicate_json(self):
        data = '{"mVersion":1,"mVersion":2}'.encode("utf-16le")
        self.idx["91"].find("StartKeyframeValue").text = base64.b64encode(len(data).to_bytes(8,"little")+data).decode()
        self.check(2)


if __name__ == "__main__":
    unittest.main()
