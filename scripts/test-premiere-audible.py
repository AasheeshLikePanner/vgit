#!/usr/bin/env python3
"""Actual independent MOV encodes; no Adobe host or sample credentials required."""
import array
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import wave

SCRIPT = Path(__file__).with_name("compare-premiere-review.py")
RATE = 48000


class AudibleControls(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix="vgit-audible-control-")
        cls.addClassCleanup(cls.temp.cleanup)
        cls.root = Path(cls.temp.name)
        for name, level, swap in (("mix", 8192, False), ("swap", 8192, True), ("silent", 0, False), ("low", 1, False)):
            vals = array.array("h")
            for i in range(RATE):
                # Distinguishable square-wave cues with different periods on L/R.
                pair = [level * (1 if i//48 % 2 else -1), level * (1 if i//80 % 2 else -1)]
                vals.extend(reversed(pair) if swap else pair)
            if sys.byteorder != "little":
                vals.byteswap()
            with wave.open(str(cls.root / (name + ".wav")), "wb") as out:
                out.setparams((2, 2, RATE, 0, "NONE", "not compressed"))
                out.writeframes(vals.tobytes())
        for name, sound, shift, codec in (("ref","mix",37,"pcm_s16le"),("candidate","mix",37,"pcm_s16le"),
                                          ("moved","mix",38,"pcm_s16le"),("stereo","swap",37,"pcm_s16le"),
                                          ("other-codec","mix",37,"pcm_s24le"),("silent","silent",37,"pcm_s16le"),
                                          ("low","low",37,"pcm_s16le")):
            cls.encode(name, sound, shift, codec)

    @classmethod
    def encode(cls, name, sound, shift, codec):
        # Distinct invocations produce an authentic demux/decode path on each side.
        subprocess.run(["ffmpeg","-v","error","-nostdin","-f","lavfi","-i","color=c=navy:s=64x48:r=24:d=1",
                        "-i",str(cls.root/(sound+".wav")),"-map","0:v:0","-map","1:a:0","-c:v","png",
                        "-threads:v","1","-pix_fmt","rgb24","-af",f"asetpts=PTS+{shift}",
                        "-c:a",codec,"-movie_timescale",str(RATE),"-use_editlist","1",str(cls.root/(name+".mov"))],
                       check=True,timeout=30)

    def check(self, left, right, expected, *flags):
        proc=subprocess.run([sys.executable,"-B",str(SCRIPT),"--timeout","30",*flags,
                             self.root/(left+".mov"),self.root/(right+".mov")],capture_output=True,text=True,timeout=90)
        self.assertEqual(proc.returncode,expected,proc.stderr+proc.stdout)
        return json.loads(proc.stdout)

    def test_reference_and_independent_export_match_pcm_and_start_sample(self):
        report=self.check("ref","candidate",0,"--distinct-files","--require-audible")
        self.assertEqual(report["audio_minus_picture_start_samples"],"37")
        self.assertEqual(report["audio_minus_picture_start_seconds"],"37/48000")
        self.assertEqual(report["reference_audio"]["samples_per_channel"],RATE)
        self.assertAlmostEqual(report["reference_audio"]["rms_dbfs"],-12.0412,places=3)

    def test_one_sample_stream_shift_fails(self):
        report=self.check("ref","moved",1,"--require-audible","--fast-reject")
        a,b=report["reference"][1],report["candidate"][1]
        self.assertEqual((a["start_pts"],b["start_pts"],a["time_base"],b["time_base"]),(37,38,"1/48000","1/48000"))

    def test_same_rms_swapped_stereo_fails_decoded_audio(self):
        self.assertEqual(self.check("ref","stereo",1,"--require-audible")["stream"],"audio")

    def test_equivalent_pcm_different_codec_fails(self):
        report=self.check("ref","other-codec",1,"--require-audible")
        self.assertEqual(report["reference"][1]["codec_name"],"pcm_s16le")
        self.assertEqual(report["candidate"][1]["codec_name"],"pcm_s24le")

    def test_silence_and_below_floor_do_not_count_as_audible(self):
        for name in ("silent","low"):
            with self.subTest(name=name):
                report=self.check(name,name,1,"--require-audible","--fast-reject")
                self.assertFalse(report["reference_audio"]["meets_floor"])
                self.assertEqual(report["reference_audio"]["samples_per_channel"],RATE)
        self.assertTrue(self.check("silent","silent",0,"--require-audio")["equal"])


if __name__=="__main__":
    unittest.main(verbosity=2)
