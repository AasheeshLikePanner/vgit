package play

import (
	"encoding/json"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"testing"
)

func TestFCP7OnlyPlaysPlacedAudio(t *testing.T) {
	x := tl.New("dialogue", tl.I(24))
	for _, id := range []tl.MediaID{"camera", "adr"} {
		x.Media[id] = &tl.Media{ID: id, Rate: x.Rate}
	}
	x.Items["picture"] = &tl.Item{ID: "picture", Kind: tl.KClip, Media: "camera", In: tl.I(0), Out: tl.I(1), Rate: x.Rate}
	x.Storyline = []tl.ItemID{"picture"}
	x.Lanes[-1] = tl.Lane{Kind: "Audio", Name: "A1"}
	ordinaryKey := Pieces(x)[0].Hash()
	for _, tc := range []struct {
		name                        string
		xml, external, wantEmbedded bool
	}{{"ordinary OTIO", false, false, true}, {"FCP7 video only", true, false, false}, {"FCP7 external dialogue", true, true, false}, {"ordinary with separate recording", false, true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			cut := x.Clone()
			if tc.xml {
				cut.Extra = map[string]json.RawMessage{"otio.metadata": json.RawMessage(`{"xmeml":{"name":"Dialogue"}}`)}
			}
			if tc.external {
				cut.Items["dub"] = &tl.Item{ID: "dub", Kind: tl.KClip, Media: "adr", In: tl.I(0), Out: tl.I(1), Rate: x.Rate, Anchor: &tl.Anchor{Parent: "picture", Offset: tl.I(0), Lane: -1, How: "explicit"}}
			}
			p := Pieces(cut)
			if len(p) != 1 {
				t.Fatalf("got %d pieces", len(p))
			}
			var sawPicture, sawDub bool
			for _, l := range p[0].Layers {
				switch l.Media {
				case "camera":
					sawPicture = l.Video
					if l.Audio != tc.wantEmbedded {
						t.Errorf("camera layer plays audio=%v, want %v", l.Audio, tc.wantEmbedded)
					}
				case "adr":
					sawDub = l.Audio && !l.Video
				}
			}
			if !sawPicture || sawDub != tc.external {
				t.Errorf("picture=%v external audio=%v", sawPicture, sawDub)
			}
			if tc.xml && !tc.external && ordinaryKey == p[0].Hash() {
				t.Error("cached render containing camera audio can be reused")
			}
		})
	}
}
