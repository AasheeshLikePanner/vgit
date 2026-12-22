package xmeml

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"github.com/AasheeshLikePanner/vgit/internal/premiereclock"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"io"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Admission uses the same bound as media decoding, but only for files actually
// used by this review (not disabled clip references).
func (s OverlayPreviewSource) checkPictureBudget(rate tl.Rat) error {
	limit := premiereclock.MaxSourceFrames(rate)
	if s.FileFrames < 1 || s.FileFrames > limit {
		return fmt.Errorf("source declares %d frames; maximum at %s fps is %d", s.FileFrames, rate, limit)
	}
	return nil
}

// OverlayPreviewPlan describes a bounded picture-only reconstruction. It is
// not an editable import or a claim that arbitrary Premiere effects round-trip.
type OverlayPreviewPlan struct {
	Width, Height, FPS, OffsetX, OffsetY int // FPS is the legacy nominal timebase. Use Rate for physical timing.
	Rate                                 tl.Rat
	Base                                 []OverlayPreviewSource
	Upper                                OverlayPreviewSource
}

type OverlayPreviewSource struct {
	Path       string // Original local file URL; callers must resolve it explicitly.
	In, Out    int64
	FileFrames int64 // Declared full source duration, not the timeline edit length.
}

// A source file may describe its audio stream even when no corresponding
// clip is present in the sequence audio tracks. These static fields have
// no bearing on the picture-only preview; audio edit elements do.
func overlaySourceAudioMetadata(a *overlayNode) bool {
	if a == nil {
		return true
	}
	sc := a.one("samplecharacteristics")
	return a.shape("samplecharacteristics channelcount", "", "") &&
		sc.shape("depth samplerate", "", "") &&
		(a.val("channelcount") == "1" || a.val("channelcount") == "2") &&
		(sc.val("depth") == "16" || sc.val("depth") == "24") &&
		(sc.val("samplerate") == "44100" || sc.val("samplerate") == "48000")
}

type overlayNode struct {
	tag      string
	text     string
	attrs    []xml.Attr
	children []*overlayNode
}

