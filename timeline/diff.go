package timeline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Change is one editorial operation between two timelines.
type Change struct {
	Kind  string          `json:"kind"` // insert delete trim_in trim_out move set anchor rename media_swap meta
	Item  ItemID          `json:"item"`
	Name  string          `json:"name,omitempty"`
	Field string          `json:"field,omitempty"`
	Old   json.RawMessage `json:"old,omitempty"`
	New   json.RawMessage `json:"new,omitempty"`
	// Ripple is how much the item's length changed. Every storyline item
	// after it shifted by this much.
	Ripple Rat `json:"ripple"`
	// At is the item's start on the timeline in the new version (or the old
	// version for deletes): where to point a "play the change" preview.
	At Rat `json:"at"`
}

func cell(it *Item, f string) []byte {
	switch f {
	case "kind":
		return Canon(it.Kind)
	case "name":
		return Canon(it.Name)
	case "media":
		return Canon(it.Media)
	case "in":
		return Canon(it.In)
	case "out":
		return Canon(it.Out)
	case "rate":
		return Canon(it.Rate)
	case "anchor":
		if it.Anchor == nil {
			return []byte("null")
		}
		return Canon(it.Anchor)
	}
	if k, ok := strings.CutPrefix(f, "props."); ok {
		if v, ok := it.Props[k]; ok {
			return v
		}
		return nil
	}
	panic("unknown field " + f)
}

func setCell(it *Item, f string, v []byte) error {
	switch f {
	case "kind":
		return json.Unmarshal(v, &it.Kind)
	case "name":
		return json.Unmarshal(v, &it.Name)
	case "media":
		return json.Unmarshal(v, &it.Media)
	case "in":
		return json.Unmarshal(v, &it.In)
	case "out":
		return json.Unmarshal(v, &it.Out)
	case "rate":
		return json.Unmarshal(v, &it.Rate)
	case "anchor":
		if string(v) == "null" || len(v) == 0 {
			it.Anchor = nil
			return nil
		}
		var a Anchor
		if err := json.Unmarshal(v, &a); err != nil {
			return err
		}
		it.Anchor = &a
		return nil
	}
	if k, ok := strings.CutPrefix(f, "props."); ok {
		if len(v) == 0 {
			delete(it.Props, k)
			return nil
		}
		if it.Props == nil {
			it.Props = map[string]json.RawMessage{}
		}
		it.Props[k] = append(json.RawMessage(nil), v...)
		return nil
	}
	return fmt.Errorf("unknown field %q", f)
}

var baseFields = []string{"kind", "name", "media", "in", "out", "rate", "anchor"}

// fieldsOf lists every cell of the given items, props keys sorted.
func fieldsOf(items ...*Item) []string {
	fs := append([]string(nil), baseFields...)
	keys := map[string]bool{}
	for _, it := range items {
		if it == nil {
			continue
		}
		for k := range it.Props {
			keys[k] = true
		}
	}
	ks := make([]string, 0, len(keys))
	for k := range keys {
		ks = append(ks, "props."+k)
	}
	sort.Strings(ks)
	return append(fs, ks...)
}

// lisKeep returns the base-members of seq that form a longest chain in base
// order. Everything else in seq (that is also in base) was moved.
func lisKeep(seq []ItemID, basePos map[ItemID]int) map[ItemID]bool {
	var ids []ItemID
	var pos []int
	for _, id := range seq {
		if p, ok := basePos[id]; ok {
			ids = append(ids, id)
			pos = append(pos, p)
		}
	}
	tails := []int{} // index into pos of smallest tail per length
	prev := make([]int, len(pos))
	for i, p := range pos {
		lo, hi := 0, len(tails)
		for lo < hi {
			m := (lo + hi) / 2
			if pos[tails[m]] < p {
				lo = m + 1
			} else {
				hi = m
			}
		}
		if lo > 0 {
			prev[i] = tails[lo-1]
		} else {
			prev[i] = -1
		}
		if lo == len(tails) {
			tails = append(tails, i)
		} else {
			tails[lo] = i
		}
	}
	keep := map[ItemID]bool{}
	if len(tails) == 0 {
		return keep
	}
	for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
		keep[ids[i]] = true
	}
	return keep
}

