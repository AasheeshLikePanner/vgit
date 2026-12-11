package repo

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

var ErrApprovalRequired = errors.New("agent changes need review approval")

type Policy struct {
	AgentApproval bool `json:"agent_approval"`
}

func IsAgentBranch(branch string) bool {
	return strings.HasPrefix(branch, "agent/") && store.CheckRefName("heads/"+branch) == nil
}

func (r *Repo) Policy() (Policy, error) {
	var policy Policy
	b, err := os.ReadFile(r.S.Path("policy.json"))
	if errors.Is(err, os.ErrNotExist) {
		return policy, nil
	}
	if err != nil {
		return policy, err
	}
	if err := json.Unmarshal(b, &policy); err != nil {
		return Policy{}, fmt.Errorf("repository policy: %w: %v", store.ErrCorrupt, err)
	}
	return policy, nil
}

func (r *Repo) SetPolicy(policy Policy) error {
	return r.S.WritePolicy(tl.Canon(policy))
}

type integration struct {
	candidate    *store.Commit
	base         store.Hash
	agentRef     bool
	sourceBranch string
	review       *MergeReview
}

// The caller holds the same lock that protects changes to refs, renders and
// review decisions. Approval and publication therefore use one snapshot.
func (r *Repo) checkIntegration(branch string, inbound *integration, apply bool) error {
	if IsAgentBranch(branch) || inbound == nil && !apply {
		return nil
	}
	policy, err := r.Policy()
	if err != nil || !policy.AgentApproval {
		return err
	}
	if apply {
		return fmt.Errorf("%w: propose edits on an agent/ branch first", ErrApprovalRequired)
	}
	if !inbound.agentRef {
		agent, err := r.S.IntroducesAgentEdit(inbound.base, inbound.candidate.Hash)
		if err != nil || !agent {
			return err
		}
	}
	c := inbound.candidate
	t, err := r.S.ReadTree(c.Tree)
	if err != nil {
		return err
	}
	pieces, err := r.PlayPieces(t, c)
	if err != nil {
		return err
	}
	blocker, err := r.approvalBlocker(t, c, pieces)
	if err != nil {
		return err
	}
	if blocker != "" {
		return fmt.Errorf("%w: %s", ErrApprovalRequired, blocker)
	}
	events, err := r.readReview(c.Hash)
	if err != nil {
		return err
	}
	fingerprint := play.PieceFingerprint(pieces)
	for _, e := range approvalEvents(events) {
		if e.Kind == "approve" && e.Fingerprint == fingerprint {
			return nil
		}
	}
	return fmt.Errorf("%w: approve playback of %s in Review version before bringing it into %s", ErrApprovalRequired, short(c.Hash), branch)
}

func (r *Repo) publishBranch(branch string, old, next store.Hash, inbound *integration, apply bool) error {
	if inbound == nil && !apply {
		return r.S.UpdateRef("heads/"+branch, old, next)
	}
	unlock, err := r.S.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	if inbound != nil && inbound.review != nil {
		source, err := r.S.Ref("heads/" + inbound.sourceBranch)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if source != inbound.review.Source {
			return fmt.Errorf("the incoming branch changed since the merge preview: %w", store.ErrStale)
		}
		c, err := r.S.ReadCommit(next)
		if err != nil {
			return err
		}
		t, err := r.S.ReadTree(c.Tree)
		if err != nil {
			return err
		}
		pieces, err := r.PlayPieces(t, c)
		if err != nil {
			return err
		}
		if mergeResultKey(c) != inbound.review.Result || play.PieceFingerprint(pieces) != inbound.review.Playback {
			return fmt.Errorf("the merged cut changed since the preview: %w", store.ErrStale)
		}
	}
	if err := r.checkIntegration(branch, inbound, apply); err != nil {
		return err
	}
	return r.S.UpdateRefLocked("heads/"+branch, old, next)
}
