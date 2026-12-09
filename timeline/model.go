// Package timeline is the vgit engine: an exact, ripple-safe timeline model
// with diff, three-way merge, and a sync checker.
//
// Positions are never stored for storyline items. A storyline is an ordered
// list of IDs with durations, so ripple is automatic: trim one clip and every
// later position follows. Everything else is anchored to a storyline item by
// (parent, offset in the parent's source time), or is floating.
package timeline

import (
	"bytes"
	"encoding/json"
	"sort"
)

type (
	ItemID  string
	MediaID string
	Kind    string
)

const (
	KClip       Kind = "clip"
	KGap        Kind = "gap"
	KTransition Kind = "transition"
)

// Anchor places a non-storyline item. Parent=="" means floating, and Offset is
// then an absolute timeline time. Otherwise Offset is a time in the parent's
// source, so the item follows the parent through trims and ripples.
type Anchor struct {
	Parent ItemID `json:"parent,omitempty"`
	Offset Rat    `json:"offset"`
	Lane   int    `json:"lane"`
	How    string `json:"how"` // explicit, linked, inferred, floating
}

type Item struct {
	ID    ItemID  `json:"id"`
	Kind  Kind    `json:"kind"`
	Name  string  `json:"name,omitempty"`
	Media MediaID `json:"media,omitempty"`
	In    Rat     `json:"in"`  // source start (the trim-in edge)
	Out   Rat     `json:"out"` // source end   (the trim-out edge)
	Rate  Rat     `json:"rate"`
	// Anchor is nil for storyline items.
	Anchor *Anchor `json:"anchor,omitempty"`
	// Props holds everything vgit does not interpret (effects, markers,
	// metadata, ...). It is merged per key and written back unchanged.
	Props map[string]json.RawMessage `json:"props,omitempty"`
}

// Dur is the item's length on the timeline. Transitions take no time.
func (it *Item) Dur() Rat {
	if it.Kind == KTransition {
		return Rat{}
	}
	return it.Out.Sub(it.In)
}

type Media struct {
	ID    MediaID                    `json:"id"`
	URL   string                     `json:"url,omitempty"` // machine-specific hint, never identity
	Rate  Rat                        `json:"rate"`
	Size  int64                      `json:"size,omitempty"`
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

type Lane struct {
	Name  string                     `json:"name"`
	Kind  string                     `json:"kind"` // Video | Audio
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

type Timeline struct {
	Name      string                     `json:"name"`
	Rate      Rat                        `json:"rate"`
	Storyline []ItemID                   `json:"storyline"`
	Items     map[ItemID]*Item           `json:"items"`
	Media     map[MediaID]*Media         `json:"media"`
	Lanes     map[int]Lane               `json:"lanes"`
	Extra     map[string]json.RawMessage `json:"extra,omitempty"`
}

func New(name string, rate Rat) *Timeline {
	return &Timeline{Name: name, Rate: rate, Items: map[ItemID]*Item{}, Media: map[MediaID]*Media{}, Lanes: map[int]Lane{}}
}

func cloneProps(p map[string]json.RawMessage) map[string]json.RawMessage {
	if p == nil {
		return nil
	}
	o := make(map[string]json.RawMessage, len(p))
	for k, v := range p {
		o[k] = append(json.RawMessage(nil), v...)
	}
	return o
}

func (it *Item) Clone() *Item {
	c := *it
	c.Props = cloneProps(it.Props)
	if it.Anchor != nil {
		a := *it.Anchor
		c.Anchor = &a
	}
	return &c
}

func (t *Timeline) Clone() *Timeline {
	c := &Timeline{Name: t.Name, Rate: t.Rate, Extra: cloneProps(t.Extra),
		Storyline: append([]ItemID(nil), t.Storyline...),
		Items:     make(map[ItemID]*Item, len(t.Items)),
		Media:     make(map[MediaID]*Media, len(t.Media)),
		Lanes:     make(map[int]Lane, len(t.Lanes))}
	for id, it := range t.Items {
		c.Items[id] = it.Clone()
	}
	for id, m := range t.Media {
		mm := *m
		mm.Extra = cloneProps(m.Extra)
		c.Media[id] = &mm
	}
	for k, l := range t.Lanes {
		l.Extra = cloneProps(l.Extra)
		c.Lanes[k] = l
	}
	return c
}

// Canon returns the canonical JSON bytes of any value: sorted map keys, no
// HTML escaping, no trailing newline. Equal timelines have equal bytes.
func Canon(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}

// CanonRaw normalizes raw JSON (sorted keys, compact) while preserving number
// literals exactly.
func CanonRaw(raw []byte) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return Canon(v), nil
}

func Equal(a, b *Timeline) bool { return bytes.Equal(Canon(a), Canon(b)) }

// MarshalJSON writes an empty storyline as [] so nil and empty hash the same.
func (t *Timeline) MarshalJSON() ([]byte, error) {
	type plain Timeline
	p := plain(*t)
	if p.Storyline == nil {
		p.Storyline = []ItemID{}
	}
	return json.Marshal(&p)
}

func (t *Timeline) SortedIDs() []ItemID {
	ids := make([]ItemID, 0, len(t.Items))
	for id := range t.Items {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// InStoryline reports membership of the storyline list.
func (t *Timeline) storySet() map[ItemID]bool {
	s := make(map[ItemID]bool, len(t.Storyline))
	for _, id := range t.Storyline {
		s[id] = true
	}
	return s
}
