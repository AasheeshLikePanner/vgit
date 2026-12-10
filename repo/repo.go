// Package repo is vgit's porcelain: commit, branch, merge, resolve, label,
// export. Every command the CLI, the HTTP server and AI agents run goes
// through here, and every ref move is a compare-and-swap, so two people or
// agents racing on one branch can never silently overwrite each other.
package repo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/otio"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"github.com/AasheeshLikePanner/vgit/xmeml"
)

var (
	ErrNothingToCommit = errors.New("nothing to commit (timeline unchanged)")
	ErrConflicts       = errors.New("unresolved conflicts")
	ErrUpToDate        = errors.New("already up to date")
	ErrWouldOverwrite  = errors.New("file changed since vgit last wrote it")
)

type Repo struct {
	S      *store.Store
	Media  *media.Registry
	Author string
	Now    func() time.Time

	mu sync.Mutex // serialises registry saves within one process
}

func Init(dir string) (*Repo, error) {
	s, err := store.Init(dir)
	if err != nil {
		return nil, err
	}
	return open(s)
}

func Open(dir string) (*Repo, error) {
	s, err := store.Open(dir)
	if err != nil {
		return nil, err
	}
	return open(s)
}

func open(s *store.Store) (*Repo, error) {
	reg, err := media.OpenRegistry(s.Path("media.json"))
	if reg != nil {
		reg.Lock = s.Lock
	}
	if err != nil {
		return nil, err
	}
	r := &Repo{S: s, Media: reg, Now: time.Now}
	r.Author = os.Getenv("VGIT_AUTHOR")
	if r.Author == "" {
		if u, err := user.Current(); err == nil {
			r.Author = u.Username
		}
	}
	return r, nil
}

// Load returns the timeline and commit a revision points at.
func (r *Repo) Load(rev string) (*tl.Timeline, *store.Commit, error) {
	h, err := r.S.ResolveRev(rev)
	if err != nil {
		return nil, nil, err
	}
	c, err := r.S.ReadCommit(h)
	if err != nil {
		return nil, nil, err
	}
	t, err := r.S.ReadTree(c.Tree)
	return t, c, err
}

// Head returns the checked-out branch, its commit and timeline (nil before
// the first commit).
func (r *Repo) Head() (string, *store.Commit, *tl.Timeline, error) {
	b, h, err := r.S.Head()
	if err != nil || h == "" {
		return b, nil, nil, err
	}
	c, err := r.S.ReadCommit(h)
	if err != nil {
		return b, nil, nil, err
	}
	t, err := r.S.ReadTree(c.Tree)
	return b, c, t, err
}

type CommitOpts struct {
	Branch string // default: current branch
	// Expect is the commit the caller based its work on. The commit fails
	// with store.ErrStale if the branch moved since. Empty = current tip.
	Expect       store.Hash
	ExpectNone   bool // branch must not exist yet
	AllowEmpty   bool
	AppState     *string      // nil inherits the first parent's editor state
	Parents      []store.Hash // extra parents (merges)
	Conflicts    []tl.Conflict
	Warnings     []tl.SyncWarning
	keepConf     bool
	renderSource *store.Commit
	inbound      *integration
	agent        bool
	apply        bool
}

