package xmeml

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/AasheeshLikePanner/vgit/otio"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

type itemMap = map[string]any

func rationalTime(frames int64, r tl.Rat) itemMap {
	return itemMap{"OTIO_SCHEMA": "RationalTime.1", "value": frames, "rate": r.Float()}
}

func sourceRange(start, duration int64, sourceRate, sequenceRate tl.Rat) itemMap {
	return itemMap{"OTIO_SCHEMA": "TimeRange.1", "start_time": rationalTime(start, sourceRate), "duration": rationalTime(duration, sequenceRate)}
}

func gap(frames int64, r tl.Rat) itemMap {
	return itemMap{"OTIO_SCHEMA": "Gap.1", "source_range": sourceRange(0, frames, r, r)}
}

// Import shares OTIO anchor inference but refuses ambiguous clip matching.
// Source offsets are relative to the XML file; duration is on the sequence grid.
func Import(data []byte, previous *tl.Timeline, identify otio.MediaFunc) (timeline *tl.Timeline, err error) {
	err = tl.Safe(func() error {
		seq, files, err := parseXML(data)
		if err != nil {
			return err
		}
		if issues := auditFeatures(seq, files, false).blockers; len(issues) > 0 {
			return fmt.Errorf("xmeml: %s (run vgit premiere inspect to see all unsupported features)", issues[0])
		}
		timeline, err = importSequence(seq, files, previous, identify)
		return err
	})
	return timeline, err
}

func scan(data []byte, visit func(*xml.Decoder, xml.StartElement) (bool, error)) error {
	d := xml.NewDecoder(bytes.NewReader(data))
	depth, roots := 0, 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			if roots != 1 || depth != 0 {
				return errors.New("expected one xmeml document")
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch e := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if e.Name.Local != "xmeml" {
					return errors.New("expected Premiere Final Cut Pro 7 XML (xmeml)")
				}
			}
			depth++
			consumed, err := visit(d, e)
			if err != nil {
				return err
			}
			if consumed {
				depth-- // the visitor consumed the whole element
			}
		case xml.EndElement:
			depth--
		}
	}
}

