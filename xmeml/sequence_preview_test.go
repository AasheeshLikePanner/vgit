package xmeml

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestSequenceReviewRealProducer(t *testing.T) {
	b, err := os.ReadFile("testdata/workflow-showcase/premiere-synthetic.xml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	p, err := PlanSequenceReview(b)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	var counts []int64
	var names []string
	for _, step := range p.Steps {
		kinds = append(kinds, step.Kind)
		counts = append(counts, step.Frames)
		if step.Kind == "source" {
			parts := strings.Split(step.Source.Path, "/")
			names = append(names, parts[len(parts)-1])
		}
	}
	if !reflect.DeepEqual(kinds, []string{"source", "overlay", "source", "source", "source", "black"}) ||
		!reflect.DeepEqual(counts, []int64{48, 72, 24, 72, 72, 24}) || !reflect.DeepEqual(names, []string{"clip-a.mp4", "clip-b.mp4", "clip-a.mp4", "clip-c.mp4"}) ||
		p.Frames != 312 || p.Steps[2].Source.In != 48 || p.Steps[2].Source.Out != 72 || p.Overlay.OffsetY != -76 {
		t.Fatalf("bad plan %+v", p)
	}
	rewrite := func(orig string, pairs ...string) string {
		t.Helper()
		for j := 0; j < len(pairs); j += 2 {
			if !strings.Contains(orig, pairs[j]) {
				t.Fatalf("missing mutation %s", pairs[j])
			}
			orig = strings.Replace(orig, pairs[j], pairs[j+1], 1)
		}
		return orig
	}
	shifted := rewrite(s, "<duration>312</duration>", "<duration>313</duration>", "<end>312</end>", "<end>313</end>", "<out>86424</out>", "<out>86425</out>")
	q, err := PlanSequenceReview([]byte(shifted))
	if err != nil || q.Frames != 313 || q.Steps[len(q.Steps)-1].Frames != 25 {
		t.Fatalf("recipe not derived from XML: %+v %v", q, err)
	}
	// No blanket acceptance from similar filenames, source types or bit-identical timing.
	for _, tc := range []struct {
		name    string
		changes []string
	}{
		{"authored audio", []string{"<outputchannelindex>1</outputchannelindex>", "<outputchannelindex>1</outputchannelindex><clipitem/>"}},
		{"track processing", []string{"<numOutputChannels>1</numOutputChannels>", "<numOutputChannels>1</numOutputChannels><filter/>"}},
		{"unknown audio route", []string{"<downmix>0</downmix>", "<downmix>1</downmix>"}},
		{"matte color", []string{"<blue>0</blue>", "<blue>255</blue>"}},
		{"matte alpha", []string{"<alpha>0</alpha>", "<alpha>255</alpha>"}},
		{"matte control duplicate", []string{"<red>0</red>", "<red>0</red><red>0</red>"}},
		{"matte not covering tail", []string{"<end>312</end>", "<end>311</end>"}},
		{"overlap matte", []string{"<start>288</start>", "<start>287</start>", "<out>86424</out>", "<out>86425</out>"}},
		{"hole after overlay", []string{"<start>216</start>", "<start>217</start>"}},
		{"source effect after overlay", []string{"<start>216</start>", "<start>216</start><filter><effect><effectid>Lumetri</effectid></effect></filter>"}},
		{"active replacement for disabled picture", []string{"<enabled>FALSE</enabled>", "<enabled>TRUE</enabled>"}},
		{"opacity changed", []string{"<effectid>opacity</effectid>", "<effectid>blend</effectid>"}},
		{"upper op outside tested mode", []string{"<compositemode>texturize</compositemode>", "<compositemode>multiply</compositemode>"}},
		{"hidden unsupported item on spare layer", []string{"<end>192</end>", "<end>192</end><sequence/>"}},
		{"mixed rate", []string{"<timebase>24</timebase>", "<timebase>30</timebase>"}},
		{"matte trim overflow", []string{"<in>86400</in>", "<in>9223372036854775807</in>"}},
		{"lower clip disable", []string{"<start>216</start>", "<start>216</start><enabled>FALSE</enabled>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if p, e := PlanSequenceReview([]byte(rewrite(s, tc.changes...))); e == nil {
				t.Fatalf("accepted %+v", p)
			}
		})
	}
}

