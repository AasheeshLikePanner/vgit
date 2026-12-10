package repo

import (
	"fmt"

	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// ItemVersion describes what a saved version changed about one item.
type ItemVersion struct {
	Hash store.Hash `json:"hash"`
	*store.Commit
	Changes []tl.Change `json:"changes"`
}

// ItemHistory shows changes as they entered the selected branch. A merge
// appears if it changed the item compared to its first parent.
func (r *Repo) ItemHistory(rev string, id tl.ItemID, limit int) ([]ItemVersion, error) {
	h, err := r.S.ResolveRev(rev)
	if err != nil {
		return nil, err
	}
	c, err := r.S.ReadCommit(h)
	if err != nil {
		return nil, err
	}
	var history []ItemVersion
	for c != nil {
		parent, err := r.firstParent(c)
		if err != nil {
			return nil, err
		}
		changes, err := r.S.ItemChanges(treeOf(parent), c.Tree, id)
		if err != nil {
			return nil, err
		}
		if len(changes) != 0 {
			history = append(history, ItemVersion{Hash: c.Hash, Commit: c, Changes: changes})
			if limit > 0 && len(history) == limit {
				break
			}
		}
		c = parent
	}
	if len(history) == 0 {
		return nil, fmt.Errorf("item %q has no history on %s", id, rev)
	}
	return history, nil
}

// BlameItem follows an unchanged item through first parents. When a merge
// brings in an unchanged copy from another parent, follow that parent's
// history to the author who actually made the edit.
func (r *Repo) BlameItem(rev string, id tl.ItemID) (ItemVersion, error) {
	t, c, err := r.Load(rev)
	if err != nil {
		return ItemVersion{}, err
	}
	if _, ok := t.Items[id]; !ok {
		return ItemVersion{}, fmt.Errorf("no item %q in %s; use log --item to find when it was removed", id, rev)
	}
walk:
	for {
		parent, err := r.firstParent(c)
		if err != nil {
			return ItemVersion{}, err
		}
		changes, err := r.S.ItemChanges(treeOf(parent), c.Tree, id)
		if err != nil {
			return ItemVersion{}, err
		}
		if len(changes) == 0 && parent != nil {
			c = parent
			continue
		}
		for i := 1; i < len(c.Parents); i++ {
			other, err := r.S.ReadCommit(c.Parents[i])
			if err != nil {
				return ItemVersion{}, err
			}
			delta, err := r.S.ItemChanges(other.Tree, c.Tree, id)
			if err != nil {
				return ItemVersion{}, err
			}
			if len(delta) == 0 {
				c = other
				continue walk
			}
		}
		return ItemVersion{Hash: c.Hash, Commit: c, Changes: changes}, nil
	}
}

func (r *Repo) firstParent(c *store.Commit) (*store.Commit, error) {
	if len(c.Parents) == 0 {
		return nil, nil
	}
	return r.S.ReadCommit(c.Parents[0])
}

func treeOf(c *store.Commit) store.Hash {
	if c == nil {
		return ""
	}
	return c.Tree
}
