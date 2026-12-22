package xmeml

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// Feature is evidence from the input XML, not a list of every native setting
// in Premiere. XML-only values are carried for re-export, not rendered or
// merged as native effects. "not carried" identifies intentionally dropped
// editor bookkeeping, rather than claiming byte-for-byte fidelity.
type Feature struct {
	Location string      `json:"location"`
	Element  string      `json:"element"`
	Category string      `json:"category"`
	Handling string      `json:"handling"`
	Detail   string      `json:"detail,omitempty"`
	Effect   *EffectInfo `json:"effect,omitempty"`
}

type EffectInfo struct {
	ID         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Category   string `json:"category,omitempty"`
	Type       string `json:"type,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	Parameters int    `json:"parameters"`
	Keyframes  int    `json:"keyframes"`
	// Raw producer controls only, not interpreted optical opacity or rendered color.
	Matte *MatteControls `json:"matte_controls,omitempty"`
}

const (
	xmlOnly    = "xml_only"
	cutModel   = "cut_model"
	blocked    = "blocked"
	notCarried = "not_carried"
)

type featureAudit struct {
	inventory bool
	files     map[string]*sourceFile
	seenFiles map[string]bool
	nestDepth int
	blockers  []Issue
	features  []Feature
}

// auditFeatures is shared by inspect and import. Adding a rendering-affecting
// feature must change its policy here, not in a parallel CLI allowlist.
func auditFeatures(seq *sequence, files map[string]*sourceFile, inventory bool) *featureAudit {
	a := &featureAudit{inventory: inventory, files: files, seenFiles: map[string]bool{},
		blockers: []Issue{}, features: []Feature{}}
	a.sequence(seq, "sequence")
	return a
}

func (a *featureAudit) add(location, element, category, handling, detail string, effect *EffectInfo) {
	if handling == blocked {
		a.blockers = append(a.blockers, Issue{location, element, detail})
	}
	if a.inventory {
		a.features = append(a.features, Feature{location, element, category, handling, detail, effect})
	}
}

func (a *featureAudit) xml(location, element, category, detail string) {
	a.add(location, element, category, xmlOnly, detail, nil)
}

func (a *featureAudit) deny(location, element, category, detail string) {
	a.add(location, element, category, blocked, detail, nil)
}

func (a *featureAudit) sequence(seq *sequence, whereSeq string) {
	prefix := ""
	if whereSeq != "sequence" {
		prefix = whereSeq + " > "
	}
	for _, e := range seq.Media.Extra {
		a.deny(whereSeq+" media", e.XMLName.Local, "unsupported media", "only video and audio media containers are supported")
	}
	for _, e := range seq.Extra {
		a.element(whereSeq, "", e)
	}
	seen := map[string]string{}
	leveled := map[string]bool{}
	var references []struct{ where, id string }
	for _, group := range []struct {
		kind   string
		tracks *tracks
	}{{"video", seq.Media.Video}, {"audio", seq.Media.Audio}} {
		if group.tracks == nil {
			continue
		}
		for _, e := range group.tracks.Extra {
			a.element(prefix+group.kind+" settings", group.kind, e)
		}
		for ti, tr := range group.tracks.Tracks {
			where := fmt.Sprintf("%s%s track %d", prefix, group.kind, ti+1)
			for _, e := range tr.Extra {
				a.element(where, group.kind, e)
			}
			if tr.EndBlack {
				a.add(where, "transitionitem", "transition", cutModel, "19-frame video fade to black into a gap at 30 fps (XML review, not native parity)", nil)
			} else if tr.Dissolve {
				a.add(where, "transitionitem", "transition", cutModel, "centered Cross Dissolve: 12/13 frames at the declared sequence rate (XML review, not native parity)", nil)
			}
			a.trackSettings(where, group.kind, tr)
			for ci, c := range tr.Clips {
				pos := fmt.Sprintf("%s clip %d %q", where, ci+1, c.Name)
				if old, repeated := seen[c.ID]; c.ID != "" && repeated {
					a.deny(pos, "duplicate clip ID", "clip identity", fmt.Sprintf("%q is already used at %s", c.ID, old))
				} else if c.ID != "" {
					seen[c.ID] = pos
				}
				if c.ID == "" && len(c.Links) > 0 {
					a.deny(pos, "linked clip has no ID", "clip identity", "")
				}
				for _, l := range c.Links {
					references = append(references, struct{ where, id string }{pos, l.Ref})
				}
				a.clipSettings(pos, group.kind, c, tr, seq.Rate)
				opacityIndex, percentage := staticOpacity(c, group.kind)
				level, hasLevel := clipLevel(c, tr, group.kind, a.resolveFile(c.File))
				if hasLevel {
					leveled[c.ID] = true
				}
				for i, e := range c.Extra {
					if i == opacityIndex {
						fx := describeEffect(e)
						a.add(pos, "filter", "motion/compositing", cutModel, fmt.Sprintf("static normal Opacity %g%%", percentage), &fx)
						continue
					}
					if e.XMLName.Local == "filter" && hasLevel {
						fx := describeEffect(e)
						a.add(pos, "filter", "audio effect", cutModel, "static stereo level "+level, &fx)
						continue
					}
					if e.XMLName.Local == "masterclipid" {
						var ref string
						if decodeOpaque(e, &ref) == nil {
							id := strings.TrimSpace(ref)
							for _, fx := range seq.masterProcessing[id] {
								effect := fx.effect
								detail := fmt.Sprintf("%s on referenced master clip %q is not applied by the playback engine", firstNonempty(effect.ID, effect.Name, fx.element), id)
								a.add(pos, fx.element, "master "+fx.medium+" processing", blocked, detail, &effect)
							}
						}
					}
					a.element(pos, group.kind, e)
				}
				a.source(pos, c.File)
			}
		}
	}
	for _, ref := range references {
		if leveled[ref.id] {
			a.deny(ref.where, "link", "audio effect", "linked stereo Audio Levels is not supported")
		}
		if ref.id == "" || seen[ref.id] == "" {
			a.deny(ref.where, "unresolved clip link", "clip identity", ref.id)
		}
	}
}

func (a *featureAudit) element(where, kind string, e opaque) {
	tag := e.XMLName.Local
	switch tag {
	case "effect", "filter", "transitionitem", "generatoritem":
		fx := describeEffect(e)
		category := "effect"
		switch {
		case tag == "transitionitem":
			category = "transition"
		case tag == "generatoritem":
			category = "generator"
			if a.inventory && kind == "video" && fx.ID == "Color" {
				fx.Matte = reportedMatteControls(e)
			}
		case containsLabel(fx, "caption", "subtitle", "graphic", "title", "text"):
			category = "title/graphics"
		case containsLabel(fx, "lut", "lumetri", "color", "colour"):
			category = "color effect"
		case kind == "audio" || strings.EqualFold(fx.MediaType, "audio"):
			category = "audio effect"
		case containsLabel(fx, "timeremap", "time remap", "speed"):
			category = "time remap"
		case containsLabel(fx, "motion", "transform", "opacity"):
			category = "motion/compositing"
		}
		detail := fx.ID
		if detail == "" {
			detail = fx.Name
		}
		if kind == "audio" && fx.ID == "audiolevels" && fx.Keyframes > 0 {
			detail = fmt.Sprintf("animated Audio Levels (%d keyframes): only static clip gain is rendered; the automation curve is not applied", fx.Keyframes)
		}
		a.add(where, tag, category, blocked, detail, &fx)
	case "sequence":
		var n struct {
			Name  string  `xml:"name"`
			Media *opaque `xml:"media"`
		}
		decodeOpaque(e, &n)
		label := attr(e.Attrs, "id")
		if n.Name != "" {
			label += fmt.Sprintf(" %q", n.Name)
		}
		if n.Media == nil {
			label += " (reference)"
		} else {
			label += " (definition)"
		}
		a.deny(where, tag, "nested sequence", strings.TrimSpace(label))
		if a.inventory && n.Media != nil {
			where += " > nest " + firstNonempty(n.Name, attr(e.Attrs, "id"), "(unnamed)")
			if a.nestDepth >= 4 {
				a.add(where, tag, "nested sequence", notCarried, "inventory stops at four nesting levels", nil)
				return
			}
			var child sequence
			if decodeOpaque(e, &child) == nil {
				a.nestDepth++
				a.sequence(&child, where)
				a.nestDepth--
			}
		}
	case "multiclip", "multicam", "multicamclip", "angles":
		a.deny(where, tag, "multicam", "angle selection is not represented in VGit cuts")
	case "caption", "captions", "captionitem", "captiontrack", "subtitle", "subtitles", "subtitletrack":
		a.deny(where, tag, "captions", "caption content and timing are not represented in VGit cuts")
	case "colorinfo":
		if active, err := populated(e); err != nil || active {
			a.deny(where, tag, "color metadata", "nonempty color pipeline settings or LUTs")
		} else {
			a.xml(where, tag, "color metadata", "empty exporter placeholders; no grade is represented here")
		}
	case "compositemode":
		value := strings.TrimSpace(e.Inner)
		if value != "" && !strings.EqualFold(value, "normal") {
			a.deny(where, tag, "compositing", value)
		} else {
			a.xml(where, tag, "compositing", "normal")
		}
	case "subclipinfo", "syncoffset", "subframeoffset", "mediadelay", "mixedratesoffset", "stillframeoffset", "timeremap", "speed", "fielddominance":
		a.deny(where, tag, "timing or frame interpretation", "not represented in VGit cuts")
	case "timecode":
		if a.inventory {
			a.xml(where, tag, "timecode", timecodeDetails(e))
		}
	case "format", "samplecharacteristics":
		if a.inventory {
			a.xml(where, tag, "format", formatDetails(e))
		}
	case "numOutputChannels":
		n, err := strconv.Atoi(strings.TrimSpace(e.Inner))
		if err != nil || n < 1 || n > 2 {
			a.deny(where, tag, "audio routing", "only mono or stereo output is supported")
		} else {
			a.xml(where, tag, "audio routing", fmt.Sprintf("%d output channels", n))
		}
	case "outputs":
		var settings struct {
			Groups []struct {
				Index    int     `xml:"index"`
				Count    int     `xml:"numchannels"`
				Downmix  float64 `xml:"downmix"`
				Channels []struct {
					Index int `xml:"index"`
				} `xml:"channel"`
			} `xml:"group"`
		}
		valid := decodeOpaque(e, &settings) == nil && len(settings.Groups) <= 2
		for _, group := range settings.Groups {
			if group.Index < 1 || group.Index > 2 || group.Count > 2 || group.Downmix != 0 || len(group.Channels) > 2 {
				valid = false
			}
			for _, channel := range group.Channels {
				if channel.Index < 1 || channel.Index > 2 {
					valid = false
				}
			}
		}
		if !valid {
			a.deny(where, tag, "audio routing", "non-stereo output mapping")
		} else {
			a.xml(where, tag, "audio routing", fmt.Sprintf("%d output groups", len(settings.Groups)))
		}
	case "mediaSource":
		a.deny(where, tag, "generated or alternate media", strings.TrimSpace(e.Inner))
	case "marker":
		a.xml(where, tag, "marker", "kept with its original XML coordinates")
	case "uuid", "labels", "logginginfo", "description", "comments", "comment", "reel", "filmdata", "metadata", "pixelaspectratio", "anamorphic", "alphatype":
		a.xml(where, tag, "metadata", "")
	case "pproTicksIn", "pproTicksOut":
		if a.inventory {
			a.add(where, tag, "editor bookkeeping", notCarried, "cut timing uses frame-range fields", nil)
		}
	case "masterclipid":
		if a.inventory {
			a.add(where, tag, "editor bookkeeping", notCarried, "VGit does not maintain native project-bin references", nil)
		}
	default:
		a.deny(where, tag, "unrecognized XML", "fidelity is not established for this element")
	}
}

func (a *featureAudit) trackSettings(where, kind string, tr track) {
	if !enabled(tr.Enabled) {
		a.add(where, "enabled", "track state", cutModel, "disabled track", nil)
	}
	if strings.EqualFold(strings.TrimSpace(tr.Locked), "true") {
		a.xml(where, "locked", "track state", "locked in the original export")
	}
	if kind != "audio" {
		return
	}
	t := attr(tr.Attrs, "premiereTrackType")
	switch strings.ToLower(t) {
	case "", "mono", "stereo":
		if t != "" || tr.Output != 0 {
			a.xml(where, "outputchannelindex", "audio routing", fmt.Sprintf("%s track, output %d", t, tr.Output))
		}
	default:
		a.deny(where, "premiereTrackType", "audio routing", t)
	}
	if tr.Output < 0 || tr.Output > 2 || intAttr(tr.Attrs, "totalExplodedTrackCount") > 2 {
		a.deny(where, "outputchannelindex", "audio routing", "routing exceeds stereo")
	}
	// Premiere writes panner attributes even on neutral stereo tracks. Do not
	// treat a changed balance or extra automation channels as mere metadata.
	panner := attr(tr.Attrs, "PannerCurrentValue")
	initial := attr(tr.Attrs, "PannerStartKeyframe")
	if panner != "" || initial != "" {
		if neutralPanner(panner, initial) {
			a.xml(where, "panner", "audio routing", "neutral pan/balance declaration")
		} else {
			a.deny(where, "panner", "audio effect", "non-neutral pan/balance or keyframe data")
		}
	}
}

func (a *featureAudit) clipSettings(where, kind string, c clip, tr track, seqRate rate) {
	if !enabled(c.Enabled) {
		a.add(where, "enabled", "clip state", cutModel, "disabled clip", nil)
	}
	if blend := strings.TrimSpace(attr(c.Attrs, "frameBlend")); blend != "" && !strings.EqualFold(blend, "false") && blend != "0" {
		a.deny(where, "frameBlend", "timing or frame interpretation", blend)
	}
	if kind == "audio" && c.Audio != nil {
		if c.Audio.Index > 2 || c.Audio.Index < 0 {
			a.deny(where, "sourcetrack", "audio routing", fmt.Sprintf("source channel %d is outside stereo", c.Audio.Index))
		} else if tr.Output > 0 && intAttr(tr.Attrs, "totalExplodedTrackCount") > 1 && c.Audio.Index > 0 {
			a.add(where, "sourcetrack", "audio routing", cutModel, fmt.Sprintf("source channel %d → output %d", c.Audio.Index, tr.Output), nil)
		} else {
			a.xml(where, "sourcetrack", "audio routing", fmt.Sprintf("source track %d", c.Audio.Index))
		}
	}
	if a.inventory {
		if len(c.Links) > 0 {
			a.add(where, "link", "clip identity", cutModel, fmt.Sprintf("%d clip link references", len(c.Links)), nil)
		}
		r := c.Rate
		if (r == nil || r.Timebase == 0) && c.File != nil {
			if f := a.resolveFile(c.File); f != nil {
				r = f.Rate
			}
		}
		if r != nil {
			if source, err := r.value(); err == nil {
				if sequence, err := seqRate.value(); err == nil && !sequence.Eq(source) {
					a.add(where, "rate", "mixed frame rates", cutModel, fmt.Sprintf("source %s fps, sequence %s fps", source, sequence), nil)
				}
			}
		}
	}
}

func (a *featureAudit) resolveFile(f *sourceFile) *sourceFile {
	if f == nil || strings.TrimSpace(f.Path) != "" {
		return f
	}
	return a.files[f.ID]
}

func (a *featureAudit) source(where string, raw *sourceFile) {
	if raw == nil {
		return
	}
	// A definition may be elsewhere in the project. Only audit resolved files
	// actually used by this sequence; unused bins are out of scope.
	if f := a.resolveFile(raw); f != nil {
		where = fmt.Sprintf("source file %q used by %s", firstNonempty(f.ID, f.Name, "(unnamed)"), where)
		key := f.ID + "\x00" + f.Path
		// References can precede a definition, or contradictory copies may
		// appear later with the same ID/path. An inactive bin is not a used source.
		observed := f.sourceProcessing
		if canonical := a.files[f.ID]; f.ID != "" && canonical != nil {
			observed = canonical.sourceProcessing
		}
		if len(observed) != 0 && !a.seenFiles["source-media-fx\x00"+key] {
			a.seenFiles["source-media-fx\x00"+key] = true
			for _, fx := range observed {
				effect := fx.effect
				detail := firstNonempty(effect.ID, effect.Name, fx.element) + " on source " + fx.medium + " is not applied by the playback engine"
				a.add(where, fx.element, "source "+fx.medium+" processing", blocked, detail, &effect)
			}
		}

		if a.seenFiles[key] {
			return
		}
		a.seenFiles[key] = true
		if f.Timecode != nil {
			a.element(where, "", *f.Timecode)
		}
		if f.Media != nil && a.inventory {
			a.xml(where, "media", "source format", formatDetails(*f.Media))
		}
		for _, e := range f.Extra {
			a.element(where, "", e)
		}
	} else {
		for _, e := range raw.Extra {
			a.element(where, "", e)
		}
	}
}

func neutralPanner(current, initial string) bool {
	if current != "" && !numberEquals(current, 0.5) {
		return false
	}
	if initial == "" {
		return true
	}
	parts := strings.Split(initial, ",")
	if len(parts) != 8 || !numberEquals(parts[1], 0.5) {
		return false
	}
	// The first slot is Premiere's keyframe time. Custom times and curves
	// have not been validated; only accept the observed initial sentinel.
	if strings.TrimSpace(parts[0]) != "-91445760000000000" {
		return false
	}
	for _, v := range parts[2:] {
		if !numberEquals(v, 0) {
			return false
		}
	}
	return true
}

func numberEquals(value string, expected float64) bool {
	n, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return err == nil && n == expected
}

func containsLabel(fx EffectInfo, words ...string) bool {
	// Do not infer an effect from user-entered graphic/text copy. The exporter
	// IDs and categories are preferred; fall back to the name for older XML.
	field := strings.ToLower(firstNonempty(fx.ID, fx.Name) + " " + fx.Category)
	for _, word := range words {
		if strings.Contains(field, word) {
			return true
		}
	}
	return false
}

func describeEffect(e opaque) EffectInfo {
	type spec struct {
		ID         string `xml:"effectid"`
		Name       string `xml:"name"`
		Category   string `xml:"effectcategory"`
		Type       string `xml:"effecttype"`
		MediaType  string `xml:"mediatype"`
		Parameters []struct {
			Keyframes []struct{} `xml:"keyframe"`
		} `xml:"parameter"`
	}
	var v struct {
		spec
		Effect *spec `xml:"effect"`
	}
	if decodeOpaque(e, &v) != nil {
		return EffectInfo{}
	}
	s := &v.spec
	if v.Effect != nil {
		s = v.Effect
	}
	fx := EffectInfo{ID: s.ID, Name: strings.Join(strings.Fields(s.Name), " "),
		Category: s.Category, Type: s.Type, MediaType: s.MediaType, Parameters: len(s.Parameters)}
	for _, p := range s.Parameters {
		fx.Keyframes += len(p.Keyframes)
	}
	return fx
}

func decodeOpaque(e opaque, dst any) error {
	return xml.Unmarshal([]byte("<"+e.XMLName.Local+">"+e.Inner+"</"+e.XMLName.Local+">"), dst)
}

func populated(e opaque) (bool, error) {
	if len(e.Attrs) > 0 {
		return true, nil
	}
	var body struct {
		Text     string   `xml:",chardata"`
		Children []opaque `xml:",any"`
	}
	if err := decodeOpaque(e, &body); err != nil {
		return false, err
	}
	if strings.TrimSpace(body.Text) != "" {
		return true, nil
	}
	// The Adobe placeholder fields are empty. Unknown tags or anything
	// populated could describe a grade even if there is no native filter.
	for _, f := range body.Children {
		switch f.XMLName.Local {
		case "lut", "lut1", "lut2", "asc_sop", "asc_sat":
			if len(f.Attrs) > 0 || strings.TrimSpace(f.Inner) != "" {
				return true, nil
			}
		default:
			return true, nil
		}
	}
	return false, nil
}

func timecodeDetails(e opaque) string {
	var v struct {
		Label   string `xml:"string"`
		Frame   string `xml:"frame"`
		Display string `xml:"displayformat"`
		Rate    *rate  `xml:"rate"`
	}
	if decodeOpaque(e, &v) != nil {
		return ""
	}
	var details []string
	if v.Label != "" {
		details = append(details, v.Label)
	}
	if v.Frame != "" {
		details = append(details, "frame "+v.Frame)
	}
	if v.Display != "" {
		details = append(details, v.Display)
	}
	if v.Rate != nil {
		if r, err := v.Rate.value(); err == nil {
			details = append(details, r.String()+" fps")
		}
	}
	return strings.Join(details, ", ")
}

func formatDetails(e opaque) string {
	type sample struct {
		Width      int    `xml:"width"`
		Height     int    `xml:"height"`
		SampleRate int    `xml:"samplerate"`
		Depth      int    `xml:"depth"`
		Aspect     string `xml:"pixelaspectratio"`
		Fields     string `xml:"fielddominance"`
	}
	var v struct {
		sample
		Sample *sample `xml:"samplecharacteristics"`
		Video  *struct {
			Sample *sample `xml:"samplecharacteristics"`
		} `xml:"video"`
		Audio *struct {
			Sample *sample `xml:"samplecharacteristics"`
		} `xml:"audio"`
	}
	if decodeOpaque(e, &v) != nil {
		return ""
	}
	format := func(s *sample) []string {
		if s == nil {
			return nil
		}
		var d []string
		if s.Width > 0 && s.Height > 0 {
			d = append(d, fmt.Sprintf("%d×%d", s.Width, s.Height))
		}
		if s.SampleRate > 0 {
			d = append(d, fmt.Sprintf("%d Hz", s.SampleRate))
			if s.Depth > 0 {
				d = append(d, fmt.Sprintf("%d-bit", s.Depth))
			}
		}
		if s.Aspect != "" {
			d = append(d, s.Aspect+" pixels")
		}
		if s.Fields != "" {
			d = append(d, "field order "+s.Fields)
		}
		return d
	}
	d := format(&v.sample)
	d = append(d, format(v.Sample)...)
	if v.Video != nil {
		d = append(d, format(v.Video.Sample)...)
	}
	if v.Audio != nil {
		d = append(d, format(v.Audio.Sample)...)
	}
	return strings.Join(d, ", ")
}

func firstNonempty(values ...string) string {
	for _, s := range values {
		if s != "" {
			return s
		}
	}
	return ""
}
