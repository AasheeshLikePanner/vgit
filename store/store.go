// Package store keeps timelines, commits and refs on disk under .vgit/.
//
// Objects are content addressed (sha256 of the uncompressed bytes), gzip'd,
// written atomically and checked on every read. A timeline is stored as a
// small tree object pointing at a meta object, a storyline object and up to
// 256 item buckets keyed by hash(item id), so a commit that touches one clip
// writes a few KB, not the whole timeline.
package store

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

type Hash string

var (
	ErrNotFound = errors.New("not found")
	ErrCorrupt  = errors.New("object corrupt")
	ErrStale    = errors.New("ref changed since it was read")
	ErrExists   = errors.New("already exists")
	ErrNoRepo   = errors.New("not a vgit repository (no .vgit found)")
)

const Dir = ".vgit"

type Store struct {
	Root string // directory containing .vgit
	dir  string

	mu    sync.Mutex
	index map[Hash]*Commit // nil until loaded
	trees map[Hash]*tl.Timeline
}

// Init creates a repository in root with an empty main branch.
func Init(root string) (*Store, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	d := filepath.Join(root, Dir)
	if _, err := os.Stat(d); err == nil {
		return nil, fmt.Errorf("%s: %w", d, ErrExists)
	}
	for _, sub := range []string{"objects", "refs/heads", "refs/labels", "tmp"} {
		if err := os.MkdirAll(filepath.Join(d, sub), 0o755); err != nil {
			return nil, err
		}
	}
	s := &Store{Root: root, dir: d}
	if err := s.atomicWrite(filepath.Join(d, "HEAD"), []byte("ref: heads/main\n")); err != nil {
		return nil, err
	}
	return s, nil
}

// Open finds .vgit in start or any parent directory.
func Open(start string) (*Store, error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return nil, err
	}
	for p := abs; ; p = filepath.Dir(p) {
		if fi, err := os.Stat(filepath.Join(p, Dir)); err == nil && fi.IsDir() {
			s := &Store{Root: p, dir: filepath.Join(p, Dir)}
			s.sweepTmp()
			return s, nil
		}
		if filepath.Dir(p) == p {
			return nil, ErrNoRepo
		}
	}
}

func (s *Store) Path(parts ...string) string {
	return filepath.Join(append([]string{s.dir}, parts...)...)
}

// sweepTmp deletes temp files left by processes that died mid-write. Only
// old ones: a fresh file may belong to a writer that is still running.
func (s *Store) sweepTmp() {
	es, _ := os.ReadDir(s.Path("tmp"))
	for _, e := range es {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 10*time.Minute {
			os.Remove(s.Path("tmp", e.Name()))
		}
	}
}

// ---- objects ----

func sum(b []byte) Hash {
	h := sha256.Sum256(b)
	return Hash(hex.EncodeToString(h[:]))
}

var hexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Store) objPath(h Hash) (string, error) {
	if !hexRe.MatchString(string(h)) {
		return "", fmt.Errorf("bad object id %q", h)
	}
	return s.Path("objects", string(h[:2]), string(h[2:])), nil
}

// Put stores b and returns its hash. Storing an existing object is free.
func (s *Store) Put(b []byte) (Hash, error) {
	h := sum(b)
	p, _ := s.objPath(h)
	if _, err := os.Stat(p); err == nil {
		return h, nil
	}
	var z bytes.Buffer
	w, _ := gzip.NewWriterLevel(&z, gzip.BestSpeed)
	w.Write(b)
	w.Close()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return h, s.atomicWrite(p, z.Bytes())
}

