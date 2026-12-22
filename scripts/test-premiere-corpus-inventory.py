#!/usr/bin/env python3
"""Small deterministic controls for the saved-record report, no Adobe or fixture download."""
import gzip
from hashlib import sha256
from pathlib import Path
import runpy
import tempfile
import unittest

api = runpy.run_path(str(Path(__file__).with_name("inventory-premiere-corpus.py")))


class InventoryControls(unittest.TestCase):
    def test_actual_bytes_required(self):
        data = b"abc"
        lock = {"sha256": sha256(data).hexdigest(), "size": len(data)}
        with tempfile.TemporaryDirectory() as d:
            path = Path(d) / "sample.prproj"
            for wrong in (b"version https://git-lfs.github.com/spec/v1", b"xbc"):
                path.write_bytes(wrong)
                with self.assertRaises(ValueError):
                    api["pinned_bytes"](path, lock)
            path.write_bytes(data)
            self.assertEqual(api["pinned_bytes"](path, lock), data)

    def test_owned_record_not_pointer_or_start_keyframe(self):
        xml = b"<PremiereData><VideoTransitionTrackItem ObjectRef='1'/><StartKeyframe>v</StartKeyframe></PremiereData>"
        item = api["inspect"](gzip.compress(xml))
        self.assertNotIn("picture transition track items", item["features"])
        self.assertNotIn("filled keyframe records", item["features"])
        xml = b"<PremiereData><VideoTransitionTrackItem ObjectID='1'/><Keyframes>a;b;</Keyframes></PremiereData>"
        item = api["inspect"](gzip.compress(xml))
        self.assertIn("picture transition track items", item["features"])
        self.assertIn("filled keyframe records", item["features"])


if __name__ == "__main__":
    unittest.main()