// Commit records t on a branch. With no message one is written from the
// diff ("trim_out c3 -12f, insert 2 clips; ripple -0.5s").
func (r *Repo) Commit(t *tl.Timeline, msg string, o CommitOpts) (store.Hash, error) {
	if err := t.Err(); err != nil {
		return "", err
	}
	branch := o.Branch
	if branch == "" {
		var err error
		if branch, _, err = r.S.Head(); err != nil {
			return "", err
		}
	}
	tip, err := r.S.Ref("heads/" + branch)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	expect := o.Expect
	if o.ExpectNone {
		expect = ""
		if tip != "" {
			return "", fmt.Errorf("branch %s: %w", branch, store.ErrExists)
		}
	} else if expect == "" {
		expect = tip
	} else if expect != tip {
		return "", fmt.Errorf("branch %s moved (you started from %s, it is now at %s): %w", branch, short(expect), short(tip), store.ErrStale)
	}
	var parent *tl.Timeline
	var parentC *store.Commit
	if expect != "" {
		if parentC, err = r.S.ReadCommit(expect); err != nil {
			return "", err
		}
		if parent, err = r.S.ReadTree(parentC.Tree); err != nil {
			return "", err
		}
	}
	tree, err := r.S.WriteTree(t)
	if err != nil {
		return "", err
	}
	state := parentC.RenderState()
	if o.AppState != nil {
		state = *o.AppState
	}
	stateChanged := state != parentC.RenderState()
	if parentC != nil && tree == parentC.Tree && !stateChanged && !o.AllowEmpty && len(o.Parents) == 0 {
		return "", ErrNothingToCommit
	}
	if msg == "" {
		if parent == nil {
			msg = fmt.Sprintf("first commit: %d items, %s", len(t.Items), fmtDur(t.Duration()))
		} else {
			msg = tl.Summarize(tl.Diff(parent, t))
			if stateChanged && tree == parentC.Tree {
				msg = "change editing app render state"
			}
		}
	}
	conf := o.Conflicts
	if !o.keepConf && parentC != nil && len(o.Parents) == 0 {
		// unresolved conflicts stay listed until resolved
		conf = stillOpen(parentC.Conflicts, t)
	}
	c := &store.Commit{Tree: tree, Agent: o.agent || IsAgentBranch(branch), AppState: &state, Author: r.Author, Time: r.Now(), Message: msg, Conflicts: conf, Warnings: o.Warnings}
	if expect != "" {
		c.Parents = append(c.Parents, expect)
	}
	c.Parents = append(c.Parents, o.Parents...)
	h, err := r.S.WriteCommit(c)
	if err != nil {
		return "", err
	}
	if err := r.inheritRenders(c, t, parentC, o.renderSource); err != nil {
		return "", err
	}
	if err := r.publishBranch(branch, expect, h, o.inbound, o.apply); err != nil {
		return "", err
	}
	return h, nil
}

// stillOpen drops conflicts whose item is gone.
func stillOpen(cs []tl.Conflict, t *tl.Timeline) []tl.Conflict {
	var out []tl.Conflict
	for _, c := range cs {
		if c.Item == "" || t.Items[c.Item] != nil || c.Kind == "delete_vs_modify" {
			out = append(out, c)
		}
	}
	return out
}

func short(h store.Hash) string {
	if len(h) > 10 {
		return string(h[:10])
	}
	if h == "" {
		return "(nothing)"
	}
	return string(h)
}

func fmtDur(d tl.Rat) string { return fmt.Sprintf("%.2fs", d.Float()) }

// ---- the editing app <-> vgit ----

// ReadOTIO imports an editor export against the current branch (so clip ids
// survive apps that drop metadata) and registers its media.
func (r *Repo) ReadOTIO(path string) (*tl.Timeline, error) {
	_, _, prev, err := r.Head()
	if err != nil {
		return nil, err
	}
	return r.readOTIO(path, prev)
}

func (r *Repo) readOTIO(path string, prev *tl.Timeline) (*tl.Timeline, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t, err := importTimeline(path, b, prev, r.Media)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return t, r.Media.Save()
}

func importTimeline(path string, b []byte, prev *tl.Timeline, registry *media.Registry) (*tl.Timeline, error) {
	base := filepath.Dir(path)
	identify := func(u string) tl.MediaID {
		p := media.PathOf(u)
		if !filepath.IsAbs(p) && !strings.Contains(u, "://") {
			p = filepath.Join(base, p) // relative paths are relative to the .otio file
		}
		return registry.ID(p)
	}
	if strings.EqualFold(filepath.Ext(path), ".xml") {
		return xmeml.Import(b, prev, identify)
	}
	return otio.Import(b, prev, identify)
}

type SaveOptions struct {
	AllowEmpty bool
	AppState   *string
}

type SavedEdit struct {
	Branch   string
	Commit   *store.Commit
	Timeline *tl.Timeline
}

// SaveOTIO matches clip identities against the same branch version it updates.
func (r *Repo) SaveOTIO(path, message string, options SaveOptions) (*SavedEdit, error) {
	branch, base, prev, err := r.Head()
	if err != nil {
		return nil, err
	}
	t, err := r.readOTIO(path, prev)
	if err != nil {
		return nil, err
	}
	opts := CommitOpts{Branch: branch, ExpectNone: base == nil, AllowEmpty: options.AllowEmpty, AppState: options.AppState}
	if base != nil {
		opts.Expect = base.Hash
	}
	h, err := r.Commit(t, message, opts)
	if err != nil {
		return nil, err
	}
	c, err := r.S.ReadCommit(h)
	if err != nil {
		return nil, err
	}
	return &SavedEdit{Branch: branch, Commit: c, Timeline: t}, nil
}