func posMap(s []ItemID) map[ItemID]int {
	m := make(map[ItemID]int, len(s))
	for i, id := range s {
		m[id] = i
	}
	return m
}

// StorylineMoves identifies reordered items without treating ripple, insertions
// or deletions as moves.
func StorylineMoves(before, after []ItemID) map[ItemID]bool {
	bpos := posMap(before)
	moved := map[ItemID]bool{}
	keep := lisKeep(after, bpos)
	for _, id := range after {
		if _, ok := bpos[id]; ok && !keep[id] {
			moved[id] = true
		}
	}
	return moved
}

// Diff lists the editorial operations that turn a into b, in timeline order.
func Diff(a, b *Timeline) []Change {
	var out []Change
	before, after := metaCells(a), metaCells(b)
	for _, field := range metaFields(before, after) {
		if !bytes.Equal(before[field], after[field]) {
			out = append(out, Change{Kind: "meta", Field: field, Old: before[field], New: after[field]})
		}
	}
	sa, sb := a.Derive(), b.Derive()
	moved := StorylineMoves(a.Storyline, b.Storyline)
	for id, nb := range b.Items {
		out = append(out, ItemChanges(id, a.Items[id], nb, moved[id], sb[id].Start)...)
	}
	for id, na := range a.Items {
		if b.Items[id] == nil {
			out = append(out, ItemChanges(id, na, nil, false, sa[id].Start)...)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if c := out[i].At.Cmp(out[j].At); c != 0 {
			return c < 0
		}
		return out[i].Item < out[j].Item
	})
	return out
}

// ItemChanges compares one clip using the same change descriptions as Diff.
func ItemChanges(id ItemID, before, after *Item, moved bool, at Rat) []Change {
	name := string(id)
	item := after
	if item == nil {
		item = before
	}
	if item == nil {
		return nil
	}
	if item.Name != "" {
		name = item.Name
	}
	if before == nil {
		return []Change{{Kind: "insert", Item: id, Name: name, Ripple: storylineDuration(after), At: at}}
	}
	if after == nil {
		return []Change{{Kind: "delete", Item: id, Name: name, Ripple: storylineDuration(before).Neg(), At: at}}
	}
	var out []Change
	for _, f := range fieldsOf(before, after) {
		o, n := cell(before, f), cell(after, f)
		if bytes.Equal(o, n) {
			continue
		}
		c := Change{Item: id, Name: name, Field: f, Old: o, New: n, At: at}
		switch f {
		case "in":
			c.Kind = "trim_in"
			if before.Anchor == nil && after.Anchor == nil && before.Kind == after.Kind && after.Kind != KTransition {
				c.Ripple = before.In.Sub(after.In)
			}
		case "out":
			c.Kind = "trim_out"
			if before.Anchor == nil && after.Anchor == nil && before.Kind == after.Kind && after.Kind != KTransition {
				c.Ripple = after.Out.Sub(before.Out)
			}
		case "name":
			c.Kind = "rename"
		case "anchor":
			c.Kind = "anchor"
		case "media":
			c.Kind = "media_swap"
		default:
			c.Kind = "set"
		}
		out = append(out, c)
	}
	if moved {
		out = append(out, Change{Kind: "move", Item: id, Name: name, At: at})
	}
	return out
}

func storylineDuration(it *Item) Rat {
	if it.Anchor != nil {
		return Rat{}
	}
	return it.Dur()
}

func secs(r Rat) string {
	f := r.Float()
	s := fmt.Sprintf("%+.2fs", f)
	return s
}

