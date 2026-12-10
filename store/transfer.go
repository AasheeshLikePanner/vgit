package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
)

// TransferID supplies a stable lock order even when two machines mount the
// same repositories at different paths. The ID belongs to this checkout.
func (s *Store) TransferID() (string, error) {
	path := s.Path("transfer-id")
	read := func() (string, error) {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		id := strings.TrimSpace(string(b))
		if len(id) != 26 {
			return "", fmt.Errorf("invalid repository transfer ID: %w", ErrCorrupt)
		}
		return id, nil
	}
	id, err := read()
	if !errors.Is(err, os.ErrNotExist) {
		return id, err
	}
	unlock, err := s.Lock()
	if err != nil {
		return "", err
	}
	defer unlock()
	id, err = read()
	if !errors.Is(err, os.ErrNotExist) {
		return id, err
	}
	id = rand.Text()
	return id, s.atomicWrite(path, []byte(id+"\n"))
}

// ImportHistory copies the objects reachable from tips. Tree dependencies are
// written before their tree and source bytes are verified before publication.
// Both repositories must stay locked while the caller imports and publishes refs.
func (s *Store) ImportHistory(src *Store, tips []Hash, visit func(*Commit) error) error {
	copied := map[Hash]bool{}
	copyObject := func(id Hash) error {
		if copied[id] {
			return nil
		}
		if !s.Has(id) {
			b, err := src.Get(id)
			if err != nil {
				return err
			}
			if _, err := s.Put(b); err != nil {
				return err
			}
		}
		copied[id] = true
		return nil
	}
	seen := map[Hash]bool{}
	trees := map[Hash]bool{}
	stack := append([]Hash(nil), tips...)
	for len(stack) > 0 {
		h := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[h] {
			continue
		}
		seen[h] = true
		c, err := src.ReadCommit(h)
		if err != nil {
			return err
		}
		if !trees[c.Tree] {
			var tr tree
			if err := src.getJSON(c.Tree, &tr); err != nil {
				return err
			}
			if tr.V != 1 {
				return fmt.Errorf("tree %s: unsupported version %d", short(c.Tree), tr.V)
			}
			for _, id := range []Hash{tr.Meta, tr.Story} {
				if err := copyObject(id); err != nil {
					return err
				}
			}
			for _, id := range tr.Buckets {
				if err := copyObject(id); err != nil {
					return err
				}
			}
			if err := copyObject(c.Tree); err != nil {
				return err
			}
			trees[c.Tree] = true
		}
		if err := copyObject(h); err != nil {
			return err
		}
		if err := visit(c); err != nil {
			return err
		}
		stack = append(stack, c.Parents...)
	}
	return nil
}

// WriteReviewLocked publishes review activity while the caller holds the
// repository lock, including during a repository transfer.
func (s *Store) WriteReviewLocked(h Hash, b []byte) error {
	if _, err := s.objPath(h); err != nil {
		return err
	}
	dir := s.Path("reviews")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return s.atomicWrite(s.Path("reviews", string(h)+".json"), b)
}
