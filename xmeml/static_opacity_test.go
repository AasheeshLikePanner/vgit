package xmeml

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// This data is transcribed from the standalone opacity declaration (no
// Basic Motion filter or texturize compositemode), not from the exporter.
const declaredOpacity = `<filter><effect><name>Opacity</name><effectid>opacity</effectid><effectcategory>motion</effectcategory><effecttype>motion</effecttype><mediatype>video</mediatype><pproBypass>false</pproBypass><parameter authoringApp="PremierePro"><parameterid>opacity</parameterid><name>opacity</name><valuemin>0</valuemin><valuemax>100</valuemax><value>100</value></parameter></effect></filter>`

func opacityCut(kind, clipExtra, trackExtra string) []byte {
	return []byte("<xmeml version=\"4\"><sequence><name>opacity</name><rate><timebase>24</timebase></rate><media><" + kind + "><track><clipitem id=\"vgit-c1\"><name>src</name><start>0</start><end>12</end><in>0</in><out>12</out><file id=\"f\"><name>source.mov</name><duration>12</duration><pathurl>file:///source.mov</pathurl></file>" + clipExtra + "</clipitem>" + trackExtra + "</track></" + kind + "></media></sequence></xmeml>")
}

func TestOpacityScalarMergeAndXMLRoundTrip(t *testing.T) {
	cut := func(s string) *tl.Timeline {
		raw := opacityCut("video", strings.Replace(declaredOpacity, "<value>100", "<value>"+s, 1), "")
		r, err := Inspect(raw)
		if err != nil || !r.Compatible {
			t.Fatalf("inspect %+v %v", r, err)
		}
		tt, err := Import(raw, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return tt
	}
	base, left, right := cut("100"), cut("37.125"), cut("100")
	right.Items["c1"].Name = "new-name"
	m := tl.Merge(base, left, right)
	if len(m.Conflicts) != 0 || string(m.T.Items["c1"].Props[tl.XMLOpacityProp]) != "37.125" || m.T.Items["c1"].Name != "new-name" {
		t.Fatalf("merge %+v", m)
	}
	b, err := Export(m.T, nil)
	if err != nil || bytes.Count(b, []byte("<filter>")) != 1 || !bytes.Contains(b, []byte("<value>37.125</value>")) {
		t.Fatalf("export %s %v", b, err)
	}
	reopened, err := Import(b, m.T, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d := tl.Diff(m.T, reopened); len(d) != 0 {
		t.Fatalf("reopen %+v", d)
	}
	d := tl.Merge(base, cut("0"), cut("50"))
	if len(d.Conflicts) != 1 || !strings.Contains(d.Conflicts[0].Field, tl.XMLOpacityProp) {
		t.Fatalf("conflicts %+v", d.Conflicts)
	}
	for _, v := range []string{"null", "-1", "101", `"50"`} {
		m.T.Items["c1"].Props[tl.XMLOpacityProp] = json.RawMessage(v)
		if _, err := Export(m.T, nil); err == nil {
			t.Fatalf("invalid scalar exported %s", v)
		}
	}
}

func TestOpacityRejectsUnmodeledVariants(t *testing.T) {
	f := declaredOpacity
	cases := map[string][]byte{"duplicate": opacityCut("video", f+f, ""), "audio": opacityCut("audio", f, ""), "track": opacityCut("video", "", f), "blend": opacityCut("video", f+"<compositemode>texturize</compositemode>", ""), "alpha": opacityCut("video", f+"<alphatype>premultiplied</alphatype>", ""), "nested": opacityCut("video", f+"<sequence id=\"sub\"/>", "")}
	for _, p := range [][2]string{
		{"<parameter ", "<parameter bogus=\"1\" "}, {"<filter>", "<filter hidden=\"yes\">"}, {"<value>100</value>", "<keyframe><when>0</when></keyframe><value>100</value>"}, {"<value>100", "<value>101"}, {"<value>100", "<value>100.000000000000000000001"}, {"<value>100", "<value>NaN"}, {"<value>100", "<value>5e1"}, {"<value>100", "<value>5</value><value>100"}, {"<name>Opacity", "<name>Other"}, {"<valuemax>100", "<valuemax>110"}, {"<pproBypass>false", "<pproBypass>true"}, {"authoringApp=\"PremierePro\"", "authoringApp=\"Other\""}, {"<effect>", "<effect xmlns=\"other\">"},
	} {
		cases[p[1]] = opacityCut("video", strings.Replace(f, p[0], p[1], 1), "")
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			r, err := Inspect(data)
			if err == nil && r.Compatible {
				t.Fatal("inspect accepted")
			}
			if _, err := Import(data, nil, nil); err == nil {
				t.Fatal("import accepted")
			}
		})
	}
}
func TestImplicitXMLAudioRouteAndExplicitRightChannel(t *testing.T) {
	for _, route := range []string{"", "<sourcetrack><mediatype>audio</mediatype><trackindex>2</trackindex></sourcetrack>"} {
		a, err := Import(opacityCut("audio", route, ""), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Export(a, nil)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("<sourcetrack>")) != (route != "") {
			t.Fatal("route declaration changed")
		}
		reopen, err := Import(b, a, nil)
		if err != nil {
			t.Fatal(err)
		}
		if d := tl.Diff(a, reopen); len(d) != 0 {
			t.Fatalf("audio roundtrip %+v", d)
		}
	}
}
