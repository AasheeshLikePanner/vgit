package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// MinGrace is the shortest grace Prune allows.
const MinGrace = 10 * time.Minute

// Live returns every object reachable from a branch or label, and every
// media id those versions use.
func (s *Store) Live() (map[Hash]bool, map[tl.MediaID]bool, error) {
	objs, media := map[Hash]bool{}, map[tl.MediaID]bool{}
	var ferr error
	err := s.Reachable(func(c *Commit) bool {
		objs[c.Hash] = true
		if objs[c.Tree] {
			return false
		}
		objs[c.Tree] = true
		var tr tree
		if ferr = s.getJSON(c.Tree, &tr); ferr != nil {
			return true
		}
		objs[tr.Meta], objs[tr.Story] = true, true
		for _, b := range tr.Buckets {
			objs[b] = true
		}
		var m meta
		if ferr = s.getJSON(tr.Meta, &m); ferr != nil {
			return true
		}
		for id := range m.Media {
			media[id] = true
		}
		return false
	})
	if err == nil {
		err = ferr
	}
	return objs, media, err
}

// Prune deletes objects that nothing reaches and that are older than grace
// (so a commit being written right now, or a branch deleted by mistake
// recently, is never lost). It returns how many objects and bytes it freed.
func (s *Store) Prune(grace time.Duration) (n int, freed int64, err error) {
	// a commit writes its objects before it moves its branch: never race one
	grace = max(grace, MinGrace)
	unlock, err := s.Lock()
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	live, _, err := s.Live()
	if err != nil {
		return 0, 0, err // never prune from a repository we cannot fully read
	}
	cut := time.Now().Add(-grace)
	root := s.Path("objects")
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		h := Hash(filepath.Dir(rel) + filepath.Base(rel))
		if live[h] {
			return nil
		}
		fi, err := d.Info()
		if err != nil || fi.ModTime().After(cut) {
			return nil
		}
		if os.Remove(p) == nil {
			n++
			freed += fi.Size()
		}
		return nil
	})
	if err != nil {
		return n, freed, err
	}
	return n, freed, s.rewriteIndex()
}

// rewriteIndex drops index entries whose commit object is gone. Caller holds
// the lock.
func (s *Store) rewriteIndex() error {
	f, err := os.Open(s.Path("commits.idx"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var out bytes.Buffer
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		d := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		for {
			var l idxLine
			if d.Decode(&l) != nil {
				break
			}
			if p, err := s.objPath(l.H); err == nil {
				if _, err := os.Stat(p); err == nil {
					out.Write(tl.Canon(l))
					out.WriteByte('\n')
				}
			}
		}
	}
	f.Close()
	tmp, err := os.CreateTemp(s.Path("tmp"), "idx-*")
	if err != nil {
		return err
	}
	if _, err = tmp.Write(out.Bytes()); err == nil {
		err = tmp.Sync()
	}
	tmp.Close()
	if err == nil {
		err = os.Rename(tmp.Name(), s.Path("commits.idx"))
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	s.mu.Lock()
	s.index = nil
	s.mu.Unlock()
	return err
}
