package xmeml

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// Real, independently published Premiere-exported picture Opacity. The
// insertion into the clean sample's source-file/master is a controlled
// mutation; this test does not claim Adobe applies these XML placements.
func fixtureSourceOpacity(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/workflow-showcase/premiere-synthetic.xml")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	id := strings.Index(s, "<effectid>opacity</effectid>")
	if id < 0 {
		t.Fatal("missing authored opacity")
	}
	start := strings.LastIndex(s[:id], "<filter>")
	end := strings.Index(s[id:], "</filter>")
	if start < 0 || end < 0 {
		t.Fatal("incomplete authored filter")
	}
	fx := s[start : id+end+len("</filter>")]
	if strings.Count(fx, "<value>100</value>") != 1 {
		t.Fatal("unexpected authorship")
	}
	return strings.Replace(fx, "<value>100</value>", "<value>0</value>", 1)
}

func TestReferencedPictureProcessing(t *testing.T) {
	raw := string(fixture(t, "premiere_enable_property.xml"))
	fx := fixtureSourceOpacity(t)
	start := strings.Index(raw, `<file id="file-33">`)
	stop := strings.Index(raw[start:], "</file>") + start + 7
	orig := raw[start:stop]
	if !strings.Contains(orig, "</video>") {
		t.Fatal("unexpected source file fixture")
	}
	patch := func(s string) string { return strings.Replace(raw, orig, s, 1) }
	add := func(s string) string { return strings.Replace(raw, "<sequence ", s+"<sequence ", 1) }
	source := strings.Replace(orig, "</video>", fx+"</video>", 1)
	master := `<clip id="masterclip-33"><masterclipid>masterclip-33</masterclipid><ismasterclip>TRUE</ismasterclip><media><video><track><clipitem>` + fx + `</clipitem></track></video></media></clip>`
	rows := []struct{ name, doc, category string }{
		{"clean 16 placements", raw, ""},
		{"file media video", patch(source), "source video processing"},
		{"earlier file media shadowed", patch(strings.Replace(source, "</media>", "</media><media><video/></media>", 1)), "source video processing"},
		{"earlier clean file definition", add(orig + source), "source video processing"},
		{"source ref defined after use", strings.Replace(patch(`<file id="file-33"/>`), "</xmeml>", source+"</xmeml>", 1), "source video processing"},
		{"unused file", add(strings.Replace(source, `id="file-33"`, `id="unused"`, 1)), ""},
		{"direct shadowed file", add(orig + strings.Replace(orig, "</file>", fx+"</file>", 1)), "source video processing"},
		{"comment under file video", patch(strings.Replace(orig, "</video>", "<!--"+fx+"--></video>", 1)), ""},
		{"reachable master", add(master), "master video processing"},
		{"reachable later master", strings.Replace(raw, "</xmeml>", master+"</xmeml>", 1), "master video processing"},
		{"master own id differs", add(strings.Replace(master, `id="masterclip-33"`, `id="bin-9"`, 1)), "master video processing"},
		{"direct master filter", add(`<clip id="masterclip-33">` + fx + `</clip>`), "master video processing"},
		{"unrelated master", add(strings.ReplaceAll(master, "masterclip-33", "unused")), ""},
		{"unused subclip referring to same master", add(strings.Replace(strings.Replace(master, `id="masterclip-33"`, `id="unused"`, 1), "TRUE", "FALSE", 1)), ""},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			report, err := Inspect([]byte(tc.doc))
			if err != nil {
				t.Fatal(err)
			}
			if report.Compatible != (tc.category == "") {
				t.Fatalf("unexpected compatible=%t: %v", report.Compatible, report.Blockers)
			}
			if _, err := Import([]byte(tc.doc), nil, nil); (err == nil) != (tc.category == "") {
				t.Fatalf("save preflight: %v", err)
			}
			if tc.category == "" {
				return
			}
			for _, f := range report.Features {
				if f.Handling == blocked && f.Category == tc.category && f.Effect != nil && f.Effect.ID == "opacity" && f.Effect.Parameters == 1 {
					return
				}
			}
			t.Fatalf("did not inventory blocked Opacity as %s", tc.category)
		})
	}
	// Historical cuts can contain opaque file descriptors, but did not
	// preserve a discarded bin definition. Only assert rejection for the
	// file descriptor that is actually still there.
	seq, files, err := parseXML([]byte(rows[1].doc))
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := importSequence(seq, files, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Export(legacy, nil); err == nil || !strings.Contains(err.Error(), "saved source video processing") {
		t.Fatalf("legacy checkout: %v", err)
	}
	found := false
	for _, it := range legacy.Items {
		m := it.Props["otio.metadata"]
		if bytes.Contains(m, []byte("pproBypass")) {
			found = true
			if _, err := ItemAudioLevel(m); err == nil || !strings.Contains(err.Error(), "source video processing") {
				t.Fatalf("legacy render preflight: %v", err)
			}
		}
	}
	if !found {
		t.Fatal("legacy item descriptors not present")
	}
}
