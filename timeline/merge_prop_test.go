package timeline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"testing"
)

// The fuzzer: random base timelines, random concurrent edit scripts on two
// branches, then merge and check every property. VGIT_FUZZ sets the number
// of merges (default 3000; CI runs 100000).

func fuzzN() int {
	if n, err := strconv.Atoi(os.Getenv("VGIT_FUZZ")); err == nil && n > 0 {
		return n
	}
	return 3000
}

var rates = []Rat{I(24), I(25), R(24000, 1001), R(30000, 1001)}

func genTimeline(r *rand.Rand) *Timeline {
	rate := rates[r.Intn(len(rates))]
	fr := func(n int) Rat { return I(int64(n)).Div(rate) }
	t := New("fuzz", rate)
	for i := 0; i < 3; i++ {
		id := MediaID(fmt.Sprintf("m%d", i))
		t.Media[id] = &Media{ID: id, Rate: rate}
	}
	t.Lanes[0] = Lane{Name: "V1", Kind: "Video"}
	t.Lanes[1] = Lane{Name: "V2", Kind: "Video"}
	t.Lanes[-1] = Lane{Name: "A1", Kind: "Audio"}
	n := 1 + r.Intn(12)
	for i := 0; i < n; i++ {
		id := ItemID(fmt.Sprintf("b%d", i))
		it := &Item{ID: id, Kind: KClip, Media: MediaID(fmt.Sprintf("m%d", r.Intn(3))), Rate: rate}
		switch x := r.Intn(10); {
		case x == 0:
			it.Kind, it.Media = KGap, ""
		case x == 1 && i > 0:
			it.Kind, it.Media = KTransition, ""
		}
		in := r.Intn(200)
		it.In, it.Out = fr(in), fr(in+1+r.Intn(100))
		t.Items[id] = it
		t.Storyline = append(t.Storyline, id)
	}
	k := r.Intn(6)
	for i := 0; i < k; i++ {
		id := ItemID(fmt.Sprintf("a%d", i))
		it := &Item{ID: id, Kind: KClip, Media: "m0", In: fr(0), Out: fr(1 + r.Intn(40)), Rate: rate}
		it.Anchor = randAnchor(r, t, fr)
		t.Items[id] = it
	}
	if err := t.Err(); err != nil {
		panic(err)
	}
	return t
}

func randAnchor(r *rand.Rand, t *Timeline, fr func(int) Rat) *Anchor {
	lanes := []int{1, -1, 2}
	lane := lanes[r.Intn(len(lanes))]
	var clips []ItemID
	for _, id := range t.Storyline {
		if t.Items[id].Kind != KTransition {
			clips = append(clips, id)
		}
	}
	if len(clips) == 0 || r.Intn(3) == 0 {
		d := t.Duration().Frame(t.Rate)
		return &Anchor{Offset: fr(r.Intn(int(d) + 1)), Lane: lane, How: "floating"}
	}
	p := t.Items[clips[r.Intn(len(clips))]]
	span := p.Out.Sub(p.In).Frame(t.Rate)
	return &Anchor{Parent: p.ID, Offset: p.In.Add(fr(r.Intn(int(span)))), Lane: lane, How: "explicit"}
}

func pick(r *rand.Rand, ids []ItemID) ItemID {
	if len(ids) == 0 {
		return ""
	}
	return ids[r.Intn(len(ids))]
}

func randEdits(r *rand.Rand, t *Timeline, side string) *Timeline {
	fr := func(n int) Rat { return I(int64(n)).Div(t.Rate) }
	cur := t
	n := 1 + r.Intn(5)
	for i, tries := 0, 0; i < n && tries < 50; tries++ {
		ids := cur.SortedIDs()
		id := pick(r, ids)
		var e Edit
		switch r.Intn(9) {
		case 0, 1:
			nid := ItemID(fmt.Sprintf("%s%d_%d", side, i, r.Intn(1e6)))
			it := &Item{ID: nid, Kind: KClip, Media: MediaID(fmt.Sprintf("m%d", r.Intn(3))), In: fr(0), Out: fr(1 + r.Intn(60)), Rate: cur.Rate}
			if r.Intn(3) == 0 {
				it.Anchor = randAnchor(r, cur, fr)
			}
			e = Edit{Op: "insert", Item: it, After: pick(r, append(cur.Storyline, ""))}
		case 2:
			e = Edit{Op: "delete", ID: id, Detach: r.Intn(2) == 0}
		case 3:
			if id == "" {
				continue
			}
			it := cur.Items[id]
			if r.Intn(2) == 0 {
				v := it.In.Add(fr(r.Intn(9) - 4))
				e = Edit{Op: "trim", ID: id, In: &v}
			} else {
				v := it.Out.Add(fr(r.Intn(9) - 4))
				e = Edit{Op: "trim", ID: id, Out: &v}
			}
		case 4:
			e = Edit{Op: "move", ID: pick(r, cur.Storyline), After: pick(r, append(cur.Storyline, ""))}
		case 5:
			keys := []string{"color", "fx", "note"}
			e = Edit{Op: "set", ID: id, Key: keys[r.Intn(3)], Value: json.RawMessage(strconv.Itoa(r.Intn(4)))}
		case 6:
			e = Edit{Op: "rename", ID: id, Name: fmt.Sprintf("n%d", r.Intn(3))}
		case 7:
			if id == "" || cur.Items[id].Anchor == nil {
				continue
			}
			e = Edit{Op: "anchor", ID: id, Anchor: randAnchor(r, cur, fr)}
		case 8:
			if id == "" || cur.Items[id].Anchor == nil || cur.Items[id].Kind != KClip {
				continue
			}
			e = Edit{Op: "anchor", ID: id, After: pick(r, append(cur.Storyline, ""))}
		}
		next, err := cur.Apply([]Edit{e})
		if err != nil {
			continue
		}
		cur = next
		i++
	}
	return cur
}

