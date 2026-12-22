package timeline

import (
	"fmt"
	"sort"
	"strings"
)

type Span struct{ Start, End Rat }

// Derive computes every item's placement. Storyline positions come from
// cumulative durations. Anchored items follow their parent. Items whose
// parent is missing are omitted (Check reports them).
func (t *Timeline) Derive() map[ItemID]Span {
	sp := make(map[ItemID]Span, len(t.Items))
	cur := Rat{}
	for _, id := range t.Storyline {
		it := t.Items[id]
		if it == nil {
			continue
		}
		end := cur.Add(it.Dur())
		sp[id] = Span{cur, end}
		cur = end
	}
	for id, it := range t.Items {
		a := it.Anchor
		if a == nil {
			continue
		}
		var start Rat
		if a.Parent == "" {
			start = a.Offset
		} else {
			p, ok := sp[a.Parent]
			par := t.Items[a.Parent]
			if !ok || par == nil || par.Anchor != nil {
				continue
			}
			start = p.Start.Add(a.Offset.Sub(par.In))
		}
		sp[id] = Span{start, start.Add(it.Dur())}
	}
	return sp
}

// Duration is the end of the storyline.
func (t *Timeline) Duration() Rat {
	cur := Rat{}
	for _, id := range t.Storyline {
		if it := t.Items[id]; it != nil {
			cur = cur.Add(it.Dur())
		}
	}
	return cur
}

// Children returns the items anchored to parent, in a stable order.
func (t *Timeline) Children(parent ItemID) []ItemID {
	var out []ItemID
	for id, it := range t.Items {
		if it.Anchor != nil && it.Anchor.Parent == parent && parent != "" {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// AnchorInRange reports whether an anchored item still points inside its
// parent's source range.
func (t *Timeline) AnchorInRange(id ItemID) bool {
	it := t.Items[id]
	if it == nil || it.Anchor == nil || it.Anchor.Parent == "" {
		return true
	}
	p := t.Items[it.Anchor.Parent]
	if p == nil {
		return false
	}
	o := it.Anchor.Offset
	return o.Cmp(p.In) >= 0 && o.Cmp(p.Out) < 0
}

type Problem struct {
	Item ItemID
	Msg  string
}

func (p Problem) Error() string { return fmt.Sprintf("%s: %s", p.Item, p.Msg) }

// Check validates structural invariants. Out-of-range anchors are allowed
// here (a merge can produce them and reports them as conflicts).
func (t *Timeline) Check() []Problem {
	var ps []Problem
	bad := func(id ItemID, f string, a ...any) { ps = append(ps, Problem{id, fmt.Sprintf(f, a...)}) }
	if t.Rate.N <= 0 || t.Rate.norm().D <= 0 {
		bad("", "timeline rate must be positive")
	}
	seen := map[ItemID]bool{}
	for _, id := range t.Storyline {
		it := t.Items[id]
		switch {
		case seen[id]:
			bad(id, "duplicate in storyline")
		case it == nil:
			bad(id, "storyline references missing item")
		case it.Anchor != nil:
			bad(id, "anchored item in storyline")
		}
		seen[id] = true
	}
	for _, id := range t.SortedIDs() {
		it := t.Items[id]
		if it.ID != id {
			bad(id, "item key does not match item id %q", it.ID)
		}
		if it.Anchor == nil && !seen[id] {
			bad(id, "storyline item missing from storyline")
		}
		if v, err := XMLOpacity(it); err != nil {
			bad(id, "%s", err)
		} else if v != nil {
			lane := 0
			if it.Anchor != nil {
				lane = it.Anchor.Lane
			}
			if it.Kind != KClip || strings.EqualFold(t.Lanes[lane].Kind, "audio") || t.Lanes[lane].Kind == "" && lane < 0 {
				bad(id, "static XML Opacity requires a video clip")
			}
		}
		switch it.Kind {
		case KClip:
			if it.Media == "" {
				bad(id, "clip without media")
			} else if t.Media[it.Media] == nil {
				bad(id, "unknown media %s", it.Media)
			}
			if it.Out.Cmp(it.In) <= 0 {
				bad(id, "clip out must be after in")
			}
		case KGap:
			if it.Out.Cmp(it.In) <= 0 {
				bad(id, "gap must have positive duration")
			}
		case KTransition:
		default:
			bad(id, "unknown kind %q", it.Kind)
		}
		if a := it.Anchor; a != nil && a.Parent != "" {
			p := t.Items[a.Parent]
			switch {
			case p == nil:
				bad(id, "anchor parent %s missing", a.Parent)
			case p.Anchor != nil:
				bad(id, "anchor parent %s is not a storyline item", a.Parent)
			}
		}
	}
	return ps
}

func (t *Timeline) Err() error {
	ps := t.Check()
	if len(ps) == 0 {
		return nil
	}
	var s []string
	for i, p := range ps {
		if i == 5 {
			s = append(s, fmt.Sprintf("and %d more", len(ps)-5))
			break
		}
		s = append(s, p.Error())
	}
	return fmt.Errorf("invalid timeline: %s", strings.Join(s, "; "))
}
