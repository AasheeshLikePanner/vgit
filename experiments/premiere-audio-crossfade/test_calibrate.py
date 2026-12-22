import array
from pathlib import Path
import subprocess
import tempfile
import unittest
import wave
import sys
import os
from calibrate import analyze


class Calibrate(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.dir=Path(self.temp.name)
        self.left,self.right=(self.dir/"left.wav", self.dir/"right.wav")
        for j,p,frequencies,src in ((0,self.left,(231,379),os.getenv("VGIT_FADE_LEFT")),
                                    (1,self.right,(407,613),os.getenv("VGIT_FADE_RIGHT"))):
            if src:
                ff("-ss", "0.25", "-i",src,"-map","0:a:0","-t","1.5","-ar","48000",
                   "-ac","2","-af","volume=0.35","-map_metadata","-1","-map_chapters","-1","-c:a","pcm_s16le",p)
            else:
                f,g=frequencies
                ff("-f","lavfi","-i",f"aevalsrc=0.20*sin(2*PI*{f}*t)|0.16*sin(2*PI*{g}*t):s=48000:d=1.5","-c:a","pcm_s16le",p)

    def fade(self,curve):
        # Separate single-input FFmpeg envelopes avoid multi-input acrossfade's
        # early-EOF scheduling in FFmpeg 7.1.6. No retry/padding/trim to hide a
        # short reference: every input and output must have its exact length.
        n=48000
        left,right=self.dir/"left-envelope.wav",self.dir/"right-envelope.wav"
        ff("-i",self.left,"-af",f"afade=t=out:ss=24000:ns={n}:curve={curve}",
           "-c:a","pcm_s16le",left)
        ff("-i",self.right,"-af",f"afade=t=in:ss=0:ns={n}:curve={curve}",
           "-c:a","pcm_s16le",right)
        def load(path):
            with wave.open(str(path),"rb") as w:
                self.assertEqual((w.getnframes(),w.getnchannels(),w.getsampwidth(),w.getframerate()),
                                 (72000,2,2,48000),f"bad fixture {path.name}")
                a=array.array("h");a.frombytes(w.readframes(72000))
                self.assertEqual(len(a),144000)
                if sys.byteorder!="little":a.byteswap()
                return a
        a,b=load(left),load(right)
        wet=array.array("h")
        for x,y in zip(a[-2*n:],b[:2*n]):
            total=x+y
            self.assertTrue(-32767<total<32767,"reference calibration mix clipped")
            wet.append(total)
        mix=a[:-2*n]+wet+b[2*n:]
        self.assertEqual(len(mix),192000)
        if sys.byteorder!="little":mix.byteswap()
        out=self.dir/(curve+".wav")
        with wave.open(str(out),"wb") as w:
            w.setparams((2,2,48000,96000,"NONE","not compressed"))
            w.writeframes(mix.tobytes())
        return out

    def test_controls(self):
        for curve,want in (("tri","linear"),("qsin","sine_cosine"),("squ","square_root")):
            out=self.fade(curve)
            got=analyze(self.left,self.right,out,48000)
            self.assertEqual(set(got["matches"]),{want},got)
            print(f"{curve}: {want}, max error {min(got['max_error_s16'][want].values())}")
        log=self.fade("exp")
        self.assertEqual(analyze(self.left,self.right,log,48000)["matches"],{})
        nominal=self.fade("tri")
        # A previous reference generator occasionally exited zero but emitted a
        # header-only WAV or just 5,248 frames instead of the required 96,000.
        # Those are well-formed WAV files, not valid measurement references.
        for size,reason in ((0,"ten-second"),(5248,"duration")):
            short=self.dir/("truncated-"+str(size)+".wav")
            with wave.open(str(short),"wb") as w:
                w.setparams((2,2,48000,size,"NONE","not compressed"))
                w.writeframes(bytes(4*size))
            with self.assertRaisesRegex(ValueError,reason):
                analyze(self.left,self.right,short,48000)

        with self.assertRaisesRegex(ValueError,"duration"):
            analyze(self.left,self.right,nominal,47999)
        for mode in ("swap","delay","glitch","mono"):
            out=self.dir/(mode+".wav")
            if mode=="mono":
                ff("-i",nominal,"-ac","1",out)
                with self.assertRaisesRegex(ValueError,"stereo"):analyze(self.left,self.right,out,48000)
                continue
            with wave.open(str(nominal),"rb") as w:
                param=w.getparams();a=array.array("h");a.frombytes(w.readframes(w.getnframes()))
            if mode=="swap":
                a[0::2],a[1::2]=a[1::2],a[0::2]
            elif mode=="delay":
                a[2:]=a[:-2];a[:2]=array.array("h",[0,0])
            else:a[96000]=10000 if a[96000]<5000 else -10000
            with wave.open(str(out),"wb") as w:w.setparams(param);w.writeframes(a.tobytes())
            with wave.open(str(out),"rb") as w: self.assertEqual(w.getnframes(),96000,(mode,w.getparams(),len(a),param))
            if mode=="glitch":self.assertEqual(analyze(self.left,self.right,out,48000)["matches"],{})
            else:
                with self.assertRaisesRegex(ValueError,"dry samples"):analyze(self.left,self.right,out,48000)
        same=self.dir/"same.wav"
        for file,n in ((self.left,72000),(self.right,72000),(same,96000)):
            with wave.open(str(file),"wb") as w:
                w.setparams((2,2,48000,n,"NONE","not compressed"))
                w.writeframes(array.array("h",[500,800]*n).tobytes())
        with self.assertRaisesRegex(ValueError,"too similar"):analyze(self.left,self.right,same,48000)


def ff(*args):
    command=["ffmpeg","-nostdin","-v","error","-y","-filter_complex_threads","1","-filter_threads","1"]
    for arg in args:
        if arg=="-i": command.extend(["-threads","1"])
        command.append(str(arg))
    subprocess.run(command,check=True)


if __name__ == "__main__":
    unittest.main()
