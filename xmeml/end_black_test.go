package xmeml

import (
	"encoding/json"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Use the transition node from the Apache-2.0 OTIO Adobe fixture itself,
// not an invented effect ID or an inference from the centered fade.
func endBlackFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/otio-fcp-adapter/premiere_example.xml")
	if err != nil {
		t.Fatal(err)
	}
	rec := regexp.MustCompile("(?s)<transitionitem>.*?</transitionitem>")
	var trans string
	for _, row := range rec.FindAllString(string(b), -1) {
		if strings.Contains(row, "<alignment>end-black</alignment>") {
			trans = row
			break
		}
	}
	if !strings.Contains(trans, "<start>538</start>") || !strings.Contains(trans, "<end>557</end>") || !strings.Contains(trans, "<cutPointTicks>160876800000</cutPointTicks>") {
		t.Fatal("unexpected licensed fixture")
	}
	trans = strings.NewReplacer("<start>538</start>", "<start>43</start>", "<end>557</end>", "<end>62</end>").Replace(trans)
	s := rec.ReplaceAllString(calibration(t), trans)
	return strings.NewReplacer("<duration>72</duration>", "<duration>90</duration>", "<out>53</out>", "<out>66</out>", "<start>-1</start>", "<start>68</start>", "<end>72</end>", "<end>90</end>", "<out>54</out>", "<out>28</out>").Replace(s)
}
func TestEndBlackRoundTripAndEdits(t *testing.T) {
	raw := endBlackFixture(t)
	parse := func(s string, prev *tl.Timeline) *tl.Timeline {
		t.Helper()
		m, e := Import([]byte(s), prev, nil)
		if e != nil {
			t.Fatal(e)
		}
		return m
	}
	base := parse(raw, nil)
	if len(base.Storyline) != 4 {
		t.Fatal(base.Storyline)
	}
	a, x, g, b := base.Storyline[0], base.Storyline[1], base.Storyline[2], base.Storyline[3]
	if it := base.Items[x]; it.Kind != tl.KTransition || string(it.Props[endBlackProp]) != "true" || !it.Out.Eq(tl.R(19, 30)) {
		t.Fatal(it)
	}
	if base.Items[g].Kind != tl.KGap || !base.Items[g].Dur().Eq(tl.R(6, 30)) || !base.Items[a].Out.Eq(tl.R(66, 30)) || !base.Items[b].In.Eq(tl.R(6, 30)) {
		t.Fatal("gap or trim changed")
	}
	left := parse(strings.NewReplacer("<in>4</in>", "<in>6</in>", "<out>66</out>", "<out>68</out>").Replace(raw), base)
	right := parse(strings.NewReplacer("<in>6</in>", "<in>5</in>", "<out>28</out>", "<out>27</out>").Replace(raw), base)
	m := tl.Merge(base, left, right)
	if len(m.Conflicts) != 0 {
		t.Fatal(m.Conflicts)
	}
	enc, err := Export(m.T, nil)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := readOverlayTree(enc)
	if err != nil {
		t.Fatal(err)
	}
	tr := tree.one("sequence").one("media").one("video").one("track")
	ac, bc := tr.list("clipitem")[0], tr.list("clipitem")[1]
	if ac.val("in") != "6" || ac.val("out") != "68" || ac.val("end") != "-1" || bc.val("in") != "5" || bc.val("out") != "27" || bc.val("start") != "68" || tr.one("transitionitem").val("alignment") != "end-black" {
		t.Fatal(string(enc))
	}
	back := parse(string(enc), m.T)
	if len(back.Storyline) != 4 || back.Storyline[1] != x || back.Items[back.Storyline[2]].Kind != tl.KGap {
		t.Fatal("transition/gap lost")
	}
	changedGap := m.T.Clone()
	changedGap.Items[g].Props = map[string]json.RawMessage{"otio.markers": json.RawMessage(`[{"name":"retake"}]`)}
	if out, e := Export(changedGap, nil); e == nil || out != nil {
		t.Fatal("nonempty gap metadata silently dropped")
	}
	m.T.Items[x].Props["otio.in_offset"] = json.RawMessage(`{"OTIO_SCHEMA":"RationalTime.1","value":18,"rate":30}`)
	if out, e := Export(m.T, nil); e == nil || out != nil {
		t.Fatal("stale/re-aligned transition exported")
	}
}
func TestEndBlackRejectsUnsupportedLayouts(t *testing.T) {
	s := endBlackFixture(t)
	for name, change := range map[string][2]string{
		"not end black":             {"<alignment>end-black</alignment>", "<alignment>end</alignment>"},
		"short ramp":                {"<start>43</start>", "<start>44</start>"},
		"wrong cut tick":            {"160876800000", "160876799999"},
		"incoming sentinel":         {"<start>68</start>", "<start>-1</start>"},
		"no black gap":              {"<start>68</start>", "<start>62</start>"},
		"B overlaps fade":           {"<start>68</start>", "<start>60</start>"},
		"short outgoing media":      {"<out>66</out>", "<out>65</out>"},
		"missing outgoing sentinel": {"<end>-1</end>", "<end>62</end>"},
		"mixed-rate fade":           {"<timebase>30</timebase>", "<timebase>24</timebase>"},
		"lower-layer reveal":        {"<track>", "<track/><track>"},
		"audio counterpart":         {"</video>\n    </media>", "</video><audio><track/></audio>\n    </media>"},
		"other fade effect":         {"<effectid>Cross Dissolve</effectid>", "<effectid>Dip to Black</effectid>"},
		"modified end ratio":        {"<endratio>1</endratio>", "<endratio>0</endratio>"},
	} {
		t.Run(name, func(t *testing.T) {
			bad := strings.Replace(s, change[0], change[1], 1)
			if bad == s {
				t.Fatal("negative not constructed")
			}
			r, e := Inspect([]byte(bad))
			if e == nil && r.Compatible {
				t.Fatal("incorrectly compatible")
			}
			if _, e := Import([]byte(bad), nil, nil); e == nil {
				t.Fatal("unsupported import")
			}
		})
	}
}
