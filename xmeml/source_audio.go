package xmeml

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

type sourceAudioFeature struct {
	element string
	effect  EffectInfo
}

// The render model operates on file PCM, not source/master effects. Media
// descriptors are normally opaque; don't mistake nested processing for a
// sample rate or codec label. Look at XML tokens, never comment/label text.
func sourceAudioIn(media opaque) ([]sourceAudioFeature, error) {
	if !strings.Contains(media.Inner, "filter") && !strings.Contains(media.Inner, "effect") && !strings.Contains(media.Inner, "transitionitem") {
		return nil, nil
	}
	var out []sourceAudioFeature
	d := xml.NewDecoder(strings.NewReader(media.Inner))
	depth := 0
	audio := false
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
				audio = v.Name.Local == "audio"
			}
			if audio && (v.Name.Local == "filter" || v.Name.Local == "effect" || v.Name.Local == "transitionitem") {
				var o opaque
				if err := d.DecodeElement(&o, &v); err != nil {
					return nil, err
				}
				out = appendSourceAudio(out, sourceAudioFeature{v.Name.Local, describeEffect(o)})
				continue
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 {
				audio = false
			}
		}
	}
}

func appendSourceAudio(to []sourceAudioFeature, obs ...sourceAudioFeature) []sourceAudioFeature {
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
		observations, err := sourceAudioIn(*m)
		if err != nil {
			return fmt.Errorf("source audio: %w", err)
		}
		f.sourceAudio = appendSourceAudio(f.sourceAudio, observations...)
	}
	return nil
}

// Historical cuts stored the opaque source-media section. Re-read that exact
// metadata on export and playback rather than accepting an old false positive.
func storedSourceAudio(f *sourceFile) error {
	if f == nil || f.Media == nil {
		return nil
	}
	obs, err := sourceAudioIn(*f.Media)
	if err != nil {
		return err
	}
	if len(obs) > 0 {
		return fmt.Errorf("saved source audio processing (%s) requires a native render", firstNonempty(obs[0].effect.ID, obs[0].effect.Name, obs[0].element))
	}
	return nil
}