// Status compares the editing app's current export with the branch tip.
func (r *Repo) Status(path string) ([]tl.Change, error) {
	_, _, head, err := r.Head()
	if err != nil {
		return nil, err
	}
	t, err := r.readOTIO(path, head)
	if err != nil {
		return nil, err
	}
	if head == nil {
		head = tl.New(t.Name, t.Rate)
	}
	return tl.Diff(head, t), nil
}

type exportLog map[string]string // abs path -> sha256 of bytes vgit wrote

func (r *Repo) exports() exportLog {
	m := exportLog{}
	b, _ := os.ReadFile(r.S.Path("exports.json"))
	json.Unmarshal(b, &m)
	return m
}

func hashBytes(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Export writes a revision in the format selected by the file extension. It refuses
// to overwrite a file vgit did not write, or one changed since vgit wrote
// it (unsaved work in the app), unless force is set.
func (r *Repo) Export(rev, path string, force bool) error {
	t, _, err := r.Load(rev)
	if err != nil {
		return err
	}
	var b []byte
	if strings.EqualFold(filepath.Ext(path), ".xml") {
		b, err = xmeml.Export(t, r.Media.Locate)
	} else {
		b, err = otio.Export(t)
	}
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	unlock, err := r.S.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	log := r.exports()
	if !force {
		cur, err := os.ReadFile(abs)
		switch {
		case err == nil:
			h := hashBytes(cur)
			if h != log[abs] && h != hashBytes(b) && !r.committed(abs, cur) {
				return fmt.Errorf("%s: %w (commit it first, or use --force to discard those changes)", path, ErrWouldOverwrite)
			}
		case !errors.Is(err, os.ErrNotExist):
			return err
		}
	}
	tmp := abs + ".vgit-tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, abs); err != nil {
		os.Remove(tmp)
		return err
	}
	log[abs] = hashBytes(b)
	lb, _ := json.MarshalIndent(log, "", " ")
	return os.WriteFile(r.S.Path("exports.json"), lb, 0o644)
}

// committed reports whether the file's timeline is exactly a version still
// reachable from a branch or label, i.e. overwriting it loses nothing.
func (r *Repo) committed(path string, data []byte) bool {
	// Checkout already holds the repository lock. Classifying the existing
	// file must not save media registrations or take that lock again.
	registry, err := media.OpenRegistry(r.S.Path("media.json"))
	if err != nil {
		return false
	}
	_, _, prev, err := r.Head()
	if err != nil {
		return false
	}
	t, err := importTimeline(path, data, prev, registry)
	if err != nil {
		return false
	}
	h, err := r.S.TreeHash(t)
	if err != nil {
		return false
	}
	found := false
	r.S.Reachable(func(c *store.Commit) bool { found = c.Tree == h; return found })
	return found
}

// ---- branches, labels ----

func (r *Repo) Branch(name, from string) (store.Hash, error) {
	h, err := r.S.ResolveRev(from)
	if err != nil {
		return "", err
	}
	return h, r.S.UpdateRef("heads/"+name, "", h)
}

func (r *Repo) DeleteBranch(name string) error {
	cur, _, err := r.S.Head()
	if err != nil {
		return err
	}
	if cur == name {
		return fmt.Errorf("cannot delete the checked-out branch %s", name)
	}
	h, err := r.S.Ref("heads/" + name)
	if err != nil {
		return err
	}
	return r.S.UpdateRef("heads/"+name, h, "")
}

// Switch makes branch the current one (it must exist, unless create).
func (r *Repo) Switch(branch string, create bool, from string) error {
	if create {
		if _, err := r.Branch(branch, from); err != nil {
			return err
		}
	} else if _, err := r.S.Ref("heads/" + branch); err != nil {
		return err
	}
	return r.S.SetHead(branch)
}

func (r *Repo) Label(name, rev string, move bool) error {
	h, err := r.S.ResolveRev(rev)
	if err != nil {
		return err
	}
	old := store.Hash("")
	if move {
		old, _ = r.S.Ref("labels/" + name)
	}
	return r.S.UpdateRef("labels/"+name, old, h)
}

// ---- merge ----

type MergeResult struct {
	Commit      store.Hash
	FastForward bool
	Conflicts   []tl.Conflict
	Warnings    []tl.SyncWarning
	Changes     []tl.Change // what theirs brought into ours
}

