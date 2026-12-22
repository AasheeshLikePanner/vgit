package timeline

import (
	"slices"
	"testing"
)

func TestSharedInsertAcrossGapsRequiresPlacementChoice(t *testing.T) {
	b := story(24, 24, 24)
	insert := func(at ItemID) *Timeline {
		return ok(b.Apply([]Edit{{Op: "insert", After: at, Item: &Item{ID: "shared", Name: "same shot", Kind: KClip, Media: "m", In: f(4), Out: f(12), Rate: I(24)}}}))
	}
	for _, gaps := range [][2]ItemID{{"c1", "c2"}, {"c2", "c1"}, {"", "c3"}, {"c3", ""}} {
		ours, theirs := insert(gaps[0]), insert(gaps[1])
		r := Merge(b, ours, theirs)
		if !slices.Equal(r.T.Storyline, ours.Storyline) || len(r.Conflicts) != 1 || r.Conflicts[0].Kind != "divergent_move" || r.Conflicts[0].Item != "shared" {
			t.Fatalf("gap %q vs %q: got order %v, conflicts %+v", gaps[0], gaps[1], r.T.Storyline, r.Conflicts)
		}
		for choice, want := range map[string]*Timeline{"base": b, "ours": ours, "theirs": theirs} {
			resolved := r.T.Clone()
			if err := resolved.Resolve(r.Conflicts[0], choice); err != nil {
				t.Fatal(err)
			}
			if !Equal(resolved, want) {
				t.Fatalf("%s %v: resolved cut %v wanted %v", choice, gaps, resolved.Storyline, want.Storyline)
			}
		}
	}
	// The same surviving base gap is not a positional disagreement when
	// one branch also inserted other footage in that gap.
	common := insert("c1")
	more := ok(common.Apply([]Edit{{Op: "insert", After: "c1", Item: &Item{ID: "extra", Media: "m", Kind: KClip, In: f(21), Out: f(23), Rate: I(24)}}}))
	for _, sides := range [][2]*Timeline{{common, more}, {more, common}} {
		r := Merge(b, sides[0], sides[1])
		if len(r.Conflicts) != 0 || !slices.Equal(r.T.Storyline, more.Storyline) {
			t.Fatalf("same gap false conflict or missing local clip: %+v", r)
		}
	}
}