// Describe renders a change the way an editor would say it.
func (c Change) Describe() string {
	rip := ""
	if delta := c.Ripple.Float(); delta < 0 {
		rip = fmt.Sprintf(", later clips moved %.2f s earlier", -delta)
	} else if delta > 0 {
		rip = fmt.Sprintf(", later clips moved %.2f s later", delta)
	}
	switch c.Kind {
	case "app_state":
		return "changed editing app render settings"
	case "meta":
		switch c.Field {
		case "name":
			return "renamed the timeline"
		case "rate":
			return "changed the timeline frame rate"
		}
		if lane, ok := strings.CutPrefix(c.Field, "lane."); ok {
			var old, new Lane
			_ = json.Unmarshal(c.Old, &old)
			_ = json.Unmarshal(c.New, &new)
			switch {
			case len(c.Old) == 0:
				return fmt.Sprintf("added track %s", new.Name)
			case len(c.New) == 0:
				return fmt.Sprintf("removed track %s", old.Name)
			case old.Name != new.Name:
				return fmt.Sprintf("renamed track %s to %s", old.Name, new.Name)
			case new.Name != "":
				return fmt.Sprintf("changed settings on track %s", new.Name)
			default:
				return fmt.Sprintf("changed settings on track %s", lane)
			}
		}
		return "changed timeline metadata"
	case "insert":
		return fmt.Sprintf("added %s at %.2fs", c.Name, c.At.Float())
	case "delete":
		return fmt.Sprintf("removed %s%s", c.Name, rip)
	case "trim_in":
		return fmt.Sprintf("trimmed start of %s%s", c.Name, rip)
	case "trim_out":
		return fmt.Sprintf("trimmed end of %s%s", c.Name, rip)
	case "move":
		return fmt.Sprintf("moved %s to %.2fs", c.Name, c.At.Float())
	case "rename":
		return fmt.Sprintf("renamed %s", c.Name)
	case "anchor":
		return fmt.Sprintf("re-anchored %s", c.Name)
	case "media_swap":
		return fmt.Sprintf("replaced media of %s", c.Name)
	}
	field := strings.TrimPrefix(c.Field, "props.")
	if plain, ok := plainField[field]; ok {
		field = plain
	} else if _, rest, ok := strings.Cut(field, "."); ok && (strings.HasPrefix(field, "otio.") || strings.HasPrefix(field, "xmeml.")) {
		field = rest // a format's own key, without the format's name
	}
	return fmt.Sprintf("changed %s on %s", field, c.Name)
}

// plainField names the settings editors change, the way they say them.
var plainField = map[string]string{
	"otio.effects": "the effects", "otio.enabled": "whether it plays", "otio.markers": "the markers",
	"otio.metadata": "app settings", "xmeml.audio_input": "the audio channel", "xmeml.audio_output": "the audio output",
	"xmeml.link": "its links", "in": "the start", "out": "the end",
}

// ChangeStats counts editorial operations and their net effect on the
// storyline duration. Attached layers do not add to the ripple total.
type ChangeStats struct {
	Items      int            `json:"items"`
	Operations int            `json:"operations"`
	Kinds      map[string]int `json:"kinds"`
	Ripple     Rat            `json:"ripple"`
}

func Stats(cs []Change) ChangeStats {
	stats := ChangeStats{Operations: len(cs), Kinds: make(map[string]int)}
	items := map[ItemID]bool{}
	for _, c := range cs {
		stats.Kinds[c.Kind]++
		stats.Ripple = stats.Ripple.Add(c.Ripple)
		if c.Item != "" {
			items[c.Item] = true
		}
	}
	stats.Items = len(items)
	return stats
}

// Summarize is the automatic commit message: counts by kind plus net ripple.
func Summarize(cs []Change) string {
	if len(cs) == 0 {
		return "no changes"
	}
	stats := Stats(cs)
	label := map[string]string{"insert": "added", "delete": "removed", "trim_in": "trimmed in", "trim_out": "trimmed out",
		"move": "moved", "set": "changed", "rename": "renamed", "anchor": "re-anchored", "media_swap": "swapped media", "app_state": "changed app render state"}
	var parts []string
	for _, k := range []string{"insert", "delete", "trim_in", "trim_out", "move", "set", "rename", "anchor", "media_swap", "meta", "app_state"} {
		if n := stats.Kinds[k]; n > 0 {
			if k == "meta" {
				parts = append(parts, fmt.Sprintf("changed %d timeline or track settings", n))
				continue
			}
			parts = append(parts, fmt.Sprintf("%s %d", label[k], n))
		}
	}
	s := strings.Join(parts, ", ")
	if !stats.Ripple.IsZero() {
		s += fmt.Sprintf(" (net %s)", secs(stats.Ripple))
	}
	return s
}
