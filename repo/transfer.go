package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// OpenRemote requires the exact project directory so a mistyped path cannot
// silently target a repository farther up the directory tree.
func OpenRemote(path string) (*Repo, error) {
	root, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(filepath.Join(root, store.Dir))
	if errors.Is(err, os.ErrNotExist) || err == nil && !info.IsDir() {
		return nil, fmt.Errorf("%s: %w", path, store.ErrNoRepo)
	}
	if err != nil {
		return nil, err
	}
	return Open(root)
}

func lockRepositories(a, b *Repo) (func(), error) {
	ai, err := os.Stat(a.S.Path())
	if err != nil {
		return nil, err
	}
	bi, err := os.Stat(b.S.Path())
	if err != nil {
		return nil, err
	}
	if os.SameFile(ai, bi) {
		return nil, errors.New("source and destination are the same repository")
	}
	aid, err := a.S.TransferID()
	if err != nil {
		return nil, err
	}
	bid, err := b.S.TransferID()
	if err != nil {
		return nil, err
	}
	if aid == bid {
		return nil, errors.New("these folders share a repository identity; use vgit clone to create a separate checkout")
	}
	if aid > bid {
		a, b = b, a
	}
	first, err := a.S.Lock()
	if err != nil {
		return nil, err
	}
	second, err := b.S.Lock()
	if err != nil {
		first()
		return nil, err
	}
	return func() { second(); first() }, nil
}

// SyncRef transfers a branch or label from source. Branch updates must be
// fast-forwards. A label must be new or already name the same commit.
func (r *Repo) SyncRef(source *Repo, from, into string) (store.Hash, error) {
	unlock, err := lockRepositories(source, r)
	if err != nil {
		return "", err
	}
	defer unlock()
	next, err := source.S.Ref(from)
	if err != nil {
		return "", err
	}
	old, err := r.S.Ref(into)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if old != "" && old != next {
		if strings.HasPrefix(into, "labels/") {
			return "", fmt.Errorf("%s already names a different version: %w", into, store.ErrExists)
		}
		forward, err := source.S.IsAncestor(old, next)
		if err != nil {
			return "", err
		}
		if !forward {
			return "", fmt.Errorf("%s cannot move forward to %s; pull into a separate branch and merge: %w", into, short(next), store.ErrStale)
		}
	}
	if err := r.importHistory(source, []store.Hash{next}); err != nil {
		return "", err
	}
	if old != next {
		if branch, ok := strings.CutPrefix(into, "heads/"); ok {
			candidate, err := r.S.ReadCommit(next)
			if err != nil {
				return "", err
			}
			if err := r.checkIntegration(branch, &integration{candidate: candidate, base: old,
				agentRef: IsAgentBranch(strings.TrimPrefix(from, "heads/"))}, false); err != nil {
				return "", err
			}
		}
		if err := r.S.UpdateRefLocked(into, old, next); err != nil {
			return "", err
		}
	}
	return next, nil
}

// Clone publishes a new repository only after all its reachable versions and
// saved render assets are present. Camera footage and machine paths stay local.
func Clone(source *Repo, destination string) (err error) {
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	if err = os.Mkdir(destination, 0o755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(destination) // only the empty directory we reserved
		}
	}()
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".vgit-clone-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	target, err := Init(stage)
	if err != nil {
		return err
	}
	unlock, err := lockRepositories(source, target)
	if err != nil {
		return err
	}
	defer func() { unlock() }()

	refs := map[string]store.Hash{}
	var tips []store.Hash
	for _, kind := range []string{"heads", "labels"} {
		names, err := source.S.Refs(kind)
		if err != nil {
			return err
		}
		for name, tip := range names {
			refs[kind+"/"+name] = tip
			tips = append(tips, tip)
		}
	}
	if err := target.importHistory(source, tips); err != nil {
		return err
	}
	for ref, tip := range refs {
		if err := target.S.UpdateRefLocked(ref, "", tip); err != nil {
			return err
		}
	}
	branch, _, err := source.S.Head()
	if err != nil {
		return err
	}
	if err := target.S.SetHead(branch); err != nil {
		return err
	}
	policy, err := source.Policy()
	if err != nil {
		return err
	}
	// On Windows the lock file must be closed before its parent can move.
	unlock()
	unlock = func() {}
	if policy.AgentApproval {
		if err := target.SetPolicy(policy); err != nil {
			return err
		}
	}
	return os.Rename(target.S.Path(), filepath.Join(destination, store.Dir))
}