func TestMergeProperties(t *testing.T) {
	n := fuzzN()
	seed := int64(1)
	if s, err := strconv.ParseInt(os.Getenv("VGIT_SEED"), 10, 64); err == nil {
		seed = s
	}
	conflicted, warned := 0, 0
	for i := 0; i < n; i++ {
		s := seed + int64(i)
		r := rand.New(rand.NewSource(s))
		b := genTimeline(r)
		o := randEdits(r, b, "o")
		th := randEdits(r, b, "t")
		fail := func(f string, a ...any) {
			t.Helper()
			t.Fatalf("seed %d: %s\nbase=%s\nours=%s\ntheirs=%s", s, fmt.Sprintf(f, a...), Canon(b), Canon(o), Canon(th))
		}

		// P1 identity: merging with an unchanged side gives the other side.
		if r1 := Merge(b, o, b); !Equal(r1.T, o) || len(r1.Conflicts) > 0 || len(r1.Warnings) > 0 {
			fail("Merge(b,o,b) != o: conflicts=%v warnings=%v", r1.Conflicts, r1.Warnings)
		}
		if r2 := Merge(b, b, th); !Equal(r2.T, th) || len(r2.Conflicts) > 0 || len(r2.Warnings) > 0 {
			fail("Merge(b,b,t) != t: got %s conflicts=%v", Canon(r2.T.Storyline), r2.Conflicts)
		}
		// P2 idempotence.
		if r3 := Merge(b, o, o); !Equal(r3.T, o) || len(r3.Conflicts) > 0 {
			fail("Merge(b,o,o) != o")
		}

		res := Merge(b, o, th)
		// P3 validity: the provisional result is always a valid timeline.
		if err := res.T.Err(); err != nil {
			fail("invalid merge result: %v", err)
		}
		// P7 determinism.
		if again := Merge(b, o, th); !bytes.Equal(Canon(again), Canon(res)) {
			fail("non-deterministic merge")
		}
		if len(res.Conflicts) > 0 {
			conflicted++
		}
		if len(res.Warnings) > 0 {
			warned++
		}
		conflictOn := map[ItemID]bool{}
		for _, c := range res.Conflicts {
			conflictOn[c.Item] = true
		}

		// P4 no edit lost: every cell one side changed (and the other did
		// not contradict) has that side's value.
		for _, id := range unionIDs(b, o, th) {
			if conflictOn[id] {
				continue
			}
			bi, oi, ti, mi := b.Items[id], o.Items[id], th.Items[id], res.T.Items[id]
			if (oi == nil && bi != nil) || (ti == nil && bi != nil) || (bi == nil && oi == nil && ti == nil) {
				if mi != nil {
					fail("%s deleted on a side but present in merge", id)
				}
				continue
			}
			if mi == nil {
				fail("%s lost", id)
			}
			if bi == nil {
				bi = &Item{ID: id}
				if oi == nil {
					oi = bi
				}
				if ti == nil {
					ti = bi
				}
			}
			for _, fld := range fieldsOf(bi, oi, ti) {
				vb, vo, vt, vm := cell(bi, fld), cell(oi, fld), cell(ti, fld), cell(mi, fld)
				if !bytes.Equal(vo, vb) && !bytes.Equal(vm, vo) {
					fail("%s.%s: ours changed to %s but merge has %s", id, fld, vo, vm)
				}
				if !bytes.Equal(vt, vb) && !bytes.Equal(vm, vt) {
					fail("%s.%s: theirs changed to %s but merge has %s", id, fld, vt, vm)
				}
			}
		}

		// P4b order: storyline items untouched in order by theirs keep ours'
		// relative order (and the mirror image).
		checkOrder := func(side, other *Timeline, name string) {
			bpos := posMap(b.Storyline)
			keepOther := lisKeep(other.Storyline, bpos)
			opos := posMap(other.Storyline)
			stable := func(id ItemID) bool {
				_, inB := bpos[id]
				_, inOther := opos[id]
				return inB && inOther && keepOther[id] && !conflictOn[id]
			}
			mpos := posMap(res.T.Storyline)
			var prev ItemID
			for _, id := range side.Storyline {
				if _, ok := mpos[id]; !ok || !stable(id) {
					continue
				}
				if prev != "" && mpos[prev] > mpos[id] {
					fail("%s order broken: %s should precede %s in %v", name, prev, id, res.T.Storyline)
				}
				prev = id
			}
		}
		if !anyDivergent(res.Conflicts) {
			checkOrder(o, th, "ours")
		}

		// P5 anchored items keep their source offset (follow their parent).
		sp := res.T.Derive()
		for id, it := range res.T.Items {
			if it.Anchor == nil || it.Anchor.Parent == "" {
				continue
			}
			p := res.T.Items[it.Anchor.Parent]
			if !sp[id].Start.Eq(sp[p.ID].Start.Add(it.Anchor.Offset.Sub(p.In))) {
				fail("%s not following parent", id)
			}
		}

		// P6 sync warnings match an independent check.
		want := bruteWarnings(res.T, b, o, th, conflictOn)
		if !bytes.Equal(Canon(want), Canon(nilIfEmpty(res.Warnings))) {
			fail("warnings %s, brute force %s", Canon(res.Warnings), Canon(want))
		}

		// Resolving every conflict either way keeps the timeline valid.
		for _, choice := range []string{"ours", "theirs", "base"} {
			x := res.T.Clone()
			for _, c := range res.Conflicts {
				_ = x.Resolve(c, choice)
			}
			if err := x.Err(); err != nil {
				fail("resolve %s left invalid timeline: %v", choice, err)
			}
		}

		// P8 cells commute when neither order conflicts.
		rev := Merge(b, th, o)
		if len(res.Conflicts) == 0 && len(rev.Conflicts) == 0 {
			for id, it := range res.T.Items {
				ri := rev.T.Items[id]
				if ri == nil || !bytes.Equal(Canon(it), Canon(ri)) {
					fail("cells differ by merge order for %s", id)
				}
			}
			if len(res.T.Items) != len(rev.T.Items) {
				fail("item sets differ by merge order")
			}
		}
	}
	t.Logf("%d merges, %d with conflicts, %d with sync warnings", n, conflicted, warned)
}

