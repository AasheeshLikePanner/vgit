package timeline

import (
	"encoding/json"
	"math"
	"testing"
)

func f(n int64) Rat { return R(n, 24) } // n frames at 24 fps

// story builds: storyline clips c1..cN of the given frame lengths on media m.
func story(lens ...int64) *Timeline {
	t := New("t", I(24))
	t.Media["m"] = &Media{ID: "m", Rate: I(24)}
	t.Lanes[0] = Lane{Name: "V1", Kind: "Video"}
	var in int64
	for i, l := range lens {
		id := ItemID("c" + string(rune('1'+i)))
		t.Items[id] = &Item{ID: id, Kind: KClip, Name: string(id), Media: "m", In: f(in), Out: f(in + l), Rate: I(24)}
		t.Storyline = append(t.Storyline, id)
		in += l
	}
	return t
}

func ok(tl *Timeline, err error) *Timeline {
	if err != nil {
		panic(err)
	}
	return tl
}

func ptr(r Rat) *Rat { return &r }

func TestRat(t *testing.T) {
	if !R(24000, 1001).Add(R(1, 1001)).Eq(R(24001, 1001)) {
		t.Fatal("add")
	}
	if R(2, 4).String() != "1/2" || R(-3, -6).String() != "1/2" || R(0, 5).String() != "0" {
		t.Fatal("norm")
	}
	if R(-1, 48).Frame(I(24)) != -1 || R(1, 48).Frame(I(24)) != 0 || R(1, 24).Frame(I(24)) != 1 {
		t.Fatal("frame floor")
	}
	if _, err := ParseRat("1/0"); err == nil {
		t.Fatal("1/0 accepted")
	}
	if _, err := ParseRat("x"); err == nil {
		t.Fatal("garbage accepted")
	}
	err := Try(func() { Rat{math.MaxInt64, 1}.Add(I(1)) })
	if err == nil {
		t.Fatal("overflow not caught")
	}
	err = Try(func() { Rat{math.MaxInt64 / 2, 1}.Mul(I(3)) })
	if err == nil {
		t.Fatal("mul overflow not caught")
	}
	var r Rat
	if err := json.Unmarshal([]byte(`"30000/1001"`), &r); err != nil || !r.Eq(R(30000, 1001)) {
		t.Fatal("json")
	}
	// NTSC frames stay exact: 1001 frames at 30000/1001 is exactly 33.3667s
	if !R(1001, 1).Div(R(30000, 1001)).Eq(R(1002001, 30000)) {
		t.Fatal("ntsc")
	}
}

func TestDeriveRippleAndAnchors(t *testing.T) {
	tl := story(48, 24, 72)
	tl.Lanes[1] = Lane{Name: "V2", Kind: "Video"}
	// overlay anchored 12 frames into c3's source
	tl.Items["fx"] = &Item{ID: "fx", Kind: KClip, Media: "m", In: f(0), Out: f(10), Rate: I(24),
		Anchor: &Anchor{Parent: "c3", Offset: tl.Items["c3"].In.Add(f(12)), Lane: 1, How: "explicit"}}
	sp := tl.Derive()
	if !sp["c3"].Start.Eq(f(72)) || !sp["fx"].Start.Eq(f(84)) {
		t.Fatalf("derive: %v %v", sp["c3"], sp["fx"])
	}
	// Trim c1 by 10 frames: c3 and fx ripple left together.
	tl2 := ok(tl.Apply([]Edit{{Op: "trim", ID: "c1", Out: ptr(f(38))}}))
	sp2 := tl2.Derive()
	if !sp2["c3"].Start.Eq(f(62)) || !sp2["fx"].Start.Eq(f(74)) {
		t.Fatalf("ripple: %v %v", sp2["c3"], sp2["fx"])
	}
	// Trimming c3's head by 5 frames: fx stays on the same source frame,
	// so it moves 5 frames earlier relative to c3's start? No: c3 starts at
	// the same place, its first 5 frames are gone, fx keeps its source frame.
	tl3 := ok(tl.Apply([]Edit{{Op: "trim", ID: "c3", In: ptr(tl.Items["c3"].In.Add(f(5)))}}))
	if sp3 := tl3.Derive(); !sp3["fx"].Start.Eq(f(79)) {
		t.Fatalf("head trim: %v", sp3["fx"])
	}
	if !tl.Duration().Eq(f(144)) {
		t.Fatal("duration")
	}
}

