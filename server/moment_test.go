package server

import (
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// When one side of a conflict doesn't have the clip, comparing still plays the
// moment it concerns on that side, never 0:00.
func TestMomentOfMissingClip(t *testing.T) {
	clip := func(id string, secs int64) *tl.Item {
		return &tl.Item{ID: tl.ItemID(id), Kind: tl.KClip, Media: "m", In: tl.I(0), Out: tl.I(secs), Rate: tl.I(24)}
	}
	with := tl.New("cut", tl.I(24))
	with.Media["m"] = &tl.Media{ID: "m", Rate: tl.I(24)}
	for _, c := range []*tl.Item{clip("a", 4), clip("b", 3), clip("c", 5)} {
		with.Items[c.ID] = c
		with.Storyline = append(with.Storyline, c.ID)
	}
	title := clip("t", 2)
	title.Anchor = &tl.Anchor{Offset: tl.I(6), Lane: 1, How: "floating"}
	with.Items["t"] = title

	without := with.Clone() // b and the title removed on this side
	delete(without.Items, "b")
	delete(without.Items, "t")
	without.Storyline = []tl.ItemID{"a", "c"}

	if m := momentOf(with, without, "b"); m == nil || m.Start != 4 || m.End != 7 {
		t.Fatalf("present clip: want 4–7 s, got %+v", m)
	}
	if m := momentOf(without, with, "b"); m == nil || m.Start != 4 || m.End != 4 {
		t.Fatalf("removed clip: want the cut where a now meets c, 4 s, got %+v", m)
	}
	if m := momentOf(without, with, "t"); m == nil || m.Start != 6 {
		t.Fatalf("removed overlay: want its own time, 6 s, got %+v", m)
	}
}