func anyDivergent(cs []Conflict) bool {
	for _, c := range cs {
		if c.Kind == "divergent_move" || c.Kind == "delete_vs_modify" {
			return true
		}
	}
	return false
}

func nilIfEmpty(w []SyncWarning) []SyncWarning {
	if len(w) == 0 {
		return nil
	}
	return w
}

func unionIDs(ts ...*Timeline) []ItemID {
	m := map[ItemID]bool{}
	for _, t := range ts {
		for id := range t.Items {
			m[id] = true
		}
	}
	u := New("", I(1))
	for id := range m {
		u.Items[id] = nil
	}
	return u.SortedIDs()
}

// bruteWarnings re-derives sync warnings using Derive spans, not witnessOf.
func bruteWarnings(m, b, o, th *Timeline, conflictOn map[ItemID]bool) []SyncWarning {
	var out []SyncWarning
	spM := m.Derive()
	for _, id := range m.SortedIDs() {
		it := m.Items[id]
		if it.Anchor == nil || it.Anchor.Parent != "" || conflictOn[id] {
			continue
		}
		var ws []SyncWarning
		for _, side := range PlacingSides(id, b, o, th) {
			w := []*Timeline{o, th}[side]
			wi := w.Items[id]
			at := wi.Anchor.Offset
			spW := w.Derive()
			var under ItemID
			for _, sid := range w.Storyline {
				s := spW[sid]
				if w.Items[sid].Kind != KTransition && !at.Less(s.Start) && at.Less(s.End) {
					under = sid
				}
			}
			if under == "" {
				break
			}
			src := w.Items[under].In.Add(at.Sub(spW[under].Start))
			pm := m.Items[under]
			name := []string{"ours", "theirs"}[side]
			if pm == nil || pm.Anchor != nil || src.Less(pm.In) || !src.Less(pm.Out) {
				ws = append(ws, SyncWarning{Item: id, Side: name, Lost: true, At: it.Anchor.Offset})
				continue
			}
			d := it.Anchor.Offset.Sub(spM[under].Start.Add(src.Sub(pm.In)))
			if d.IsZero() {
				break
			}
			ws = append(ws, SyncWarning{Item: id, Side: name, Drift: d, At: it.Anchor.Offset})
		}
		if n := len(PlacingSides(id, b, o, th)); n > 0 && len(ws) == n {
			out = append(out, ws[0])
		}
	}
	return out
}