func TestApplyIsAtomic(t *testing.T) {
	tl := story(10, 10)
	before := Canon(tl)
	_, err := tl.Apply([]Edit{{Op: "trim", ID: "c1", Out: ptr(f(2))}, {Op: "delete", ID: "nope"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if string(Canon(tl)) != string(before) {
		t.Fatal("receiver modified")
	}
	if _, err := tl.Apply([]Edit{{Op: "trim", ID: "c1", Out: ptr(f(0))}}); err == nil {
		t.Fatal("zero-length clip accepted")
	}
	if _, err := tl.Apply([]Edit{{Op: "move", ID: "c1", After: "c1"}}); err == nil {
		t.Fatal("move after self accepted")
	}
	if _, err := tl.Apply([]Edit{{Op: "insert", Item: &Item{ID: "c1", Kind: KClip}}}); err == nil {
		t.Fatal("duplicate id accepted")
	}
	if _, err := tl.Apply([]Edit{{Op: "insert", Item: &Item{ID: "x", Kind: KClip, Media: "missing", In: f(0), Out: f(1)}}}); err == nil {
		t.Fatal("unknown media accepted")
	}
	if _, err := tl.Apply([]Edit{{Op: "bogus"}}); err == nil {
		t.Fatal("unknown op accepted")
	}
	if _, err := tl.Apply([]Edit{{Op: "set", ID: "c1", Key: "k", Value: json.RawMessage(`{bad`)}}); err == nil {
		t.Fatal("bad json accepted")
	}
}

func TestDeleteCascadesOrDetaches(t *testing.T) {
	tl := story(24, 24)
	tl.Items["s"] = &Item{ID: "s", Kind: KClip, Media: "m", In: f(0), Out: f(5), Rate: I(24),
		Anchor: &Anchor{Parent: "c2", Offset: tl.Items["c2"].In.Add(f(3)), Lane: -1, How: "explicit"}}
	gone := ok(tl.Apply([]Edit{{Op: "delete", ID: "c2"}}))
	if gone.Items["s"] != nil {
		t.Fatal("child should be deleted with parent")
	}
	fl := ok(tl.Apply([]Edit{{Op: "delete", ID: "c2", Detach: true}}))
	a := fl.Items["s"].Anchor
	if a.Parent != "" || !a.Offset.Eq(f(27)) {
		t.Fatalf("child should float at its old position: %+v", a)
	}
	if _, err := tl.Apply([]Edit{{Op: "anchor", ID: "c2", Anchor: &Anchor{Offset: f(0)}}}); err == nil {
		t.Fatal("anchoring a parent with children should fail")
	}
}

func kinds(cs []Change) map[string]int {
	m := map[string]int{}
	for _, c := range cs {
		m[c.Kind]++
	}
	return m
}

func TestDiff(t *testing.T) {
	a := story(24, 24, 24, 24)
	b := ok(a.Apply([]Edit{
		{Op: "trim", ID: "c1", Out: ptr(f(12))},
		{Op: "move", ID: "c4", After: ""},
		{Op: "delete", ID: "c2"},
		{Op: "set", ID: "c3", Key: "color", Value: json.RawMessage(`"warm"`)},
		{Op: "insert", After: "c3", Item: &Item{ID: "n", Kind: KClip, Media: "m", In: f(0), Out: f(6), Rate: I(24)}},
	}))
	k := kinds(Diff(a, b))
	want := map[string]int{"trim_out": 1, "move": 1, "delete": 1, "set": 1, "insert": 1}
	for kk, v := range want {
		if k[kk] != v {
			t.Fatalf("diff kinds %v, want %v", k, want)
		}
	}
	if len(Diff(a, a)) != 0 {
		t.Fatal("self diff not empty")
	}
	s := Summarize(Diff(a, b))
	if s == "" || s == "no changes" {
		t.Fatal(s)
	}
	for _, c := range Diff(a, b) {
		if c.Describe() == "" {
			t.Fatal("empty description")
		}
	}
}

func clean(t *testing.T, r *MergeResult) *Timeline {
	t.Helper()
	if len(r.Conflicts) > 0 {
		t.Fatalf("unexpected conflicts: %+v", r.Conflicts)
	}
	if err := r.T.Err(); err != nil {
		t.Fatal(err)
	}
	return r.T
}

func TestMergeRippleKeepsAnchorsInSync(t *testing.T) {
	base := story(48, 48, 48)
	base.Lanes[-1] = Lane{Name: "A1", Kind: "Audio"}
	// theirs: remove silence by trimming c1 (everything ripples -24 frames)
	theirs := ok(base.Apply([]Edit{{Op: "trim", ID: "c1", Out: ptr(f(24))}}))
	// ours: add a sound effect on a word inside c3
	ours := ok(base.Apply([]Edit{{Op: "insert", Item: &Item{ID: "sfx", Kind: KClip, Media: "m", In: f(0), Out: f(6), Rate: I(24),
		Anchor: &Anchor{Parent: "c3", Offset: base.Items["c3"].In.Add(f(10)), Lane: -1, How: "explicit"}}}}))
	m := clean(t, Merge(base, ours, theirs))
	sp := m.Derive()
	if !sp["sfx"].Start.Eq(sp["c3"].Start.Add(f(10))) {
		t.Fatalf("sfx lost sync: %v vs %v", sp["sfx"], sp["c3"])
	}
	if !sp["c3"].Start.Eq(f(72)) {
		t.Fatalf("ripple not applied: %v", sp["c3"])
	}
}

func TestMergeFloatingDriftWarns(t *testing.T) {
	base := story(48, 48, 48)
	// ours: a floating music hit lined up with frame 10 of c3 (timeline 106)
	ours := ok(base.Apply([]Edit{{Op: "insert", Item: &Item{ID: "hit", Kind: KClip, Media: "m", In: f(0), Out: f(4), Rate: I(24),
		Anchor: &Anchor{Offset: f(106), Lane: -2, How: "floating"}}}}))
	theirs := ok(base.Apply([]Edit{{Op: "trim", ID: "c1", Out: ptr(f(24))}}))
	r := Merge(base, ours, theirs)
	clean(t, r)
	if len(r.Warnings) != 1 || r.Warnings[0].Item != "hit" || !r.Warnings[0].Drift.Eq(f(24)) {
		t.Fatalf("want a 24-frame drift warning, got %+v", r.Warnings)
	}
	// The same timelines merged the other way: theirs places the hit.
	r2 := Merge(base, theirs, ours)
	if len(r2.Warnings) != 1 || r2.Warnings[0].Side != "theirs" {
		t.Fatalf("reverse: %+v", r2.Warnings)
	}
	// Deleting the content under the hit is reported as lost.
	gone := ok(base.Apply([]Edit{{Op: "delete", ID: "c3"}}))
	r3 := Merge(base, ours, gone)
	if len(r3.Warnings) != 1 || !r3.Warnings[0].Lost {
		t.Fatalf("lost: %+v", r3.Warnings)
	}
}

func TestMergeTrimEdges(t *testing.T) {
	base := story(48, 48)
	head := ok(base.Apply([]Edit{{Op: "trim", ID: "c1", In: ptr(f(4))}}))
	tail := ok(base.Apply([]Edit{{Op: "trim", ID: "c1", Out: ptr(f(40))}}))
	m := clean(t, Merge(base, head, tail))
	if c := m.Items["c1"]; !c.In.Eq(f(4)) || !c.Out.Eq(f(40)) {
		t.Fatal("head and tail trims should both apply")
	}
	other := ok(base.Apply([]Edit{{Op: "trim", ID: "c1", Out: ptr(f(44))}}))
	r := Merge(base, tail, other)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Kind != "same_cell" || r.Conflicts[0].Field != "out" {
		t.Fatalf("same edge should conflict: %+v", r.Conflicts)
	}
	if !r.T.Items["c1"].Out.Eq(f(40)) {
		t.Fatal("provisional value should be ours")
	}
	res := r.T.Clone()
	if err := res.Resolve(r.Conflicts[0], "theirs"); err != nil || !res.Items["c1"].Out.Eq(f(44)) {
		t.Fatal("resolve theirs")
	}
}

func TestMergeDeleteVsModify(t *testing.T) {
	base := story(24, 24, 24)
	del := ok(base.Apply([]Edit{{Op: "delete", ID: "c2"}}))
	mod := ok(base.Apply([]Edit{{Op: "rename", ID: "c2", Name: "keeper"}}))
	r := Merge(base, del, mod)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Kind != "delete_vs_modify" {
		t.Fatalf("%+v", r.Conflicts)
	}
	if r.T.Items["c2"] != nil {
		t.Fatal("provisional should be ours (deleted)")
	}
	res := r.T.Clone()
	if err := res.Resolve(r.Conflicts[0], "theirs"); err != nil {
		t.Fatal(err)
	}
	if res.Items["c2"] == nil || res.Items["c2"].Name != "keeper" || indexOf(res.Storyline, "c2") != 1 {
		t.Fatalf("restore: %v", res.Storyline)
	}
	if err := res.Err(); err != nil {
		t.Fatal(err)
	}
	for _, result := range []*MergeResult{r, Merge(base, mod, del)} {
		restored := result.T.Clone()
		if err := restored.Resolve(result.Conflicts[0], "base"); err != nil {
			t.Fatal(err)
		}
		if !Equal(restored, base) {
			t.Fatal("the original choice must restore the original clip and its position")
		}
	}
	// delete on one side, untouched on the other: clean delete
	m := clean(t, Merge(base, del, base))
	if m.Items["c2"] != nil {
		t.Fatal("delete lost")
	}
}

func TestResolveDeleteKeepsNewAnchoredEdit(t *testing.T) {
	base := story(24, 24, 24)
	sfx := &Item{ID: "sfx", Kind: KClip, Media: base.Items["c2"].Media, In: f(0), Out: f(3), Rate: I(24),
		Anchor: &Anchor{Parent: "c2", Offset: base.Items["c2"].In.Add(f(3)), Lane: -1}}
	ours := ok(base.Apply([]Edit{{Op: "rename", ID: "c2", Name: "new name"}, {Op: "insert", Item: sfx}}))
	theirs := ok(base.Apply([]Edit{{Op: "delete", ID: "c2"}}))
	r := Merge(base, ours, theirs)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Kind != "delete_vs_modify" {
		t.Fatalf("want a conflict on the shot: %+v", r.Conflicts)
	}
	before := r.T.Derive()["sfx"].Start
	if err := r.T.Resolve(r.Conflicts[0], "theirs"); err != nil {
		t.Fatal(err)
	}
	if r.T.Items["c2"] != nil {
		t.Fatal("the shot should be deleted")
	}
	if it := r.T.Items["sfx"]; it == nil || it.Anchor.Parent != "" || !r.T.Derive()["sfx"].Start.Eq(before) {
		t.Fatal("the independently added sound effect should stay at its prior time")
	}
}

func TestMergeDeleteVersusMove(t *testing.T) {
	base := story(24, 24, 24, 24)
	deleted := ok(base.Apply([]Edit{{Op: "delete", ID: "c4"}}))
	moved := ok(base.Apply([]Edit{{Op: "move", ID: "c4", After: ""}}))
	for _, sides := range []struct {
		left, right *Timeline
		moveChoice  string
	}{{deleted, moved, "theirs"}, {moved, deleted, "ours"}} {
		result := Merge(base, sides.left, sides.right)
		if len(result.Conflicts) != 1 || result.Conflicts[0].Item != "c4" {
			t.Fatalf("expected a delete/move decision: %+v", result.Conflicts)
		}
		original := result.T.Clone()
		if err := original.Resolve(result.Conflicts[0], "base"); err != nil || !Equal(original, base) {
			t.Fatalf("original clip position was not restored: %v (%v)", original.Storyline, err)
		}
		if err := result.T.Resolve(result.Conflicts[0], sides.moveChoice); err != nil || !Equal(result.T, moved) {
			t.Fatalf("the moved clip was not kept in its new position: %v (%v)", result.T.Storyline, err)
		}
	}
}

func TestMergeMoves(t *testing.T) {
	base := story(24, 24, 24, 24)
	a := ok(base.Apply([]Edit{{Op: "move", ID: "c4", After: ""}}))
	b := ok(base.Apply([]Edit{{Op: "move", ID: "c1", After: "c4"}}))
	// ours moved c4 to the start; theirs moved c1 to sit right after c4.
	// Moves are relative to the neighbour, so c1 follows c4 wherever c4 went.
	m := clean(t, Merge(base, a, b))
	if got := m.Storyline; got[0] != "c4" || got[1] != "c1" {
		t.Fatalf("both moves should apply: %v", got)
	}
	c := ok(base.Apply([]Edit{{Op: "move", ID: "c4", After: "c1"}}))
	r := Merge(base, a, c)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Kind != "divergent_move" {
		t.Fatalf("divergent: %+v", r.Conflicts)
	}
	res := r.T.Clone()
	if err := res.Resolve(r.Conflicts[0], "theirs"); err != nil || indexOf(res.Storyline, "c4") != 1 {
		t.Fatalf("resolve move: %v %v", err, res.Storyline)
	}
}

func TestMergeConcurrentInsertsDoNotInterleave(t *testing.T) {
	base := story(24, 24)
	ins := func(after ItemID, ids ...ItemID) []Edit {
		var es []Edit
		for _, id := range ids {
			es = append(es, Edit{Op: "insert", After: after, Item: &Item{ID: id, Kind: KClip, Media: "m", In: f(0), Out: f(5), Rate: I(24)}})
			after = id
		}
		return es
	}
	o := ok(base.Apply(ins("c1", "o1", "o2", "o3")))
	th := ok(base.Apply(ins("c1", "t1", "t2")))
	m := clean(t, Merge(base, o, th))
	want := []ItemID{"c1", "o1", "o2", "o3", "t1", "t2", "c2"}
	for i, id := range want {
		if m.Storyline[i] != id {
			t.Fatalf("got %v want %v", m.Storyline, want)
		}
	}
}

func TestMergeOrphanAndOutOfRange(t *testing.T) {
	base := story(48, 48)
	withChild := ok(base.Apply([]Edit{{Op: "insert", Item: &Item{ID: "s", Kind: KClip, Media: "m", In: f(0), Out: f(5), Rate: I(24),
		Anchor: &Anchor{Parent: "c2", Offset: base.Items["c2"].In.Add(f(40)), Lane: -1, How: "explicit"}}}}))
	delParent := ok(base.Apply([]Edit{{Op: "delete", ID: "c2"}}))
	r := Merge(base, withChild, delParent)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Kind != "orphan" {
		t.Fatalf("orphan: %+v", r.Conflicts)
	}
	if err := r.T.Err(); err != nil {
		t.Fatal("orphan merge result must still be valid:", err)
	}
	if a := r.T.Items["s"].Anchor; a.Parent != "" || !a.Offset.Eq(f(88)) {
		t.Fatalf("orphan should float where it was: %+v", a)
	}
	trimmed := ok(base.Apply([]Edit{{Op: "trim", ID: "c2", Out: ptr(base.Items["c2"].In.Add(f(20)))}}))
	r2 := Merge(base, withChild, trimmed)
	if len(r2.Conflicts) != 1 || r2.Conflicts[0].Kind != "anchor_out_of_range" {
		t.Fatalf("out of range: %+v", r2.Conflicts)
	}
}

func TestMergeMetaAndProps(t *testing.T) {
	base := story(24)
	o := ok(base.Apply([]Edit{{Op: "set", ID: "c1", Key: "color", Value: json.RawMessage(`"warm"`)}}))
	th := ok(base.Apply([]Edit{{Op: "set", ID: "c1", Key: "volume", Value: json.RawMessage(`-3`)}}))
	m := clean(t, Merge(base, o, th))
	if len(m.Items["c1"].Props) != 2 {
		t.Fatalf("both props should merge: %v", m.Items["c1"].Props)
	}
	o.Name, th.Name = "A", "B"
	r := Merge(base, o, th)
	if len(r.Conflicts) != 1 || r.Conflicts[0].Kind != "meta" {
		t.Fatalf("%+v", r.Conflicts)
	}
}

// Changes read in editing words, not in the export format's field names.
func TestDescribeUsesEditingWords(t *testing.T) {
	for field, want := range map[string]string{
		"props.otio.effects": "changed the effects on Shot 3",
		"props.otio.custom":  "changed custom on Shot 3",
		"props.vendor.thing": "changed vendor.thing on Shot 3",
	} {
		if got := (Change{Kind: "set", Field: field, Name: "Shot 3"}).Describe(); got != want {
			t.Errorf("%s: got %q, want %q", field, got, want)
		}
	}
}
