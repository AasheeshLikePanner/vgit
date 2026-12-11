package repo

import (
	"errors"
	"fmt"

	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

type MergeResult struct {
	Commit      store.Hash
	FastForward bool
	Conflicts   []tl.Conflict
	Warnings    []tl.SyncWarning
	Changes     []tl.Change // what theirs brought into ours
}

// MergeReview identifies the input versions and playable output the editor saw.
type MergeReview struct {
	Source      store.Hash `json:"source"`
	Destination store.Hash `json:"destination"`
	Result      string     `json:"result"`
	Playback    string     `json:"playback"`
}

func mergeResultKey(c *store.Commit) string {
	return hashBytes(tl.Canon(struct {
		Tree      store.Hash
		State     string
		Conflicts []tl.Conflict    `json:"conflicts,omitempty"`
		Warnings  []tl.SyncWarning `json:"warnings,omitempty"`
	}{c.Tree, c.RenderState(), c.Conflicts, c.Warnings}))
}

type MergePreview struct {
	MergeResult
	Review MergeReview `json:"review"`
}

type mergePlan struct {
	ours, theirs *store.Commit
	timeline     *tl.Timeline
	state        string
	result       MergeResult
}

// Merge combines a revision with a branch. Conflicts stay on the result, with
// destination values provisionally keeping the merged timeline playable.
func (r *Repo) Merge(rev, branch, msg string) (*MergeResult, error) {
	return r.merge(rev, branch, msg, nil)
}

// MergeReviewed publishes the merge only while both named branches and the
// output playback still match the editor's preview.
func (r *Repo) MergeReviewed(from, into, msg string, review MergeReview) (*MergeResult, error) {
	if review.Source == "" || review.Destination == "" || review.Result == "" || review.Playback == "" {
		return nil, errors.New("both versions and the complete merge preview are required")
	}
	return r.merge(from, into, msg, &review)
}

func (r *Repo) merge(rev, branch, msg string, review *MergeReview) (*MergeResult, error) {
	branch, err := r.mergeTarget(branch)
	if err != nil {
		return nil, err
	}
	plan, err := r.planMerge(rev, branch, review != nil, review)
	if err != nil {
		return nil, err
	}
	ours, theirs := plan.ours.Hash, plan.theirs.Hash
	inbound := &integration{candidate: plan.theirs, base: ours, agentRef: IsAgentBranch(rev)}
	if review != nil {
		inbound.sourceBranch = rev
		inbound.review = review
	}
	res := &plan.result
	if res.FastForward {
		if err := r.publishBranch(branch, ours, theirs, inbound, false); err != nil {
			return nil, err
		}
		res.Commit = theirs
		return res, nil
	}
	if msg == "" {
		msg = fmt.Sprintf("merge %s into %s", rev, branch)
		if n := len(res.Conflicts); n > 0 {
			msg += fmt.Sprintf(" (%d conflicts)", n)
		}
	}
	res.Commit, err = r.Commit(plan.timeline, msg, CommitOpts{Branch: branch, Expect: ours, Parents: []store.Hash{theirs},
		Conflicts: res.Conflicts, Warnings: res.Warnings, keepConf: true, AllowEmpty: true,
		AppState: &plan.state, renderSource: plan.theirs, inbound: inbound})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// PreviewMerge calculates the same result as Merge and stores a detached
// version for playback. Neither branch is updated.
func (r *Repo) PreviewMerge(from, into string) (*MergePreview, error) {
	into, err := r.mergeTarget(into)
	if err != nil {
		return nil, err
	}
	plan, err := r.planMerge(from, into, true, nil)
	if err != nil {
		return nil, err
	}
	version := plan.theirs
	if !plan.result.FastForward {
		if err := plan.timeline.Err(); err != nil {
			return nil, err
		}
		tree, err := r.S.WriteTree(plan.timeline)
		if err != nil {
			return nil, err
		}
		renders, err := r.inheritedRenders(plan.state, plan.timeline, plan.ours, plan.theirs)
		if err != nil {
			return nil, err
		}
		manifest := tl.Canon(renders)
		version = &store.Commit{Tree: tree, Parents: []store.Hash{plan.ours.Hash, plan.theirs.Hash},
			Author: "vgit preview", Time: plan.ours.Time, Message: "merge preview " + hashBytes(manifest),
			AppState: &plan.state, Conflicts: plan.result.Conflicts, Warnings: plan.result.Warnings}
		if _, err := r.S.WriteCommit(version); err != nil {
			return nil, err
		}
		if len(renders) > 0 {
			if err := r.S.WriteRenderManifest(version.Hash, manifest, true); err != nil {
				return nil, err
			}
		}
	}
	pieces, err := r.PlayPieces(plan.timeline, version)
	if err != nil {
		return nil, err
	}
	plan.result.Commit = version.Hash
	return &MergePreview{MergeResult: plan.result,
		Review: MergeReview{Source: plan.theirs.Hash, Destination: plan.ours.Hash, Result: mergeResultKey(version),
			Playback: play.PieceFingerprint(pieces)}}, nil
}

func (r *Repo) mergeTarget(branch string) (string, error) {
	if branch != "" {
		return branch, nil
	}
	branch, _, err := r.S.Head()
	return branch, err
}

func (r *Repo) planMerge(rev, branch string, namedSource bool, review *MergeReview) (*mergePlan, error) {
	if rev == "" {
		return nil, errors.New("merge what? name a branch, label or commit")
	}
	ours, err := r.S.Ref("heads/" + branch)
	if review != nil && errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("the destination branch was removed since the merge preview: %w", store.ErrStale)
	}
	if err != nil {
		return nil, err
	}
	var theirs store.Hash
	if namedSource {
		theirs, err = r.S.Ref("heads/" + rev)
	} else {
		theirs, err = r.S.ResolveRev(rev)
	}
	if review != nil && errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("the incoming branch was removed since the merge preview: %w", store.ErrStale)
	}
	if err != nil {
		return nil, err
	}
	if review != nil && (ours != review.Destination || theirs != review.Source) {
		return nil, fmt.Errorf("a branch changed since the merge preview: %w", store.ErrStale)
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
	plan := &mergePlan{ours: oc, theirs: tc}
	if ok, err := r.S.IsAncestor(ours, theirs); err != nil {
		return nil, err
	} else if ok {
		plan.timeline = tt
		plan.result = MergeResult{FastForward: true, Changes: tl.Diff(ot, tt)}
		return plan, nil
	}
	bh, err := r.S.MergeBase(ours, theirs)
	if err != nil {
		return nil, err
	}
	base := tl.New(ot.Name, ot.Rate)
	var bc *store.Commit
	if bh != "" {
		bc, err = r.S.ReadCommit(bh)
		if err != nil {
			return nil, err
		}
		base, err = r.S.ReadTree(bc.Tree)
		if err != nil {
			return nil, err
		}
	}
	plan.state, err = mergeRenderState(bc.RenderState(), oc.RenderState(), tc.RenderState())
	if err != nil {
		return nil, err
	}
	m := tl.Merge(base, ot, tt)
	plan.timeline = m.T
	plan.result = MergeResult{Conflicts: m.Conflicts, Warnings: m.Warnings, Changes: tl.Diff(ot, m.T)}
	return plan, nil
}
