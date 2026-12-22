package xmeml

import (
	"os"
	"strings"
	"testing"
)

func TestOverlayPreviewPublishedFixture(t *testing.T) {
	path := os.Getenv("VGIT_EXACT_OVERLAY_FIXTURE")
	if path == "" {
		path = "testdata/workflow-showcase/premiere-synthetic.xml"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := PlanOverlayPreview(data, 48, 120)
	if err != nil {
		t.Fatal(err)
	}
	if p.OffsetX != 0 || p.OffsetY != -76 || p.Width != 1280 || p.Height != 720 || p.FPS != 24 || len(p.Base) != 2 || p.Base[0].In != 48 || p.Base[0].Out != 72 || p.Base[1].In != 0 || p.Base[1].Out != 48 || p.Upper.In != 0 || p.Upper.Out != 72 {
		t.Fatalf("%+v", p)
	}
	for _, q := range [][2]string{
		{"<compositemode>texturize</compositemode>", "<compositemode>normal</compositemode>"},
		{"<vert>-0.105556</vert>", "<vert>-0.105</vert>"},
		{"<pproBypass>false</pproBypass>", "<pproBypass>true</pproBypass>"},
		{"<start>48</start>", "<start>49</start>"},
		{"<width>1280</width>", "<width>1920</width>"},
		{"<asc_sat></asc_sat>", "<asc_sat>1</asc_sat>"},
		{"<effectid>basic</effectid>", "<effectid>basic</effectid><unknown/>"},
		{"file://localhost/", "https://localhost/"},
		{"<clipitem id=\"clipitem-9\">", "<clipitem id=\"clipitem-9\"><timeremap/>"},
	} {
		t.Run(q[0], func(t *testing.T) {
			s := string(data)
			if !strings.Contains(s, q[0]) {
				t.Fatal("fixture did not contain mutation")
			}
			if _, err := PlanOverlayPreview([]byte(strings.Replace(s, q[0], q[1], 1)), 48, 120); err == nil {
				t.Fatal("mutation accepted")
			}
		})
	}
}

func TestOverlayPreviewRejectsMalformedRoots(t *testing.T) {
	for _, s := range []string{"", "<xmeml/>", "<xmeml version=\"4\" version=\"4\"/>", "<!DOCTYPE xmeml SYSTEM \"fake\"><xmeml/>", "<xmeml/><xmeml/>"} {
		if _, err := PlanOverlayPreview([]byte(s), 48, 120); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestOverlayOnlyAdmitsStaticSourceAudioMetadata(t *testing.T) {
	const valid = "<audio><samplecharacteristics><depth>16</depth><samplerate>48000</samplerate></samplecharacteristics><channelcount>2</channelcount></audio>"
	for _, tc := range []struct {
		xml  string
		want bool
	}{
		{valid, true},
		{strings.Replace(valid, "</audio>", "<clipitem/></audio>", 1), false},
		{strings.Replace(valid, "</audio>", "<filter/></audio>", 1), false},
		{strings.Replace(valid, "<channelcount>2", "<channelcount>6", 1), false},
	} {
		root, err := readOverlayTree([]byte("<xmeml>" + tc.xml + "</xmeml>"))
		if err != nil {
			t.Fatal(err)
		}
		if got := overlaySourceAudioMetadata(root.one("audio")); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.xml, got, tc.want)
		}
	}
}

func TestOverlayReviewWindowsFromPublishedPremiere(t *testing.T) {
	data, e := os.ReadFile("testdata/workflow-showcase/premiere-synthetic.xml")
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		lo, hi int64
		lower  [][2]int64
		upper  [2]int64
	}{
		{48, 49, [][2]int64{{48, 49}}, [2]int64{0, 1}},
		{70, 75, [][2]int64{{70, 72}, {0, 3}}, [2]int64{22, 27}},
		{92, 103, [][2]int64{{20, 31}}, [2]int64{44, 55}},
		{119, 120, [][2]int64{{47, 48}}, [2]int64{71, 72}},
	} {
		p, e := PlanOverlayPreview(data, tc.lo, tc.hi)
		if e != nil {
			t.Fatal(tc, e)
		}
		if p.OffsetX != 0 || p.OffsetY != -76 || p.Upper.In != tc.upper[0] || p.Upper.Out != tc.upper[1] || len(p.Base) != len(tc.lower) {
			t.Fatal(tc, p)
		}
		for i, v := range p.Base {
			if v.In != tc.lower[i][0] || v.Out != tc.lower[i][1] {
				t.Fatal(tc, p)
			}
		}
	}
	for _, tc := range [][2]int64{{47, 49}, {119, 121}, {120, 121}, {71, 71}} {
		if _, e := PlanOverlayPreview(data, tc[0], tc[1]); e == nil {
			t.Fatal("unsupported edge", tc)
		}
	}
	s := string(data)
	wrong := strings.Replace(s, "<horiz>0</horiz>", "<horiz>0.125</horiz>", 1)
	if _, e := PlanOverlayPreview([]byte(wrong), 70, 75); wrong == s || e == nil {
		t.Fatal("planner admitted unsupported horizontal transform")
	}
}
