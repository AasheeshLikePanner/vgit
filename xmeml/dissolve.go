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
// 30 fps, two progressive opaque video clips, one centered 25-frame ramp.
const dissolveProp = "xmeml.center_dissolve_30_25"
const dissolveEffect = "<effect><name>Cross Dissolve</name><effectid>Cross Dissolve</effectid><effectcategory>Dissolve</effectcategory><effecttype>transition</effecttype><mediatype>video</mediatype><wipecode>0</wipecode><wipeaccuracy>100</wipeaccuracy><startratio>0</startratio><endratio>1</endratio><reverse>FALSE</reverse></effect>"

func n30(n *overlayNode) bool {
	return n.shape("timebase ntsc", "", "") && n.val("timebase") == "30" && n.val("ntsc") == "FALSE"
}
func trueOrAbsent(n *overlayNode, k string) bool { return n.one(k) == nil || n.val(k) == "TRUE" }
func intptr(x int64) *int64                      { return &x }
func dissolveSize(n *overlayNode) string {
	if n == nil {
		return ""
	}
	return n.val("width") + "x" + n.val("height")
}
func exactSc(n *overlayNode) bool {
	return n.shape("width height rate anamorphic pixelaspectratio fielddominance", "", "") && n30(n.one("rate")) &&
		(dissolveSize(n) == "320x180" || dissolveSize(n) == "1280x720" || dissolveSize(n) == "1920x1080") && n.val("pixelaspectratio") == "square" && n.val("anamorphic") == "FALSE" && n.val("fielddominance") == "none"
}
func dissolveNode(cut int64) opaque {
	return opaque{XMLName: xml.Name{Local: "transitionitem"}, Inner: fmt.Sprintf("<start>%d</start><end>%d</end><alignment>center</alignment><cutPointTicks>101606400000</cutPointTicks><rate><timebase>30</timebase><ntsc>FALSE</ntsc></rate>%s", cut-12, cut+13, dissolveEffect)}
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
	seq := root.one("sequence")
	if !seq.shape("name duration rate media", "", "id") || !n30(seq.one("rate")) || !seq.one("media").shape("video", "", "") {
		return
	}
	video := seq.one("media").one("video")
	if !video.shape("format track", "", "") || !video.one("format").shape("samplecharacteristics", "", "") || !exactSc(video.one("format").one("samplecharacteristics")) {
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
	if !n.shape("start end alignment cutPointTicks rate effect", "", "") || !n30(n.one("rate")) ||
		n.val("alignment") != "center" || n.val("cutPointTicks") != "101606400000" {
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
	if !ok || end != first+25 {
		return
	}
	a, b := &tr.Clips[0], &tr.Clips[1]
	for i, k := range track.list("clipitem") {
		c := &tr.Clips[i]
		if !k.shape("name enabled duration rate start end in out file", "", "id frameBlend") || c.ID == "" ||
			(k.attr("frameBlend") != "" && k.attr("frameBlend") != "FALSE") || !trueOrAbsent(k, "enabled") || !n30(k.one("rate")) {
			return
		}
		for _, key := range []string{"start", "end", "in", "out", "duration"} {
			if _, ok := oi(k.val(key)); !ok {
				return
			}
		}
		f := k.one("file")
		if !f.shape("name pathurl rate duration media", "", "id") || c.File == nil || c.File.ID == "" || f.val("pathurl") == "" ||
			!n30(f.one("rate")) || !f.one("media").shape("video", "", "") || !f.one("media").one("video").shape("samplecharacteristics", "", "") ||
			!exactSc(f.one("media").one("video").one("samplecharacteristics")) || dissolveSize(f.one("media").one("video").one("samplecharacteristics")) != dissolveSize(sc) {
			return
		}
		dur, ok := oi(f.val("duration"))
		if !ok || dur <= 0 || dur > 1000000000 || c.Duration <= 0 || *c.In < 0 || *c.Out > dur || *c.Out <= *c.In {
			return
		}
	}
	if a.ID == b.ID || a.File.ID == b.File.ID || a.File.Path == b.File.Path || *a.Start != 0 || *a.End != -1 || *b.Start != -1 ||
		*b.End <= end || *b.End > 1000000000 || *b.End != s.Duration || *a.Out-*a.In != end || *b.Out-*b.In != *b.End-first {
		return
	}
	cut := first + 12
	// XML includes both overlapping handles in its clip trims; VGit stores
	// unextended edit trims and models those handles on the transition item.
	a.End = intptr(cut)
	a.Out = intptr(*a.Out - 13)
	b.Start = intptr(cut)
	b.In = intptr(*b.In + 12)
	tr.Dissolve = true
	tr.Extra = nil
}

func dissolveItem(rate tl.Rat) itemMap {
	return itemMap{"OTIO_SCHEMA": "Transition.1", "name": "Cross Dissolve", "transition_type": "SMPTE_Dissolve",
		"in_offset": rationalTime(12, rate), "out_offset": rationalTime(13, rate),
		"metadata": itemMap{"vgit": itemMap{"props": itemMap{dissolveProp: true}}}}
}

func exportDissolve(t *tl.Timeline, ids []tl.ItemID, tr *track, cut int64) error {
	fail := errors.New("centered Premiere dissolve no longer fits the calibrated 30 fps, 12/13-handle layout")
	if len(ids) != 3 || len(tr.Clips) != 2 || cut <= 12 || len(tr.Extra) != 0 || !t.Rate.Eq(tl.I(30)) {
		return fail
	}
	it := t.Items[ids[1]]
	if it.Kind != tl.KTransition || it.Name != "Cross Dissolve" || !it.In.IsZero() || !it.Out.Eq(tl.R(25, 30)) || !it.Rate.Eq(t.Rate) || string(it.Props[dissolveProp]) != "true" || len(it.Props) != 2 {
		return fail
	}
	var off struct {
		Value, Rate int64
		Schema      string `json:"OTIO_SCHEMA"`
	}
	if json.Unmarshal(it.Props["otio.in_offset"], &off) != nil || off.Value != 12 || off.Rate != 30 || off.Schema != "RationalTime.1" {
		return fail
	}
	a, b := &tr.Clips[0], &tr.Clips[1]
	fa, fb := metaMedia(t.Items[ids[0]]), metaMedia(t.Items[ids[2]])
	if fa == nil || fb == nil || a.File == nil || b.File == nil || a.File.Path == "" || b.File.Path == "" || *a.End != cut || *b.Start != cut || *a.Out+13 > fa.Duration || *b.In < 12 || *b.End <= cut+13 {
		return fail
	}
	a.End = intptr(-1)
	a.Out = intptr(*a.Out + 13)
	a.Duration = fa.Duration
	b.Start = intptr(-1)
	b.In = intptr(*b.In - 12)
	b.Duration = fb.Duration
	tr.Dissolve = true
	tr.Extra = []opaque{dissolveNode(cut)}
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
