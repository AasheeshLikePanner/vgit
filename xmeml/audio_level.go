package xmeml

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

var levelNumber = regexp.MustCompile(`^[0-3](\.[0-9]{1,9})?$`)

// staticLevel recognizes only the unbypassed, unanimated producer shape. Keep
// the original filter text (including trailing zeroes) for XML re-export.
func staticLevel(e opaque) (string, bool) {
	if e.XMLName.Space != "" || e.XMLName.Local != "filter" || len(e.Attrs) != 0 || len(e.Inner) > 4096 {
		return "", false
	}
	n, err := readOverlayTree([]byte("<filter>" + e.Inner + "</filter>"))
	if err != nil || !n.shape("effect", "", "") {
		return "", false
	}
	fx := n.one("effect")
	if !fx.shape("name effectid effectcategory effecttype mediatype parameter", "", "") || fx.val("name") != "Audio Levels" || fx.val("effectid") != "audiolevels" || fx.val("effectcategory") != "audiolevels" || fx.val("effecttype") != "audiolevels" || fx.val("mediatype") != "audio" {
		return "", false
	}
	p := fx.one("parameter")
	if !p.shape("parameterid name valuemin valuemax value", "", "authoringApp") || p.attr("authoringApp") != "PremierePro" || p.val("parameterid") != "level" || p.val("name") != "Level" || p.val("valuemin") != "0" || p.val("valuemax") != "3.98109" {
		return "", false
	}
	s := p.val("value")
	if !levelNumber.MatchString(s) {
		return "", false
	}
	v, _ := strconv.ParseFloat(s, 64)
	return s, v <= 3.98109
}
func hasAudioLevelFilter(extra []opaque) bool {
	for _, e := range extra {
		if e.XMLName.Local == "filter" && strings.EqualFold(describeEffect(e).ID, "audiolevels") {
			return true
		}
	}
	return false
}
func clipLevel(c clip, tr track, kind string, f *sourceFile) (string, bool) {
	if kind != "audio" || !hasAudioLevelFilter(c.Extra) || f == nil || f.Media == nil || tr.Output != 0 || !strings.EqualFold(attr(tr.Attrs, "premiereTrackType"), "stereo") || !strings.EqualFold(attr(c.Attrs, "premiereChannelType"), "stereo") || c.Audio == nil || c.Audio.Kind != "audio" || c.Audio.Index != 1 || len(c.Links) != 0 {
		return "", false
	}
	for _, a := range tr.Attrs {
		if a.Name.Space != "" || (a.Name.Local != "premiereTrackType" && a.Name.Local != "MZ.TrackName") {
			return "", false
		}
	}
	for _, a := range c.Attrs {
		if a.Name.Space != "" || (a.Name.Local != "premiereChannelType" && a.Name.Local != "frameBlend") {
			return "", false
		}
	}
	if len(f.Media.Attrs) != 0 {
		return "", false
	}
	src, err := readOverlayTree([]byte("<media>" + f.Media.Inner + "</media>"))
	if err != nil || !src.shape("audio", "", "") || !src.one("audio").shape("channelcount samplecharacteristics", "", "") || src.one("audio").val("channelcount") != "2" {
		return "", false
	}
	if sc := src.one("audio").one("samplecharacteristics"); sc != nil && !sc.shape("samplerate depth", "", "") {
		return "", false
	}
	var s string
	for _, e := range c.Extra {
		switch e.XMLName.Local {
		case "filter":
			v, ok := staticLevel(e)
			if !ok || s != "" {
				return "", false
			}
			s = v
		case "effect", "transitionitem", "generatoritem":
			return "", false
		}
	}
	return s, s != ""
}

