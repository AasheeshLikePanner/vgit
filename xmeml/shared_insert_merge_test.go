package xmeml

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestPictureInsertPlacementSurvivesXMLConflictRoundTrip(t *testing.T) {
	mk := func(previous *tl.Timeline, order ...tl.ItemID) *tl.Timeline {
		var body strings.Builder
		for i, id := range order {
			fmt.Fprintf(&body, `<clipitem id="vgit-%s"><name>%s</name><start>%d</start><end>%d</end><in>0</in><out>10</out><file id="f-%s"><pathurl>file:///footage/%s.mov</pathurl><duration>50</duration></file></clipitem>`, id, id, i*10, (i+1)*10, id, id)
		}
		doc := fmt.Sprintf(`<xmeml version="4"><sequence><name>Cut</name><duration>%d</duration><rate><timebase>25</timebase></rate><media><video><track>%s</track></video></media></sequence></xmeml>`, len(order)*10, body.String())
		c, err := Import([]byte(doc), previous, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	b := mk(nil, "A", "B", "C")
	o := mk(b, "A", "cutaway", "B", "C")
	theirs := mk(b, "A", "B", "cutaway", "C")
	for _, branches := range [][2]*tl.Timeline{{o, theirs}, {theirs, o}} {
		r := tl.Merge(b, branches[0], branches[1])
		if len(r.Conflicts) != 1 || r.Conflicts[0].Item != "cutaway" {
			t.Fatalf("expected cutaway placement conflict, got %v", r.Conflicts)
		}
		for choice, want := range map[string]*tl.Timeline{"ours": branches[0], "theirs": branches[1], "base": b} {
			chosen := r.T.Clone()
			if err := chosen.Resolve(r.Conflicts[0], choice); err != nil {
				t.Fatal(err)
			}
			xml, err := Export(chosen, nil)
			if err != nil {
				t.Fatal(err)
			}
			check, err := Import(xml, chosen, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(check.Storyline, want.Storyline) {
				t.Fatalf("%s XML order %v want %v", choice, check.Storyline, want.Storyline)
			}
		}
	}
}
