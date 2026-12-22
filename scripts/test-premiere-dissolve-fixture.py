#!/usr/bin/env python3
"""Offline component tests, never Adobe-native evidence. FFmpeg framesync N starts at one."""
import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest
import xml.etree.ElementTree as ET

script = Path(__file__).with_name("premiere-dissolve-fixture.py")
spec = importlib.util.spec_from_file_location("fixture", script)
f = importlib.util.module_from_spec(spec)
spec.loader.exec_module(f)


class Calibration(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory()
        cls.d = Path(cls.temp.name) / "media"
        f.create(cls.d)

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def render(self, name, weight="clip((N-25)/24,0,1)", hold=18):
        path = self.d / (name + ".mov")
        graph = (f"[0:v]trim=start_frame=4,setpts=PTS-STARTPTS,format=gray[a];"
                 f"[1:v]tpad=start={hold}:start_mode=clone,format=gray[b];"
                 f"[a][b]blend=all_expr='A*(1-({weight}))+B*({weight})',format=rgb24[out]")
        subprocess.run(["ffmpeg", "-v", "error", "-nostdin", "-n", "-threads", "1", "-i", str(self.d/"A.mov"),
                        "-threads", "1", "-i", str(self.d/"B.mov"), "-filter_complex_threads", "1",
                        "-filter_complex", graph, "-map", "[out]", "-frames:v", "72", "-an", "-c:v", "png",
                        "-threads", "1", str(path)], check=True)
        return path

    def test_sentinels_and_handles(self):
        t = ET.parse(self.d/"center.xml").find("./sequence/media/video/track")
        self.assertEqual([x.tag for x in t], ["clipitem", "transitionitem", "clipitem"])
        self.assertEqual([t[0].findtext("end"),t[2].findtext("start")],["-1","-1"])
        self.assertEqual([t[1].findtext(k) for k in ("alignment","cutPointTicks","start","end")],
                         ["center","101606400000","24","49"])
        self.assertEqual([int(t[i].findtext("out"))-int(t[i].findtext("in")) for i in (0,2)], [49,48])

    def test_component_and_negative_controls(self):
        good = self.render("good")
        w = f.check(f.decoded(good))
        self.assertLess(w[24], 0.03)
        self.assertLess(abs(w[36]-0.5), 0.02)
        self.assertGreater(w[48], 0.97)
        for name, kwargs, msg in [
                ("hard-cut", {"weight":"gte(N,37)"}, "missing or non-monotone"),
                ("wrong-handle", {"hold":19}, "source handle"),
                ("early", {"weight":"clip((N-22)/24,0,1)"}, "outside declared"),
                ("reverse", {"weight":"1-clip((N-25)/24,0,1)"}, "outside declared")]:
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, msg):
                f.check(f.decoded(self.render(name, **kwargs)))
        same = self.render("same")
        self.assertEqual(subprocess.run(["python3", str(script), "check", str(same), "--reference", str(good)],
                                       capture_output=True).returncode, 0)
        curve = self.render("curve", weight="pow(clip((N-25)/24,0,1),2)")
        f.check(f.decoded(curve))
        r = subprocess.run(["python3", str(script), "check", str(curve), "--reference", str(good)], capture_output=True)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn(b"RGB picture mismatch",r.stderr)


if __name__ == "__main__":
    unittest.main()
