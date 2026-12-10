package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func sample(n int) *tl.Timeline {
	t := tl.New("s", tl.I(24))
	t.Media["m"] = &tl.Media{ID: "m", Rate: tl.I(24)}
	for i := 0; i < n; i++ {
		id := tl.ItemID(fmt.Sprintf("c%05d", i))
		t.Items[id] = &tl.Item{ID: id, Kind: tl.KClip, Media: "m", In: tl.I(0), Out: tl.I(1), Rate: tl.I(24)}
		t.Storyline = append(t.Storyline, id)
	}
	return t
}

func newStore(t *testing.T) *Store {
	s, err := Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestObjectsVerified(t *testing.T) {
	s := newStore(t)
	h, err := s.Put([]byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := s.Get(h); err != nil || string(b) != "hello" {
		t.Fatal(err)
	}
	p, _ := s.objPath(h)
	os.WriteFile(p, []byte("garbage"), 0o644)
	if _, err := s.Get(h); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corruption not detected: %v", err)
	}
	if _, err := s.Get("../../etc/passwd"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := s.Get(sum([]byte("missing"))); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestTreeRoundTripAndSharing(t *testing.T) {
	s := newStore(t)
	a := sample(500)
	h1, err := s.WriteTree(a)
	if err != nil {
		t.Fatal(err)
	}
	back, err := s.ReadTree(h1)
	if err != nil || !tl.Equal(a, back) {
		t.Fatalf("round trip: %v", err)
	}
	n0 := countObjects(t, s)
	b, _ := a.Apply([]tl.Edit{{Op: "rename", ID: "c00042", Name: "x"}})
	if _, err := s.WriteTree(b); err != nil {
		t.Fatal(err)
	}
	if added := countObjects(t, s) - n0; added != 2 {
		t.Fatalf("one rename wrote %d objects, want 2 (bucket + tree)", added)
	}
	bad := sample(1)
	bad.Storyline = nil
	if _, err := s.WriteTree(bad); err == nil {
		t.Fatal("invalid timeline stored")
	}
	empty := tl.New("e", tl.I(25))
	he, err := s.WriteTree(empty)
	if err != nil {
		t.Fatal(err)
	}
	if e2, err := s.ReadTree(he); err != nil || !tl.Equal(e2, empty) {
		t.Fatal("empty timeline round trip", err)
	}
}

func countObjects(t *testing.T, s *Store) int {
	n := 0
	filepath.WalkDir(s.Path("objects"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func commitTL(t *testing.T, s *Store, x *tl.Timeline, msg string, parents ...Hash) Hash {
	t.Helper()
	th, err := s.WriteTree(x)
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.WriteCommit(&Commit{Tree: th, Parents: parents, Author: "a", Time: time.Unix(int64(len(msg)), 0), Message: msg})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestRefsCASAndNames(t *testing.T) {
	s := newStore(t)
	c1 := commitTL(t, s, sample(1), "one")
	c2 := commitTL(t, s, sample(2), "two!", c1)
	if err := s.UpdateRef("heads/main", "", c1); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRef("heads/main", "", c2); !errors.Is(err, ErrExists) {
		t.Fatal("create over existing ref", err)
	}
	if err := s.UpdateRef("heads/main", c2, c1); !errors.Is(err, ErrStale) {
		t.Fatal("stale CAS accepted", err)
	}
	if err := s.UpdateRef("heads/main", c1, c2); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"heads/../x", "heads/a..b", "heads/", "heads/.hidden", "heads/x.lock", "heads/a b", "heads//a", "labels/-x", "x", "heads/a/../../b"} {
		if err := s.UpdateRef(bad, "", c1); err == nil {
			t.Fatalf("bad name %q accepted", bad)
		}
	}
	if err := s.UpdateRef("heads/agent/try-1", "", c1); err != nil {
		t.Fatal("nested branch name", err)
	}
	refs, _ := s.Refs("heads")
	if refs["main"] != c2 || refs["agent/try-1"] != c1 {
		t.Fatal(refs)
	}
	if err := s.UpdateRef("heads/main", "deadbeef", c1); err == nil {
		t.Fatal("bogus old accepted")
	}
}

func TestConcurrentCASOneWinner(t *testing.T) {
	s := newStore(t)
	c0 := commitTL(t, s, sample(1), "base")
	s.UpdateRef("heads/main", "", c0)
	var cs []Hash
	for i := 0; i < 20; i++ {
		cs = append(cs, commitTL(t, s, sample(i+2), fmt.Sprintf("c%02d", i), c0))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	for _, c := range cs {
		wg.Add(1)
		go func(c Hash) {
			defer wg.Done()
			s2, _ := Open(s.Root) // separate handle, like separate processes
			if s2.UpdateRef("heads/main", c0, c) == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}(c)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d writers won a CAS from the same base", wins)
	}
}

func TestLogMergeBaseRevs(t *testing.T) {
	s := newStore(t)
	a := commitTL(t, s, sample(1), "a")
	b := commitTL(t, s, sample(2), "bb", a)
	c := commitTL(t, s, sample(3), "ccc", a)
	m := commitTL(t, s, sample(4), "dddd", b, c)
	if mb, _ := s.MergeBase(b, c); mb != a {
		t.Fatal("merge base")
	}
	if mb, _ := s.MergeBase(m, c); mb != c {
		t.Fatal("merge base with ancestor")
	}
	lg, err := s.Log(m, 0)
	if err != nil || len(lg) != 4 || lg[0].Hash != m || lg[3].Hash != a {
		t.Fatalf("log %v", err)
	}
	s.UpdateRef("heads/main", "", m)
	s.UpdateRef("labels/v1", "", b)
	for rev, want := range map[string]Hash{"HEAD": m, "main": m, "main~1": b, "v1": b, "HEAD~2": a, string(c[:10]): c, string(a): a} {
		if got, err := s.ResolveRev(rev); err != nil || got != want {
			t.Fatalf("%s: %v %v", rev, got, err)
		}
	}
	for _, bad := range []string{"main~9", "nope", "main~x", "zz"} {
		if _, err := s.ResolveRev(bad); err == nil {
			t.Fatalf("%s resolved", bad)
		}
	}
	// A fresh handle rebuilds from the index file; a torn tail is ignored.
	f, _ := os.OpenFile(s.Path("commits.idx"), os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte(`{"h":"abc","c":{`))
	f.Close()
	s2, _ := Open(s.Root)
	if lg, err := s2.Log(m, 0); err != nil || len(lg) != 4 {
		t.Fatal("log after torn index", err)
	}
	// Index deleted entirely: still works from objects.
	os.Remove(s.Path("commits.idx"))
	s3, _ := Open(s.Root)
	if lg, err := s3.Log(m, 0); err != nil || len(lg) != 4 {
		t.Fatal("log without index", err)
	}
}

func TestOpenFindsParent(t *testing.T) {
	s := newStore(t)
	sub := filepath.Join(s.Root, "a", "b")
	os.MkdirAll(sub, 0o755)
	if s2, err := Open(sub); err != nil || s2.Root != s.Root {
		t.Fatal(err)
	}
	if _, err := Open(t.TempDir()); !errors.Is(err, ErrNoRepo) {
		t.Fatal(err)
	}
	if _, err := Init(s.Root); err == nil {
		t.Fatal("double init")
	}
}

func TestMergeBaseCrissCross(t *testing.T) {
	s := newStore(t)
	tree, err := s.WriteTree(sample(1))
	if err != nil {
		t.Fatal(err)
	}
	save := func(name string, seconds int64, parents ...Hash) Hash {
		t.Helper()
		h, err := s.WriteCommit(&Commit{Tree: tree, Message: name, Time: time.Unix(seconds, 0), Parents: parents})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	root := save("root", 100)
	a := save("a", 1, root)
	b := save("b", 1, root)
	left := save("left merge", 2, a, b)
	right := save("right merge", 3, b, a)
	got, err := s.MergeBase(left, right)
	if want := max(a, b); err != nil || got != want {
		t.Fatalf("merge base = %s, %v; want %s", got, err, want)
	}
	unrelated := save("unrelated", 4)
	if got, err := s.MergeBase(left, unrelated); err != nil || got != "" {
		t.Fatalf("unrelated merge base = %s, %v", got, err)
	}
}

func TestImportHistoryRepairsMissingTreeDependency(t *testing.T) {
	src, dst := newStore(t), newStore(t)
	original := sample(8)
	tip := commitTL(t, src, original, "cut")
	c, err := src.ReadCommit(tip)
	if err != nil {
		t.Fatal(err)
	}
	var graph tree
	if err := src.getJSON(c.Tree, &graph); err != nil {
		t.Fatal(err)
	}
	for _, id := range []Hash{tip, c.Tree} {
		data, err := src.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dst.Put(data); err != nil {
			t.Fatal(err)
		}
	}
	if dst.Has(graph.Meta) {
		t.Fatal("test must start with an incomplete tree")
	}
	if err := dst.ImportHistory(src, []Hash{tip}, func(*Commit) error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := dst.ReadTree(c.Tree)
	if err != nil || !tl.Equal(original, got) {
		t.Fatalf("import left an incomplete snapshot: %v", err)
	}
}

func BenchmarkMergeBaseLongHistory(b *testing.B) {
	for _, size := range []int{1000, 5000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			s := &Store{index: make(map[Hash]*Commit, size+2)}
			add := func(n int, parents ...Hash) Hash {
				h := Hash(fmt.Sprintf("%064x", n))
				s.index[h] = &Commit{Hash: h, Parents: parents}
				return h
			}
			base := add(1)
			for n := 2; n <= size; n++ {
				base = add(n, base)
			}
			left, right := add(size+1, base), add(size+2, base)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if got, err := s.MergeBase(left, right); err != nil || got != base {
					b.Fatalf("merge base = %s, %v; want %s", got, err, base)
				}
			}
		})
	}
}
