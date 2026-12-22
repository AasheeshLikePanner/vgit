package timeline

import "testing"

// Removing an inserted picture is not blanket permission to delete an audio
// or graphics edit made on another branch. A surviving child stays at the
// frame it occupied just before resolution. Choosing a live parent placement
// instead must leave the child attached to the same point of picture.
func TestSharedInsertParentChoicesKeepDependentEdits(t *testing.T) {
	base := story(24, 24, 24)
	add := func(after ItemID, id ItemID, lane int) *Timeline {
		return ok(base.Apply([]Edit{
			{Op: "insert", After: after, Item: &Item{ID: "p", Kind: KClip, Name: "insert", Media: "m", In: f(5), Out: f(21), Rate: I(24)}},
			{Op: "insert", Item: &Item{ID: id, Kind: KClip, Name: string(id), Media: "m", In: f(1), Out: f(4), Rate: I(24), Anchor: &Anchor{Parent: "p", Offset: f(9), How: "explicit", Lane: lane}}},
		}))
	}
	left, right := add("c1", "sound", -1), add("c2", "title", 1)
	for _, sides := range [][2]*Timeline{{left, right}, {right, left}} {
		r := Merge(base, sides[0], sides[1])
		if len(r.Conflicts) != 1 || r.Conflicts[0].Item != "p" {
			t.Fatal(r.Conflicts)
		}
		for _, choice := range []string{"base", "ours", "theirs"} {
			before := r.T.Derive()
			resolved := r.T.Clone()
			if err := resolved.Resolve(r.Conflicts[0], choice); err != nil {
				t.Fatal(err)
			}
			after := resolved.Derive()
			for _, id := range []ItemID{"sound", "title"} {
				it := resolved.Items[id]
				if it == nil || it.Anchor == nil {
					t.Fatal("lost dependent", id)
				}
				if choice == "base" {
					if resolved.Items["p"] != nil || it.Anchor.Parent != "" || it.Anchor.How != "floating" || !after[id].Start.Eq(before[id].Start) {
						t.Fatalf("removed parent left wrong child %+v at %s", it, after[id].Start)
					}
				} else if it.Anchor.Parent != "p" || !after[id].Start.Eq(after["p"].Start.Add(f(4))) {
					t.Fatal("lost sync", id)
				}
			}
		}
	}
}

func TestOrphanKeepsPositionOfWinningAnchor(t *testing.T) {
	b := story(24, 24, 24)
	b = ok(b.Apply([]Edit{{Op: "insert", Item: &Item{ID: "title", Name: "lower third", Kind: KClip, Media: "m", In: f(0), Out: f(8), Rate: I(24), Anchor: &Anchor{Parent: "c1", Offset: f(4), Lane: 1, How: "explicit"}}}}))
	del := ok(b.Apply([]Edit{{Op: "delete", ID: "c2"}}))
	move := ok(b.Apply([]Edit{{Op: "anchor", ID: "title", Anchor: &Anchor{Parent: "c2", Offset: b.Items["c2"].In.Add(f(8)), Lane: 1, How: "explicit"}}}))
	for _, sides := range [][2]*Timeline{{del, move}, {move, del}} {
		res := Merge(b, sides[0], sides[1])
		if len(res.Conflicts) != 1 || res.Conflicts[0].Kind != "orphan" {
			t.Fatalf("expected one orphan, got %+v", res.Conflicts)
		}
		s := res.T.Derive()["title"].Start
		if !s.Eq(move.Derive()["title"].Start) || res.T.Items["title"].Anchor.How != "floating" {
			t.Fatalf("new anchor placed title at frame 32 but orphan fallback placed it at %d", s.Frame(I(24)))
		}
		for _, choice := range []string{"ours", "theirs"} {
			cut := res.T.Clone()
			if err := cut.Resolve(res.Conflicts[0], choice); err != nil {
				t.Fatal(err)
			}
			if choice == "ours" && !cut.Derive()["title"].Start.Eq(f(32)) {
				t.Fatal("keep lost the selected frame")
			}
			if choice == "theirs" && cut.Items["title"] != nil {
				t.Fatal("explicit drop failed")
			}
		}
	}
}