// Merge merges rev into branch (default current) and commits the result,
// conflicts included, as data on the commit. Provisional values are ours,
// so the merged timeline always plays.
func (r *Repo) Merge(rev, branch, msg string) (*MergeResult, error) {
	if rev == "" {
		return nil, errors.New("merge what? name a branch, label or commit")
	}
	if branch == "" {
		var err error
		if branch, _, err = r.S.Head(); err != nil {
			return nil, err
		}
	}
	ours, err := r.S.Ref("heads/" + branch)
	if err != nil {
		return nil, err
	}
	theirs, err := r.S.ResolveRev(rev)
	if err != nil {
		return nil, err
	}
	oc, err := r.S.ReadCommit(ours)
	if err != nil {
		return nil, err
	}
	tc, err := r.S.ReadCommit(theirs)
	if err != nil {
		return nil, err
	}
	if len(oc.Conflicts) > 0 {
		return nil, fmt.Errorf("%s has %d %w: resolve them before merging again", branch, len(oc.Conflicts), ErrConflicts)
	}
	if len(tc.Conflicts) > 0 {
		return nil, fmt.Errorf("%s has %d %w: resolve them there first", rev, len(tc.Conflicts), ErrConflicts)
	}
	if ok, err := r.S.IsAncestor(theirs, ours); err != nil {
		return nil, err
	} else if ok {
		return nil, ErrUpToDate
	}
	ot, err := r.S.ReadTree(oc.Tree)
	if err != nil {
		return nil, err
	}
	tt, err := r.S.ReadTree(tc.Tree)
	if err != nil {
		return nil, err
	}
	inbound := &integration{candidate: tc, base: ours, agentRef: IsAgentBranch(rev)}
	if ok, err := r.S.IsAncestor(ours, theirs); err != nil {
		return nil, err
	} else if ok {
		if err := r.publishBranch(branch, ours, theirs, inbound, false); err != nil {
			return nil, err
		}
		return &MergeResult{Commit: theirs, FastForward: true, Changes: tl.Diff(ot, tt)}, nil
	}
	bh, err := r.S.MergeBase(ours, theirs)
	if err != nil {
		return nil, err
	}
	base := tl.New(ot.Name, ot.Rate)
	base.Lanes = map[int]tl.Lane{}
	var bc *store.Commit
	if bh != "" {
		bc, err = r.S.ReadCommit(bh)
		if err != nil {
			return nil, err
		}
		if base, err = r.S.ReadTree(bc.Tree); err != nil {
			return nil, err
		}
	}
	state, err := mergeRenderState(bc.RenderState(), oc.RenderState(), tc.RenderState())
	if err != nil {
		return nil, err
	}
	m := tl.Merge(base, ot, tt)
	if msg == "" {
		msg = fmt.Sprintf("merge %s into %s", rev, branch)
		if n := len(m.Conflicts); n > 0 {
			msg += fmt.Sprintf(" (%d conflicts)", n)
		}
	}
	h, err := r.Commit(m.T, msg, CommitOpts{Branch: branch, Expect: ours, Parents: []store.Hash{theirs},
		Conflicts: m.Conflicts, Warnings: m.Warnings, keepConf: true, AllowEmpty: true, AppState: &state, renderSource: tc, inbound: inbound})
	if err != nil {
		return nil, err
	}
	return &MergeResult{Commit: h, Conflicts: m.Conflicts, Warnings: m.Warnings, Changes: tl.Diff(ot, m.T)}, nil
}

// Resolve settles conflicts on the branch tip ("all" = every one) by taking
// ours, theirs or base, and commits.
func (r *Repo) Resolve(branch, id, choice string) (store.Hash, []tl.Conflict, error) {
	return r.ResolveAt(branch, id, choice, "")
}

// ResolveAt requires the version the reviewer saw when expect is given.
func (r *Repo) ResolveAt(branch, id, choice string, expect store.Hash) (store.Hash, []tl.Conflict, error) {
	if branch == "" {
		var err error
		if branch, _, err = r.S.Head(); err != nil {
			return "", nil, err
		}
	}
	tip, err := r.S.Ref("heads/" + branch)
	if err != nil {
		return "", nil, err
	}
	if expect != "" && tip != expect {
		return "", nil, fmt.Errorf("the branch moved since you opened this decision: %w", store.ErrStale)
	}
	c, err := r.S.ReadCommit(tip)
	if err != nil {
		return "", nil, err
	}
	t, err := r.S.ReadTree(c.Tree)
	if err != nil {
		return "", nil, err
	}
	if len(c.Conflicts) == 0 {
		return "", nil, fmt.Errorf("no conflicts on %s", branch)
	}
	var left []tl.Conflict
	n := 0
	for _, cf := range c.Conflicts {
		if id == "all" || cf.ID == id || strings.HasPrefix(cf.ID, id) && len(id) >= 4 {
			if err := t.Resolve(cf, choice); err != nil {
				return "", nil, err
			}
			n++
			continue
		}
		left = append(left, cf)
	}
	if n == 0 {
		return "", c.Conflicts, fmt.Errorf("no conflict %q on %s", id, branch)
	}
	msg := fmt.Sprintf("resolve %d conflict(s) with %s", n, choice)
	h, err := r.Commit(t, msg, CommitOpts{Branch: branch, Expect: tip, Conflicts: left, keepConf: true, AllowEmpty: true})
	return h, left, err
}

