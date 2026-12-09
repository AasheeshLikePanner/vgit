package timeline

import (
	"encoding/json"
	"fmt"
)

// Edit is one command from a human tool or an AI agent. A batch applies
// atomically: if any edit or the final validation fails, nothing changes.
//
//	media   add Media
//	insert  add Item; storyline unless Item.Anchor is set; After="" means start
//	delete  remove Item (anchored children go too, or float if Detach)
//	trim    set In and/or Out (source edges)
//	move    move a storyline item after After ("" = start)
//	set     set Props[Key]=Value (null/empty Value deletes the key)
//	rename  set Name
//	anchor  re-anchor Item; Anchor==nil moves it back to the storyline
type Edit struct {
	Op     string          `json:"op"`
	ID     ItemID          `json:"id,omitempty"`
	After  ItemID          `json:"after,omitempty"`
	Item   *Item           `json:"item,omitempty"`
	Media  *Media          `json:"media,omitempty"`
	In     *Rat            `json:"in,omitempty"`
	Out    *Rat            `json:"out,omitempty"`
	Key    string          `json:"key,omitempty"`
	Value  json.RawMessage `json:"value,omitempty"`
	Name   string          `json:"name,omitempty"`
	Anchor *Anchor         `json:"anchor,omitempty"`
	Detach bool            `json:"detach,omitempty"`
}

func indexOf(s []ItemID, id ItemID) int {
	for i, x := range s {
		if x == id {
			return i
		}
	}
	return -1
}

func insertAt(s []ItemID, i int, id ItemID) []ItemID {
	s = append(s, "")
	copy(s[i+1:], s[i:])
	s[i] = id
	return s
}

func (t *Timeline) afterIndex(after ItemID) (int, error) {
	if after == "" {
		return 0, nil
	}
	i := indexOf(t.Storyline, after)
	if i < 0 {
		return 0, fmt.Errorf("after %q is not a storyline item", after)
	}
	return i + 1, nil
}

// Apply returns a new timeline with the edits applied. The receiver is
// never modified.
func (t *Timeline) Apply(edits []Edit) (out *Timeline, err error) {
	out = t.Clone()
	var ferr error
	if err = Try(func() {
		for i, e := range edits {
			if e2 := out.applyOne(e); e2 != nil {
				ferr = fmt.Errorf("edit %d (%s): %w", i, e.Op, e2)
				return
			}
		}
	}); err != nil {
		return nil, err
	}
	if ferr != nil {
		return nil, ferr
	}
	if err = out.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (t *Timeline) applyOne(e Edit) error {
	item := func() (*Item, error) {
		it := t.Items[e.ID]
		if it == nil {
			return nil, fmt.Errorf("no such item %q", e.ID)
		}
		return it, nil
	}
	switch e.Op {
	case "media":
		if e.Media == nil || e.Media.ID == "" {
			return fmt.Errorf("media edit needs media.id")
		}
		m := *e.Media
		t.Media[m.ID] = &m
	case "insert":
		if e.Item == nil || e.Item.ID == "" {
			return fmt.Errorf("insert needs item.id")
		}
		if t.Items[e.Item.ID] != nil {
			return fmt.Errorf("item %q already exists", e.Item.ID)
		}
		it := e.Item.Clone()
		if it.Anchor == nil {
			i, err := t.afterIndex(e.After)
			if err != nil {
				return err
			}
			t.Storyline = insertAt(t.Storyline, i, it.ID)
		}
		t.Items[it.ID] = it
	case "delete":
		it, err := item()
		if err != nil {
			return err
		}
		spans := t.Derive()
		for _, c := range t.Children(it.ID) {
			if e.Detach {
				ch := t.Items[c]
				ch.Anchor = &Anchor{Offset: spans[c].Start, Lane: ch.Anchor.Lane, How: "floating"}
			} else {
				delete(t.Items, c)
			}
		}
		if i := indexOf(t.Storyline, it.ID); i >= 0 {
			t.Storyline = append(t.Storyline[:i], t.Storyline[i+1:]...)
		}
		delete(t.Items, it.ID)
	case "trim":
		it, err := item()
		if err != nil {
			return err
		}
		if e.In != nil {
			it.In = *e.In
		}
		if e.Out != nil {
			it.Out = *e.Out
		}
	case "move":
		it, err := item()
		if err != nil {
			return err
		}
		i := indexOf(t.Storyline, it.ID)
		if i < 0 {
			return fmt.Errorf("%q is not a storyline item", it.ID)
		}
		if e.After == it.ID {
			return fmt.Errorf("cannot move %q after itself", it.ID)
		}
		t.Storyline = append(t.Storyline[:i], t.Storyline[i+1:]...)
		j, err := t.afterIndex(e.After)
		if err != nil {
			return err
		}
		t.Storyline = insertAt(t.Storyline, j, it.ID)
	case "set":
		it, err := item()
		if err != nil {
			return err
		}
		if e.Key == "" {
			return fmt.Errorf("set needs key")
		}
		if len(e.Value) == 0 || string(e.Value) == "null" {
			delete(it.Props, e.Key)
		} else {
			v, err := CanonRaw(e.Value)
			if err != nil {
				return fmt.Errorf("bad value: %w", err)
			}
			if it.Props == nil {
				it.Props = map[string]json.RawMessage{}
			}
			it.Props[e.Key] = v
		}
	case "rename":
		it, err := item()
		if err != nil {
			return err
		}
		it.Name = e.Name
	case "anchor":
		it, err := item()
		if err != nil {
			return err
		}
		if e.Anchor == nil {
			if it.Anchor == nil {
				return nil
			}
			it.Anchor = nil
			i, err := t.afterIndex(e.After)
			if err != nil {
				return err
			}
			t.Storyline = insertAt(t.Storyline, i, it.ID)
			return nil
		}
		if len(t.Children(it.ID)) > 0 {
			return fmt.Errorf("%q has anchored children; detach them first", it.ID)
		}
		if i := indexOf(t.Storyline, it.ID); i >= 0 {
			t.Storyline = append(t.Storyline[:i], t.Storyline[i+1:]...)
		}
		a := *e.Anchor
		it.Anchor = &a
	default:
		return fmt.Errorf("unknown op %q", e.Op)
	}
	return nil
}
