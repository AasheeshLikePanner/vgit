package xmeml

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Export writes a Premiere-compatible XML cut. The locator is optional and
// supplies current paths after media has been relinked.
func Export(t *tl.Timeline, locate func(tl.MediaID) (string, error)) (data []byte, err error) {
	err = tl.Safe(func() error {
		var err error
		data, err = exportXML(t, locate)
		return err
	})
	return data, err
}

func exactFrame(seconds, rate tl.Rat) (int64, error) {
	f := seconds.Mul(rate)
	if f.N < 0 || f.N != 0 && f.D != 1 {
		return 0, fmt.Errorf("%s seconds is outside the frame grid at %s fps", seconds, rate)
	}
	return f.N, nil
}

func exportXML(t *tl.Timeline, locate func(tl.MediaID) (string, error)) ([]byte, error) {
	if err := t.Err(); err != nil {
		return nil, err
	}
	r, err := xmlRate(t.Rate)
	if err != nil {
		return nil, err
	}
	if hasPayload(t.Extra["otio.markers"]) {
		return nil, errors.New("OTIO sequence markers cannot be carried into Premiere XML")
	}
	if err := checkCompositionRanges(t); err != nil {
		return nil, err
	}
	var sm sequenceMeta
	if err := readMeta(t.Extra["otio.metadata"], &sm); err != nil {
		return nil, err
	}
	seq := sequence{ID: "vgit-sequence", Name: t.Name, Rate: r, Attrs: sm.Attrs, Extra: sm.Extra}
	spans := t.Derive()
	byLane := map[int][]tl.ItemID{0: t.Storyline}
	for id, item := range t.Items {
		if item.Anchor == nil {
			continue
		}
		if item.Anchor.Lane == 0 {
			return nil, fmt.Errorf("clip %q shares the storyline lane; move it to its own track before exporting", item.Name)
		}
		byLane[item.Anchor.Lane] = append(byLane[item.Anchor.Lane], id)
	}
	for lane := range t.Lanes {
		if _, ok := byLane[lane]; !ok {
			byLane[lane] = nil
		}
	}
	lanes := make([]int, 0, len(byLane))
	for l := range byLane {
		lanes = append(lanes, l)
	}
	sort.Slice(lanes, func(i, j int) bool {
		a, b := lanes[i], lanes[j]
		if (a >= 0) != (b >= 0) {
			return a >= 0
		}
		if a >= 0 {
			return a < b
		}
		return a > b
	})
	type position struct {
		link
	}
	positions := map[tl.ItemID]position{}
	fileIDs := map[string]string{}
	hasDissolve, hasEndBlack := false, false
	dissolveClock, canDissolve := clockForRate(t.Rate)
	for _, lane := range lanes {
		l := t.Lanes[lane]
		var tm trackMeta
		if err := readMeta(l.Extra["otio.metadata"], &tm); err != nil {
			return nil, err
		}
		tr := track{Attrs: tm.Attrs, Enabled: boolXML(notDisabled(l.Extra["otio.enabled"])), Locked: tm.Locked, Output: tm.Output, Extra: tm.Extra}
		kind := "video"
		dst := &seq.Media.Video
		extra := sm.Video
		if strings.EqualFold(l.Kind, "audio") || l.Kind == "" && lane < 0 {
			kind, dst, extra = "audio", &seq.Media.Audio, sm.Audio
		}
		if *dst == nil {
			*dst = &tracks{Extra: extra}
		}
		if l.Name != "" && attr(tr.Attrs, "MZ.TrackName") == "" && !defaultName.MatchString(l.Name) {
			tr.Attrs = append(tr.Attrs, xml.Attr{Name: xml.Name{Local: "MZ.TrackName"}, Value: l.Name})
		}
		ids := byLane[lane]
		if lane != 0 {
			sort.Slice(ids, func(i, j int) bool {
				if cmp := spans[ids[i]].Start.Cmp(spans[ids[j]].Start); cmp != 0 {
					return cmp < 0
				}
				return ids[i] < ids[j]
			})
		}
		end := int64(0)
		transitionCut := int64(-1)
		for ix, id := range ids {
			item := t.Items[id]
			span := spans[id]
			s, err := exactFrame(span.Start, t.Rate)
			if err != nil {
				return nil, fmt.Errorf("clip %q: %w", item.Name, err)
			}
			e, err := exactFrame(span.End, t.Rate)
			if err != nil {
				return nil, fmt.Errorf("clip %q: %w", item.Name, err)
			}
			if item.Kind == tl.KTransition && lane == 0 && kind == "video" && len(lanes) == 1 && ix == 1 && canDissolve && ((len(ids) == 3 && string(item.Props[dissolveClock.prop]) == "true") || (len(ids) == 4 && t.Items[ids[2]].Kind == tl.KGap && string(item.Props[endBlackProp]) == "true")) {
				transitionCut = s
				continue
			}
			if item.Kind == tl.KGap {
				if !plainXMLGap(item.Props) {
					return nil, fmt.Errorf("gap %q contains annotations or controls that Premiere XML spacing would discard", item.ID)
				}
				seq.Duration = max(seq.Duration, e)
				continue
			}
			if item.Kind != tl.KClip || s < end || s >= e {
				return nil, fmt.Errorf("clip %q needs a transition or an overlapping track; Premiere XML cuts cannot carry it", item.Name)
			}
			c, err := exportClip(t, item, s, e, kind, locate, fileIDs)
			if err != nil {
				return nil, fmt.Errorf("clip %q: %w", item.Name, err)
			}
			if hasAudioLevelFilter(c.Extra) {
				if _, ok := clipLevel(c, tr, kind, metaMedia(item)); !ok || len(item.Props["xmeml.link"]) != 0 {
					return nil, fmt.Errorf("clip %q: unsupported audio level layout on export", item.Name)
				}
			}
			tr.Clips = append(tr.Clips, c)
			p := position{link: link{Ref: c.ID, Kind: kind, Track: len((*dst).Tracks) + 1, Clip: len(tr.Clips)}}
			if json.Unmarshal(item.Props["xmeml.group"], &p.Group) != nil && kind == "audio" && tr.Output > 0 {
				p.Group = 1
			}
			positions[id] = p
			end = e
			seq.Duration = max(seq.Duration, e)
		}
		if transitionCut >= 0 {
			if err := exportDissolve(t, ids, &tr, transitionCut); err != nil {
				return nil, err
			}
			hasDissolve, hasEndBlack = true, tr.EndBlack
		}
		(*dst).Tracks = append((*dst).Tracks, tr)
	}

	// Premiere's own links come back as recorded. Clips Premiere never saw
	// (from OTIO) are linked to the storyline clip they were inferred to sync to.
	fromXML := func(id tl.ItemID) bool {
		var cm clipMeta
		return readMeta(t.Items[id].Props["otio.metadata"], &cm) == nil && cm.File != nil
	}
	groups := map[string][]tl.ItemID{}
	for id, item := range t.Items {
		if positions[id].Ref == "" {
			continue
		}
		var lead tl.ItemID
		if json.Unmarshal(item.Props["xmeml.link"], &lead) == nil && lead != "" {
			groups["x:"+string(lead)] = append(groups["x:"+string(lead)], id)
		} else if a := item.Anchor; a != nil && a.How == "linked" && positions[a.Parent].Ref != "" && !fromXML(id) && !fromXML(a.Parent) {
			groups["a:"+string(a.Parent)] = append(groups["a:"+string(a.Parent)], id)
		}
	}
	for key, ids := range groups {
		if parent, ok := strings.CutPrefix(key, "a:"); ok {
			ids = append(ids, tl.ItemID(parent))
		}
		if len(ids) < 2 {
			continue
		}
		sort.Slice(ids, func(i, j int) bool {
			a, b := positions[ids[i]], positions[ids[j]]
			if a.Kind != b.Kind {
				return a.Kind == "video"
			}
			if a.Track != b.Track {
				return a.Track < b.Track
			}
			return a.Clip < b.Clip
		})
		links := make([]link, 0, len(ids))
		for _, id := range ids {
			links = append(links, positions[id].link)
		}
		for _, id := range ids {
			p := positions[id]
			dst := seq.Media.Video
			if p.Kind == "audio" {
				dst = seq.Media.Audio
			}
			dst.Tracks[p.Track-1].Clips[p.Clip-1].Links = links
		}
	}

	var out bytes.Buffer
	out.WriteString(xml.Header + "<!DOCTYPE xmeml>\n")
	enc := xml.NewEncoder(&out)
	enc.Indent("", "  ")
	doc := struct {
		XMLName  xml.Name `xml:"xmeml"`
		Version  int      `xml:"version,attr"`
		Sequence sequence `xml:"sequence"`
	}{Version: 4, Sequence: seq}
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	if hasDissolve {
		round, _, err := parseXML(out.Bytes())
		if err != nil || round.Media.Video == nil || len(round.Media.Video.Tracks) != 1 || !round.Media.Video.Tracks[0].Dissolve || round.Media.Video.Tracks[0].EndBlack != hasEndBlack {
			return nil, errors.New("cannot encode dissolve without losing its calibrated XML shape")
		}
	}
	return out.Bytes(), nil
}

