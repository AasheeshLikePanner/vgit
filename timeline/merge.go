package timeline

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

// Conflict is stored as data inside the merge commit. The merged timeline
// always holds a valid provisional value (ours), so a merge never blocks.
type Conflict struct {
	ID     string          `json:"id"`
	Kind   string          `json:"kind"` // same_cell delete_vs_modify divergent_move orphan anchor_out_of_range meta
	Item   ItemID          `json:"item,omitempty"`
	Field  string          `json:"field,omitempty"`
	Base   json.RawMessage `json:"base,omitempty"`
	Ours   json.RawMessage `json:"ours,omitempty"`
	Theirs json.RawMessage `json:"theirs,omitempty"`
}

// SyncWarning: a floating item that was lined up with some content in the
// branch that placed it, but the merge moved that content.
type SyncWarning struct {
	Item  ItemID `json:"item"`
	Side  string `json:"side"` // the branch whose intent drifted
	Drift Rat    `json:"drift"`
	Lost  bool   `json:"lost,omitempty"` // the content it was lined up with is gone
	At    Rat    `json:"at"`
}

type MergeResult struct {
	T         *Timeline
	Conflicts []Conflict
	Warnings  []SyncWarning
}

func conflictID(kind string, item ItemID, field string) string {
	h := sha256.Sum256([]byte(kind + "|" + string(item) + "|" + field))
	return hex.EncodeToString(h[:5])
}

func merge3(b, o, t []byte) (val []byte, conflict bool) {
	switch {
	case bytes.Equal(o, t):
		return o, false
	case bytes.Equal(b, o):
		return t, false
	case bytes.Equal(b, t):
		return o, false
	}
	return o, true
}

type merger struct {
	res []Conflict
}

func (m *merger) add(kind string, item ItemID, field string, b, o, t []byte) {
	m.res = append(m.res, Conflict{ID: conflictID(kind, item, field), Kind: kind, Item: item, Field: field,
		Base: b, Ours: o, Theirs: t})
}

func mergeItem(m *merger, b, o, t *Item) *Item {
	res := o.Clone()
	for _, f := range fieldsOf(b, o, t) {
		vb, vo, vt := cell(b, f), cell(o, f), cell(t, f)
		v, c := merge3(vb, vo, vt)
		if c {
			m.add("same_cell", o.ID, f, vb, vo, vt)
			continue
		}
		if !bytes.Equal(v, vo) {
			if err := setCell(res, f, v); err != nil {
				panic(err)
			}
		}
	}
	// Each side's edit can be fine alone and broken together (ours trims the
	// head, theirs the tail, nothing left). Keep ours whole and ask.
	if res.Kind != KTransition && !res.In.Less(res.Out) {
		m.add("invalid_combination", o.ID, "*", Canon(b), Canon(o), Canon(t))
		return o.Clone()
	}
	return res
}

func jsonOr(null bool, v any) []byte {
	if null {
		return []byte("null")
	}
	return Canon(v)
}

// itemWithPos is the payload of a delete_vs_modify conflict.
type itemWithPos struct {
	Item  *Item  `json:"item"`
	After ItemID `json:"after"`
}

func predInStoryline(t *Timeline, id ItemID) ItemID {
	i := indexOf(t.Storyline, id)
	if i <= 0 {
		return ""
	}
	return t.Storyline[i-1]
}