func TestSequencePreviewRasterAgreement(t *testing.T) {
	data, err := os.ReadFile("testdata/workflow-showcase/premiere-synthetic.xml")
	if err != nil {
		t.Fatal(err)
	}
	sub := strings.NewReplacer("<width>1280</width>", "<width>1920</width>", "<height>720</height>", "<height>1080</height>")
	doc := sub.Replace(string(data))
	plan, err := PlanSequenceReview([]byte(doc))
	if err != nil || plan.Overlay.Width != 1920 || plan.Overlay.Height != 1080 || plan.Overlay.OffsetY != -114 {
		t.Fatalf("1080p: %+v / %v", plan, err)
	}
	// Leave the sequence format alone: even an inactive source declaration
	// may not contradict the selected raster.
	i := strings.LastIndex(doc, "<height>1080</height>")
	if i < 0 {
		t.Fatal("missing source raster")
	}
	for _, bad := range []string{
		doc[:i] + strings.Replace(doc[i:], "<height>1080</height>", "<height>720</height>", 1),
		strings.Replace(doc, "<vert>-0.105556</vert>", "<vert>-0.104630</vert>", 1),
		strings.ReplaceAll(doc, "<timebase>24</timebase>", "<timebase>30</timebase>"),
		strings.Replace(doc, "<ntsc>FALSE</ntsc>", "<ntsc>TRUE</ntsc>", 1),
	} {
		if _, e := PlanSequenceReview([]byte(bad)); e == nil {
			t.Fatal("preview admitted mismatched raster, position or frame clock")
		}
	}
}

// This is an explicitly generated clock conversion of the known XML, not an
// independently exported NTSC Premiere sequence.
func TestSequenceReviewFractionalClockRequiresExactAdobeTicks(t *testing.T) {
	b, err := os.ReadFile("testdata/workflow-showcase/premiere-synthetic.xml")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), "<ntsc>FALSE</ntsc>", "<ntsc>TRUE</ntsc>")
	s = strings.NewReplacer("<pproTicksOut>762048000000</pproTicksOut>", "<pproTicksOut>762810048000</pproTicksOut>", "<pproTicksOut>254016000000</pproTicksOut>", "<pproTicksOut>254270016000</pproTicksOut>").Replace(s)
	p, err := PlanSequenceReview([]byte(s))
	if err != nil || p.Overlay.Rate.N != 24000 || p.Overlay.Rate.D != 1001 {
		t.Fatalf("wrong plan rate: %+v, %v", p, err)
	}
	for _, part := range [][2]string{
		{"<pproTicksOut>762810048000</pproTicksOut>", "<pproTicksOut>762810047999</pproTicksOut>"},
		{"<pproTicksIn>0</pproTicksIn>", ""},
		{"<displayformat>NDF</displayformat>", "<displayformat>DF</displayformat>"},
		{"<frame>0</frame>", "<frame>1</frame>"},
		{"<ntsc>TRUE</ntsc>", "<ntsc>FALSE</ntsc>"},
	} {
		bad := strings.Replace(s, part[0], part[1], 1)
		if bad == s {
			t.Fatal("absent test mutation")
		}
		if _, e := PlanSequenceReview([]byte(bad)); e == nil {
			t.Fatal("admitted incompatible clock or tick pair")
		}
	}
}

func TestCommonTimebasesAndExactAudioEnd(t *testing.T) {
	b, err := os.ReadFile("testdata/workflow-showcase/premiere-synthetic.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		base  int
		ntsc  bool
		ticks int64
	}{{25, false, 10160640000}, {30, false, 8467200000}, {30, true, 8475667200}, {50, false, 5080320000}, {60, false, 4233600000}, {60, true, 4237833600}} {
		doc := strings.ReplaceAll(string(b), "<timebase>24</timebase>", fmt.Sprintf("<timebase>%d</timebase>", tc.base))
		if tc.ntsc {
			doc = strings.ReplaceAll(doc, "<ntsc>FALSE</ntsc>", "<ntsc>TRUE</ntsc>")
		}
		doc = strings.NewReplacer("<pproTicksOut>762048000000</pproTicksOut>", fmt.Sprintf("<pproTicksOut>%d</pproTicksOut>", 72*tc.ticks), "<pproTicksOut>254016000000</pproTicksOut>", fmt.Sprintf("<pproTicksOut>%d</pproTicksOut>", 24*tc.ticks)).Replace(doc)
		for frames := 311; frames <= 320; frames++ {
			s := strings.NewReplacer("<duration>312</duration>", fmt.Sprintf("<duration>%d</duration>", frames), "<end>312</end>", fmt.Sprintf("<end>%d</end>", frames), "<out>86424</out>", fmt.Sprintf("<out>%d</out>", 86424+frames-312)).Replace(doc)
			p, e := PlanSequenceReview([]byte(s))
			if tc.ntsc && frames%5 != 0 {
				if e == nil || !strings.Contains(e.Error(), "integral 48 kHz") {
					t.Fatalf("%d wrong refusal %v", frames, e)
				}
				continue
			}
			if e != nil || p.Overlay.FPS != tc.base || p.Frames != int64(frames) {
				t.Fatalf("%d %v %v", frames, p, e)
			}
			if tc.ntsc && (p.Overlay.Rate.N != int64(tc.base)*1000 || p.Overlay.Rate.D != 1001) || !tc.ntsc && (p.Overlay.Rate.N != int64(tc.base) || p.Overlay.Rate.D != 1) {
				t.Fatalf("incorrect clock %v", p.Overlay.Rate)
			}
		}
	}
}
