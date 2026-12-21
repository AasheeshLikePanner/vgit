#!/usr/bin/env python3
"""Focused CLI controls for optional first-frame rejection."""
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


# Leave source checkouts clean for the reproducible packaging check.
sys.dont_write_bytecode = True
SCRIPT = Path(__file__).with_name("compare-premiere-review.py")
SPEC = importlib.util.spec_from_file_location("review_comparator", SCRIPT)
REVIEW = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(REVIEW)


@unittest.skipUnless(shutil.which("ffmpeg") and shutil.which("ffprobe"), "FFmpeg tools required")
class PrefixControls(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory(prefix="vgit-prefix-test-")
        cls.addClassCleanup(temp.cleanup)
        cls.dir = Path(temp.name)
        cls.ref = cls.dir / "reference.mp4"
        cls.first = cls.dir / "first.mp4"
        cls.last = cls.dir / "last.mp4"
        command = ["ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i",
                   "color=c=navy:s=160x90:r=24:d=1", "-filter_complex_threads", "1", "-filter_complex",
                   "[0:v]split=3[ref][a][b];[a]drawbox=x=8:y=8:w=24:h=24:color=white:t=fill:enable='eq(n,0)'[first];"
                   "[b]drawbox=x=8:y=8:w=24:h=24:color=white:t=fill:enable='eq(n,23)'[last]"]
        for name, target in [("ref", cls.ref), ("first", cls.first), ("last", cls.last)]:
            command += ["-map", f"[{name}]", "-c:v", "libx264", "-threads:v", "1",
                        "-preset", "ultrafast", "-g", "1", "-bf", "0", "-movflags", "+faststart", str(target)]
        subprocess.run(command, check=True, timeout=30)
        cls.good = cls.dir / "same.mp4"
        shutil.copyfile(cls.ref, cls.good)
        packets = json.loads(subprocess.check_output(["ffprobe", "-v", "error", "-select_streams", "v:0",
                                                    "-show_entries", "packet=pos,size", "-of", "json", cls.ref],
                                                   timeout=30))["packets"]
        assert len(packets) == 24
        for case, packet in [("corrupt-prefix", packets[0]), ("corrupt-suffix", packets[-1])]:
            payload = bytearray(cls.ref.read_bytes())
            start = int(packet["pos"])
            # MP4 H.264 stores length-prefixed units. Break the selected sample
            # while leaving the stream headers, other samples and timings alone.
            assert int(packet["size"]) >= 4
            payload[start:start+4] = b"\xff" * 4
            (cls.dir / (case + ".mp4")).write_bytes(payload)

    def run_cli(self, other, fast=False):
        args = [sys.executable, "-B", str(SCRIPT), "--distinct-files", "--timeout", "30"]
        if fast:
            args.append("--fast-reject")
        return subprocess.run(args + [str(self.ref), str(other)], capture_output=True, text=True, timeout=90)

    def test_first_frame_report_matches_default(self):
        out = REVIEW.reject_first_frame(self.ref, self.first, 30)
        self.assertIsNotNone(out)
        self.assertEqual(out["packet_index"], 0)
        strict, fast = self.run_cli(self.first), self.run_cli(self.first, fast=True)
        self.assertEqual((strict.returncode, fast.returncode), (1, 1))
        self.assertEqual(json.loads(strict.stdout), json.loads(fast.stdout))

    def test_matching_prefix_does_not_pass_incomplete_comparison(self):
        for other, code in [(self.last, 1), (self.good, 0)]:
            with self.subTest(other=other):
                self.assertIsNone(REVIEW.reject_first_frame(self.ref, other, 30))
                result = self.run_cli(other, fast=True)
                self.assertEqual(result.returncode, code, result.stderr)
                output = json.loads(result.stdout)
                if code:
                    self.assertEqual(output["packet_index"], 23)
                else:
                    self.assertEqual(output["decoded_packets"], {"picture": 24})

    def test_malformed_prefix_and_suffix_still_report_input_failure(self):
        for case in ("corrupt-prefix", "corrupt-suffix"):
            with self.subTest(case=case):
                other = self.dir / (case + ".mp4")
                self.assertIsNone(REVIEW.reject_first_frame(self.ref, other, 30))
                strict, fast = self.run_cli(other), self.run_cli(other, fast=True)
                self.assertEqual((strict.returncode, fast.returncode), (2, 2), strict.stdout + fast.stdout)
                self.assertEqual((strict.stdout, fast.stdout), ("", ""))

    def test_prefix_timeout_is_inconclusive(self):
        with patch.object(REVIEW, "metadata", side_effect=subprocess.TimeoutExpired("ffprobe", 1)):
            self.assertIsNone(REVIEW.reject_first_frame(self.ref, self.first, 1))


if __name__ == "__main__":
    unittest.main(verbosity=2)
