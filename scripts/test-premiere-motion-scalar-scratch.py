"""Contract tests using three independent projects from the pinned public creator collection."""
import gzip
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET

SOURCE=os.environ.get("VGIT_CREATOR_MOTION_ROOT")
SAMPLES=[
 ("震動01/震動效果.prproj","f22582eb831505f86da70d0cb078e62e36f17477055ee3b6eb3615a162d527a2","62","85","96","99"),
 ("遮罩練習/遮罩練習01.prproj","b31a5cd9a139f4c4529485abdb57c99df83b6546bff072548ebffb01d2fb145f","137","349","464","467"),
 ("進度條/DEMO.prproj","0d5e9ecfd9818360ad35937b416c854fd26aa6c47d748bee704fe52b7e289e7b","161","248","325","328")]
sha=lambda b:hashlib.sha256(b).hexdigest()
CLI=Path(__file__).with_name("premiere-motion-scalar-scratch.py")


@unittest.skipUnless(SOURCE,"set VGIT_CREATOR_MOTION_ROOT to pinned creator fixture root")
class Motion(unittest.TestCase):
    def setUp(self):
        t=tempfile.TemporaryDirectory(dir=os.environ.get("VGIT_TEST_SCRATCH_DIR"));self.addCleanup(t.cleanup)
        self.base=Path(t.name);self.src=self.base/"source.prproj";self.out=self.base/"VGit-scratch-output.prproj"
        self.load(0)
    def load(self,i):
        fn,h,clip,fx,param,rot=SAMPLES[i]
        shutil.copyfile(Path(SOURCE)/fn,self.src);self.orig=self.src.read_bytes(); self.assertEqual(sha(self.orig),h)
        self.args={"clip-id":clip,"effect-id":fx,"param-id":param,"parameter":"Scale","expect":"100","set":"75","sha256":h}
        self.rot=rot
    def invoke(self,status=0,mode="edit",**change):
        opts=self.args|change;cmd=[sys.executable,str(CLI),mode,str(self.src),"--scratch",str(self.out)]
        for k,v in opts.items():cmd+=["--"+k,v]
        p=subprocess.run(cmd,capture_output=True,text=True)
        self.assertEqual(p.returncode,status,p.stderr)
        return json.loads(p.stdout) if not status else None
    def test_six_real_edits_exact_bytes_and_independent_tree_diff(self):
        for i in range(3):
            self.load(i)
            for label,pid,expected,target in [("Scale",self.args["param-id"],"100","75"),("Rotation",self.rot,"0","-12.5")]:
                with self.subTest(project=i,parameter=label):
                    req={"parameter":label,"param-id":pid,"expect":expected,"set":target}
                    r=self.invoke(**req);self.assertEqual(self.invoke(mode="verify",**req),r)
                    a,b=map(gzip.decompress,(self.orig,self.out.read_bytes()))
                    first,last=r["untouchedPrefixBytes"],r["untouchedSuffixBytes"]
                    self.assertEqual(a[:first],b[:first]);self.assertEqual(a[-last:],b[-last:])
                    ra,rb=map(ET.fromstring,(a,b)); sel=f"VideoComponentParam[@ObjectID='{pid}']/StartKeyframe"
                    orig,copy=ra.find(sel),rb.find(sel)
                    self.assertEqual(float(copy.text.split(",")[1]),float(target))
                    copy.text=orig.text;self.assertEqual(ET.tostring(ra),ET.tostring(rb));self.out.unlink()
                    self.assertEqual(self.src.read_bytes(),self.orig)
    def test_five_actual_static_point_edits_three_projects(self):
        cases=[(0,"Anchor Point","100","0.5:0.5","0.500:0.125"),
               (1,"Position","463","0.5:0.5","0.25:0.5"),
               (1,"Anchor Point","468","0.1041666641831398:0.5","0.25:0.5"),
               (2,"Position","324","0.5:0.31481480598449707","0.25:0.75"),
               (2,"Anchor Point","329","0.5:0.5","0.5:0.75")]
        for i,label,pid,old,new in cases:
            with self.subTest(project=i,parameter=label):
                self.load(i);req={"parameter":label,"param-id":pid,"expect":old,"set":new}
                r=self.invoke(**req);self.assertEqual(r,self.invoke(mode="verify",**req))
                a,b=map(gzip.decompress,(self.orig,self.out.read_bytes()))
                lo,tail=r["untouchedPrefixBytes"],r["untouchedSuffixBytes"]
                self.assertEqual(a[:lo],b[:lo]);self.assertEqual(a[-tail:],b[-tail:])
                self.assertEqual(a[lo:-tail].decode(),old)
                expected="0.5:0.125" if i==0 else new
                self.assertEqual(b[lo:-tail].decode(),expected)
                ra,rb=map(ET.fromstring,(a,b))
                xpath=f"PointComponentParam[@ObjectID='{pid}']/StartKeyframe"
                initial,reopened=ra.find(xpath),rb.find(xpath)
                row=reopened.text.split(",");self.assertEqual(row[1],expected)
                row[1]=old;reopened.text=",".join(row)
                self.assertEqual(ET.tostring(ra),ET.tostring(rb))
                self.assertEqual(self.orig,self.src.read_bytes());self.out.unlink()

    def test_refuse_animated_position_no_implicit_fallback_to_static_anchor(self):
        self.load(0)
        self.invoke(1,**{"parameter":"Position","param-id":"95","expect":"0.5:0.5","set":"0.25:0.5"})
        self.invoke(1,**{"parameter":"Position","param-id":"100","expect":"0.5:0.5","set":"0.25:0.5"})
        self.assertFalse(self.out.exists())

    def test_invalid_point_numeric_range_and_stale_expectation(self):
        self.load(2)
        for val in ("0.5","0.5:NaN","0.5:1.5","0.5:0.5:1","0.5:1e-2","0.5:-0.3"):
            self.invoke(1,**{"parameter":"Anchor Point","param-id":"329","expect":"0.5:0.5","set":val})
        self.invoke(1,**{"parameter":"Anchor Point","param-id":"329","expect":"0.5:0.501","set":"0.25:0.5"})
        self.assertFalse(self.out.exists())

    def test_unknown_tangents_or_cached_coordinates_refused_with_fresh_digest(self):
        self.load(0)
        for kind in ("suffix","cache","varying"):
            def mutate(r):
                node=r.find("PointComponentParam[@ObjectID='100']")
                if kind=="suffix":
                    k=node.find("StartKeyframe");k.text=k.text[:-1]+"1"
                elif kind=="cache":ET.SubElement(node,"CurrentValue").text="0.5:0.5"
                else:node.find("IsTimeVarying").text="true"
            self.mutate(mutate)
            self.invoke(1,**{"parameter":"Anchor Point","param-id":"100","expect":"0.5:0.5","set":"0.25:0.5"})
            self.assertFalse(self.out.exists())

    def test_actual_animated_scale_and_cached_scalar(self):
        self.load(1);self.invoke(1,**{"clip-id":"117","effect-id":"327","param-id":"427","expect":"166"})
        self.load(2);self.invoke(1,**{"clip-id":"149","effect-id":"235","param-id":"301","expect":"60"})
        self.assertFalse(self.out.exists())
    def test_bad_pin_or_target(self):
        for change in [{"sha256":"bad"},{"expect":"99"},{"param-id":self.rot},{"clip-id":"1"},{"effect-id":"1"},
                       {"set":"201"},{"set":"1e2"},{"set":"100"}]:
            self.invoke(1,**change);self.assertFalse(self.out.exists())
    def test_no_clobber_and_different_destination(self):
        self.out.write_bytes(b"keep");self.invoke(1);self.assertEqual(self.out.read_bytes(),b"keep")
        self.out.unlink();self.out.symlink_to(self.src);self.invoke(1);self.assertEqual(self.src.read_bytes(),self.orig)
    def mutate(self,fn):
        root=ET.fromstring(gzip.decompress(self.orig));fn(root)
        raw=gzip.compress(b'<?xml version="1.0" encoding="UTF-8"?>\n'+ET.tostring(root),mtime=0)
        self.src.write_bytes(raw);self.args["sha256"]=sha(raw)
    def test_input_is_not_a_hardcoded_fixture_digest(self):
        def rename(r):
            seq=next(q for q in r.findall("Sequence") if q.find(".//Name") is not None)
            seq.find(".//Name").text="Distinct scratch sequence name"
        self.mutate(rename);self.invoke();self.invoke(mode="verify")
    def test_new_sha_does_not_authorize_unknown_structure(self):
        from copy import deepcopy
        def extra_owner(r):
            e=r.find("VideoFilterComponent[@ObjectID='85']/Component/Params")
            e.append(deepcopy(e.find("Param[@Index='1']")))
        def wrong_blob(r):
            r.find("VideoFilterComponent[@ObjectID='85']/PremiereFilterPrivateData").text="AAA="
        def animation(r):
            ET.SubElement(r.find("VideoComponentParam[@ObjectID='96']"),"Keyframes").text="1,1."
        def unknown(r):
            ET.SubElement(r.find("VideoComponentParam[@ObjectID='96']"),"UnknownPrivate")
        for f in (extra_owner,wrong_blob,animation,unknown):
            self.mutate(f);self.invoke(1);self.assertFalse(self.out.exists())
    def test_duplicate_real_sibling_timeline_slot_refuses_even_with_new_pin(self):
        self.load(2)  # The creator progress-bar track contains item 161 in slot 0 and 162 in slot 1.
        def collision(root):
            table=next(t for t in root.findall("VideoClipTrack/ClipTrack/ClipItems/TrackItems")
                       if t.find("TrackItem[@ObjectRef='161']") is not None)
            left,right=table.findall("TrackItem")
            self.assertEqual([left.attrib,right.attrib],[{"Index":"0","ObjectRef":"161"},{"Index":"1","ObjectRef":"162"}])
            right.set("Index",left.get("Index"))
        self.mutate(collision)
        self.invoke(1)
        self.assertFalse(self.out.exists())
    def test_unknown_component_slot_or_duplicate_video_track_slot(self):
        def bad_component(root):
            refs=root.findall("VideoComponentChain/ComponentChain/Components/Component[@ObjectRef='85']")
            self.assertEqual(len(refs),1); del refs[0].attrib["Index"]
        def duplicate_track(root):
            track=next(t for t in root.findall("VideoClipTrack")
                       if t.find("ClipTrack/ClipItems/TrackItems/TrackItem[@ObjectRef='62']") is not None)
            table=next(t for t in root.findall("VideoTrackGroup/TrackGroup/Tracks")
                       if any(i.get("ObjectURef")==track.get("ObjectUID") for i in t))
            self.assertGreater(len(table),1);table[1].set("Index",table[0].get("Index"))
        def duplicate_sequence_group(root):
            table=root.find("Sequence/TrackGroups")
            self.assertGreater(len(table),1);table[1].set("Index",table[0].get("Index"))
        for fn in (bad_component,duplicate_track,duplicate_sequence_group):
            with self.subTest(change=fn.__name__):
                self.mutate(fn);self.invoke(1);self.assertFalse(self.out.exists())
    def test_same_number_elsewhere_does_not_validate_tampered_candidate(self):
        self.invoke();raw=gzip.decompress(self.out.read_bytes());path=raw.index(b"<TrackItem ");i=raw.index(b"Index=",path)+7
        self.out.write_bytes(gzip.compress(raw[:i]+b"9"+raw[i+1:],mtime=0));self.invoke(1,mode="verify")

if __name__=="__main__":
    unittest.main()
