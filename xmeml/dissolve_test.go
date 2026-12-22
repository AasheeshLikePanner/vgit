package xmeml

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func calibration(t *testing.T) string {
	t.Helper()
	b, e := os.ReadFile("testdata/center-dissolve-30fps.xml")
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func TestCalibratedCenterDissolveMerge(t *testing.T) {
	raw := calibration(t)
	parse := func(s string, prev *tl.Timeline) *tl.Timeline {
		t.Helper()
		x, e := Import([]byte(s), prev, nil)
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	base := parse(raw, nil)
	if len(base.Storyline) != 3 {
		t.Fatal(base.Storyline)
	}
	a, x, b := base.Storyline[0], base.Storyline[1], base.Storyline[2]
	if base.Items[x].Kind != tl.KTransition || !base.Items[x].Out.Eq(tl.R(25, 30)) || !base.Items[a].Out.Eq(tl.R(40, 30)) || !base.Items[b].In.Eq(tl.R(18, 30)) {
		t.Fatal(base.Items)
	}
	left := parse(strings.NewReplacer("<in>4</in>", "<in>5</in>", "<out>53</out>", "<out>54</out>").Replace(raw), base)
	right := parse(strings.NewReplacer("<in>6</in>", "<in>8</in>", "<out>54</out>", "<out>56</out>").Replace(raw), base)
	result := tl.Merge(base, left, right)
	if len(result.Conflicts) != 0 {
		t.Fatal(result.Conflicts)
	}
	if !result.T.Items[a].In.Eq(tl.R(5, 30)) || !result.T.Items[b].In.Eq(tl.R(20, 30)) {
		t.Fatal("merged slips not represented")
	}
	encoded, e := Export(result.T, nil)
	if e != nil {
		t.Fatal(e)
	}
	reread := parse(string(encoded), result.T)
	if len(reread.Storyline) != 3 || reread.Storyline[1] != x || !reread.Items[a].In.Eq(tl.R(5, 30)) || !reread.Items[b].In.Eq(tl.R(20, 30)) {
		t.Fatal("round trip lost edited trims or transition")
	}
	left2 := parse(strings.NewReplacer("<in>4</in>", "<in>6</in>", "<out>53</out>", "<out>55</out>").Replace(raw), base)
	if len(tl.Merge(base, left, left2).Conflicts) == 0 {
		t.Fatal("conflicting edits on the same source were silently merged")
	}
	base.Items[x].Props["otio.in_offset"] = json.RawMessage(`{"OTIO_SCHEMA":"RationalTime.1","value":13,"rate":30}`)
	if out, err := Export(base, nil); err == nil || out != nil {
		t.Fatal("changed alignment was not refused")
	}
}
func TestDissolveGuard(t *testing.T) {
	raw := calibration(t)
	trStart := strings.Index(raw, "<transitionitem>")
	trEnd := strings.Index(raw, "</transitionitem>") + len("</transitionitem>")
	transition := raw[trStart:trEnd]
	tests := map[string]string{
		"reordered":                   strings.Replace(raw[:trStart]+raw[trEnd:], "</track>", transition+"</track>", 1),
		"second transition":           strings.Replace(raw, transition, transition+transition, 1),
		"contradictory alignment":     strings.Replace(raw, "<alignment>", "<alignment>end-black</alignment><alignment>", 1),
		"different curve":             strings.Replace(raw, "<reverse>FALSE", "<reverse>TRUE", 1),
		"other effect":                strings.Replace(raw, "<effectid>Cross Dissolve", "<effectid>Film Dissolve", 1),
		"unknown parameter":           strings.Replace(raw, "</effect>", "<parameter/></effect>", 1),
		"other alignment":             strings.Replace(raw, ">center<", ">end-black<", 1),
		"wrong tick":                  strings.Replace(raw, "101606400000", "110073600000", 1),
		"source extent":               strings.Replace(raw, "<out>53</out>", "<out>52</out>", 1),
		"missing incoming sentinel":   strings.Replace(raw, "<start>-1</start>", "<start>24</start>", 1),
		"missing outgoing sentinel":   strings.Replace(raw, "<end>-1</end>", "<end>49</end>", 1),
		"short source":                strings.ReplaceAll(raw, "<duration>90</duration>", "<duration>40</duration>"),
		"disagreeing duplicate start": strings.Replace(raw, "<start>0</start>", "<start>1</start><start>0</start>", 1),
		"additional track":            strings.Replace(raw, "</track>", "</track><track/>", 1),
		"audio":                       strings.Replace(raw, "</video>\n    </media>", "</video><audio><track/></audio>\n    </media>", 1),
		"unequal geometry":            strings.Replace(raw, "<width>320</width>", "<width>1920</width>", 1),
		"disabled clip":               strings.Replace(raw, "<clipitem id=\"clip-A\">", "<clipitem id=\"clip-A\"><enabled>FALSE</enabled>", 1),
		"unknown track enable":        strings.Replace(raw, "<track>", "<track><enabled>MAYBE</enabled>", 1),
	}
	for label, doc := range tests {
		t.Run(label, func(t *testing.T) {
			if doc == raw {
				t.Fatal("bad negative control")
			}
			i, err := Inspect([]byte(doc))
			if err == nil && i.Compatible {
				t.Fatal("accepted unsupported XML")
			}
			if _, err := Import([]byte(doc), nil, nil); err == nil {
				t.Fatal("import unexpectedly succeeded")
			}
		})
	}
}

func TestDissolveFrameClock(t *testing.T) {
	for _, tt := range []struct {
		flag, ticks string
		rate        tl.Rat
	}{
		{"FALSE", "127008000000", tl.I(24)}, {"TRUE", "127135008000", tl.R(24000, 1001)},
	} {
		t.Run(tt.rate.String(), func(t *testing.T) {
			s := strings.NewReplacer("<timebase>30</timebase>", "<timebase>24</timebase>", "<ntsc>FALSE</ntsc>", "<ntsc>"+tt.flag+"</ntsc>", "101606400000", tt.ticks).Replace(calibration(t))
			cut, err := Import([]byte(s), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			tr := cut.Items[cut.Storyline[1]]
			if !cut.Rate.Eq(tt.rate) || tr.Kind != tl.KTransition || !tr.Out.Eq(tl.I(25).Div(tt.rate)) {
				t.Fatal("wrong transition timing", tr)
			}
			x, err := Export(cut, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(x), "<cutPointTicks>"+tt.ticks+"</cutPointTicks>") {
				t.Fatal("wrong exported cut point")
			}
			if _, err := Import(x, cut, nil); err != nil {
				t.Fatal(err)
			}
			for _, pair := range [][2]string{{tt.ticks, "101606400000"}, {tt.ticks, "127135007999"}, {"<timebase>24</timebase>", "<timebase>30</timebase>"}, {"<ntsc>" + tt.flag + "</ntsc>", "<ntsc>bad</ntsc>"}} {
				bad := strings.Replace(s, pair[0], pair[1], 1)
				if _, err := Import([]byte(bad), nil, nil); err == nil {
					t.Fatal("passed wrong rate or off-grid ticks", pair)
				}
			}
		})
	}
}