// defaultName is what import calls a track Premiere left unnamed.
var defaultName = regexp.MustCompile(`^(Video|Audio) [0-9]+$`)

func hasPayload(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null" && s != "[]"
}

// XML gaps are implicit distances between clip timestamps, not editable objects.
// Never turn effect or generator metadata into an indistinguishable black hole.
func plainXMLGap(props map[string]json.RawMessage) bool {
	for key, value := range props {
		switch key {
		case "otio.enabled":
			if strings.TrimSpace(string(value)) != "true" {
				return false
			}
		case "otio.markers", "otio.effects":
			var entries []json.RawMessage
			if json.Unmarshal(value, &entries) != nil || len(entries) != 0 {
				return false
			}
		case "otio.metadata":
			var values map[string]json.RawMessage
			if json.Unmarshal(value, &values) != nil || len(values) != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func notDisabled(raw json.RawMessage) bool { return string(raw) != "false" }

func exportClip(t *tl.Timeline, item *tl.Item, start, end int64, kind string, locate func(tl.MediaID) (string, error), files map[string]string) (clip, error) {
	var c clip
	for _, key := range []string{"otio.effects", "otio.markers", "otio.transition_before", "otio.transition_after", "otio.children"} {
		if hasPayload(item.Props[key]) {
			return c, fmt.Errorf("%s cannot be carried into Premiere XML", strings.TrimPrefix(key, "otio."))
		}
	}
	var meta clipMeta
	if err := readMeta(item.Props["otio.metadata"], &meta); err != nil {
		return c, err
	}
	if err := storedSourceProcessing(meta.File); err != nil {
		return c, err
	}
	m := t.Media[item.Media]
	if m == nil || m.URL == "" {
		return c, errors.New("no file media; generators and nested clips need a native export")
	}
	u := m.URL
	if locate != nil {
		if path, err := locate(item.Media); err == nil {
			u = path
		}
	}
	path, err := fileURL(u)
	if err != nil {
		return c, err
	}
	if strings.HasPrefix(strings.ToLower(m.URL), "file:") && media.PathOf(m.URL) == media.PathOf(path) {
		path = m.URL // same file: keep the editor's spelling (file://localhost/...)
	}

	sourceRate := item.Rate
	if sourceRate.N <= 0 {
		sourceRate = t.Rate
	}
	r, err := xmlRate(sourceRate)
	if err != nil {
		return c, err
	}
	f := sourceFile{Rate: &r}
	if meta.File != nil {
		f = *meta.File
	}
	f.Path = path
	if f.Name == "" {
		f.Name = filepath.Base(media.PathOf(path))
	}
	from, to := item.In, item.Out
	if meta.File == nil {
		var available struct {
			Start struct {
				Value int64   `json:"value"`
				Rate  float64 `json:"rate"`
			} `json:"start_time"`
		}
		if json.Unmarshal(m.Extra["available_range"], &available) == nil && available.Start.Value != 0 {
			return c, errors.New("file start timecode needs a native Premiere XML reference")
		}
	}
	in, err := exactFrame(from, sourceRate)
	if err != nil {
		return c, err
	}
	out := to.Frame(sourceRate)
	if r := meta.RoundedOut; r != nil && sourceRate.Eq(r.Rate) && in == r.In && item.Dur().Eq(r.Duration) {
		out = r.Out
	}
	if out <= in {
		return c, errors.New("source trim has no complete frame")
	}
	f.Duration = max(f.Duration, out)
	key := string(tl.Canon(f))
	id, exists := files[key]
	if !exists {
		id = fmt.Sprintf("file-%d", len(files)+1)
		files[key] = id
		f.ID = id
	} else {
		f = sourceFile{ID: id}
	}
	audio := meta.Audio
	// Preserve absent XML source routes; synthesize only for other formats.
	if audio == nil && kind == "audio" && meta.File == nil {
		audio = &audioSource{Kind: "audio", Index: 1}
	}
	if v, err := tl.XMLOpacity(item); err != nil {
		return c, err
	} else if v != nil {
		extra := append(append([]opaque(nil), meta.Extra...), opacityXML(*v))
		probe := clip{File: &f, Audio: audio, Attrs: meta.Attrs, Extra: extra}
		if i, _ := staticOpacity(probe, kind); i < 0 {
			return c, errors.New("static XML Opacity requires one normal video clip filter")
		}
		meta.Extra = extra
	}
	return clip{ID: "vgit-" + string(item.ID), Attrs: meta.Attrs, Name: item.Name,
		Enabled: boolXML(notDisabled(item.Props["otio.enabled"])), Duration: out - in, Rate: &r,
		Start: &start, End: &end, In: &in, Out: &out, File: &f, Audio: audio, Extra: meta.Extra}, nil
}

func fileURL(u string) (string, error) {
	// XML exports travel across platforms. A Windows drive path in a file URL
	// is already an absolute locator even if this host can't open that drive.
	if parsed, err := url.Parse(u); err == nil && strings.EqualFold(parsed.Scheme, "file") &&
		parsed.User == nil && parsed.Opaque == "" && parsed.RawQuery == "" &&
		parsed.Fragment == "" && strings.HasPrefix(parsed.Path, "/") {
		return u, nil
	}
	p := media.PathOf(u)
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("media %q has no absolute local file path; relink before export", u)
	}
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String(), nil
}
