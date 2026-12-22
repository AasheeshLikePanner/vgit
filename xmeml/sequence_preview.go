package xmeml

import (
	"errors"
	"fmt"
	"strings"
)

// A read-only recipe. None of these steps creates an editable interchange item.
type ReviewStep struct {
	Kind   string // source, overlay, black
	Frames int64
	Source OverlayPreviewSource
}
type SequenceReview struct {
	Steps   []ReviewStep
	Frames  int64
	Overlay OverlayPreviewPlan
}

func noSequenceAudio(m *overlayNode) bool {
	a := m.one("audio")
	if a == nil {
		return true
	}
	if !a.shape("numOutputChannels format outputs", "track", "") || a.val("numOutputChannels") != "1" {
		return false
	}
	f := a.one("format")
	sc := f.one("samplecharacteristics")
	if !f.shape("samplecharacteristics", "", "") || !sc.shape("depth samplerate", "", "") || sc.val("depth") != "16" || sc.val("samplerate") != "44100" {
		return false
	}
	outs := a.one("outputs")
	groups := outs.list("group")
	if !outs.shape("", "group", "") || len(groups) != 2 {
		return false
	}
	for i, g := range groups {
		ch := g.one("channel")
		idx := fmt.Sprint(i + 1)
		if !g.shape("index numchannels downmix channel", "", "") || g.val("index") != idx || g.val("numchannels") != "1" || g.val("downmix") != "0" || !ch.shape("index", "", "") || ch.val("index") != idx {
			return false
		}
	}
	for _, t := range a.list("track") {
		if !t.shape("enabled locked outputchannelindex", "", "TL.SQTrackAudioKeyframeStyle TL.SQTrackShy TL.SQTrackExpandedHeight TL.SQTrackExpanded MZ.TrackTargeted PannerCurrentValue PannerIsInverted PannerStartKeyframe PannerName currentExplodedTrackIndex totalExplodedTrackCount premiereTrackType") || t.val("enabled") != "TRUE" || (t.val("outputchannelindex") != "1" && t.val("outputchannelindex") != "2") {
			return false
		}
	}
	return true
}

func plainReviewClip(n *overlayNode) bool {
	if !n.shape("masterclipid name enabled duration rate start end in out pproTicksIn pproTicksOut compositemode alphatype pixelaspectratio anamorphic file logginginfo colorinfo labels", "", "id") || (len(n.list("compositemode")) != 0 && n.val("compositemode") != "normal") {
		return false
	}
	if color := n.one("colorinfo"); color != nil {
		if !color.shape("lut lut1 asc_sop asc_sat lut2", "", "") {
			return false
		}
		for _, v := range color.children {
			if len(v.children) != 0 || len(v.attrs) != 0 || strings.TrimSpace(v.text) != "" {
				return false
			}
		}
	}
	return true
}

func blackTail(n *overlayNode, dur int64) (int64, bool) {
	if !n.shape("name enabled duration start end in out rate effect", "", "id") || n.attr("id") == "" || n.val("enabled") != "TRUE" || !orate(n.one("rate")) {
		return 0, false
	}
	lo, hi, ok := ospan(n)
	i, a := oi(n.val("in"))
	o, b := oi(n.val("out"))
	d, k := oi(n.val("duration"))
	if !ok || hi != dur || !a || !b || !k || i < 0 || o < i || o > d || o-i != hi-lo {
		return 0, false
	}
	f := n.one("effect")
	if !f.shape("name effectid effectcategory effecttype mediatype parameter", "", "") || f.val("name") != "Color" || f.val("effectid") != "Color" || f.val("effectcategory") != "Matte" || f.val("effecttype") != "generator" || f.val("mediatype") != "video" {
		return 0, false
	}
	p := f.one("parameter")
	v := p.one("value")
	if !p.shape("parameterid name value", "", "authoringApp") || p.attr("authoringApp") != "PremierePro" || p.val("name") != "Color" || p.val("parameterid") != "fillcolor" || !v.shape("red green blue alpha", "", "") {
		return 0, false
	}
	for _, ch := range []string{"red", "green", "blue", "alpha"} {
		if v.val(ch) != "0" {
			return 0, false
		}
	}
	return lo, true
}

