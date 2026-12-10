package store

import (
	"fmt"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// ItemChanges compares one item in two trees. It reads only the relevant
// bucket, and only looks for moves when the storyline object changed.
func (s *Store) ItemChanges(before, after Hash, id tl.ItemID) ([]tl.Change, error) {
	if before == after {
		return nil, nil
	}
	readTree := func(h Hash) (tree, error) {
		var tr tree
		if h == "" {
			return tr, nil
		}
		if err := s.getJSON(h, &tr); err != nil {
			return tr, err
		}
		if tr.V != 1 {
			return tr, fmt.Errorf("tree %s: unsupported version %d", short(h), tr.V)
		}
		return tr, nil
	}
	a, err := readTree(before)
	if err != nil {
		return nil, err
	}
	b, err := readTree(after)
	if err != nil {
		return nil, err
	}
	bucket := bucketOf(id)
	ab, bb := a.Buckets[bucket], b.Buckets[bucket]
	if ab == bb && a.Story == b.Story {
		return nil, nil
	}
	item := func(h Hash) (*tl.Item, error) {
		if h == "" {
			return nil, nil
		}
		var bucket map[tl.ItemID]*tl.Item
		err := s.getJSON(h, &bucket)
		return bucket[id], err
	}
	old, err := item(ab)
	if err != nil {
		return nil, err
	}
	next := old
	if ab != bb {
		next, err = item(bb)
		if err != nil {
			return nil, err
		}
	}
	moved := false
	if old != nil && next != nil && old.Anchor == nil && next.Anchor == nil && a.Story != b.Story {
		var as, bs []tl.ItemID
		if err := s.getJSON(a.Story, &as); err != nil {
			return nil, err
		}
		if err := s.getJSON(b.Story, &bs); err != nil {
			return nil, err
		}
		moved = tl.StorylineMoves(as, bs)[id]
	}
	changes := tl.ItemChanges(id, old, next, moved, tl.Rat{})
	if len(changes) == 0 {
		return nil, nil
	}
	// Load full placements only for a version that actually changed the item.
	at := after
	if next == nil {
		at = before
	}
	t, err := s.ReadTree(at)
	if err != nil {
		return nil, err
	}
	start := t.Derive()[id].Start
	for i := range changes {
		changes[i].At = start
	}
	return changes, nil
}
