package xmeml

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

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
