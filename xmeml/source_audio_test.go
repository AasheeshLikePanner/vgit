package xmeml

import (
	"bytes"
	"strings"
	"testing"
)

const masterAudioRamp = `<filter><effect><name>Audio Levels</name><effectid>audiolevels</effectid><effectcategory>audiolevels</effectcategory><effecttype>audiolevels</effecttype><mediatype>audio</mediatype><parameter><parameterid>level</parameterid><keyframe><when>0</when><value>1</value></keyframe><keyframe><when>1252.57</when><value>0.0562341</value></keyframe></parameter></effect></filter>`

func TestPremiereReferencedSourceAudioProcessing(t *testing.T) {
	raw := string(fixture(t, "premiere_enable_property.xml"))
	start := strings.Index(raw, `<file id="file-33">`)
	stop := strings.Index(raw[start:], "</file>") + start + len("</file>")
	orig := raw[start:stop]
	if !strings.Contains(orig, "<channelcount>2</channelcount>") {
		t.Fatal("wrong upstream file fixture")
	}
	edit := strings.Replace(orig, "</audio>", masterAudioRamp+"</audio>", 1)
	prepend := func(s string) string { return strings.Replace(raw, "<sequence ", s+"<sequence ", 1) }
	trials := []struct {
		name, doc string
		blocked   bool
	}{
		{"original", raw, false},
		{"inline", strings.Replace(raw, orig, edit, 1), true},
		{"definition after use", strings.Replace(strings.Replace(raw, orig, `<file id="file-33"/>`, 1), "</xmeml>", edit+"</xmeml>", 1), true},
		{"unreferenced source", prepend(strings.Replace(edit, `id="file-33"`, `id="unused-extra"`, 1)), false},
		{"same id same path actual and clean", prepend(orig + edit), true},
		{"reverse definition order", prepend(edit + orig), true},
		{"earlier media shadowed", strings.Replace(raw, orig, strings.Replace(edit, "</media>", "</media><media><audio><channelcount>2</channelcount></audio></media>", 1), 1), true},
		{"effect in source audio track", strings.Replace(raw, orig, strings.Replace(orig, "</audio>", "<track>"+masterAudioRamp+"</track></audio>", 1), 1), true},
		{"comments are not edits", strings.Replace(raw, orig, strings.Replace(orig, "</audio>", "<!--"+masterAudioRamp+"--></audio>", 1), 1), false},
		{"escaped descriptive text", strings.Replace(raw, orig, strings.Replace(orig, "</audio>", "<description>&lt;filter&gt; example &lt;/filter&gt;</description></audio>", 1), 1), false},
	}
	for _, tc := range trials {
		t.Run(tc.name, func(t *testing.T) {
			r, e := Inspect([]byte(tc.doc))
			if e != nil {
				t.Fatal(e)
			}
			if r.Compatible == tc.blocked {
				t.Fatalf("compatible=%v blockers=%v", r.Compatible, r.Blockers)
			}
			_, e = Import([]byte(tc.doc), nil, nil)
			if (e != nil) != tc.blocked {
				t.Fatalf("import: %v", e)
			}
			if tc.blocked {
				found := false
				for _, f := range r.Features {
					if f.Category == "source audio processing" && f.Handling == blocked && f.Effect != nil && f.Effect.ID == "audiolevels" && f.Effect.Keyframes == 2 {
						found = true
					}
				}
				if !found {
					t.Fatal("missing explicit two-keyframe source effect diagnostic")
				}
			}
		})
	}
	// Construct the same cut a historical importer accepted, bypassing only the
	// feature-admission gate in this test. Its source filter persists as opaque
	// metadata. Never render it as a plain clip or silently bless its checkout.
	seq, files, e := parseXML([]byte(trials[1].doc))
	if e != nil {
		t.Fatal(e)
	}
	legacy, e := importSequence(seq, files, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := Export(legacy, nil); e == nil || !strings.Contains(e.Error(), "saved source audio processing") {
		t.Fatalf("legacy export: %v", e)
	}
	found := false
	for _, it := range legacy.Items {
		r := it.Props["otio.metadata"]
		if bytes.Contains(r, []byte("1252.57")) {
			_, e := ItemAudioLevel(r)
			if e == nil || !strings.Contains(e.Error(), "audiolevels") {
				t.Fatalf("legacy playback preflight: %v", e)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("legacy fixture contains no stored automation")
	}
}
