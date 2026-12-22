#!/usr/bin/env python3
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.dont_write_bytecode=True
SCRIPT=Path(__file__).with_name("premiere-media-lock.py")
SPEC=importlib.util.spec_from_file_location("staged_lock",SCRIPT)
MOD=importlib.util.module_from_spec(SPEC);SPEC.loader.exec_module(MOD)

class LockTests(unittest.TestCase):
    def setUp(self):
        temp=tempfile.TemporaryDirectory(); self.addCleanup(temp.cleanup)
        self.home=Path(temp.name);self.root=self.home/"stage";self.root.mkdir()
        (self.root/"audio").mkdir()
        (self.root/"audio/a.wav").write_bytes(b"abcdefgh")
        (self.root/"v.mov").write_bytes(b"video")
        self.files=["v.mov","audio/a.wav"]

    def run_cli(self,code,args):
        result=subprocess.run([sys.executable,"-B",str(SCRIPT),"--root",self.root,*args],capture_output=True,text=True,timeout=10)
        self.assertEqual(result.returncode,code,result.stderr+result.stdout);return result.stdout

    def test_snapshot_and_order_independent_verify_reject_same_size_substitution(self):
        args=["--file",self.files[0],"--file",self.files[1]]
        contents=self.run_cli(0,args);manifest=self.home/"lock.json";manifest.write_text(contents)
        self.assertEqual(json.loads(contents)["files"][0]["sha256"],hashlib.sha256(b"abcdefgh").hexdigest())
        ordered=["--file",self.files[1],"--file",self.files[0],"--verify",manifest]
        self.assertTrue(json.loads(self.run_cli(0,ordered))["equal"])
        (self.root/"audio/a.wav").write_bytes(b"abcdefgi")
        self.assertEqual(json.loads(self.run_cli(1,ordered))["changed"],["audio/a.wav"])
        self.run_cli(2,["--file","v.mov","--verify",manifest])

    def test_links_parent_links_escapes_and_hardlink_aliases_refused(self):
        (self.root/"outside").symlink_to(self.home);(self.root/"alias").symlink_to(self.root/"v.mov")
        os.link(self.root/"v.mov", self.root/"hard")
        for paths in [["outside/stage/v.mov"],["alias"],["../v.mov"],["C:/source.mov"],["audio//a.wav"],["audio"],["v.mov","hard"],["v.mov","V.mov"]]:
            with self.subTest(paths=paths),self.assertRaises((OSError,ValueError)): MOD.snapshot(self.root,paths)

    def test_path_rebound_to_other_bytes_while_original_fd_is_open_rejected(self):
        real=os.read; swapped=False
        def replace(fd,n):
            nonlocal swapped
            data=real(fd,n)
            if not swapped:
                swapped=True
                b=self.root/"other";b.write_bytes(b"12345678");os.replace(b,self.root/"audio/a.wav")
            return data
        with patch.object(MOD.os,"read",side_effect=replace),self.assertRaisesRegex(ValueError,"changed"):
            MOD.snapshot(self.root,self.files)

    def test_tampered_record_keys_and_bool_size_never_prove_equality(self):
        data=MOD.snapshot(self.root,self.files);manifest=self.home/"lock.json"
        manifest.write_text(json.dumps(data).replace('"schema":','"schema":"other","schema":',1))
        with self.assertRaisesRegex(ValueError,"duplicate"):MOD.read_locked(manifest,sorted(self.files))
        data["files"][0]["bytes"]=True;manifest.write_text(json.dumps(data))
        with self.assertRaisesRegex(ValueError,"invalid lock record"):MOD.read_locked(manifest,sorted(self.files))

if __name__=="__main__":unittest.main(verbosity=2)
