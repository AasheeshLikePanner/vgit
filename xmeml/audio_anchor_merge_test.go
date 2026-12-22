package xmeml

import (
	"encoding/json"
	"fmt"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Generate independent editor exports. No VGit anchor metadata is embedded.
func audioAnchorCut(t *testing.T, pictureIn, audioAt int, prev *tl.Timeline) *tl.Timeline {
	t.Helper()
	input := fmt.Sprintf(`<xmeml version="4"><sequence><name>Edit</name><duration>100</duration>
 <rate><timebase>25</timebase></rate><media><video><track>
 <clipitem id="v"><name>Picture</name><start>0</start><end>100</end><in>%d</in><out>%d</out><file id="vid"><pathurl>file:///camera.mov</pathurl><duration>300</duration></file></clipitem>
 </track></video><audio><track>
 <clipitem id="a"><name>Foley</name><start>%d</start><end>%d</end><in>3</in><out>13</out><file id="aud"><pathurl>file:///foley.wav</pathurl><duration>60</duration></file></clipitem>
 </track></audio></media></sequence></xmeml>`, pictureIn, pictureIn+100, audioAt, audioAt+10)
	cut, err := Import([]byte(input), prev, nil)
	if err != nil {
		t.Fatal(err)
	}
	return cut
}
func TestXMLMergeAudioMoveAndPictureSlip(t *testing.T) {
	base := audioAnchorCut(t, 20, 30, nil)
	var id tl.ItemID
	for key, it := range base.Items {
		if it.Name == "Foley" {
			id = key
		}
	}
	if id == "" || base.Items[id].Anchor.How != "inferred" {
		t.Fatal("missing independently inferred audio")
	}
	for _, test := range []struct {
		name        string
		shift, move int
	}{{"different offsets", 8, 12}, {"same encoded offsets", 12, 12}, {"negative slip and move", -10, -4}} {
		t.Run(test.name, func(t *testing.T) {
			slip := audioAnchorCut(t, 20+test.shift, 30, base)
			move := audioAnchorCut(t, 20, 30+test.move, base)
			for _, pair := range [][2]*tl.Timeline{{slip, move}, {move, slip}} {
				result := tl.Merge(base, pair[0], pair[1])
				if len(result.Conflicts) != 0 {
					t.Fatalf("unexpected conflicts: %+v", result.Conflicts)
				}
				check := func(c *tl.Timeline) {
					t.Helper()
					it := c.Items[id]
					if it == nil || !c.Derive()[id].Start.Eq(tl.R(int64(30+test.move), 25)) || !it.Anchor.Offset.Eq(tl.R(int64(50+test.shift+test.move), 25)) {
						t.Fatalf("incorrect merged audio in %+v", it)
					}
				}
				check(result.T)
				out, err := Export(result.T, nil)
				if err != nil {
					t.Fatal(err)
				}
				again, err := Import(out, result.T, nil)
				if err != nil {
					t.Fatal(err)
				}
				check(again)
			}
		})
	}
	// Different absolute moves must remain explicit even when a source slip
	// makes the stored offsets byte-identical or hides one edit from merge3.
	for _, a := range []int{20, 25, 37} {
		slip := audioAnchorCut(t, 30, a, base)
		move := audioAnchorCut(t, 20, 35, base)
		for _, pair := range [][2]*tl.Timeline{{slip, move}, {move, slip}} {
			result := tl.Merge(base, pair[0], pair[1])
			if len(result.Conflicts) != 1 || result.Conflicts[0].Item != id || result.Conflicts[0].Field != "anchor" {
				t.Fatalf("divergent edits at %d: %+v", a, result.Conflicts)
			}
			for i, choice := range []string{"base", "ours", "theirs"} {
				tree := result.T.Clone()
				if err := tree.Resolve(result.Conflicts[0], choice); err != nil {
					t.Fatal(err)
				}
				want := []*tl.Timeline{base, pair[0], pair[1]}[i].Derive()[id].Start
				if !tree.Derive()[id].Start.Eq(want) {
					t.Fatalf("resolution %s starts at %v not %v", choice, tree.Derive()[id].Start, want)
				}
			}
		}
	}
	for _, test := range []struct {
		name   string
		change func(*tl.Timeline)
	}{
		{"mixed provenance", func(c *tl.Timeline) { delete(c.Extra, "otio.metadata") }},
		{"generic child", func(c *tl.Timeline) { delete(c.Items[id].Props, "otio.metadata") }},
		{"split audio", func(c *tl.Timeline) { c.Items[id].Props["xmeml.audio_input"] = json.RawMessage("1") }},
		{"linked audio", func(c *tl.Timeline) { c.Items[id].Props["xmeml.link"] = json.RawMessage(`"linked"`) }},
		{"picture identity", func(c *tl.Timeline) { c.Items[c.Storyline[0]].Media = "other" }},
		{"parent span", func(c *tl.Timeline) { p := c.Items[c.Storyline[0]]; p.Out = p.Out.Add(tl.R(1, 25)) }},
		{"child span", func(c *tl.Timeline) { p := c.Items[id]; p.Out = p.Out.Add(tl.R(1, 25)) }},
		{"upper video", func(c *tl.Timeline) {
			n := c.Items[id].Anchor.Lane
			lane := c.Lanes[n]
			lane.Kind = "Video"
			c.Lanes[n] = lane
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			slip := audioAnchorCut(t, 27, 30, base)
			move := audioAnchorCut(t, 20, 44, base)
			test.change(slip)
			for _, pair := range [][2]*tl.Timeline{{slip, move}, {move, slip}} {
				res := tl.Merge(base, pair[0], pair[1])
				found := false
				for _, c := range res.Conflicts {
					if c.Item == id && c.Field == "anchor" {
						found = true
					}
				}
				if !found {
					t.Fatalf("nonqualifying case silently rebased: %+v", res)
				}
			}
		})
	}
}