// Get reads an object and verifies its hash.
func (s *Store) Get(h Hash) ([]byte, error) {
	p, err := s.objPath(h)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("object %s: %w", short(h), ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, fmt.Errorf("object %s: %w: %v", short(h), ErrCorrupt, err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("object %s: %w: %v", short(h), ErrCorrupt, err)
	}
	if sum(b) != h {
		return nil, fmt.Errorf("object %s: %w: hash mismatch", short(h), ErrCorrupt)
	}
	return b, nil
}

func (s *Store) Has(h Hash) bool {
	p, err := s.objPath(h)
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func short(h Hash) string {
	if len(h) > 12 {
		return string(h[:12])
	}
	return string(h)
}

// atomicWrite writes via a temp file, fsync and rename, so readers see the
// old bytes or the new bytes, never a torn file.
func (s *Store) atomicWrite(p string, b []byte) error {
	f, err := os.CreateTemp(s.Path("tmp"), "w-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// ---- trees ----

type tree struct {
	V       int             `json:"v"`
	Meta    Hash            `json:"meta"`
	Story   Hash            `json:"story"`
	Buckets map[string]Hash `json:"buckets"`
}

type meta struct {
	Name  string                     `json:"name"`
	Rate  tl.Rat                     `json:"rate"`
	Media map[tl.MediaID]*tl.Media   `json:"media"`
	Lanes map[int]tl.Lane            `json:"lanes"`
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

func bucketOf(id tl.ItemID) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:1])
}

// WriteTree stores t (which must be valid) and returns the tree hash.
func (s *Store) WriteTree(t *tl.Timeline) (Hash, error) { return s.writeTree(t, s.Put) }

// TreeHash is the hash WriteTree would return, without writing anything.
func (s *Store) TreeHash(t *tl.Timeline) (Hash, error) {
	return s.writeTree(t, func(b []byte) (Hash, error) { return sum(b), nil })
}

// Reachable calls f on every commit reachable from any branch or label
// until f returns true.
func (s *Store) Reachable(f func(*Commit) bool) error {
	seen := map[Hash]bool{}
	for _, kind := range []string{"heads", "labels"} {
		refs, err := s.Refs(kind)
		if err != nil {
			return err
		}
		for _, h := range refs {
			anc, err := s.ancestors(h)
			if err != nil {
				return err
			}
			for x := range anc {
				if seen[x] {
					continue
				}
				seen[x] = true
				c, err := s.commit(x)
				if err != nil {
					return err
				}
				if f(c) {
					return nil
				}
			}
		}
	}
	return nil
}

func (s *Store) writeTree(t *tl.Timeline, put func([]byte) (Hash, error)) (Hash, error) {
	if err := t.Err(); err != nil {
		return "", err
	}
	tr := tree{V: 1, Buckets: map[string]Hash{}}
	var err error
	if tr.Meta, err = put(tl.Canon(meta{t.Name, t.Rate, t.Media, t.Lanes, t.Extra})); err != nil {
		return "", err
	}
	story := t.Storyline
	if story == nil {
		story = []tl.ItemID{}
	}
	if tr.Story, err = put(tl.Canon(story)); err != nil {
		return "", err
	}
	buckets := map[string]map[tl.ItemID]*tl.Item{}
	for id, it := range t.Items {
		b := bucketOf(id)
		if buckets[b] == nil {
			buckets[b] = map[tl.ItemID]*tl.Item{}
		}
		buckets[b][id] = it
	}
	for k, items := range buckets {
		if tr.Buckets[k], err = put(tl.Canon(items)); err != nil {
			return "", err
		}
	}
	return put(tl.Canon(tr))
}

func (s *Store) getJSON(h Hash, v any) error {
	b, err := s.Get(h)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("object %s: %w: %v", short(h), ErrCorrupt, err)
	}
	return nil
}

// ReadTree loads a timeline. Trees are immutable, so recent ones are kept
// in memory; callers get their own copy.
func (s *Store) ReadTree(h Hash) (*tl.Timeline, error) {
	s.mu.Lock()
	t := s.trees[h]
	s.mu.Unlock()
	if t != nil {
		return t.Clone(), nil
	}
	t, err := s.readTree(h)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.trees == nil || len(s.trees) >= 8 { // ponytail: drop-all eviction, LRU if hit rate matters
		s.trees = map[Hash]*tl.Timeline{}
	}
	s.trees[h] = t
	s.mu.Unlock()
	return t.Clone(), nil
}

func (s *Store) readTree(h Hash) (*tl.Timeline, error) {
	var tr tree
	if err := s.getJSON(h, &tr); err != nil {
		return nil, err
	}
	if tr.V != 1 {
		return nil, fmt.Errorf("tree %s: unsupported version %d", short(h), tr.V)
	}
	var m meta
	if err := s.getJSON(tr.Meta, &m); err != nil {
		return nil, err
	}
	t := tl.New(m.Name, m.Rate)
	if m.Media != nil {
		t.Media = m.Media
	}
	if m.Lanes != nil {
		t.Lanes = m.Lanes
	}
	t.Extra = m.Extra
	if err := s.getJSON(tr.Story, &t.Storyline); err != nil {
		return nil, err
	}
	// buckets are independent files: read them in parallel
	type res struct {
		k     string
		items map[tl.ItemID]*tl.Item
		err   error
	}
	ch := make(chan res, len(tr.Buckets))
	sem := make(chan struct{}, 16)
	for k, bh := range tr.Buckets {
		go func(k string, bh Hash) {
			sem <- struct{}{}
			defer func() { <-sem }()
			var items map[tl.ItemID]*tl.Item
			err := s.getJSON(bh, &items)
			ch <- res{k, items, err}
		}(k, bh)
	}
	var firstErr error
	for range tr.Buckets {
		r := <-ch
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		for id, it := range r.items {
			if bucketOf(id) != r.k {
				return nil, fmt.Errorf("tree %s: %w: item %s in wrong bucket", short(h), ErrCorrupt, id)
			}
			t.Items[id] = it
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	if err := t.Err(); err != nil {
		return nil, fmt.Errorf("tree %s: %w: %v", short(h), ErrCorrupt, err)
	}
	return t, nil
}

// ---- commits ----

type Commit struct {
	Hash      Hash             `json:"-"`
	AppState  *string          `json:"app_state,omitempty"`
	Tree      Hash             `json:"tree"`
	Agent     bool             `json:"agent,omitempty"`
	Parents   []Hash           `json:"parents"`
	Author    string           `json:"author"`
	Time      time.Time        `json:"time"`
	Message   string           `json:"message"`
	Conflicts []tl.Conflict    `json:"conflicts,omitempty"`
	Warnings  []tl.SyncWarning `json:"warnings,omitempty"`
}

// RenderState returns the editor's opaque fingerprint. A nil AppState
// marks a legacy commit that predated per-version render manifests.
func (c *Commit) RenderState() string {
	if c == nil || c.AppState == nil {
		return ""
	}
	return *c.AppState
}

// WriteRenderManifest atomically publishes the caller's manifest. The caller
// holds the repository lock when replacing an existing manifest.
func (s *Store) WriteRenderManifest(h Hash, b []byte, createOnly bool) error {
	dir := s.Path("renders")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, string(h)+".json")
	if createOnly {
		unlock, err := s.Lock()
		if err != nil {
			return err
		}
		defer unlock()
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return s.atomicWrite(path, b)
}

func (s *Store) WriteCommit(c *Commit) (Hash, error) {
	if !s.Has(c.Tree) {
		return "", fmt.Errorf("commit tree %s: %w", short(c.Tree), ErrNotFound)
	}
	for _, p := range c.Parents {
		if !s.Has(p) {
			return "", fmt.Errorf("parent %s: %w", short(p), ErrNotFound)
		}
	}
	if c.Parents == nil {
		c.Parents = []Hash{}
	}
	c.Time = c.Time.UTC()
	h, err := s.Put(tl.Canon(c))
	if err != nil {
		return "", err
	}
	c.Hash = h
	return h, s.indexAdd(c)
}

func (s *Store) ReadCommit(h Hash) (*Commit, error) {
	s.mu.Lock()
	if c := s.index[h]; c != nil && c.Tree != "" {
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()
	var c Commit
	if err := s.getJSON(h, &c); err != nil {
		return nil, err
	}
	if c.Tree == "" {
		return nil, fmt.Errorf("%s is not a commit", short(h))
	}
	c.Hash = h
	return &c, nil
}

// The commit index (commits.idx) is an append-only JSON-lines cache of every
// commit, so log and merge-base never open thousands of object files. It is
// advisory: anything missing from it is read from the object store.
type idxLine struct {
	H Hash   `json:"h"`
	C Commit `json:"c"`
}

func (s *Store) loadIndex() {
	if s.index != nil {
		return
	}
	s.index = map[Hash]*Commit{}
	f, err := os.Open(s.Path("commits.idx"))
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		// one entry per line; a line may also hold several entries (indexes
		// written before entries ended in a newline)
		d := json.NewDecoder(bytes.NewReader(sc.Bytes()))
		for {
			var l idxLine
			if d.Decode(&l) != nil {
				break // torn tail after a crash: ignore, objects are the truth
			}
			c := l.C
			c.Hash = l.H
			if l.H != "" && sum(tl.Canon(&c)) == l.H {
				s.index[l.H] = &c
			}
		}
	}
}

func (s *Store) indexAdd(c *Commit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadIndex()
	if s.index[c.Hash] != nil {
		return nil
	}
	f, err := os.OpenFile(s.Path("commits.idx"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	line := append(tl.Canon(idxLine{c.Hash, *c}), '\n')
	if _, err := f.Write(line); err != nil {
		return err
	}
	cc := *c
	s.index[c.Hash] = &cc
	return nil
}

func (s *Store) commit(h Hash) (*Commit, error) {
	s.mu.Lock()
	s.loadIndex()
	c := s.index[h]
	s.mu.Unlock()
	if c != nil {
		return c, nil
	}
	c, err := s.ReadCommit(h)
	if err == nil {
		s.indexAdd(c) // self-heal a lost or torn index; best effort
	}
	return c, err
}

// Log walks first-and-merge parents newest first (by time, then hash), at
// most n commits (n <= 0: all).
func (s *Store) Log(from Hash, n int) ([]*Commit, error) {
	var out []*Commit
	seen := map[Hash]bool{from: true}
	queue := []*Commit{}
	c, err := s.commit(from)
	if err != nil {
		return nil, err
	}
	queue = append(queue, c)
	for len(queue) > 0 && (n <= 0 || len(out) < n) {
		sort.Slice(queue, func(i, j int) bool {
			if !queue[i].Time.Equal(queue[j].Time) {
				return queue[i].Time.After(queue[j].Time)
			}
			return queue[i].Hash > queue[j].Hash
		})
		c := queue[0]
		queue = queue[1:]
		out = append(out, c)
		for _, p := range c.Parents {
			if !seen[p] {
				seen[p] = true
				pc, err := s.commit(p)
				if err != nil {
					return nil, err
				}
				queue = append(queue, pc)
			}
		}
	}
	return out, nil
}

// MergeBase returns the best common ancestor of a and b ("" if none): a
// common ancestor that is not an ancestor of another common ancestor; ties
// broken by newest time then hash so the answer is deterministic.
func (s *Store) MergeBase(a, b Hash) (Hash, error) {
	ancA, err := s.ancestors(a)
	if err != nil {
		return "", err
	}
	ancB, err := s.ancestors(b)
	if err != nil {
		return "", err
	}
	var common []*Commit
	dominated := map[Hash]bool{}
	for h := range ancA {
		if !ancB[h] {
			continue
		}
		c, err := s.commit(h)
		if err != nil {
			return "", err
		}
		common = append(common, c)
		// Every parent of a common ancestor is also common. Visiting each
		// parent edge once marks every common ancestor with a common descendant.
		for _, p := range c.Parents {
			dominated[p] = true
		}
	}
	var best *Commit
	for _, c := range common {
		if dominated[c.Hash] {
			continue
		}
		if best == nil || c.Time.After(best.Time) || (c.Time.Equal(best.Time) && c.Hash > best.Hash) {
			best = c
		}
	}
	if best == nil {
		return "", nil
	}
	return best.Hash, nil
}

// IsAncestor reports whether a is b or an ancestor of b.
func (s *Store) IsAncestor(a, b Hash) (bool, error) {
	anc, err := s.ancestors(b)
	return anc[a], err
}

func (s *Store) ancestors(h Hash) (map[Hash]bool, error) {
	seen := map[Hash]bool{h: true}
	stack := []Hash{h}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		c, err := s.commit(x)
		if err != nil {
			return nil, err
		}
		for _, p := range c.Parents {
			if !seen[p] {
				seen[p] = true
				stack = append(stack, p)
			}
		}
	}
	return seen, nil
}

// ---- refs ----

var refRe = regexp.MustCompile(`^(heads|labels)/[A-Za-z0-9_][A-Za-z0-9._-]*(/[A-Za-z0-9_][A-Za-z0-9._-]*)*$`)

// CheckRefName rejects names that could escape .vgit or confuse rev parsing.
func CheckRefName(name string) error {
	if !refRe.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, ".lock") ||
		strings.HasSuffix(name, ".") || len(name) > 200 {
		return fmt.Errorf("invalid name %q (letters, digits, . _ - and / only)", strings.TrimPrefix(strings.TrimPrefix(name, "heads/"), "labels/"))
	}
	return nil
}

func (s *Store) Ref(name string) (Hash, error) {
	if err := CheckRefName(name); err != nil {
		return "", err
	}
	b, err := os.ReadFile(s.Path("refs", name))
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", name, ErrNotFound)
	}
	if err != nil {
		return "", err
	}
	h := Hash(strings.TrimSpace(string(b)))
	if !hexRe.MatchString(string(h)) {
		return "", fmt.Errorf("ref %s: %w", name, ErrCorrupt)
	}
	return h, nil
}

// UpdateRef moves name from old to new atomically. old == "" means the ref
// must not exist yet; new == "" deletes it. Anything else that moved the ref
// first makes this fail with ErrStale: no lost updates between processes.
func (s *Store) UpdateRef(name string, old, new Hash) error {
	unlock, err := s.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	return s.UpdateRefLocked(name, old, new)
}

// UpdateRefLocked performs the same ref check and write as UpdateRef.
// The caller holds this repository's write lock.
func (s *Store) UpdateRefLocked(name string, old, new Hash) error {
	cur, err := s.Ref(name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if cur != old {
		if old == "" {
			return fmt.Errorf("%s: %w", name, ErrExists)
		}
		return fmt.Errorf("%s: %w (expected %s, found %s)", name, ErrStale, short(old), short(cur))
	}
	p := s.Path("refs", name)
	if new == "" {
		return os.Remove(p)
	}
	if !s.Has(new) {
		return fmt.Errorf("%s: %w", short(new), ErrNotFound)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return s.atomicWrite(p, []byte(string(new)+"\n"))
}

func (s *Store) Refs(kind string) (map[string]Hash, error) {
	out := map[string]Hash{}
	root := s.Path("refs", kind)
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		name := kind + "/" + filepath.ToSlash(rel)
		if h, err := s.Ref(name); err == nil {
			out[strings.TrimPrefix(name, kind+"/")] = h
		}
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return out, err
}

// Head returns the current branch name and its commit ("" before the first
// commit).
func (s *Store) Head() (branch string, h Hash, err error) {
	b, err := os.ReadFile(s.Path("HEAD"))
	if err != nil {
		return "", "", err
	}
	line := strings.TrimSpace(string(b))
	if !strings.HasPrefix(line, "ref: heads/") {
		return "", "", fmt.Errorf("HEAD: %w", ErrCorrupt)
	}
	branch = strings.TrimPrefix(line, "ref: heads/")
	h, err = s.Ref("heads/" + branch)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	return branch, h, err
}

func (s *Store) SetHead(branch string) error {
	if err := CheckRefName("heads/" + branch); err != nil {
		return err
	}
	return s.atomicWrite(s.Path("HEAD"), []byte("ref: heads/"+branch+"\n"))
}

// ResolveRev turns a branch, label, full or unique-prefix hash, or HEAD, each
// optionally followed by ~N (N first parents back), into a commit hash.
func (s *Store) ResolveRev(rev string) (Hash, error) {
	base, back := rev, 0
	if i := strings.LastIndex(rev, "~"); i >= 0 {
		n, err := strconv.Atoi(rev[i+1:])
		if err != nil || n < 0 {
			return "", fmt.Errorf("bad revision %q", rev)
		}
		base, back = rev[:i], n
	}
	h, err := s.resolveBase(base)
	if err != nil {
		return "", err
	}
	for ; back > 0; back-- {
		c, err := s.commit(h)
		if err != nil {
			return "", err
		}
		if len(c.Parents) == 0 {
			return "", fmt.Errorf("%s goes past the first commit", rev)
		}
		h = c.Parents[0]
	}
	return h, nil
}

var prefixRe = regexp.MustCompile(`^[0-9a-f]{4,64}$`)

func (s *Store) resolveBase(rev string) (Hash, error) {
	if rev == "HEAD" || rev == "" {
		_, h, err := s.Head()
		if err == nil && h == "" {
			return "", fmt.Errorf("no commits yet")
		}
		return h, err
	}
	// Links and reviewed merges use full hashes to name immutable versions.
	// A ref with the same spelling must not redirect an exact version.
	if hexRe.MatchString(rev) && s.Has(Hash(rev)) {
		if _, err := s.ReadCommit(Hash(rev)); err == nil {
			return Hash(rev), nil
		}
	}
	if CheckRefName("heads/"+rev) == nil {
		if h, err := s.Ref("heads/" + rev); err == nil {
			return h, nil
		}
		if h, err := s.Ref("labels/" + rev); err == nil {
			return h, nil
		}
	}
	if prefixRe.MatchString(rev) {
		s.mu.Lock()
		s.loadIndex()
		var match []Hash
		for h := range s.index {
			if strings.HasPrefix(string(h), rev) {
				match = append(match, h)
			}
		}
		s.mu.Unlock()
		if len(match) == 1 {
			return match[0], nil
		}
		if len(match) > 1 {
			return "", fmt.Errorf("%q is ambiguous (%d commits)", rev, len(match))
		}
		if len(rev) == 64 {
			if _, err := s.ReadCommit(Hash(rev)); err == nil {
				return Hash(rev), nil
			}
		}
		// not in the index (lost or torn): walk everything reachable
		s.Reachable(func(c *Commit) bool {
			if strings.HasPrefix(string(c.Hash), rev) {
				match = append(match, c.Hash)
			}
			return len(match) > 1
		})
		if len(match) == 1 {
			return match[0], nil
		}
		if len(match) > 1 {
			return "", fmt.Errorf("%q is ambiguous", rev)
		}
	}
	return "", fmt.Errorf("unknown revision %q", rev)
}