// ItemAudioLevel derives playback from XML metadata rather than merging an
// independent cached copy of the scalar.
func ItemAudioLevel(raw []byte) (string, error) {
	var cm clipMeta
	if err := readMeta(raw, &cm); err != nil {
		return "", err
	}
	if err := storedSourceProcessing(cm.File); err != nil {
		return "", err
	}
	if !hasAudioLevelFilter(cm.Extra) {
		return "", nil
	}
	var s string
	for _, e := range cm.Extra {
		if e.XMLName.Local == "filter" {
			v, ok := staticLevel(e)
			if !ok || s != "" {
				return "", fmt.Errorf("unsupported or repeated clip filter")
			}
			s = v
		}
	}
	return s, nil
}
func metaMedia(it *tl.Item) *sourceFile {
	var m clipMeta
	_ = readMeta(it.Props["otio.metadata"], &m)
	return m.File
}

// encoding/xml assigns repeated scalar elements to one Go field. Do not
// choose silently between contradictory route or source-media declarations.
func validateAudioLevelStructure(data []byte, seq *sequence, files map[string]*sourceFile) error {
	if seq.Media.Audio == nil {
		return nil
	}
	targets := map[string]bool{}
	for _, tr := range seq.Media.Audio.Tracks {
		for _, c := range tr.Clips {
			if !hasAudioLevelFilter(c.Extra) {
				continue
			}
			f := c.File
			if f != nil && strings.TrimSpace(f.Path) == "" {
				f = files[f.ID]
			}
			if _, ok := clipLevel(c, tr, "audio", f); ok {
				if c.ID == "" {
					return fmt.Errorf("Audio Levels requires an explicit clip ID")
				}
				targets[c.ID] = true
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	root, err := readOverlayTree(data)
	if err != nil {
		return fmt.Errorf("Audio Levels: %w", err)
	}
	defs := map[string][]*overlayNode{}
	seen := map[string]int{}
	var targetFiles []*overlayNode
	var walk func(*overlayNode, *overlayNode) error
	walk = func(n, parent *overlayNode) error {
		if n.tag == "file" && len(n.list("pathurl")) > 0 {
			defs[n.attr("id")] = append(defs[n.attr("id")], n)
		}
		if n.tag == "clipitem" && targets[n.attr("id")] {
			seen[n.attr("id")]++
			if parent == nil || parent.tag != "track" || len(parent.list("outputchannelindex")) > 1 {
				return fmt.Errorf("ambiguous Audio Levels track route")
			}
			for _, key := range []string{"sourcetrack", "file", "start", "end", "in", "out", "filter"} {
				if len(n.list(key)) != 1 {
					return fmt.Errorf("Audio Levels requires one %s per clip", key)
				}
			}
			for _, key := range []string{"enabled", "rate", "duration"} {
				if len(n.list(key)) > 1 {
					return fmt.Errorf("duplicate %s on Audio Levels clip", key)
				}
			}
			route := n.one("sourcetrack")
			if !route.shape("mediatype trackindex", "", "") || route.val("mediatype") != "audio" || route.val("trackindex") != "1" {
				return fmt.Errorf("ambiguous Audio Levels source route")
			}
			targetFiles = append(targetFiles, n.one("file"))
		}
		for _, child := range n.children {
			if err := walk(child, n); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, nil); err != nil {
		return err
	}
	for id := range targets {
		if seen[id] != 1 {
			return fmt.Errorf("ambiguous Audio Levels clip ID %q", id)
		}
	}
	for _, r := range targetFiles {
		d := r
		if id := r.attr("id"); id != "" {
			if len(defs[id]) != 1 {
				return fmt.Errorf("ambiguous source definition for Audio Levels clip")
			}
			d = defs[id][0]
			if d != r && !r.shape("", "", "id") {
				return fmt.Errorf("conflicting settings on Audio Levels source reference")
			}
		}
		if len(d.list("pathurl")) != 1 || d.val("pathurl") == "" || len(d.list("media")) != 1 || !d.one("media").shape("audio", "", "") {
			return fmt.Errorf("ambiguous source media in Audio Levels clip")
		}
	}
	return nil
}
