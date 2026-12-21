package xmeml

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "otio-fcp-adapter", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPremiereExportFixtureRoundTrip(t *testing.T) {
	data := fixture(t, "premiere_enable_property.xml")
	report, err := Inspect(data)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Compatible || report.Clips != 16 || report.VideoTracks+report.AudioTracks != 9 ||
		report.FrameRate != "25" || report.DeclaredFrames != 256 || report.DisabledClips == 0 {
		t.Fatalf("unexpected Adobe fixture report: %+v", report)
	}
	before, err := Import(data, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := Export(before, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := Import(encoded, before, nil)
	if err != nil {
		t.Fatal(err)
	}
	if changes := tl.Diff(before, after); len(changes) != 0 {
		t.Fatalf("real XML fixture round trip changed the cut: %+v", changes)
	}
	again, err := Export(after, nil)
	if err != nil || !bytes.Equal(encoded, again) {
		t.Fatalf("export changed on repeat: %v", err)
	}
}

func TestPremiereFixtureReportsNestsAndTransitions(t *testing.T) {
	data := fixture(t, "premiere_example.xml")
	report, err := Inspect(data)
	if err != nil {
		t.Fatal(err)
	}
	hits := map[string]int{}
	for _, issue := range report.Blockers {
		hits[issue.Feature]++
	}
	if report.Compatible || hits["transitionitem"] != 2 || hits["sequence"] != 3 {
		t.Fatalf("expected all transitions and nests, got %+v", report)
	}
	if _, err := Import(data, nil, nil); err == nil || !strings.Contains(err.Error(), "premiere inspect") {
		t.Fatalf("unsupported Adobe timeline was not rejected: %v", err)
	}
}

func TestMixedNTSCExportKeepsPremiereBoundaryAndWindowsURL(t *testing.T) {
	url := "file://localhost/D%3a/media/Take%20Two.mov"
	input := []byte(strings.ReplaceAll(`<xmeml version="4"><sequence><name>30-ish</name><duration>30</duration>
	<rate><timebase>30</timebase><ntsc>TRUE</ntsc></rate>
	<media><video><track><clipitem id="first"><name>Take Two</name><start>0</start><end>30</end><in>10</in><out>36</out>
	<rate><timebase>25</timebase><ntsc>FALSE</ntsc></rate>
	<file id="camera"><name>Take Two.mov</name><duration>80</duration><pathurl>URL</pathurl></file>
	</clipitem></track></video></media></sequence></xmeml>`, "URL", url))
	before, err := Import(input, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	first := before.Items[before.Storyline[0]]
	if !before.Rate.Eq(tl.R(30000, 1001)) || !first.Dur().Eq(tl.R(1001, 1000)) {
		t.Fatalf("incorrect mixed-rate timing: %s fps, %s seconds", before.Rate, first.Dur())
	}
	out, err := Export(before, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "<out>36</out>") || !strings.Contains(string(out), url) {
		t.Fatalf("untrimmed export lost editor boundary or portable URL:\n%s", out)
	}
	after, err := Import(out, before, nil)
	if err != nil || !bytes.Equal(tl.Canon(before), tl.Canon(after)) {
		t.Fatalf("mixed-rate XML round trip changed timeline: %v", err)
	}
	first.Out = first.In.Add(tl.I(24).Div(before.Rate))
	out, err = Export(before, nil)
	if err != nil || !strings.Contains(string(out), "<out>30</out>") {
		t.Fatalf("edited export carried stale boundary: %v\n%s", err, out)
	}
}

func TestSparsePremiereLinksSurviveRoundTrip(t *testing.T) {
	data := []byte(`<xmeml version="4"><sequence><name>Links</name><duration>25</duration>
		<rate><timebase>25</timebase></rate><media><video><track>
		<clipitem id="v"><name>Picture</name><start>0</start><end>25</end><in>0</in><out>25</out>
		<file id="f"><pathurl>file:///source.mov</pathurl><duration>25</duration></file>
		<link><linkclipref>a</linkclipref><mediatype>audio</mediatype><trackindex>1</trackindex><clipindex>1</clipindex></link>
		</clipitem></track></video><audio><track>
		<clipitem id="a"><name>Audio</name><start>0</start><end>25</end><in>0</in><out>25</out><file id="f"/></clipitem>
		</track></audio></media></sequence></xmeml>`)
	timeline, err := Import(data, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lead string
	for _, item := range timeline.Items {
		l := string(item.Props["xmeml.link"])
		if l == "" || lead != "" && lead != l {
			t.Fatalf("one-way link did not produce a shared group: %q vs %q", lead, l)
		}
		lead = l
	}
	encoded, err := Export(timeline, nil)
	if err != nil || strings.Count(string(encoded), "<link>") != 4 {
		t.Fatalf("did not write reciprocal links: %v\n%s", err, encoded)
	}
}

func TestRoundTripSelfClosingFileReference(t *testing.T) {
	input := []byte(`<xmeml version="4"><sequence>
	<name>Example</name><duration>50</duration><rate><timebase>25</timebase><ntsc>FALSE</ntsc></rate>
	<media><video><track>
		<clipitem id="first"><name>First</name><start>0</start><end>25</end><in>0</in><out>25</out>
			<file id="camera"><name>camera.mov</name><duration>50</duration><pathurl>file://localhost/camera.mov</pathurl></file>
		</clipitem>
		<clipitem id="second"><name>Second</name><start>25</start><end>50</end><in>25</in><out>50</out>
			<enabled>FALSE</enabled><file id="camera"/>
		</clipitem>
	</track></video></media>
	</sequence></xmeml>`)
	identify := func(u string) tl.MediaID { return tl.MediaID("path:" + media.PathOf(u)) }
	before, err := Import(input, nil, identify)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Storyline) != 2 || len(before.Media) != 1 || !before.Duration().Eq(tl.I(2)) {
		t.Fatal("expected two clips sharing one source across two seconds")
	}
	if second := before.Items[before.Storyline[1]]; string(second.Props["otio.enabled"]) != "false" {
		t.Fatal("second clip should still be marked disabled")
	}
	exported, err := Export(before, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := Import(exported, before, identify)
	if err != nil {
		t.Fatal(err)
	}
	if changes := tl.Diff(before, after); len(changes) != 0 {
		t.Fatalf("round trip changed the cut: %+v", changes)
	}
}

// Premiere renumbers clip ids on every export; links must survive by vgit id,
// and nothing vgit did not change may be rewritten (or a re-save is a new version).
func TestLinksAndSpellingSurviveRoundTrips(t *testing.T) {
	clip := func(id, kind string, track, start, end int, links string) string {
		src := ""
		if kind == "audio" {
			src = fmt.Sprintf(`<sourcetrack><mediatype>audio</mediatype><trackindex>%d</trackindex></sourcetrack>`, track)
		}
		return fmt.Sprintf(`<clipitem id="%s"><name>%s</name><start>%d</start><end>%d</end><in>0</in><out>%d</out>
			<file id="f"><name>a.mov</name><duration>500</duration><pathurl>file://localhost/media/a.mov</pathurl></file>%s%s</clipitem>`,
			id, id, start, end, end-start, src, links)
	}
	pair := func(a, b string, ai, bi int) string {
		return fmt.Sprintf(`<link><linkclipref>%s</linkclipref><mediatype>audio</mediatype><trackindex>1</trackindex><clipindex>%d</clipindex><groupindex>1</groupindex></link>
			<link><linkclipref>%s</linkclipref><mediatype>audio</mediatype><trackindex>2</trackindex><clipindex>%d</clipindex><groupindex>1</groupindex></link>`, a, ai, b, bi)
	}
	input := []byte(`<xmeml version="4"><sequence><name>S</name><duration>50</duration><rate><timebase>25</timebase></rate><media>
		<video><track>` + clip("v1", "video", 1, 0, 50, "") + `</track></video>
		<audio><track>` + clip("a1", "audio", 1, 0, 50, pair("a1", "a2", 1, 1)) + `</track>
		<track>` + clip("a2", "audio", 2, 0, 50, pair("a1", "a2", 1, 1)) + `</track></audio></media></sequence></xmeml>`)
	identify := func(u string) tl.MediaID { return tl.MediaID("path:" + media.PathOf(u)) }
	before, err := Import(input, nil, identify)
	if err != nil {
		t.Fatal(err)
	}
	first, err := Export(before, nil)
	if err != nil {
		t.Fatal(err)
	}
	// the stereo pair stays linked; the video was never linked to it in Premiere
	if n := strings.Count(string(first), "<link>"); n != 4 {
		t.Fatalf("want the 2 audio clips linked to each other (4 links), got %d:\n%s", n, first)
	}
	if !strings.Contains(string(first), "file://localhost/media/a.mov") || strings.Contains(string(first), "MZ.TrackName") {
		t.Fatalf("export rewrote what the editor wrote:\n%s", first)
	}
	after, err := Import(first, before, identify)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(tl.Canon(before), tl.Canon(after)) {
		t.Fatal("re-importing an unchanged export changed the stored timeline (a re-save would make a new version)")
	}
	second, err := Export(after, nil)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("second export differs (%v)", err)
	}
}