// Apply runs edits on a branch for an agent or script: it loads the commit
// the caller saw (expect), applies the edits all-or-nothing, and commits only
// if the branch has not moved. Nothing is half-applied, nothing overwritten.
func (r *Repo) Apply(branch string, expect store.Hash, edits []tl.Edit, msg string) (store.Hash, []tl.Change, error) {
	c, err := r.S.ReadCommit(expect)
	if err != nil {
		return "", nil, err
	}
	t, err := r.S.ReadTree(c.Tree)
	if err != nil {
		return "", nil, err
	}
	nt, err := t.Apply(edits)
	if err != nil {
		return "", nil, err
	}
	h, err := r.Commit(nt, msg, CommitOpts{Branch: branch, Expect: expect, agent: true, apply: true})
	if err != nil {
		return "", nil, err
	}
	return h, tl.Diff(t, nt), nil
}

// Branches lists branches with their tips, sorted.
func (r *Repo) Branches() ([]string, map[string]store.Hash, error) {
	m, err := r.S.Refs("heads")
	var names []string
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, m, err
}

// Preview answers "what would this version look like if conflict id were
// decided as choice?" without deciding it. The answer is a commit no branch
// points at (gc removes it in time), so it plays and renders like any other
// version. Its time is its parent's, so the same question always gives the
// same commit and its renders are reused. The other conflicts stay open in it.
func (r *Repo) Preview(rev, id, choice string) (store.Hash, tl.Conflict, error) {
	switch choice {
	case "ours", "theirs", "base":
	default:
		return "", tl.Conflict{}, fmt.Errorf("choice must be ours, theirs or base, not %q", choice)
	}
	h, err := r.S.ResolveRev(rev)
	if err != nil {
		return "", tl.Conflict{}, err
	}
	c, err := r.S.ReadCommit(h)
	if err != nil {
		return "", tl.Conflict{}, err
	}
	t, err := r.S.ReadTree(c.Tree)
	if err != nil {
		return "", tl.Conflict{}, err
	}
	var cf *tl.Conflict
	var others []tl.Conflict
	for i := range c.Conflicts {
		x := c.Conflicts[i]
		if cf == nil && (x.ID == id || len(id) >= 4 && strings.HasPrefix(x.ID, id)) {
			cf = &x
			continue
		}
		others = append(others, x)
	}
	if cf == nil {
		return "", tl.Conflict{}, fmt.Errorf("version %s has no conflict %q (vgit conflicts lists them)", short(h), id)
	}
	if err := t.Resolve(*cf, choice); err != nil {
		return "", *cf, fmt.Errorf("%s alone cannot be chosen for this one: %w (decide the related conflict first)", choice, err)
	}
	if err := t.Err(); err != nil {
		return "", *cf, fmt.Errorf("%s alone cannot be chosen for this one: %w (decide the related conflict first)", choice, err)
	}
	tree, err := r.S.WriteTree(t)
	if err != nil {
		return "", *cf, err
	}
	state := c.RenderState()
	preview := &store.Commit{Tree: tree, Parents: []store.Hash{h}, Author: "vgit preview", Time: c.Time, AppState: &state,
		Message: fmt.Sprintf("preview: %s for %s", choice, cf.ID), Conflicts: others, Warnings: c.Warnings}
	p, err := r.S.WriteCommit(preview)
	if err == nil {
		err = r.inheritRenders(preview, t, c)
	}
	return p, *cf, err
}

// Take applies one version's change onto a branch (git's cherry-pick): what
// rev changed relative to its parent is merged into the branch tip. Undo is
// the reverse (git's revert): it takes back what rev changed. Both are a
// three-way merge, so a clip changed since then is kept and a real
// disagreement becomes a conflict on the commit, and the cut still plays.
func (r *Repo) Take(rev, branch, msg string) (*MergeResult, error) {
	return r.applyChange(rev, branch, msg, false)
}

