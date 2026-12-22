package xmeml

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"strings"
)

// The calibrated mapping is intentionally not a generic transition reader.
// Two progressive opaque video clips, one calibrated centered or end-black ramp.
const dissolveProp = "xmeml.center_dissolve_30_25"
const endBlackProp = "xmeml.end_black_30_19"
const endBlackTicks = "160876800000"
const dissolveEffect = "<effect><name>Cross Dissolve</name><effectid>Cross Dissolve</effectid><effectcategory>Dissolve</effectcategory><effecttype>transition</effecttype><mediatype>video</mediatype><wipecode>0</wipecode><wipeaccuracy>100</wipeaccuracy><startratio>0</startratio><endratio>1</endratio><reverse>FALSE</reverse></effect>"

type dissolveClock struct {
	rate             tl.Rat
	base, ntsc, prop string
}

var dissolveClocks = []dissolveClock{
	{tl.I(30), "30", "FALSE", dissolveProp},
	{tl.I(24), "24", "FALSE", "xmeml.center_dissolve_24_25"},
	{tl.R(24000, 1001), "24", "TRUE", "xmeml.center_dissolve_24000_1001_25"},
}

func clockForRate(r tl.Rat) (dissolveClock, bool) {
	for _, c := range dissolveClocks {
		if c.rate.Eq(r) {
			return c, true
		}
	}
	return dissolveClock{}, false
}
func (c dissolveClock) matches(n *overlayNode) bool {
	return n.shape("timebase ntsc", "", "") && n.val("timebase") == c.base && n.val("ntsc") == c.ntsc
}
func (c dissolveClock) ticks() string {
	// All supported clocks divide Adobe's fixed ticks/second exactly.
	return fmt.Sprint(12 * int64(254016000000) * c.rate.D / c.rate.N)
}
func trueOrAbsent(n *overlayNode, k string) bool { return n.one(k) == nil || n.val(k) == "TRUE" }
func intptr(x int64) *int64                      { return &x }
func dissolveSize(n *overlayNode) string {
	if n == nil {
		return ""
	}
	return n.val("width") + "x" + n.val("height")
}
func (clock dissolveClock) exactSc(n *overlayNode) bool {
	return n.shape("width height rate anamorphic pixelaspectratio fielddominance", "", "") && clock.matches(n.one("rate")) &&
		(dissolveSize(n) == "320x180" || dissolveSize(n) == "1280x720" || dissolveSize(n) == "1920x1080") && n.val("pixelaspectratio") == "square" && n.val("anamorphic") == "FALSE" && n.val("fielddominance") == "none"
}
func (clock dissolveClock) dissolveNode(cut int64) opaque {
	return opaque{XMLName: xml.Name{Local: "transitionitem"}, Inner: fmt.Sprintf("<start>%d</start><end>%d</end><alignment>center</alignment><cutPointTicks>%s</cutPointTicks><rate><timebase>%s</timebase><ntsc>%s</ntsc></rate>%s", cut-12, cut+13, clock.ticks(), clock.base, clock.ntsc, dissolveEffect)}
}