func (r *Repo) importHistory(source *Repo, tips []store.Hash) error {
	assets := map[tl.MediaID]tl.MediaID{}
	updates := map[store.Hash]map[string]play.AppPiece{}
	reviews := map[store.Hash]map[string]ReviewEvent{}
	err := r.S.ImportHistory(source.S, tips, func(c *store.Commit) error {
		events, err := source.readReview(c.Hash)
		if err != nil {
			return err
		}
		if len(events) != 0 {
			local, err := r.readReview(c.Hash)
			if err != nil {
				return err
			}
			changed := false
			for id, event := range events {
				if before, ok := local[id]; ok {
					if before != event {
						return fmt.Errorf("version %s has conflicting review event %s", short(c.Hash), id)
					}
					continue
				}
				local[id] = event
				changed = true
			}
			if changed {
				reviews[c.Hash] = local
			}
		}
		incoming, err := source.readRenders(c)
		if err != nil || len(incoming) == 0 {
			return err
		}
		if c.AppState == nil {
			// The legacy global manifest may include unrelated pieces.
			t, err := source.S.ReadTree(c.Tree)
			if err != nil {
				return err
			}
			filtered := map[string]play.AppPiece{}
			for _, piece := range play.Pieces(t) {
				key := piece.ContentHash()
				if attachment, ok := incoming[key]; ok {
					filtered[key] = attachment
				}
			}
			incoming = filtered
		}
		current, err := r.readRenders(c)
		if err != nil {
			return err
		}
		if current == nil {
			current = map[string]play.AppPiece{}
		}
		changed := false
		for key, attachment := range incoming {
			id, ok := assets[attachment.Media]
			if !ok {
				id, err = r.importRenderAsset(source, attachment.Media)
				if err != nil {
					return fmt.Errorf("version %s: %w", short(c.Hash), err)
				}
				assets[attachment.Media] = id
			}
			attachment.Media = id
			if old, ok := current[key]; ok {
				if old.Src != attachment.Src || !r.sameRenderAsset(old.Media, id) {
					return fmt.Errorf("version %s has different attachments for piece %s", short(c.Hash), key)
				}
				if old.Media == id {
					if !attachment.PinnedOnly || old.PinnedOnly {
						continue
					}
					// Matching bytes from another repository may tighten an
					// existing attachment's scope, never loosen it.
					old.PinnedOnly = true
					attachment = old
				} else {
					attachment.PinnedOnly = attachment.PinnedOnly || old.PinnedOnly
				}
			}
			current[key] = attachment
			changed = true
		}
		if changed {
			updates[c.Hash] = current
		}
		return nil
	})
	if err != nil {
		return err
	}
	for hash, events := range reviews {
		if err := r.S.WriteReviewLocked(hash, tl.Canon(events)); err != nil {
			return err
		}
	}
	for hash, manifest := range updates {
		if err := r.S.WriteRenderManifest(hash, tl.Canon(manifest), false); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repo) importRenderAsset(source *Repo, id tl.MediaID) (tl.MediaID, error) {
	if media.IsRenderAsset(id) {
		if _, err := r.Media.Locate(id); err == nil {
			return id, nil
		}
	}
	path, err := source.Media.Locate(id)
	if err != nil {
		return "", fmt.Errorf("app render %s is unavailable at the source: %w", id, err)
	}
	if media.IsURL(path) {
		return "", fmt.Errorf("archive the app render %s at the source before sharing it", id)
	}
	staged, archived, err := r.stageRenderAsset(path)
	if err != nil {
		return "", err
	}
	defer os.Remove(staged)
	if media.IsRenderAsset(id) && archived != id {
		return "", fmt.Errorf("app render %s changed during transfer", id)
	}
	return archived, r.publishRenderAsset(staged, archived)
}