func (r *Repo) Undo(rev, branch, msg string) (*MergeResult, error) {
	return r.applyChange(rev, branch, msg, true)
}

func (r *Repo) applyChange(rev, branch, msg string, undo bool) (*MergeResult, error) {
	verb := "take"
	if undo {
		verb = "undo"
	}
	if rev == "" {
		return nil, fmt.Errorf("%s which version? name a commit, branch or label", verb)
	}
	if branch == "" {
		var err error
		if branch, _, err = r.S.Head(); err != nil {
			return nil, err
		}
	}
	tip, err := r.S.Ref("heads/" + branch)
	if err != nil {
		return nil, err
	}
	h, err := r.S.ResolveRev(rev)
	if err != nil {
		return nil, err
	}
	c, err := r.S.ReadCommit(h)
	if err != nil {
		return nil, err
	}
	if len(c.Parents) == 0 {
		return nil, fmt.Errorf("%s is the first version: there is no change in it to %s", short(h), verb)
	}
	tc, err := r.S.ReadCommit(tip)
	if err != nil {
		return nil, err
	}
	if len(tc.Conflicts) > 0 {
		return nil, fmt.Errorf("%s has %d %w: resolve them first", branch, len(tc.Conflicts), ErrConflicts)
	}
	if !undo {
		if len(c.Conflicts) > 0 {
			return nil, fmt.Errorf("source version %s has %d %w: resolve them on the source branch first", short(h), len(c.Conflicts), ErrConflicts)
		}
		if ok, err := r.S.IsAncestor(h, tip); err != nil {
			return nil, err
		} else if ok {
			return nil, fmt.Errorf("%s is already in %s: nothing to take", short(h), branch)
		}
	}
	pc, err := r.S.ReadCommit(c.Parents[0]) // a merge's change is relative to the branch it merged into
	if err != nil {
		return nil, err
	}
	before, err := r.S.ReadTree(pc.Tree)
	if err != nil {
		return nil, err
	}
	after, err := r.S.ReadTree(c.Tree)
	if err != nil {
		return nil, err
	}
	ours, err := r.S.ReadTree(tc.Tree)
	if err != nil {
		return nil, err
	}
	base, theirs := before, after
	baseState, theirState := pc.RenderState(), c.RenderState()
	renderSource := c
	if undo {
		base, theirs = after, before
		baseState, theirState = theirState, baseState
		renderSource = pc
	}
	state, err := mergeRenderState(baseState, tc.RenderState(), theirState)
	if err != nil {
		return nil, err
	}
	m := tl.Merge(base, ours, theirs)
	ch := tl.Diff(ours, m.T)
	if len(ch) == 0 && len(m.Conflicts) == 0 && state == tc.RenderState() {
		if undo {
			return nil, fmt.Errorf("%s already has none of what %s changed: nothing to undo", branch, short(h))
		}
		return nil, fmt.Errorf("%s already has what %s changed: nothing to take", branch, short(h))
	}
	if msg == "" {
		msg = fmt.Sprintf("%s %s: %s", verb, short(h), c.Message)
		if n := len(m.Conflicts); n > 0 {
			msg += fmt.Sprintf(" (%d conflicts)", n)
		}
	}
	var inbound *integration
	agent := false
	if !undo {
		inbound = &integration{candidate: c, base: pc.Hash, agentRef: IsAgentBranch(rev)}
		agent, err = r.S.IntroducesAgentEdit(pc.Hash, c.Hash)
		if err != nil {
			return nil, err
		}
		agent = agent || inbound.agentRef
	}
	nh, err := r.Commit(m.T, msg, CommitOpts{Branch: branch, Expect: tip, Conflicts: m.Conflicts, Warnings: m.Warnings, keepConf: true, AllowEmpty: true, AppState: &state, renderSource: renderSource, inbound: inbound, agent: agent})
	if err != nil {
		return nil, err
	}
	return &MergeResult{Commit: nh, Conflicts: m.Conflicts, Warnings: m.Warnings, Changes: ch}, nil
}

// Native state is opaque, so only a one-sided change or agreement can merge
// without asking the editor to reconcile the native settings.
func mergeRenderState(base, ours, theirs string) (string, error) {
	switch {
	case ours == theirs || theirs == base:
		return ours, nil
	case ours == base:
		return theirs, nil
	default:
		return "", errors.New("both sides changed the editing app render state; reconcile the native settings in the editing app")
	}
}