// Only inspect the second, bounded tree for a plausible transition candidate.
// The original order is authoritative: the plain track decoder stores clips and
// extra children separately, and ordinary XML import sorts its clips by start.
func recognizeDissolve(data []byte, s *sequence) {
	if s.Media.Video == nil || len(s.Media.Video.Tracks) != 1 || s.Media.Audio != nil {
		return
	}
	tr := &s.Media.Video.Tracks[0]
	if len(tr.Extra) != 1 || tr.Extra[0].XMLName.Local != "transitionitem" || len(tr.Clips) != 2 || len(data) > 256<<10 {
		return
	}
	root, err := readOverlayTree(data)
	if err != nil || root.tag != "xmeml" || !root.shape("sequence", "", "version") || root.attr("version") != "4" {
		return
	}
	r, err := s.Rate.value()
	if err != nil {
		return
	}
	clock, ok := clockForRate(r)
	if !ok {
		return
	}
	seq := root.one("sequence")
	if !seq.shape("name duration rate media", "", "id") || !clock.matches(seq.one("rate")) || !seq.one("media").shape("video", "", "") {
		return
	}
	video := seq.one("media").one("video")
	if !video.shape("format track", "", "") || !video.one("format").shape("samplecharacteristics", "", "") || !clock.exactSc(video.one("format").one("samplecharacteristics")) {
		return
	}
	sc := video.one("format").one("samplecharacteristics")
	track := video.one("track")
	if !track.shape("enabled locked transitionitem", "clipitem", "") || !trueOrAbsent(track, "enabled") || (track.one("locked") != nil && track.val("locked") != "FALSE" && track.val("locked") != "TRUE") {
		return
	}
	var order []string
	for _, child := range track.children {
		if child.tag == "transitionitem" || child.tag == "clipitem" {
			order = append(order, child.tag)
		}
	}
	if strings.Join(order, ",") != "clipitem,transitionitem,clipitem" {
		return
	}
	n := track.one("transitionitem")
	endBlack := n.val("alignment") == "end-black" && n.val("cutPointTicks") == endBlackTicks && clock.rate.Eq(tl.I(30))
	if !n.shape("start end alignment cutPointTicks rate effect", "", "") || !clock.matches(n.one("rate")) ||
		(!endBlack && (n.val("alignment") != "center" || n.val("cutPointTicks") != clock.ticks())) {
		return
	}
	fx := n.one("effect")
	if !fx.shape("name effectid effectcategory effecttype mediatype wipecode wipeaccuracy startratio endratio reverse", "", "") {
		return
	}
	for k, v := range map[string]string{"name": "Cross Dissolve", "effectid": "Cross Dissolve", "effectcategory": "Dissolve", "effecttype": "transition", "mediatype": "video", "wipecode": "0", "wipeaccuracy": "100", "startratio": "0", "endratio": "1", "reverse": "FALSE"} {
		if fx.val(k) != v {
			return
		}
	}
	first, ok := oi(n.val("start"))
	if !ok || first <= 0 || first > 1000000000 {
		return
	}
	end, ok := oi(n.val("end"))
	length := int64(25)
	if endBlack {
		length = 19
	}
	if !ok || end != first+length {
		return
	}
	a, b := &tr.Clips[0], &tr.Clips[1]
	for i, k := range track.list("clipitem") {
		c := &tr.Clips[i]
		if !k.shape("name enabled duration rate start end in out file", "", "id frameBlend") || c.ID == "" ||
			(k.attr("frameBlend") != "" && k.attr("frameBlend") != "FALSE") || !trueOrAbsent(k, "enabled") || !clock.matches(k.one("rate")) {
			return
		}
		for _, key := range []string{"start", "end", "in", "out", "duration"} {
			if _, ok := oi(k.val(key)); !ok {
				return
			}
		}
		f := k.one("file")
		if !f.shape("name pathurl rate duration media", "", "id") || c.File == nil || c.File.ID == "" || f.val("pathurl") == "" ||
			!clock.matches(f.one("rate")) || !f.one("media").shape("video", "", "") || !f.one("media").one("video").shape("samplecharacteristics", "", "") ||
			!clock.exactSc(f.one("media").one("video").one("samplecharacteristics")) || dissolveSize(f.one("media").one("video").one("samplecharacteristics")) != dissolveSize(sc) {
			return
		}
		dur, ok := oi(f.val("duration"))
		if !ok || dur <= 0 || dur > 1000000000 || c.Duration <= 0 || *c.In < 0 || *c.Out > dur || *c.Out <= *c.In {
			return
		}
	}
	if a.ID == b.ID || a.File.ID == b.File.ID || a.File.Path == b.File.Path || *a.Start != 0 || *a.End != -1 ||
		*b.End <= end || *b.End > 1000000000 || *b.End != s.Duration || *a.Out-*a.In != end {
		return
	}
	if endBlack {
		// For end-black the outgoing cut sits at the END of the fade. There
		// is no incoming dissolve source: B must begin after a real black gap.
		if *b.Start <= end || *b.Start >= *b.End || *b.Out-*b.In != *b.End-*b.Start {
			return
		}
		a.End = intptr(end)
		tr.EndBlack = true
	} else {
		if *b.Start != -1 || *b.Out-*b.In != *b.End-first {
			return
		}
		cut := first + 12
		// Centered XML includes the overlap in both clip trims.
		a.End = intptr(cut)
		a.Out = intptr(*a.Out - 13)
		b.Start = intptr(cut)
		b.In = intptr(*b.In + 12)
	}
	tr.Dissolve = true
	tr.Extra = nil
}