func parseXML(data []byte) (*sequence, map[string]*sourceFile, error) {
	files := map[string]*sourceFile{}
	observed := map[string][]sourceFeature{}
	hasProjectClips := false
	err := scan(data, func(d *xml.Decoder, e xml.StartElement) (bool, error) {
		if e.Name.Local == "clip" {
			hasProjectClips = true
		}
		if e.Name.Local != "file" {
			return false, nil
		}
		var f sourceFile
		if err := d.DecodeElement(&f, &e); err != nil {
			return false, err
		}
		if f.ID != "" && len(f.sourceProcessing) > 0 {
			observed[f.ID] = appendSourceProcessing(observed[f.ID], f.sourceProcessing...)
		}
		if f.ID != "" && strings.TrimSpace(f.Path) != "" {
			if old := files[f.ID]; old != nil && old.Path != f.Path {
				return false, fmt.Errorf("file reference %q names two different paths", f.ID)
			}
			if files[f.ID] == nil {
				files[f.ID] = &f
			}
		}
		return true, nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("xmeml: %w", err)
	}
	for id, fx := range observed {
		if f := files[id]; f != nil {
			f.sourceProcessing = fx
		}
	}
	var seq *sequence
	err = scan(data, func(d *xml.Decoder, e xml.StartElement) (bool, error) {
		if e.Name.Local != "sequence" {
			return false, nil
		}
		if seq != nil {
			return false, errors.New("export one Premiere sequence at a time")
		}
		seq = new(sequence)
		return true, d.DecodeElement(seq, &e)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("xmeml: %w", err)
	}
	if seq == nil {
		return nil, nil, errors.New("xmeml: no sequence in the document")
	}
	if hasProjectClips && (bytes.Contains(data, []byte("filter")) || bytes.Contains(data, []byte("effect")) || bytes.Contains(data, []byte("transitionitem"))) {
		seq.masterProcessing, err = referencedMasterProcessing(data, seq)
		if err != nil {
			return nil, nil, fmt.Errorf("xmeml: %w", err)
		}
	}
	if err := validateAudioLevelStructure(data, seq, files); err != nil {
		return nil, nil, fmt.Errorf("xmeml: %w", err)
	}
	recognizeDissolve(data, seq)
	return seq, files, nil
}

func importSequence(seq *sequence, files map[string]*sourceFile, previous *tl.Timeline, identify otio.MediaFunc) (*tl.Timeline, error) {
	seqRate, err := seq.Rate.value()
	if err != nil {
		return nil, err
	}
	sm := sequenceMeta{Attrs: seq.Attrs, Extra: seq.Extra}
	var trackList []itemMap
	total := int64(0)
	for _, layer := range []struct {
		kind string
		data *tracks
	}{{"Video", seq.Media.Video}, {"Audio", seq.Media.Audio}} {
		if layer.data == nil {
			continue
		}
		if layer.kind == "Video" {
			sm.Video = layer.data.Extra
		} else {
			sm.Audio = layer.data.Extra
		}
		for i, tr := range layer.data.Tracks {
			t, duration, err := importTrack(layer.kind, i, tr, files, seqRate)
			if err != nil {
				return nil, fmt.Errorf("xmeml: %s track %d: %w", strings.ToLower(layer.kind), i+1, err)
			}
			total = max(total, duration)
			trackList = append(trackList, t)
		}
	}
	if len(trackList) == 0 {
		return nil, errors.New("xmeml: sequence has no tracks")
	}
	// A trailing gap on the storyline preserves longer audio and upper tracks.
	// Some editors report a shorter sequence duration than the last clip's end.
	kids := trackList[0]["children"].([]itemMap)
	storyEnd := trackList[0]["end"].(int64)
	delete(trackList[0], "end")
	for _, tr := range trackList[1:] {
		delete(tr, "end")
	}
	if end := max(total, seq.Duration); end > storyEnd {
		trackList[0]["children"] = append(kids, gap(end-storyEnd, seqRate))
	}

	md := meta(sm)
	md["vgit"] = itemMap{"rate": seqRate}
	doc := itemMap{"OTIO_SCHEMA": "Timeline.1", "name": seq.Name, "metadata": md,
		"tracks": itemMap{"OTIO_SCHEMA": "Stack.1", "name": "", "children": trackList}}
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	t, err := otio.ImportWithStrictClipIdentity(b, previous, identify)
	if err != nil {
		return nil, err
	}
	linkGroups(t)
	return t, nil
}

// linkGroups turns Premiere's clip references (XML IDs can be renumbered on
// export) into connected groups keyed by the smallest stable VGit item ID.
// Some exporters only emit one direction or omit a self-reference, so no
// individual clip is required to contain the complete link group.
func linkGroups(t *tl.Timeline) {
	byClip := map[string]tl.ItemID{}
	parent := map[tl.ItemID]tl.ItemID{}
	for id, it := range t.Items {
		var c string
		if json.Unmarshal(it.Props["xmeml.clip"], &c) == nil && c != "" {
			byClip[c] = id
		}
		delete(it.Props, "xmeml.clip")
	}
	root := func(id tl.ItemID) tl.ItemID {
		for p := parent[id]; p != ""; p = parent[id] {
			if next := parent[p]; next != "" {
				parent[id] = next
			}
			id = p
		}
		return id
	}
	members := map[tl.ItemID]bool{}
	for id, it := range t.Items {
		var refs []string
		err := json.Unmarshal(it.Props["xmeml.links"], &refs)
		delete(it.Props, "xmeml.links")
		if err != nil {
			continue
		}
		for _, ref := range refs {
			other := byClip[ref]
			if other == "" || id == other {
				continue
			}
			members[id], members[other] = true, true
			a, b := root(id), root(other)
			if a == b {
				continue
			}
			if a > b {
				a, b = b, a
			}
			parent[b] = a
		}
	}
	for id := range members {
		it := t.Items[id]
		if it.Props == nil {
			it.Props = map[string]json.RawMessage{}
		}
		it.Props["xmeml.link"], _ = json.Marshal(root(id))
	}
}

func importTrack(kind string, index int, tr track, files map[string]*sourceFile, seqRate tl.Rat) (itemMap, int64, error) {
	kids := []itemMap{}
	end := int64(0)
	if tr.Output < 0 || tr.Output > 2 {
		return nil, 0, fmt.Errorf("audio output channel %d is outside stereo", tr.Output)
	}
	for _, c := range tr.Clips {
		if c.Start == nil || c.End == nil {
			return nil, 0, fmt.Errorf("%q has no timeline start or end", c.Name)
		}
	}
	sort.SliceStable(tr.Clips, func(i, j int) bool { return *tr.Clips[i].Start < *tr.Clips[j].Start })
	for ci, c := range tr.Clips {
		if tr.Dissolve && ci == 1 {
			kids = append(kids, dissolveItem(seqRate, tr.EndBlack))
		}
		if start := *c.Start; start > end {
			kids = append(kids, gap(start-end, seqRate))
		}
		item, err := importClip(c, strings.ToLower(kind), files, seqRate, end, tr.Output, intAttr(tr.Attrs, "totalExplodedTrackCount"))
		if err != nil {
			return nil, 0, fmt.Errorf("%q: %w", c.Name, err)
		}
		kids = append(kids, item)
		end = *c.End
	}
	name := attr(tr.Attrs, "MZ.TrackName")
	if name == "" {
		name = fmt.Sprintf("%s %d", kind, index+1)
	}
	return itemMap{"OTIO_SCHEMA": "Track.1", "name": name, "kind": kind, "end": end, "enabled": enabled(tr.Enabled),
		"metadata": meta(trackMeta{Attrs: tr.Attrs, Locked: tr.Locked, Output: tr.Output, Extra: tr.Extra}), "children": kids}, end, nil
}

func importClip(c clip, kind string, files map[string]*sourceFile, seqRate tl.Rat, prevEnd int64, output, split int) (itemMap, error) {
	if *c.Start < prevEnd || *c.End <= *c.Start {
		return nil, errors.New("clip overlaps its predecessor or needs a transition")
	}
	if c.In == nil || c.Out == nil || *c.In < 0 || *c.Out <= *c.In || *c.End > 1_000_000_000 || *c.Out > 1_000_000_000 {
		return nil, errors.New("invalid clip source range")
	}
	f := c.File
	if f != nil && strings.TrimSpace(f.Path) == "" {
		f = files[f.ID]
	}
	if f == nil || strings.TrimSpace(f.Path) == "" {
		return nil, errors.New("missing media file reference")
	}
	sourceRate := seqRate
	source := c.Rate
	if source == nil || source.Timebase == 0 {
		source = f.Rate
	}
	if source != nil && source.Timebase != 0 {
		var err error
		sourceRate, err = source.value()
		if err != nil {
			return nil, err
		}
	}
	duration := *c.End - *c.Start
	// Some Premiere exports round mixed-rate source endpoints to whole source
	// frames. Timeline placement is authoritative within one source frame.
	sourceFrames := tl.I(duration).Div(seqRate).Mul(sourceRate)
	delta := sourceFrames.Sub(tl.I(*c.Out - *c.In))
	if seqRate.Eq(sourceRate) && !delta.IsZero() || delta.Cmp(tl.I(1)) >= 0 || delta.Cmp(tl.I(-1)) <= 0 {
		return nil, errors.New("source duration differs from the cut; subframe timing and speed changes need a native Premiere render")
	}
	metadataFile := *f
	metadataFile.ID, metadataFile.Path = "", ""
	cm := clipMeta{Attrs: c.Attrs, File: &metadataFile, Audio: c.Audio}
	if !delta.IsZero() && *c.Out != *c.In+sourceFrames.Frame(tl.I(1)) {
		cm.RoundedOut = &roundedOut{In: *c.In, Out: *c.Out, Duration: tl.I(duration).Div(seqRate), Rate: sourceRate}
	}
	opacityIdx, opacity := staticOpacity(c, kind)
	for i, e := range c.Extra {
		if i == opacityIdx {
			continue
		}
		switch e.XMLName.Local {
		case "masterclipid", "pproTicksIn", "pproTicksOut":
			// Derived indexes and ticks would describe the old cut after an edit.
		default:
			cm.Extra = append(cm.Extra, e)
		}
	}
	md := meta(cm)
	vgit := itemMap{}
	if id, ok := strings.CutPrefix(c.ID, "vgit-"); ok && id != "" {
		vgit["id"] = id
	}
	props := itemMap{}
	if opacityIdx >= 0 {
		props[tl.XMLOpacityProp] = opacity
	}
	if split > 1 && c.Audio != nil && c.Audio.Index > 0 && output > 0 {
		if c.Audio.Index > 2 {
			return nil, errors.New("only stereo split-channel XML audio is supported")
		}
		props["xmeml.audio_input"], props["xmeml.audio_output"] = c.Audio.Index, output
	}
	if c.ID != "" { // all possible link targets, resolved to stable item IDs
		props["xmeml.clip"] = c.ID
	}
	if len(c.Links) > 0 && c.ID != "" {
		refs := make([]string, len(c.Links))
		for i, l := range c.Links {
			refs[i] = l.Ref
			if l.Ref == c.ID && l.Group > 0 {
				props["xmeml.group"] = l.Group
			}
		}
		props["xmeml.links"] = refs
	}
	if len(props) != 0 {
		vgit["props"] = props
	}
	if len(vgit) != 0 {
		md["vgit"] = vgit
	}
	return itemMap{"OTIO_SCHEMA": "Clip.2", "name": c.Name, "enabled": enabled(c.Enabled), "metadata": md,
		"source_range": sourceRange(*c.In, duration, sourceRate, seqRate), "active_media_reference_key": "DEFAULT_MEDIA",
		"media_references": itemMap{"DEFAULT_MEDIA": itemMap{"OTIO_SCHEMA": "ExternalReference.1", "target_url": f.Path}}}, nil
}