func readOverlayTree(data []byte) (*overlayNode, error) {
	if len(data) == 0 || len(data) > 16<<20 {
		return nil, fmt.Errorf("XML size outside preview bounds")
	}
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	var root *overlayNode
	var stack []*overlayNode
	count := 0
	dtd := false
	for {
		t, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		switch v := t.(type) {
		case xml.StartElement:
			count++
			if v.Name.Space != "" || count > 100000 || len(stack) >= 64 {
				return nil, fmt.Errorf("XML structure outside preview bounds")
			}
			n := &overlayNode{tag: v.Name.Local, attrs: v.Attr}
			attrs := map[string]bool{}
			for _, a := range n.attrs {
				if a.Name.Space != "" || attrs[a.Name.Local] {
					return nil, fmt.Errorf("ambiguous XML attribute")
				}
				attrs[a.Name.Local] = true
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, fmt.Errorf("multiple roots")
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				n := stack[len(stack)-1]
				n.text += string(v)
			} else if strings.TrimSpace(string(v)) != "" {
				return nil, fmt.Errorf("text outside root")
			}
		case xml.Directive:
			if dtd || root != nil || strings.TrimSpace(string(v)) != "DOCTYPE xmeml" {
				return nil, fmt.Errorf("unsupported XML directive")
			}
			dtd = true
		case xml.ProcInst:
			if root != nil || v.Target != "xml" {
				return nil, fmt.Errorf("unsupported processing instruction")
			}
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, fmt.Errorf("missing XML root")
	}
	return root, nil
}

func (n *overlayNode) list(k string) []*overlayNode {
	var out []*overlayNode
	if n != nil {
		for _, c := range n.children {
			if c.tag == k {
				out = append(out, c)
			}
		}
	}
	return out
}
func (n *overlayNode) one(k string) *overlayNode {
	l := n.list(k)
	if len(l) != 1 {
		return nil
	}
	return l[0]
}
func (n *overlayNode) val(k string) string {
	c := n.one(k)
	if c == nil || len(c.children) != 0 || len(c.attrs) != 0 {
		return ""
	}
	return strings.TrimSpace(c.text)
}
func (n *overlayNode) attr(k string) string {
	for _, a := range n.attrs {
		if a.Name.Local == k {
			return a.Value
		}
	}
	return ""
}
func (n *overlayNode) shape(single, repeat, attrs string) bool {
	if n == nil || strings.TrimSpace(n.text) != "" {
		return false
	}
	count := map[string]bool{}
	has := func(s, k string) bool { return strings.Contains(" "+s+" ", " "+k+" ") }
	for _, c := range n.children {
		if !has(repeat, c.tag) && (!has(single, c.tag) || count[c.tag]) {
			return false
		}
		count[c.tag] = true
	}
	for _, a := range n.attrs {
		if !has(attrs, a.Name.Local) {
			return false
		}
	}
	return true
}
func oi(s string) (int64, bool) { x, e := strconv.ParseInt(s, 10, 64); return x, e == nil }
func orate(n *overlayNode) bool {
	_, ok := premiereclock.FromXML(n.val("timebase"), n.val("ntsc"))
	return n.shape("timebase ntsc", "", "") && ok
}
func overlayRate(n *overlayNode) tl.Rat {
	rate, _ := premiereclock.FromXML(n.val("timebase"), n.val("ntsc"))
	return rate
}

// Every rate declaration including file and sequence timecode must agree;
// 23.976 is not 24. This recipe does no frame-rate conversion.
func oneOverlayClock(n *overlayNode, rate tl.Rat) bool {
	if n.tag == "rate" && (!orate(n) || overlayRate(n) != rate) {
		return false
	}
	if n.tag == "timecode" && rate != tl.I(24) && (!n.shape("rate string frame displayformat", "", "") ||
		n.one("rate") == nil || n.val("displayformat") != "NDF" || n.val("frame") != "0" || n.val("string") != "00:00:00:00") {
		return false
	}
	for _, c := range n.children {
		if !oneOverlayClock(c, rate) {
			return false
		}
	}
	return true
}
func ostill(n *overlayNode) bool {
	for _, k := range []string{"pixelaspectratio", "anamorphic", "fielddominance", "alphatype"} {
		v := n.val(k)
		if len(n.list(k)) > 0 && v != map[string]string{"pixelaspectratio": "square", "anamorphic": "FALSE", "fielddominance": "none", "alphatype": "none"}[k] {
			return false
		}
	}
	return true
}
func orect(n *overlayNode, sequence bool, width, height int) bool {
	keys := "rate width height pixelaspectratio anamorphic fielddominance"
	if sequence {
		keys += " codec colordepth"
	}
	return n.shape(keys, "", "") && orate(n.one("rate")) && n.val("width") == strconv.Itoa(width) && n.val("height") == strconv.Itoa(height) && ostill(n) && (!sequence || len(n.list("colordepth")) == 0 || n.val("colordepth") == "24")
}
func ospan(n *overlayNode) (int64, int64, bool) {
	s, a := oi(n.val("start"))
	e, b := oi(n.val("end"))
	return s, e, a && b && s >= 0 && s < e
}
func onumber(n *overlayNode, k string) (float64, bool) {
	v, e := strconv.ParseFloat(n.val(k), 64)
	return v, e == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}
func ocheckedEffect(f *overlayNode, id string) (map[string]*overlayNode, bool) {
	m := map[string]*overlayNode{}
	e := f.one("effect")
	if !f.shape("effect", "", "") || !e.shape("name effectid effectcategory effecttype mediatype pproBypass", "parameter", "") || e.val("effectid") != id || e.val("effectcategory") != "motion" || e.val("effecttype") != "motion" || e.val("mediatype") != "video" || e.val("pproBypass") != "false" {
		return nil, false
	}
	for _, p := range e.list("parameter") {
		k := p.val("parameterid")
		if k == "" || m[k] != nil || !p.shape("parameterid name valuemin valuemax value", "", "authoringApp") || p.attr("authoringApp") != "PremierePro" {
			return nil, false
		}
		m[k] = p
	}
	return m, true
}
func otranslation(filters []*overlayNode, width, height int) (int, int, bool) {
	if len(filters) != 2 {
		return 0, 0, false
	}
	m, ok := ocheckedEffect(filters[0], "basic")
	o, ok2 := ocheckedEffect(filters[1], "opacity")
	if !ok || !ok2 || len(m) != 9 || len(o) != 1 {
		return 0, 0, false
	}
	for k, want := range map[string]float64{"scale": 100, "rotation": 0, "antiflicker": 0, "leftcrop": 0, "rightcrop": 0, "topcrop": 0, "bottomcrop": 0} {
		if m[k] == nil {
			return 0, 0, false
		}
		if f, ok := onumber(m[k], "value"); !ok || f != want {
			return 0, 0, false
		}
	}
	if o["opacity"] == nil {
		return 0, 0, false
	}
	if f, ok := onumber(o["opacity"], "value"); !ok || f != 100 {
		return 0, 0, false
	}
	pair := func(n *overlayNode) (float64, float64, bool) {
		v := n.one("value")
		if !v.shape("horiz vert", "", "") {
			return 0, 0, false
		}
		x, a := onumber(v, "horiz")
		y, b := onumber(v, "vert")
		return x, y, a && b
	}
	x, y, a := pair(m["center"])
	ax, ay, b := pair(m["centerOffset"])
	if !a || !b || ax != 0 || ay != 0 {
		return 0, 0, false
	}
	x *= float64(width)
	y *= float64(height)
	rx, ry := math.Round(x), math.Round(y)
	// Require nearly integral offsets (Premiere serializes six decimal places)
	// and even coordinates for the explicitly supported 4:2:0 raster.
	if math.Abs(x-rx) > 0.001 || math.Abs(y-ry) > 0.001 || math.Abs(rx) >= float64(width) || math.Abs(ry) >= float64(height) || int(rx)%2 != 0 || int(ry)%2 != 0 {
		return 0, 0, false
	}
	return int(rx), int(ry), true
}

// PlanOverlayPreview admits only an exact static two-layer video window.
// It examines interchange bytes without changing their normal import policy.
func PlanOverlayPreview(data []byte, start, end int64) (OverlayPreviewPlan, error) {
	var plan OverlayPreviewPlan
	bad := func(reason string) (OverlayPreviewPlan, error) {
		return OverlayPreviewPlan{}, fmt.Errorf("overlay preview: %s", reason)
	}
	if start < 0 || start >= end || end > 30*60*60 || end-start > 30*60 {
		return bad("invalid or oversized frame window")
	}
	r, e := readOverlayTree(data)
	if e != nil {
		return bad(e.Error())
	}
	if r.tag != "xmeml" || !r.shape("sequence", "", "version") || r.attr("version") != "4" {
		return bad("expected one xmeml v4 sequence")
	}
	s := r.one("sequence")
	if !s.shape("uuid duration rate name media timecode labels logginginfo", "", "id TL.SQAudioVisibleBase TL.SQVideoVisibleBase TL.SQVisibleBaseTime TL.SQAVDividerPosition TL.SQHideShyTracks TL.SQHeaderWidth TL.SQDataTrackViewControlState Monitor.ProgramZoomOut Monitor.ProgramZoomIn TL.SQTimePerPixel MZ.EditLine MZ.Sequence.PreviewFrameSizeHeight MZ.Sequence.PreviewFrameSizeWidth MZ.Sequence.AudioTimeDisplayFormat MZ.Sequence.PreviewRenderingClassID MZ.Sequence.PreviewRenderingPresetCodec MZ.Sequence.PreviewRenderingPresetPath MZ.Sequence.PreviewUseMaxRenderQuality MZ.Sequence.PreviewUseMaxBitDepth MZ.Sequence.EditingModeGUID MZ.Sequence.VideoTimeDisplayFormat MZ.WorkOutPoint MZ.WorkInPoint explodedTracks") || !orate(s.one("rate")) {
		return bad("unsupported sequence settings")
	}
	rate := overlayRate(s.one("rate"))
	if !oneOverlayClock(s, rate) || end*rate.D > 3600*rate.N || (end-start)*rate.D > 60*rate.N {
		return bad("mixed or unsupported frame clock or timecode")
	}
	d, ok := oi(s.val("duration"))
	if !ok || d < end {
		return bad("window outside declared duration")
	}
	m := s.one("media")
	v := m.one("video")
	f := v.one("format")
	sc := f.one("samplecharacteristics")
	width, height := 1280, 720
	if sc.val("width") == "1920" && sc.val("height") == "1080" {
		width, height = 1920, 1080
	}
	if !m.shape("video audio", "", "") || !v.shape("format", "track", "") || !f.shape("samplecharacteristics", "", "") || !orect(sc, true, width, height) {
		return bad("expected progressive square-pixel 720p or 1080p video on a supported matched frame clock")
	}
	if audio := m.one("audio"); audio != nil {
		if !audio.shape("numOutputChannels format outputs", "track", "") {
			return bad("unsupported audio container")
		}
		for _, t := range audio.list("track") {
			for _, n := range t.children {
				if n.tag != "enabled" && n.tag != "locked" && n.tag != "outputchannelindex" {
					return bad("audio edit or effect not supported by picture-only preview")
				}
			}
		}
	}
	defs := map[string]*overlayNode{}
	for _, t := range v.list("track") {
		for _, c := range t.list("clipitem") {
			f := c.one("file")
			if f == nil {
				continue
			}
			id := f.attr("id")
			if id == "" {
				return bad("missing source file ID")
			}
			if len(f.children) > 0 {
				if defs[id] != nil {
					return bad("duplicate source declaration")
				}
				defs[id] = f
			}
		}
	}

	type part struct {
		lo, hi int64
		source OverlayPreviewSource
	}
	var base []part
	var upper bool
	ids := map[string]bool{}
	for ti, t := range v.list("track") {
		if !t.shape("enabled locked", "clipitem generatoritem transitionitem", "TL.SQTrackShy TL.SQTrackExpandedHeight TL.SQTrackExpanded MZ.TrackTargeted") || t.val("enabled") != "TRUE" {
			return bad("unsupported track settings")
		}
		for _, n := range t.children {
			switch n.tag {
			case "enabled", "locked":
				continue
			}
			ts, te, ok := ospan(n)
			if !ok {
				return bad("ambiguous clip or transition placement")
			}
			if te <= start || ts >= end {
				continue
			}
			if n.tag != "clipitem" {
				return bad("generator or transition in active span")
			}
			id := n.attr("id")
			if id == "" || ids[id] {
				return bad("duplicate or missing active clip ID")
			}
			ids[id] = true
			if !n.shape("masterclipid name enabled duration rate start end in out pproTicksIn pproTicksOut compositemode alphatype pixelaspectratio anamorphic file logginginfo colorinfo labels", "filter", "id") {
				return bad("unknown active clip field")
			}
			if color := n.one("colorinfo"); color != nil {
				if !color.shape("lut lut1 asc_sop asc_sat lut2", "", "") {
					return bad("active color metadata")
				}
				for _, c := range color.children {
					if len(c.children) != 0 || len(c.attrs) != 0 || strings.TrimSpace(c.text) != "" {
						return bad("active color metadata")
					}
				}
			}
			if n.val("enabled") != "TRUE" {
				return bad("nonenabled clip in active span")
			}
			lo, hi := max(start, ts), min(end, te)
			src, ok := previewSource(defs, n, ts, te, lo, hi, width, height)
			if !ok {
				return bad("invalid local source or non-unit timing")
			}
			if err := src.checkPictureBudget(rate); err != nil {
				return bad(err.Error())
			}
			switch ti {
			case 0:
				if len(n.list("filter")) != 0 || (len(n.list("compositemode")) != 0 && n.val("compositemode") != "normal") {
					return bad("non-normal lower picture")
				}
				base = append(base, part{lo, hi, src})
			case 1:
				if upper || ts > start || te < end || n.val("compositemode") != "texturize" {
					return bad("one upper Overlay clip must cover the entire requested window")
				}
				x, y, ok := otranslation(n.list("filter"), width, height)
				if !ok || x != 0 || y < -height/2 || y > height/2 {
					return bad("unsupported upper geometry or opacity")
				}
				plan.OffsetX, plan.OffsetY, plan.Upper = x, y, src
				upper = true
			default:
				return bad("more than two active picture layers")
			}
		}
	}
	if !upper || len(base) == 0 || len(base) > 32 {
		return bad("missing upper or lower span")
	}
	sort.Slice(base, func(i, j int) bool { return base[i].lo < base[j].lo })
	at := start
	for _, p := range base {
		if p.lo != at {
			return bad("lower pictures overlap or leave a gap")
		}
		plan.Base = append(plan.Base, p.source)
		at = p.hi
	}
	if at != end {
		return bad("lower pictures leave an uncovered tail")
	}
	plan.Width, plan.Height, plan.FPS = width, height, int((rate.N+rate.D-1)/rate.D)
	plan.Rate = rate
	return plan, nil
}

func previewSource(defs map[string]*overlayNode, c *overlayNode, ts, te, lo, hi int64, width, height int) (OverlayPreviewSource, bool) {
	var none OverlayPreviewSource
	i, a := oi(c.val("in"))
	o, b := oi(c.val("out"))
	if !a || !b || i < 0 || o > 30*60*60 || o <= i || o-i != te-ts || !orate(c.one("rate")) || !ostill(c) {
		return none, false
	}
	rate := overlayRate(c.one("rate"))
	if o*rate.D > 3600*rate.N {
		return none, false
	}
	// For the new review clocks require both independent Adobe
	// tick declarations in addition to the XML frame offsets.
	if rate != tl.I(24) && (c.one("pproTicksIn") == nil || c.one("pproTicksOut") == nil) {
		return none, false
	}
	ticksPerFrame := int64(254016000000) * rate.D / rate.N
	for _, k := range []string{"pproTicksIn", "pproTicksOut"} {
		if len(c.list(k)) != 0 {
			w := i
			if k == "pproTicksOut" {
				w = o
			}
			if ticks, ok := oi(c.val(k)); !ok || ticks != w*ticksPerFrame {
				return none, false
			}
		}
	}
	ref := c.one("file")
	if ref == nil || strings.TrimSpace(ref.text) != "" {
		return none, false
	}
	if len(ref.children) == 0 && !ref.shape("", "", "id") {
		return none, false
	}
	f := defs[ref.attr("id")]
	if !f.shape("name pathurl rate duration timecode media", "", "id") || !orate(f.one("rate")) {
		return none, false
	}
	fd, ok := oi(f.val("duration"))
	if !ok || o > fd {
		return none, false
	}
	m := f.one("media")
	v := m.one("video")
	if !m.shape("video audio", "", "") || !v.shape("samplecharacteristics", "", "") || !orect(v.one("samplecharacteristics"), false, width, height) {
		return none, false
	}
	if !overlaySourceAudioMetadata(m.one("audio")) {
		return none, false
	}
	p := f.val("pathurl")
	u, e := url.Parse(p)
	if e != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") || strings.ContainsAny(u.Path, "\\\x00\r\n") {
		return none, false
	}
	return OverlayPreviewSource{Path: p, In: i + lo - ts, Out: i + hi - ts, FileFrames: fd}, true
}
