package xmeml

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type sourceFeature struct {
	medium, element string
	effect          EffectInfo
}

// The render model operates on decoded media, not source/master effects. Media
// descriptors are normally opaque; don't mistake nested processing for a
// sample rate or codec label. Look at XML tokens, never comment/label text.
func sourceProcessingIn(media opaque) ([]sourceFeature, error) {
	if !strings.Contains(media.Inner, "filter") && !strings.Contains(media.Inner, "effect") && !strings.Contains(media.Inner, "transitionitem") {
		return nil, nil
	}
	var out []sourceFeature
	d := xml.NewDecoder(strings.NewReader(media.Inner))
	depth := 0
	medium := ""
	for {
		t, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		switch v := t.(type) {
		case xml.StartElement:
			if depth == 0 {
				medium = v.Name.Local
				if medium != "audio" && medium != "video" {
					medium = ""
				}
			}
			if medium != "" && (v.Name.Local == "filter" || v.Name.Local == "effect" || v.Name.Local == "transitionitem") {
				var o opaque
				if err := d.DecodeElement(&o, &v); err != nil {
					return nil, err
				}
				out = appendSourceProcessing(out, sourceFeature{medium, v.Name.Local, describeEffect(o)})
				continue
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 {
				medium = ""
			}
		}
	}
}

func appendSourceProcessing(to []sourceFeature, obs ...sourceFeature) []sourceFeature {
	for _, x := range obs {
		var seen bool
		for _, y := range to {
			if y == x {
				seen = true
				break
			}
		}
		if !seen && len(to) < 8 {
			to = append(to, x)
		}
	}
	return to
}

// Preserve earlier detection even if a repeated <media> field would otherwise
// replace it. The wire media field still retains the original last-field model.
func (f *sourceFile) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	type plainFile sourceFile
	var v struct {
		plainFile
		Sections []opaque `xml:"media"`
	}
	if err := d.DecodeElement(&v, &start); err != nil {
		return err
	}
	*f = sourceFile(v.plainFile)
	for i := range v.Sections {
		m := &v.Sections[i]
		f.Media = m
		observations, err := sourceProcessingIn(*m)
		if err != nil {
			return fmt.Errorf("source media processing: %w", err)
		}
		f.sourceProcessing = appendSourceProcessing(f.sourceProcessing, observations...)
	}
	f.sourceProcessing = appendDirectSourceEffects(f.sourceProcessing, f.Extra)
	return nil
}

// Historical cuts stored the opaque source-media section. Re-read that exact
// metadata on export and playback rather than accepting an old false positive.
func storedSourceProcessing(f *sourceFile) error {
	if f == nil {
		return nil
	}
	obs := appendDirectSourceEffects(nil, f.Extra)
	if f.Media != nil && len(obs) == 0 {
		var err error
		obs, err = sourceProcessingIn(*f.Media)
		if err != nil {
			return err
		}
	}
	if len(obs) > 0 {
		return fmt.Errorf("saved source %s processing (%s) requires a native render", obs[0].medium, firstNonempty(obs[0].effect.ID, obs[0].effect.Name, obs[0].element))
	}
	return nil
}

// A Premiere bin master may have a separate clip definition. Timeline clips
// carry only masterclipid, not the master's effect stack. Inspect only masters
// referenced by this sequence; an effect on an unrelated bin is not a blocker.
func referencedMasterProcessing(data []byte, seq *sequence) (map[string][]sourceFeature, error) {
	used := map[string]bool{}
	for _, group := range []*tracks{seq.Media.Video, seq.Media.Audio} {
		if group == nil {
			continue
		}
		for _, tr := range group.Tracks {
			for _, c := range tr.Clips {
				for _, e := range c.Extra {
					if e.XMLName.Local == "masterclipid" {
						var ref string
						if err := decodeOpaque(e, &ref); err != nil {
							return nil, err
						}
						if id := strings.TrimSpace(ref); id != "" {
							used[id] = true
						}
					}
				}
			}
		}
	}
	if len(used) == 0 {
		return nil, nil
	}
	result := map[string][]sourceFeature{}
	err := scan(data, func(d *xml.Decoder, e xml.StartElement) (bool, error) {
		if e.Name.Local != "clip" {
			return false, nil
		}
		var master struct {
			ID        string   `xml:"id,attr"`
			IsMaster  []string `xml:"ismasterclip"`
			MasterIDs []string `xml:"masterclipid"`
			Media     []opaque `xml:"media"`
			Filters   []opaque `xml:"filter"`
			Effects   []opaque `xml:"effect"`
		}
		if err := d.DecodeElement(&master, &e); err != nil {
			return false, err
		}
		ids := []string{master.ID}
		// A bin subclip may point at another master. Its effects belong to
		// that subclip, not every clip that shares the original master.
		for _, flag := range master.IsMaster {
			if strings.EqualFold(strings.TrimSpace(flag), "true") {
				ids = append(ids, master.MasterIDs...)
				break
			}
		}
		var refs []string
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if used[id] {
				refs = append(refs, id)
			}
		}
		if len(refs) == 0 {
			return true, nil
		}
		var obs []sourceFeature
		for _, m := range master.Media {
			xs, err := sourceProcessingIn(m)
			if err != nil {
				return false, err
			}
			obs = appendSourceProcessing(obs, xs...)
		}
		obs = appendDirectSourceEffects(obs, master.Filters)
		obs = appendDirectSourceEffects(obs, master.Effects)
		if len(obs) > 0 {
			for _, id := range refs {
				result[id] = appendSourceProcessing(result[id], obs...)
			}
		}
		return true, nil
	})
	return result, err
}

func appendDirectSourceEffects(obs []sourceFeature, extra []opaque) []sourceFeature {
	for _, o := range extra {
		switch o.XMLName.Local {
		case "filter", "effect", "transitionitem":
		default:
			continue
		}
		fx := describeEffect(o)
		kind := strings.ToLower(strings.TrimSpace(fx.MediaType))
		if kind != "video" && kind != "audio" {
			kind = "media"
		}
		obs = appendSourceProcessing(obs, sourceFeature{kind, o.XMLName.Local, fx})
	}
	return obs
}
