package xmeml

import (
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
