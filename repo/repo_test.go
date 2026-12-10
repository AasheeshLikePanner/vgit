package repo

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AasheeshLikePanner/vgit/otio"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func f(n int64) tl.Rat { return tl.R(n, 24) }

func base() *tl.Timeline {
	t := tl.New("cut", tl.I(24))
	t.Media["m"] = &tl.Media{ID: "m", URL: "file:///m.mov", Rate: tl.I(24)}
	t.Lanes[0] = tl.Lane{Name: "V1", Kind: "Video"}
	t.Lanes[-1] = tl.Lane{Name: "A1", Kind: "Audio"}
	for i, l := range []int64{48, 48, 48} {
		id := tl.ItemID(fmt.Sprintf("c%d", i+1))
		t.Items[id] = &tl.Item{ID: id, Kind: tl.KClip, Name: string(id), Media: "m", In: f(int64(i) * 100), Out: f(int64(i)*100 + l), Rate: tl.I(24)}
		t.Storyline = append(t.Storyline, id)
	}
	return t
}

func newRepo(t *testing.T) *Repo {
	r, err := Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r.Author = "tester"
	tick := time.Unix(1_700_000_000, 0)
	r.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	return r
}

func tip(t *testing.T, r *Repo, b string) store.Hash {
	h, err := r.S.Ref("heads/" + b)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestCommitBasics(t *testing.T) {
	r := newRepo(t)
	if _, err := r.Commit(base(), "", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(base(), "", CommitOpts{}); !errors.Is(err, ErrNothingToCommit) {
		t.Fatal("empty commit accepted", err)
	}
	x, _ := base().Apply([]tl.Edit{{Op: "trim", ID: "c1", Out: ptr(f(36))}})
	h, err := r.Commit(x, "", CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := r.S.ReadCommit(h)
	if !strings.Contains(c.Message, "trim") || c.Author != "tester" {
		t.Fatalf("auto message %q", c.Message)
	}
	bad := base()
	bad.Storyline = nil
	if _, err := r.Commit(bad, "x", CommitOpts{}); err == nil {
		t.Fatal("invalid timeline committed")
	}
	if _, err := r.Commit(base(), "x", CommitOpts{Expect: "0000000000000000000000000000000000000000000000000000000000000000"}); !errors.Is(err, store.ErrStale) {
		t.Fatal("stale expect accepted", err)
	}
}

func ptr(x tl.Rat) *tl.Rat { return &x }

func TestBranchMergeResolveFlow(t *testing.T) {
	r := newRepo(t)
	r.Commit(base(), "rough cut", CommitOpts{})
	if _, err := r.Branch("agent/sfx", "main"); err != nil {
		t.Fatal(err)
	}
	// agent adds a sound effect anchored inside c3
	sfx := &tl.Item{ID: "sfx", Kind: tl.KClip, Media: "m", In: f(0), Out: f(6), Rate: tl.I(24),
		Anchor: &tl.Anchor{Parent: "c3", Offset: f(210), Lane: -1, How: "explicit"}}
	if _, _, err := r.Apply("agent/sfx", tip(t, r, "agent/sfx"), []tl.Edit{{Op: "insert", Item: sfx}}, ""); err != nil {
		t.Fatal(err)
	}
	// main: editor removes a pause (everything after c1 ripples)
	x, _, _ := r.Load("main")
	y, _ := x.Apply([]tl.Edit{{Op: "trim", ID: "c1", Out: ptr(f(24))}})
	r.Commit(y, "tighten intro", CommitOpts{})

	m, err := r.Merge("agent/sfx", "", "")
	if err != nil || m.FastForward || len(m.Conflicts) != 0 {
		t.Fatalf("%+v %v", m, err)
	}
	got, _, _ := r.Load("main")
	sp := got.Derive()
	if !sp["sfx"].Start.Eq(sp["c3"].Start.Add(f(10))) {
		t.Fatal("sfx out of sync after merge")
	}
	if _, err := r.Merge("agent/sfx", "", ""); !errors.Is(err, ErrUpToDate) {
		t.Fatal("re-merge", err)
	}

	// conflicting trims on the same edge
	r.Branch("alt", "main")
	a, _, _ := r.Load("main")
	a1, _ := a.Apply([]tl.Edit{{Op: "trim", ID: "c2", Out: ptr(f(140))}})
	r.Commit(a1, "", CommitOpts{})
	a2, _ := a.Apply([]tl.Edit{{Op: "trim", ID: "c2", Out: ptr(f(130))}})
	r.Commit(a2, "", CommitOpts{Branch: "alt"})
	m, err = r.Merge("alt", "", "")
	if err != nil || len(m.Conflicts) != 1 {
		t.Fatalf("%+v %v", m, err)
	}
	r.Branch("later", "main")
	if _, err := r.Merge("later", "", ""); !errors.Is(err, ErrConflicts) && !errors.Is(err, ErrUpToDate) {
		t.Fatal("merge on top of conflicts allowed", err)
	}
	other, _ := r.Branch("other", "alt")
	_ = other
	if _, err := r.Merge("other", "", ""); !errors.Is(err, ErrConflicts) {
		t.Fatal("merge on top of conflicts allowed", err)
	}
	// a regular commit keeps the conflict listed
	z, _, _ := r.Load("main")
	z2, _ := z.Apply([]tl.Edit{{Op: "rename", ID: "c1", Name: "intro"}})
	h, _ := r.Commit(z2, "", CommitOpts{})
	if c, _ := r.S.ReadCommit(h); len(c.Conflicts) != 1 {
		t.Fatal("conflict dropped by an unrelated commit")
	}
	if _, _, err := r.Resolve("", "nope", "ours"); err == nil {
		t.Fatal("unknown conflict resolved")
	}
	if _, _, err := r.Resolve("", m.Conflicts[0].ID, "sideways"); err == nil {
		t.Fatal("bad choice accepted")
	}
	_, left, err := r.Resolve("", m.Conflicts[0].ID, "theirs")
	if err != nil || len(left) != 0 {
		t.Fatal(err, left)
	}
	fin, _, _ := r.Load("main")
	if !fin.Items["c2"].Out.Eq(f(130)) || fin.Items["c1"].Name != "intro" {
		t.Fatal("resolution not applied")
	}
	if _, err := r.Merge("other", "", ""); err != nil && !errors.Is(err, ErrUpToDate) {
		t.Fatal("merge after resolving", err)
	}
}

func TestFastForwardAndUnrelatedHistories(t *testing.T) {
	r := newRepo(t)
	r.Commit(base(), "", CommitOpts{})
	r.Branch("f", "main")
	x, _, _ := r.Load("f")
	x2, _ := x.Apply([]tl.Edit{{Op: "delete", ID: "c2"}})
	h, _ := r.Commit(x2, "", CommitOpts{Branch: "f"})
	m, err := r.Merge("f", "", "")
	if err != nil || !m.FastForward || tip(t, r, "main") != h {
		t.Fatal(m, err)
	}
	// a branch with its own root (imported separately) still merges
	other := tl.New("other", tl.I(24))
	other.Media["m"] = &tl.Media{ID: "m", Rate: tl.I(24)}
	other.Items["z"] = &tl.Item{ID: "z", Kind: tl.KGap, In: f(0), Out: f(10), Rate: tl.I(24)}
	other.Storyline = []tl.ItemID{"z"}
	if _, err := r.Commit(other, "", CommitOpts{Branch: "orphan", ExpectNone: true}); err != nil {
		t.Fatal(err)
	}
	m, err = r.Merge("orphan", "", "")
	if err != nil {
		t.Fatal(err)
	}
	got, _, _ := r.Load("main")
	if got.Items["z"] == nil || got.Items["c1"] == nil {
		t.Fatal("unrelated merge lost items")
	}
	if err := r.DeleteBranch("main"); err == nil {
		t.Fatal("deleted checked-out branch")
	}
	if err := r.DeleteBranch("f"); err != nil {
		t.Fatal(err)
	}
}

// Ten agents edit the same branch at once. Each retries on ErrStale by
// re-applying its edit to the new tip. Every edit must land exactly once.
func TestConcurrentAgentsNoLostUpdates(t *testing.T) {
	r := newRepo(t)
	r.Commit(base(), "", CommitOpts{})
	var wg sync.WaitGroup
	stale := 0
	var mu sync.Mutex
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r2, _ := Open(r.S.Root) // own handle, like a separate process
			r2.Author = fmt.Sprintf("agent%d", i)
			id := tl.ItemID(fmt.Sprintf("n%d", i))
			for tries := 0; tries < 100; tries++ {
				h, _ := r2.S.Ref("heads/main")
				_, _, err := r2.Apply("main", h, []tl.Edit{{Op: "insert", After: "c1", Item: &tl.Item{ID: id, Kind: tl.KClip, Media: "m", In: f(0), Out: f(5), Rate: tl.I(24)}}}, "")
				if err == nil {
					return
				}
				if !errors.Is(err, store.ErrStale) {
					t.Error(err)
					return
				}
				mu.Lock()
				stale++
				mu.Unlock()
			}
			t.Error("agent starved")
		}(i)
	}
	wg.Wait()
	got, _, _ := r.Load("main")
	for i := 0; i < 10; i++ {
		if got.Items[tl.ItemID(fmt.Sprintf("n%d", i))] == nil {
			t.Fatalf("agent %d's edit lost", i)
		}
	}
	lg, _ := r.S.Log(tip(t, r, "main"), 0)
	if len(lg) != 11 {
		t.Fatalf("want 11 commits, got %d", len(lg))
	}
	t.Logf("%d stale retries, 0 lost updates", stale)
}

func TestExportNeverClobbersUnsavedWork(t *testing.T) {
	r := newRepo(t)
	r.Commit(base(), "", CommitOpts{})
	p := filepath.Join(t.TempDir(), "cut.otio")
	os.WriteFile(p, []byte("the editor's own file"), 0o644)
	if err := r.Export("main", p, false); !errors.Is(err, ErrWouldOverwrite) {
		t.Fatal("overwrote a file vgit never wrote", err)
	}
	os.Remove(p)
	if err := r.Export("main", p, false); err != nil {
		t.Fatal(err)
	}
	if err := r.Export("main", p, false); err != nil {
		t.Fatal("re-export of an untouched file", err)
	}
	// the app saves changes into the file
	x, err := r.ReadOTIO(p)
	if err != nil || !tl.Equal(x, base()) {
		t.Fatalf("read back: %v", err)
	}
	y, _ := x.Apply([]tl.Edit{{Op: "rename", ID: "c1", Name: "edited in app"}})
	r.Commit(y, "", CommitOpts{Branch: "tmp", ExpectNone: true})
	r.Export("tmp", p, true)
	r.S.UpdateRef("heads/tmp", tip(t, r, "tmp"), "")
	os.WriteFile(p, append([]byte(" "), mustRead(p)...), 0o644) // app touched it after export
	if err := r.Export("main", p, false); !errors.Is(err, ErrWouldOverwrite) {
		t.Fatal("clobbered edited file", err)
	}
	ch, err := r.Status(p)
	if err != nil || len(ch) != 1 || ch[0].Kind != "rename" {
		t.Fatalf("status %v %v", ch, err)
	}
	if err := r.Export("main", p, true); err != nil {
		t.Fatal(err)
	}
}

func TestExportRefusesUnsavedWorkWithUnregisteredMedia(t *testing.T) {
	r := newRepo(t)
	if _, err := r.Commit(base(), "assembly", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	footage := filepath.Join(dir, "new.mov")
	if err := os.WriteFile(footage, []byte("footage identity is independent of codec"), 0o644); err != nil {
		t.Fatal(err)
	}
	edit := base()
	edit.Media["m"].URL = footage
	edit.Items["c1"].Name = "unsaved edit"
	data, err := otio.Export(edit)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cut.otio")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.Export("main", path, false); !errors.Is(err, ErrWouldOverwrite) {
		t.Fatalf("want overwrite refusal, got %v", err)
	}
	if got := mustRead(path); string(got) != string(data) {
		t.Fatal("checkout changed the unsaved file")
	}
	if ids := r.Media.IDs(); len(ids) != 0 {
		t.Fatalf("overwrite check registered media: %v", ids)
	}
}

func TestSaveOTIORejectsBranchAdvanceDuringImport(t *testing.T) {
	r := newRepo(t)
	if _, err := r.Commit(base(), "assembly", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	footage := filepath.Join(dir, "camera.mov")
	if err := os.WriteFile(footage, []byte("camera contents"), 0o644); err != nil {
		t.Fatal(err)
	}
	editor := base()
	editor.Media["m"].URL = footage
	data, err := otio.Export(editor)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cut.otio")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	// Publish another edit after SaveOTIO has read the branch and imported
	// the file, at the media registry's cross-process write boundary.
	var intervening store.Hash
	r.Media.Lock = func() (func(), error) {
		changed := base()
		changed.Items["c1"].Name = "another editor's change"
		intervening, err = r.Commit(changed, "concurrent edit", CommitOpts{Branch: "main"})
		if err != nil {
			return nil, err
		}
		return r.S.Lock()
	}
	if _, err := r.SaveOTIO(path, "save", SaveOptions{}); !errors.Is(err, store.ErrStale) {
		t.Fatalf("save should require a retry on the new branch tip: %v", err)
	}
	if got := tip(t, r, "main"); intervening == "" || got != intervening {
		t.Fatalf("the concurrent edit must remain at the branch tip: %s, want %s", got, intervening)
	}
}

func mustRead(p string) []byte {
	b, _ := os.ReadFile(p)
	return b
}

func TestLabelsAndSwitch(t *testing.T) {
	r := newRepo(t)
	h, _ := r.Commit(base(), "", CommitOpts{})
	if err := r.Label("v1-client", "main", false); err != nil {
		t.Fatal(err)
	}
	if err := r.Label("v1-client", "main", false); err == nil {
		t.Fatal("label silently moved")
	}
	if got, _ := r.S.ResolveRev("v1-client"); got != h {
		t.Fatal("label")
	}
	if err := r.Switch("nope", false, ""); err == nil {
		t.Fatal("switched to missing branch")
	}
	if err := r.Switch("cut2", true, "v1-client"); err != nil {
		t.Fatal(err)
	}
	if b, _, _, _ := r.Head(); b != "cut2" {
		t.Fatal("head", b)
	}
	if err := r.Switch("../evil", true, "main"); err == nil {
		t.Fatal("bad branch name")
	}
}

// Take (cherry-pick) brings one version's change onto another branch and keeps
// what that branch did since; Undo (revert) takes one change back and keeps the
// edits made after it; a clip changed again since becomes a conflict, and the
// cut still plays.
func TestTakeAndUndo(t *testing.T) {
	r := newRepo(t)
	edit := func(b string, msg string, e ...tl.Edit) store.Hash {
		t.Helper()
		x, _, err := r.Load(string(tip(t, r, b)))
		if err != nil {
			t.Fatal(err)
		}
		y, err := x.Apply(e)
		if err != nil {
			t.Fatal(err)
		}
		h, err := r.Commit(y, msg, CommitOpts{Branch: b})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	if _, err := r.Commit(base(), "assembly", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Branch("agent", "main"); err != nil {
		t.Fatal(err)
	}
	trim := edit("agent", "agent: tighten c2", tl.Edit{Op: "trim", ID: "c2", Out: ptr(f(124))})
	edit("agent", "agent: rename c3", tl.Edit{Op: "rename", ID: "c3", Name: "agent title"})
	rn := edit("main", "editor: rename c1", tl.Edit{Op: "rename", ID: "c1", Name: "Cold open"})

	// take only the agent's trim: main gets it, keeps its own rename, not the agent's other change
	res, err := r.Take(string(trim), "main", "")
	if err != nil || len(res.Conflicts) > 0 {
		t.Fatalf("take: %v %+v", err, res)
	}
	m, _, _ := r.Load("main")
	if !m.Items["c2"].Out.Eq(f(124)) || m.Items["c1"].Name != "Cold open" || m.Items["c3"].Name != "c3" {
		t.Fatalf("take brought the wrong things: c2 out %v, c1 %q, c3 %q", m.Items["c2"].Out, m.Items["c1"].Name, m.Items["c3"].Name)
	}
	if _, err := r.Take(string(trim), "main", ""); err == nil || !strings.Contains(err.Error(), "nothing to take") {
		t.Fatalf("taking it twice should say there is nothing to take: %v", err)
	}

	// undo the editor's rename after more edits: the rename goes, the later trim stays
	edit("main", "editor: trim c1", tl.Edit{Op: "trim", ID: "c1", In: ptr(f(6))})
	if _, err := r.Undo(string(rn), "main", ""); err != nil {
		t.Fatal(err)
	}
	m, _, _ = r.Load("main")
	if m.Items["c1"].Name != "c1" || !m.Items["c1"].In.Eq(f(6)) || !m.Items["c2"].Out.Eq(f(124)) {
		t.Fatalf("undo: c1 %q in %v, c2 out %v", m.Items["c1"].Name, m.Items["c1"].In, m.Items["c2"].Out)
	}
	if _, err := r.Undo(string(rn), "main", ""); err == nil {
		t.Fatal("undoing it twice should say there is nothing to undo")
	}

	// undo a trim whose edge was trimmed again since: a conflict, not a silent overwrite
	tr1 := edit("main", "trim c3 a", tl.Edit{Op: "trim", ID: "c3", Out: ptr(f(240))})
	edit("main", "trim c3 b", tl.Edit{Op: "trim", ID: "c3", Out: ptr(f(236))})
	res, err = r.Undo(string(tr1), "main", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Item != "c3" {
		t.Fatalf("want one conflict on c3, got %+v", res.Conflicts)
	}
	m, c, _ := r.Load("main")
	if len(c.Conflicts) != 1 || !m.Items["c3"].Out.Eq(f(236)) { // the cut plays with the branch's latest choice
		t.Fatalf("conflict not recorded or cut changed: %d conflicts, c3 out %v", len(c.Conflicts), m.Items["c3"].Out)
	}
	if _, err := r.Take(string(trim), "main", ""); !errors.Is(err, ErrConflicts) {
		t.Fatalf("a branch with open conflicts must not take more changes: %v", err)
	}
}

func TestTakeRejectsUnresolvedSource(t *testing.T) {
	r := newRepo(t)
	if _, err := r.Commit(base(), "assembly", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alternate", "review"} {
		if _, err := r.Branch(name, "main"); err != nil {
			t.Fatal(err)
		}
	}
	ours, theirs := base(), base()
	ours.Items["c2"].Out = f(140)
	theirs.Items["c2"].Out = f(130)
	theirs.Items["c3"].Name = "alternate ending"
	if _, err := r.Commit(ours, "editor trim", CommitOpts{}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(theirs, "alternate trim and ending", CommitOpts{Branch: "alternate"}); err != nil {
		t.Fatal(err)
	}
	merged, err := r.Merge("alternate", "main", "")
	if err != nil || len(merged.Conflicts) != 1 {
		t.Fatalf("want one open conflict: %+v, %v", merged, err)
	}
	before := tip(t, r, "review")
	if _, err := r.Take(string(merged.Commit), "review", ""); !errors.Is(err, ErrConflicts) {
		t.Errorf("taking an unresolved version must report open conflicts, got %v", err)
	}
	if got := tip(t, r, "review"); got != before {
		t.Errorf("rejected take moved the destination from %s to %s", before, got)
	}
}

// The editing app's own render (its grades and effects) attaches to a version
// and plays instead of vgit's; after an edit only the pieces whose content
// changed need a new one, the rest keep playing from the app's render.
func TestMergeAppRenderState(t *testing.T) {
	r := newRepo(t)
	x := base()
	save := func(branch, state string, cut *tl.Timeline) store.Hash {
		t.Helper()
		hash, err := r.Commit(cut, "", CommitOpts{Branch: branch, AppState: &state})
		if err != nil {
			t.Fatal(err)
		}
		return hash
	}
	save("main", "original", x)
	if _, err := r.Branch("editor", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Branch("alternate", "main"); err != nil {
		t.Fatal(err)
	}
	editor := save("editor", "new grade", x)
	save("alternate", "another grade", x)
	cut := x.Clone()
	cut.Items["c1"].Name = "renamed by agent"
	save("main", "original", cut)
	merged, err := r.Merge("editor", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	mergedCut, c, err := r.Load(string(merged.Commit))
	if err != nil || c.RenderState() != "new grade" || mergedCut.Items["c1"].Name != "renamed by agent" {
		t.Fatalf("merge should keep both changes: %v (%v)", c, err)
	}
	if _, err := r.Merge("alternate", "main", ""); err == nil || tip(t, r, "main") != merged.Commit {
		t.Fatalf("divergent opaque app state must leave the tip alone: %v", err)
	}
	undone, err := r.Undo(string(editor), "main", "")
	if err != nil {
		t.Fatal(err)
	}
	undoneCut, c, err := r.Load(string(undone.Commit))
	if err != nil || c.RenderState() != "original" || undoneCut.Items["c1"].Name != "renamed by agent" {
		t.Fatalf("undo should restore only the app state: %v (%v)", c, err)
	}
}

func TestAppRenders(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	r := newRepo(t)
	d := t.TempDir()
	ff := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v %s", err, out)
		}
	}
	src, app := filepath.Join(d, "red.mov"), filepath.Join(d, "app.mov")
	ff("-f", "lavfi", "-i", "color=c=red:s=320x180:r=24:d=12", "-c:v", "libx264", "-preset", "ultrafast", src)
	ff("-f", "lavfi", "-i", "color=c=gray:s=320x180:r=24:d=8",
		"-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo", "-shortest",
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", app)
	id := r.Media.ID(src)
	x := tl.New("cut", tl.I(24))
	x.Media[id] = &tl.Media{ID: id, Rate: tl.I(24)}
	x.Lanes[0] = tl.Lane{Name: "V1", Kind: "Video"}
	for i, in := range []int64{0, 120} {
		cid := tl.ItemID(fmt.Sprint("c", i))
		x.Items[cid] = &tl.Item{ID: cid, Kind: tl.KClip, Media: id, In: f(in), Out: f(in + 96), Rate: tl.I(24)}
		x.Storyline = append(x.Storyline, cid)
	}
	h, err := r.Commit(x, "cut", CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := r.S.ReadCommit(h)
	if u, err := r.Unrendered(x, c); err != nil || len(u) != 1 || !u[0][0].IsZero() || !u[0][1].Eq(f(192)) {
		t.Fatalf("before any app render the whole 8 s should be listed: %v", u)
	}
	n, err := r.Attach(string(h), app, tl.Rat{}, "test")
	if err != nil || n != 4 {
		t.Fatalf("attach: %d pieces, %v", n, err)
	}
	if u, err := r.Unrendered(x, c); err != nil || len(u) != 0 {
		t.Fatalf("all pieces should have an app render: %v", u)
	}
	archived, err := r.RenderMedia(x, c)
	if err != nil || len(archived) != 1 {
		t.Fatalf("render assets: %v (%v)", archived, err)
	}
	var appID tl.MediaID
	for id := range archived {
		appID = id
	}
	pieces, err := r.PlayPieces(x, c)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pieces {
		if len(p.Layers) != 1 || p.Layers[0].Media != appID {
			t.Fatalf("piece at %v should play from the app render: %+v", p.Start, p.Layers)
		}
	}
	// the second clip starts a second later: only its stretch needs the app again
	y, _ := x.Apply([]tl.Edit{{Op: "trim", ID: "c1", In: ptr(f(144))}})
	yh, err := r.Commit(y, "trim", CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	yc, _ := r.S.ReadCommit(yh)
	u, err := r.Unrendered(y, yc)
	if err != nil || len(u) != 1 || !u[0][0].Eq(f(96)) || !u[0][1].Eq(f(168)) {
		t.Fatalf("only the changed clip's stretch (4 s to 7 s) should need rendering: %v", u)
	}
	pieces, err = r.PlayPieces(y, yc)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pieces {
		fromApp := p.Layers[0].Media == appID
		if fromApp != p.Start.Less(f(96)) {
			t.Fatalf("piece at %v: from app render %v; unchanged pieces keep it, changed ones do not", p.Start, fromApp)
		}
	}
}