func dissolveItem(rate tl.Rat, endBlack bool) itemMap {
	clock, _ := clockForRate(rate)
	in, out, key := int64(12), int64(13), clock.prop
	if endBlack {
		in, out, key = 19, 0, endBlackProp
	}
	return itemMap{"OTIO_SCHEMA": "Transition.1", "name": "Cross Dissolve", "transition_type": "SMPTE_Dissolve",
		"in_offset": rationalTime(in, rate), "out_offset": rationalTime(out, rate),
		"metadata": itemMap{"vgit": itemMap{"props": itemMap{key: true}}}}
}

func exportDissolve(t *tl.Timeline, ids []tl.ItemID, tr *track, cut int64) error {
	fail := errors.New("Premiere dissolve no longer fits its calibrated alignment, handle or gap layout")
	clock, ok := clockForRate(t.Rate)
	if !ok {
		return fail
	}
	endBlack := len(ids) == 4 && clock.rate.Eq(tl.I(30)) && t.Items[ids[2]].Kind == tl.KGap
	if (!endBlack && len(ids) != 3) || len(tr.Clips) != 2 || len(tr.Extra) != 0 {
		return fail
	}
	pre, post, key, bi := int64(12), int64(13), clock.prop, 2
	if endBlack {
		gap := t.Items[ids[2]]
		if len(gap.Props) > 0 || gap.Name != "" || !gap.In.IsZero() || gap.Media != "" {
			return fail
		}
		pre, post, key, bi = 19, 0, endBlackProp, 3
	}
	if cut <= pre {
		return fail
	}
	it := t.Items[ids[1]]
	if it.Kind != tl.KTransition || it.Name != "Cross Dissolve" || !it.In.IsZero() || !it.Out.Eq(tl.I(pre+post).Div(clock.rate)) ||
		!it.Rate.Eq(t.Rate) || string(it.Props[key]) != "true" || len(it.Props) != 2 {
		return fail
	}
	var off struct {
		Value  int64
		Rate   float64
		Schema string `json:"OTIO_SCHEMA"`
	}
	if json.Unmarshal(it.Props["otio.in_offset"], &off) != nil || off.Value != pre || off.Rate != clock.rate.Float() || off.Schema != "RationalTime.1" {
		return fail
	}
	a, b := &tr.Clips[0], &tr.Clips[1]
	fa, fb := metaMedia(t.Items[ids[0]]), metaMedia(t.Items[ids[bi]])
	if fa == nil || fb == nil || a.File == nil || b.File == nil || a.File.Path == "" || b.File.Path == "" || *a.End != cut || *a.Out+post > fa.Duration {
		return fail
	}
	if endBlack {
		if *b.Start <= cut || *b.End <= *b.Start {
			return fail
		}
		tr.EndBlack = true
		tr.Extra = []opaque{{XMLName: xml.Name{Local: "transitionitem"}, Inner: fmt.Sprintf("<start>%d</start><end>%d</end><alignment>end-black</alignment><cutPointTicks>%s</cutPointTicks><rate><timebase>30</timebase><ntsc>FALSE</ntsc></rate>%s", cut-19, cut, endBlackTicks, dissolveEffect)}}
	} else {
		if *b.Start != cut || *b.In < pre || *b.End <= cut+post {
			return fail
		}
		a.Out = intptr(*a.Out + post)
		b.Start = intptr(-1)
		b.In = intptr(*b.In - pre)
		tr.Extra = []opaque{clock.dissolveNode(cut)}
	}
	a.End = intptr(-1)
	a.Duration = fa.Duration
	b.Duration = fb.Duration
	tr.Dissolve = true
	return nil
}

// Only use the interleaved wire form for the exact layout authorized above.
func (t track) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	type ordinary track
	if !t.Dissolve {
		return e.EncodeElement(ordinary(t), start)
	}
	if len(t.Clips) != 2 || len(t.Extra) != 1 || t.Extra[0].XMLName.Local != "transitionitem" {
		return errors.New("invalid ordered dissolve track")
	}
	start.Attr = t.Attrs
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	child := func(name string, v any) error {
		return e.EncodeElement(v, xml.StartElement{Name: xml.Name{Local: name}})
	}
	if t.Enabled != "" {
		if err := child("enabled", t.Enabled); err != nil {
			return err
		}
	}
	if t.Locked != "" {
		if err := child("locked", t.Locked); err != nil {
			return err
		}
	}
	if err := child("clipitem", t.Clips[0]); err != nil {
		return err
	}
	if err := child("transitionitem", t.Extra[0]); err != nil {
		return err
	}
	if err := child("clipitem", t.Clips[1]); err != nil {
		return err
	}
	return e.EncodeToken(start.End())
}