func PlanSequenceReview(data []byte) (SequenceReview, error) {
	fail := func(s string) (SequenceReview, error) { return SequenceReview{}, errors.New("sequence review: " + s) }
	root, e := readOverlayTree(data)
	if e != nil {
		return fail(e.Error())
	}
	seq := root.one("sequence")
	m := seq.one("media")
	vid := m.one("video")
	tracks := vid.list("track")
	total, ok := oi(seq.val("duration"))
	if !ok || total < 3 || total > 1800 || len(tracks) < 2 || len(tracks) > 4 || !noSequenceAudio(m) {
		return fail("requires a bounded supported-rate sequence with no authored audio")
	}
	lower := tracks[0]
	upper := tracks[1]
	tail := lower.one("generatoritem")
	matte, ok := blackTail(tail, total)
	if !ok {
		return fail("requires exactly one final black Color generator on the bottom picture track")
	}
	var active *overlayNode
	var ulo, uhi int64
	defs := map[string]*overlayNode{}
	ids := map[string]bool{}
	for ti, t := range tracks {
		for _, n := range t.children {
			switch n.tag {
			case "enabled", "locked":
				continue
			case "generatoritem":
				if ti == 0 && n == tail {
					continue
				}
				return fail("generator over content")
			case "clipitem":
			default:
				return fail("unsupported timeline item")
			}
			if ti > 1 {
				return fail("extra active picture track")
			}
			id := n.attr("id")
			if id == "" || ids[id] || id == tail.attr("id") {
				return fail("ambiguous item ID")
			}
			ids[id] = true
			f := n.one("file")
			if f == nil || f.attr("id") == "" {
				return fail("missing source reference")
			}
			if len(f.children) > 0 {
				key := f.attr("id")
				if defs[key] != nil {
					return fail("duplicate source definition")
				}
				defs[key] = f
			}
			l, h, valid := ospan(n)
			if !valid || h > total {
				return fail("invalid clip span")
			}
			if ti == 1 && n.val("enabled") == "TRUE" {
				if active != nil {
					return fail("requires one upper Overlay")
				}
				active = n
				ulo, uhi = l, h
			}
		}
	}
	if active == nil || uhi > matte || uhi-ulo > 300 {
		return fail("one upper Overlay must lie before the final black tail")
	}
	// Whole XML audit: a source/master effect or another blocker cannot be
	// dropped just because it lies outside the Overlay interval.
	inspected, err := Inspect(data)
	if err != nil {
		return fail(err.Error())
	}
	required := map[string]int{"generatoritem:Color": 1, "compositemode:texturize": 1, "filter:basic": 1, "filter:opacity": 1}
	for _, b := range inspected.Blockers {
		k := b.Feature + ":" + b.Detail
		if required[k] != 1 {
			return fail("unsupported " + b.String())
		}
		required[k]--
	}
	for _, n := range required {
		if n != 0 {
			return fail("unrecognized producer effect layout")
		}
	}
	overlay, err := PlanOverlayPreview(data, ulo, uhi)
	if err != nil {
		return fail(err.Error())
	}
	if total*overlay.Rate.D > 60*overlay.Rate.N || (uhi-ulo)*overlay.Rate.D > 10*overlay.Rate.N {
		return fail("sequence or Overlay exceeds time limit")
	}
	// 30000/1001 and 60000/1001 require a five-frame multiple to end on a whole sample.
	if (total*48000*overlay.Rate.D)%overlay.Rate.N != 0 {
		return fail("sequence end is not an integral 48 kHz sample boundary")
	}
	if len(overlay.Base) > 4 {
		return fail("too many lower sources under Overlay")
	}
	for _, n := range upper.list("clipitem") {
		if n == active {
			continue
		}
		l, h, _ := ospan(n)
		if n.val("enabled") != "FALSE" || !plainReviewClip(n) {
			return fail("unsupported inactive item")
		}
		if _, ok := previewSource(defs, n, l, h, l, h, overlay.Width, overlay.Height); !ok {
			return fail("ambiguous inactive source")
		}
	}
	plan := SequenceReview{Frames: total, Overlay: overlay}
	cursor := int64(0)
	clips := lower.list("clipitem")
	if len(clips) == 0 || len(clips) > 12 {
		return fail("ordinary track must have 1–12 clips")
	}
	for _, n := range clips {
		l, h, ok := ospan(n)
		if !ok || l != cursor || h > matte || n.val("enabled") != "TRUE" || !plainReviewClip(n) {
			return fail("lower clips must be consecutive, enabled and unmodified")
		}
		appendSource := func(a, b int64) bool {
			if a >= b {
				return true
			}
			s, ok := previewSource(defs, n, l, h, a, b, overlay.Width, overlay.Height)
			if ok {
				plan.Steps = append(plan.Steps, ReviewStep{Kind: "source", Frames: b - a, Source: s})
			}
			return ok
		}
		src, ok := previewSource(defs, n, l, h, l, h, overlay.Width, overlay.Height)
		if !ok {
			return fail("invalid source or timing")
		}
		if err := src.checkPictureBudget(overlay.Rate); err != nil {
			return fail(err.Error())
		}
		if !appendSource(l, min(h, ulo)) {
			return fail("invalid source range")
		}
		if l <= ulo && ulo < h {
			plan.Steps = append(plan.Steps, ReviewStep{Kind: "overlay", Frames: uhi - ulo})
		}
		if !appendSource(max(l, uhi), h) {
			return fail("invalid source range")
		}
		cursor = h
	}
	if cursor != matte {
		return fail("bottom track does not meet matte exactly")
	}
	plan.Steps = append(plan.Steps, ReviewStep{Kind: "black", Frames: total - matte})
	return plan, nil
}