// Merge three-way merges two timelines that diverged from base. ours is the
// target branch: where both sides insert at the same point, ours goes first.
func Merge(base, ours, theirs *Timeline) *MergeResult {
	m := &merger{}
	out := New(ours.Name, ours.Rate)
	out.Extra = cloneProps(ours.Extra)

	mergeMeta(m, base, ours, theirs, out)

	ids := map[ItemID]bool{}
	for _, t := range []*Timeline{base, ours, theirs} {
		for id := range t.Items {
			ids[id] = true
		}
	}
	sorted := make([]ItemID, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	var movesO, movesT map[ItemID]bool
	for _, id := range sorted {
		bi, oi, ti := base.Items[id], ours.Items[id], theirs.Items[id]
		switch {
		case oi == nil && ti == nil:
		case bi == nil && (oi == nil || ti == nil):
			if oi != nil {
				out.Items[id] = oi.Clone()
			} else {
				out.Items[id] = ti.Clone()
			}
		case bi == nil:
			out.Items[id] = mergeItem(m, &Item{ID: id}, oi, ti)
		case oi == nil:
			if movesT == nil {
				movesT = StorylineMoves(base.Storyline, theirs.Storyline)
			}
			field := ""
			if movesT[id] {
				field = "position"
			}
			if field != "" || !bytes.Equal(Canon(bi), Canon(ti)) {
				m.add("delete_vs_modify", id, field, Canon(itemWithPos{bi, predInStoryline(base, id)}), []byte("null"),
					Canon(itemWithPos{ti, predInStoryline(theirs, id)}))
			}
		case ti == nil:
			if movesO == nil {
				movesO = StorylineMoves(base.Storyline, ours.Storyline)
			}
			field := ""
			if movesO[id] {
				field = "position"
			}
			if field != "" || !bytes.Equal(Canon(bi), Canon(oi)) {
				m.add("delete_vs_modify", id, field, Canon(itemWithPos{bi, predInStoryline(base, id)}),
					Canon(itemWithPos{oi, predInStoryline(ours, id)}), []byte("null"))
				out.Items[id] = oi.Clone() // ours kept the modified item
			}
		default:
			out.Items[id] = mergeItem(m, bi, oi, ti)
		}
	}

	final := map[ItemID]bool{}
	for id, it := range out.Items {
		if it.Anchor == nil {
			final[id] = true
		}
	}
	out.Storyline = mergeOrder(m, base, ours.Storyline, theirs.Storyline, final)

	// Anchors whose parent is gone become floating, with a conflict.
	spO, spT := ours.Derive(), theirs.Derive()
	rebaseXMLAudio(m, base, ours, theirs, out, spO, spT)
	for _, id := range out.SortedIDs() {
		it := out.Items[id]
		if it.Anchor == nil || it.Anchor.Parent == "" {
			continue
		}
		if p := out.Items[it.Anchor.Parent]; p != nil && p.Anchor == nil {
			continue
		}
		// The item can exist on both sides while only theirs reattached it
		// to this missing parent. Float it at the frame witnessed by that
		// anchor, not the frame of an unrelated, superseded anchor on ours.
		matches := func(src *Item) bool {
			return src != nil && src.Anchor != nil && src.Anchor.Parent == it.Anchor.Parent &&
				src.Anchor.Lane == it.Anchor.Lane && src.Anchor.How == it.Anchor.How &&
				src.Anchor.Offset.Eq(it.Anchor.Offset)
		}
		start, ok := spO[id]
		if !ok || !matches(ours.Items[id]) && matches(theirs.Items[id]) {
			if other, found := spT[id]; found {
				start, ok = other, true
			}
		}
		if !ok {
			start = Span{Start: it.Anchor.Offset}
		}
		m.add("orphan", id, "anchor", nil, Canon(it.Anchor), []byte("null"))
		it.Anchor = &Anchor{Offset: start.Start, Lane: it.Anchor.Lane, How: "floating"}
	}
	// Anchors the merge pushed outside their parent's source range.
	for _, id := range out.SortedIDs() {
		it := out.Items[id]
		if it.Anchor == nil || it.Anchor.Parent == "" || out.AnchorInRange(id) {
			continue
		}
		badO := ours.Items[id] != nil && !ours.AnchorInRange(id)
		badT := theirs.Items[id] != nil && !theirs.AnchorInRange(id)
		if !badO && !badT {
			m.add("anchor_out_of_range", id, "anchor", nil, Canon(it.Anchor), []byte("null"))
		}
	}

	sort.SliceStable(m.res, func(i, j int) bool {
		a, b := m.res[i], m.res[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Item != b.Item {
			return a.Item < b.Item
		}
		return a.Field < b.Field
	})
	r := &MergeResult{T: out, Conflicts: m.res}
	r.Warnings = syncWarnings(out, base, ours, theirs, r.Conflicts)
	return r
}

func mergeMeta(m *merger, b, o, t, out *Timeline) {
	base, ours, theirs := metaCells(b), metaCells(o), metaCells(t)
	for _, field := range metaFields(base, ours, theirs) {
		value, conflict := merge3(base[field], ours[field], theirs[field])
		if conflict {
			m.add("meta", "", field, base[field], ours[field], theirs[field])
		}
		// Every key and value above comes from metaCells on a saved timeline.
		_ = out.setMeta(field, value)
	}
	for id, md := range o.Media {
		c := *md
		out.Media[id] = &c
	}
	for id, md := range t.Media {
		if _, ok := out.Media[id]; !ok {
			c := *md
			out.Media[id] = &c
		}
	}
}

// mergeOrder three-way merges the storyline order, with moves.
func mergeOrder(m *merger, base *Timeline, O, T []ItemID, final map[ItemID]bool) []ItemID {
	B := base.Storyline
	bpos, opos, tpos := posMap(B), posMap(O), posMap(T)
	keepO, keepT := lisKeep(O, bpos), lisKeep(T, bpos)
	inBase := func(id ItemID) bool { _, ok := bpos[id]; return ok }
	movedO := func(id ItemID) bool { _, ok := opos[id]; return ok && inBase(id) && !keepO[id] }
	movedT := func(id ItemID) bool { _, ok := tpos[id]; return ok && inBase(id) && !keepT[id] }
	pred := func(seq []ItemID, i int) ItemID {
		for j := i - 1; j >= 0; j-- {
			if inBase(seq[j]) && final[seq[j]] {
				return seq[j]
			}
		}
		return ""
	}

	// A stable ID first added on both branches still has editorial placement.
	// Compare it against shared surviving landmarks, not branch-only inserts.
	// A null base distinguishes an absent clip from a clip at the start ("").
	sharedAdd := func(id ItemID) bool {
		_, left := opos[id]
		_, right := tpos[id]
		return left && right && final[id] && base.Items[id] == nil
	}
	type trackPredecessor struct{ landmark, immediate ItemID }
	anchors := map[ItemID]trackPredecessor{}
	for side, order := range [][]ItemID{O, T} {
		var p trackPredecessor
		for _, id := range order {
			if !final[id] {
				continue
			}
			if sharedAdd(id) {
				if side == 0 {
					anchors[id] = p
				} else if before := anchors[id]; before.landmark != p.landmark {
					m.add("divergent_move", id, "", []byte("null"), Canon(before.immediate), Canon(p.immediate))
				}
			}
			if inBase(id) || sharedAdd(id) {
				p.landmark = id
			}
			p.immediate = id
		}
	}
	res := make([]ItemID, 0, len(O))
	for _, id := range O {
		if final[id] {
			res = append(res, id)
		}
	}
	for i, id := range T {
		if !final[id] || !movedT(id) {
			continue
		}
		pt := pred(T, i)
		if movedO(id) {
			if po := pred(O, opos[id]); po != pt {
				m.add("divergent_move", id, "", Canon(pred(B, bpos[id])), Canon(po), Canon(pt))
			}
			continue
		}
		cur := indexOf(res, id)
		if cur < 0 {
			continue
		}
		rest := append(append([]ItemID(nil), res[:cur]...), res[cur+1:]...)
		idx := 0
		if pt != "" {
			if idx = indexOf(rest, pt) + 1; idx == 0 {
				continue
			}
		}
		res = insertAt(rest, idx, id)
	}

	has := make(map[ItemID]bool, len(res))
	for _, id := range res {
		has[id] = true
	}
	newO := map[ItemID]bool{}
	for _, id := range O {
		if !inBase(id) && !sharedAdd(id) {
			newO[id] = true
		}
	}
	placed := map[ItemID]bool{}
	for i := 0; i < len(T); {
		if inBase(T[i]) || !final[T[i]] || has[T[i]] {
			i++
			continue
		}
		var run []ItemID
		j := i
		for ; j < len(T) && !inBase(T[j]) && !has[T[j]]; j++ {
			if final[T[j]] && !has[T[j]] {
				run = append(run, T[j])
			}
		}
		anchor := ItemID("")
		for k := i - 1; k >= 0; k-- {
			if has[T[k]] {
				anchor = T[k]
				break
			}
		}
		idx := 0
		if anchor != "" {
			idx = indexOf(res, anchor) + 1
		}
		for idx < len(res) && (newO[res[idx]] || placed[res[idx]]) {
			idx++
		}
		tail := append([]ItemID(nil), res[idx:]...)
		res = append(append(res[:idx], run...), tail...)
		for _, id := range run {
			has[id] = true
			placed[id] = true
		}
		i = j
	}

	// Safety net: exactly the final members, once each.
	seen := map[ItemID]bool{}
	clean := res[:0]
	for _, id := range res {
		if final[id] && !seen[id] {
			clean = append(clean, id)
			seen[id] = true
		}
	}
	var missing []ItemID
	for id := range final {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
	return append(clean, missing...)
}

// syncWarnings checks floating items. For each one, find what it was lined
// up with in the branch whose placement won, then see where that content is
// in the merged result.
func syncWarnings(m, base, ours, theirs *Timeline, conflicts []Conflict) []SyncWarning {
	conflicted := map[ItemID]bool{}
	for _, c := range conflicts {
		conflicted[c.Item] = true
	}
	spM := m.Derive()
	var ws []SyncWarning
	for _, id := range m.SortedIDs() {
		it := m.Items[id]
		if it.Anchor == nil || it.Anchor.Parent != "" || conflicted[id] {
			continue
		}
		var first SyncWarning
		all := true
		for i, side := range PlacingSides(id, base, ours, theirs) {
			w := []*Timeline{ours, theirs}[side]
			warn, ok := checkWitness(w, m, spM, id)
			if !ok {
				all = false
				break
			}
			if i == 0 {
				warn.Side = []string{"ours", "theirs"}[side]
				first = warn
			}
		}
		if all {
			ws = append(ws, first)
		}
	}
	return ws
}

// PlacingSides are the branches whose placement of a floating item counts:
// the ones that changed it, or both if neither did. A drift is only reported
// when it breaks every one of them (a ripple a branch made on purpose, with
// the item in view, is not a merge accident).
func PlacingSides(id ItemID, base, ours, theirs *Timeline) []int {
	floating := func(it *Item) bool { return it != nil && it.Anchor != nil && it.Anchor.Parent == "" }
	changed := func(it *Item) bool {
		bi := base.Items[id]
		return bi == nil || !bytes.Equal(cell(bi, "anchor"), cell(it, "anchor"))
	}
	var sides []int
	for i, t := range []*Timeline{ours, theirs} {
		if it := t.Items[id]; floating(it) && changed(it) {
			sides = append(sides, i)
		}
	}
	if len(sides) == 0 {
		for i, t := range []*Timeline{ours, theirs} {
			if floating(t.Items[id]) {
				sides = append(sides, i)
			}
		}
	}
	return sides
}

// Witness is the storyline item and source time under a floating item's start.
func witnessOf(t *Timeline, at Rat) (ItemID, Rat, bool) {
	cur := Rat{}
	for _, id := range t.Storyline {
		it := t.Items[id]
		d := it.Dur()
		end := cur.Add(d)
		if it.Kind != KTransition && at.Cmp(cur) >= 0 && at.Cmp(end) < 0 {
			return id, it.In.Add(at.Sub(cur)), true
		}
		cur = end
	}
	return "", Rat{}, false
}

func checkWitness(w, m *Timeline, spM map[ItemID]Span, id ItemID) (SyncWarning, bool) {
	wi := w.Items[id]
	if wi.Anchor == nil || wi.Anchor.Parent != "" {
		return SyncWarning{}, false
	}
	p, src, ok := witnessOf(w, wi.Anchor.Offset)
	if !ok {
		return SyncWarning{}, false
	}
	at := m.Items[id].Anchor.Offset
	pm := m.Items[p]
	if pm == nil || pm.Anchor != nil || src.Cmp(pm.In) < 0 || src.Cmp(pm.Out) >= 0 {
		return SyncWarning{Item: id, Lost: true, At: at}, true
	}
	pos := spM[p].Start.Add(src.Sub(pm.In))
	if d := at.Sub(pos); !d.IsZero() {
		return SyncWarning{Item: id, Drift: d, At: at}, true
	}
	return SyncWarning{}, false
}

// Resolve applies the user's choice for one conflict to the timeline.
// choice is "ours" (the provisional value), "theirs" or "base". For orphan
// and anchor_out_of_range, "theirs" means delete and float respectively.
// Resolve settles one conflict by taking the ours, theirs or base value.
// It is all-or-nothing: on error t is unchanged, on success t is valid.
func (t *Timeline) Resolve(c Conflict, choice string) error {
	x := t.Clone()
	before := t.Derive()
	if err := x.resolve(c, choice); err != nil {
		return err
	}
	x.reconcile(before)
	if err := x.Err(); err != nil {
		return fmt.Errorf("resolving %s on %s with %s: %w", c.Kind, c.Item, choice, err)
	}
	*t = *x
	return nil
}

// reconcile restores the structural rules after a cell was overwritten:
// storyline holds exactly the unanchored items, and every anchor points at
// a storyline item (otherwise the item floats where it was).
func (t *Timeline) reconcile(before map[ItemID]Span) {
	keep := t.Storyline[:0:0]
	in := map[ItemID]bool{}
	for _, id := range t.Storyline {
		if it := t.Items[id]; it != nil && it.Anchor == nil && !in[id] {
			keep = append(keep, id)
			in[id] = true
		}
	}
	t.Storyline = keep
	for _, id := range t.SortedIDs() {
		it := t.Items[id]
		if it.Anchor == nil && !in[id] {
			// ponytail: appended at the end; position heuristics if users hit this
			t.Storyline = append(t.Storyline, id)
			in[id] = true
		}
	}
	for _, id := range t.SortedIDs() {
		it := t.Items[id]
		if it.Anchor == nil || it.Anchor.Parent == "" {
			continue
		}
		if p := t.Items[it.Anchor.Parent]; p == nil || !in[p.ID] {
			it.Anchor = &Anchor{Offset: before[id].Start, Lane: it.Anchor.Lane, How: "floating"}
		}
	}
}

func (t *Timeline) resolve(c Conflict, choice string) error {
	pick := func() ([]byte, error) {
		switch choice {
		case "ours":
			return c.Ours, nil
		case "theirs":
			return c.Theirs, nil
		case "base":
			return c.Base, nil
		}
		return nil, fmt.Errorf("choice must be ours, theirs or base, got %q", choice)
	}
	v, err := pick()
	if err != nil {
		return err
	}
	switch c.Kind {
	case "same_cell":
		it := t.Items[c.Item]
		if it == nil {
			return fmt.Errorf("item %s no longer exists", c.Item)
		}
		return setCell(it, c.Field, v)
	case "meta":
		return t.setMeta(c.Field, v)
	case "delete_vs_modify":
		if string(v) == "null" {
			delete(t.Items, c.Item) // reconcile detaches surviving children at their prior positions
			return nil
		}
		var p itemWithPos
		if err := json.Unmarshal(v, &p); err != nil {
			return err
		}
		present := t.Items[c.Item] != nil
		t.Items[c.Item] = p.Item
		if p.Item.Anchor == nil && (!present || c.Field == "position" && choice == "base") {
			if at := indexOf(t.Storyline, c.Item); at >= 0 {
				t.Storyline = append(t.Storyline[:at], t.Storyline[at+1:]...)
			}
			i := 0
			if p.After != "" {
				i = indexOf(t.Storyline, p.After) + 1
			}
			t.Storyline = insertAt(t.Storyline, i, c.Item)
		}
		return nil
	case "invalid_combination":
		var it Item
		if err := json.Unmarshal(v, &it); err != nil {
			return err
		}
		if t.Items[c.Item] == nil {
			return fmt.Errorf("item %s no longer exists", c.Item)
		}
		t.Items[c.Item] = &it
		return nil
	case "divergent_move":
		if string(v) == "null" {
			delete(t.Items, c.Item) // base did not have this shared insert
			return nil
		}
		var after ItemID
		if err := json.Unmarshal(v, &after); err != nil {
			return err
		}
		i := indexOf(t.Storyline, c.Item)
		if i < 0 {
			return fmt.Errorf("item %s is not in the storyline", c.Item)
		}
		t.Storyline = append(t.Storyline[:i], t.Storyline[i+1:]...)
		j := 0
		if after != "" {
			if j = indexOf(t.Storyline, after) + 1; j == 0 {
				j = len(t.Storyline)
			}
		}
		t.Storyline = insertAt(t.Storyline, j, c.Item)
		return nil
	case "orphan":
		if choice == "theirs" {
			_, err := t.Apply2([]Edit{{Op: "delete", ID: c.Item}})
			_ = err
		}
		return nil
	case "anchor_out_of_range":
		if choice == "theirs" {
			it := t.Items[c.Item]
			if it == nil {
				return nil
			}
			sp := t.Derive()
			it.Anchor = &Anchor{Offset: sp[c.Item].Start, Lane: it.Anchor.Lane, How: "floating"}
		}
		return nil
	}
	return fmt.Errorf("unknown conflict kind %q", c.Kind)
}

// Apply2 applies edits in place and reports an error without rolling back
// (internal: used by Resolve, which works on a timeline the caller cloned).
func (t *Timeline) Apply2(edits []Edit) (*Timeline, error) {
	for _, e := range edits {
		if err := t.applyOne(e); err != nil {
			return nil, err
		}
	}
	return t, nil
}
