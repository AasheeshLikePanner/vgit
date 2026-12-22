package xmeml

import (
	"bytes"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"os"
	"strings"
	"testing"
)

func TestPremiereStaticStereoAudioLevel(t *testing.T) {
	b, e := os.ReadFile("testdata/static-stereo-level.xml")
	if e != nil {
		t.Fatal(e)
	}
	r, e := Inspect(b)
	if e != nil || !r.Compatible {
		t.Fatalf("inspect %+v %v", r, e)
	}
	x, e := Import(b, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	n := 0
	for _, it := range x.Items {
		s, e := ItemAudioLevel(it.Props["otio.metadata"])
		if e != nil {
			t.Fatal(e)
		}
		if s == "0.5306540" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d exact levels", n)
	}
	out, e := Export(x, nil)
	f := b[bytes.Index(b, []byte("<filter>")) : bytes.Index(b, []byte("</filter>"))+len("</filter>")]
	if e != nil || !bytes.Contains(out, f) {
		t.Fatalf("changed filter: %v", e)
	}
	y, e := Import(out, x, nil)
	if e != nil || !bytes.Equal(tl.Canon(x), tl.Canon(y)) {
		t.Fatalf("unstable cut: %v", e)
	}
	for _, z := range []struct{ name, from, to string }{
		{"animated", "<value>", "<keyframe><when>1</when></keyframe><value>"}, {"duplicate", "</value>", "</value><value>1</value>"}, {"stack", "</filter>", "</filter>" + string(f)}, {"bypass", "<effect>", "<effect><pproBypass>true</pproBypass>"}, {"split", "premiereTrackType=", `totalExplodedTrackCount="2" premiereTrackType=`}, {"mono", "<channelcount>2", "<channelcount>1"}, {"wrong-filter", "<effectid>audiolevels", "<effectid>gain"}, {"wrong-units", "3.98109", "12"}, {"nan", "0.5306540", "NaN"}, {"negative", "0.5306540", "-6"}, {"range", "0.5306540", "3.98109001"}, {"source", "<trackindex>1", "<trackindex>2"}, {"output", "<clipitem ", "<outputchannelindex>2</outputchannelindex><clipitem "}, {"link", "</clipitem>", "<link><linkclipref>clipitem-1</linkclipref></link></clipitem>"},
		{"duplicate-source-index", "<trackindex>1", "<trackindex>2</trackindex><trackindex>1"}, {"duplicate-route", "<sourcetrack>", "<sourcetrack><mediatype>audio</mediatype><trackindex>2</trackindex></sourcetrack><sourcetrack>"}, {"duplicate-out", "<out>24", "<out>22</out><out>24"}, {"duplicate-path", "<pathurl>", "<pathurl>file:///other.wav</pathurl><pathurl>"}, {"unknown-route", "<trackindex>1", "<weirdroute>3</weirdroute><trackindex>1"}, {"duplicate-file", `<file id="music">`, `<file id="music"/><file id="music">`}, {"conflicting-definition", "</xmeml>", `<file id="music"><pathurl>file://localhost/music.wav</pathurl><media><audio><channelcount>1</channelcount></audio></media></file></xmeml>`}, {"duplicate-channels", "</channelcount>", "</channelcount><channelcount>2</channelcount>"}, {"duplicate-type", "<track premiereTrackType=", `<track premiereTrackType="mono" premiereTrackType=`}} {
		t.Run(z.name, func(t *testing.T) {
			doc := []byte(strings.Replace(string(b), z.from, z.to, 1))
			r, e := Inspect(doc)
			if e == nil && r.Compatible {
				t.Fatal("inspect passed")
			}
			if _, e := Import(doc, nil, nil); e == nil {
				t.Fatal("import passed")
			}
		})
	}
}

func TestAnimatedLevelNeverFallsBackToScalar(t *testing.T) {
	raw, err := os.ReadFile("testdata/static-stereo-level.xml")
	if err != nil {
		t.Fatal(err)
	}
	// Controlled FCP7 mutations, not the native producer export. Fractional
	// and trimmed-out keys are still authored automation, not static gain.
	keys := `<keyframe><when>30.00</when><value>0.20000000298</value></keyframe><keyframe><when>60.25</when><value>0.800000011921</value></keyframe>`
	for _, rest := range []string{"", "<value>0.35</value>"} {
		data := bytes.Replace(raw, []byte("<value>0.5306540</value>"), []byte(rest+keys), 1)
		rep, e := Inspect(data)
		if e != nil {
			t.Fatal(e)
		}
		if rep.Compatible || len(rep.Blockers) != 1 || !strings.Contains(rep.Blockers[0].Detail, "animated Audio Levels (2 keyframes)") {
			t.Fatalf("diagnostic %+v", rep.Blockers)
		}
		if _, e := Import(data, nil, nil); e == nil || !strings.Contains(e.Error(), "automation curve is not applied") {
			t.Fatalf("save %v", e)
		}
	}
}
