package repo

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// ReviewEvent is immutable so separate checkouts can combine review activity.
type ReviewEvent struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Author      string    `json:"author"`
	Time        time.Time `json:"time"`
	Frame       int64     `json:"frame"`
	Text        string    `json:"text,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
}

type Review struct {
	Commit      store.Hash    `json:"commit"`
	Fingerprint string        `json:"fingerprint"`
	Author      string        `json:"author"`
	Notes       []ReviewEvent `json:"notes"`
	Approvals   []ReviewEvent `json:"approvals"`
	CanApprove  bool          `json:"can_approve"`
	Blocker     string        `json:"approval_blocker,omitempty"`
}

type ReviewChange struct {
	Kind   string `json:"kind"`
	Frame  int64  `json:"frame"`
	Text   string `json:"text"`
	Expect string `json:"expect"`
}

func (r *Repo) readReview(h store.Hash) (map[string]ReviewEvent, error) {
	events := map[string]ReviewEvent{}
	b, err := os.ReadFile(r.S.Path("reviews", string(h)+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return events, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &events); err != nil {
		return nil, fmt.Errorf("review %s: %w: %v", short(h), store.ErrCorrupt, err)
	}
	if events == nil {
		events = map[string]ReviewEvent{}
	}
	return events, nil
}

func approvalEvents(events map[string]ReviewEvent) map[string]ReviewEvent {
	latest := map[string]ReviewEvent{}
	for _, e := range events {
		if e.Kind != "approve" && e.Kind != "revoke" {
			continue
		}
		old, ok := latest[e.Author]
		if !ok || old.Time.Before(e.Time) || old.Time.Equal(e.Time) && old.ID < e.ID {
			latest[e.Author] = e
		}
	}
	return latest
}

func reviewView(c *store.Commit, author, fingerprint, blocker string, events map[string]ReviewEvent) Review {
	view := Review{Commit: c.Hash, Fingerprint: fingerprint, Author: author,
		Notes: []ReviewEvent{}, Approvals: []ReviewEvent{}, CanApprove: blocker == "", Blocker: blocker}
	for _, e := range events {
		if e.Kind == "note" {
			view.Notes = append(view.Notes, e)
		}
	}
	for _, e := range approvalEvents(events) {
		if e.Kind == "approve" {
			view.Approvals = append(view.Approvals, e)
		}
	}
	slices.SortFunc(view.Notes, func(a, b ReviewEvent) int {
		if a.Frame < b.Frame {
			return -1
		}
		if a.Frame > b.Frame {
			return 1
		}
		if order := a.Time.Compare(b.Time); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	slices.SortFunc(view.Approvals, func(a, b ReviewEvent) int { return strings.Compare(a.Author, b.Author) })
	return view
}

func (r *Repo) reviewSnapshot(rev string) (*tl.Timeline, *store.Commit, []*play.Piece, error) {
	t, c, err := r.Load(rev)
	if err != nil {
		return nil, nil, nil, err
	}
	pieces, err := r.PlayPieces(t, c)
	return t, c, pieces, err
}

func (r *Repo) approvalBlocker(t *tl.Timeline, c *store.Commit, pieces []*play.Piece) (string, error) {
	if len(c.Conflicts) != 0 {
		return "Resolve decisions before approving", nil
	}
	if len(pieces) == 0 {
		return "There is no playback to approve", nil
	}
	if c.RenderState() != "" {
		pending, err := r.Unrendered(t, c)
		if err != nil {
			return "", err
		}
		if len(pending) != 0 {
			return "Attach the remaining editor renders before approving", nil
		}
	}
	return "", nil
}

func (r *Repo) Review(rev string) (Review, error) {
	t, c, pieces, err := r.reviewSnapshot(rev)
	if err != nil {
		return Review{}, err
	}
	events, err := r.readReview(c.Hash)
	if err != nil {
		return Review{}, err
	}
	blocker, err := r.approvalBlocker(t, c, pieces)
	if err != nil {
		return Review{}, err
	}
	return reviewView(c, r.Author, play.PieceFingerprint(pieces), blocker, events), nil
}

// RecordReview updates a fixed version. Approval is conditional on the exact
// playback manifest the reviewer saw, including any attached app frames.
func (r *Repo) RecordReview(rev string, change ReviewChange) (Review, error) {
	unlock, err := r.S.Lock()
	if err != nil {
		return Review{}, err
	}
	defer unlock()
	t, c, pieces, err := r.reviewSnapshot(rev)
	if err != nil {
		return Review{}, err
	}
	if string(c.Hash) != rev {
		return Review{}, errors.New("review changes require a full version hash")
	}
	events, err := r.readReview(c.Hash)
	if err != nil {
		return Review{}, err
	}
	key := play.PieceFingerprint(pieces)
	blocker, err := r.approvalBlocker(t, c, pieces)
	if err != nil {
		return Review{}, err
	}
	now := r.Now().UTC()
	event := ReviewEvent{ID: rand.Text(), Kind: change.Kind, Author: r.Author, Time: now}
	switch change.Kind {
	case "note":
		event.Text = strings.TrimSpace(change.Text)
		if event.Text == "" || len(event.Text) > 4000 {
			return Review{}, errors.New("write a note between 1 and 4000 bytes")
		}
		if len(pieces) == 0 || change.Frame < 0 {
			return Review{}, errors.New("note frame is outside this version")
		}
		last := pieces[len(pieces)-1]
		end := last.Start.Add(last.Dur)
		if float64(change.Frame) > end.Float()*t.Rate.Float()+1 || !tl.I(change.Frame).Div(t.Rate).Less(end) {
			return Review{}, errors.New("note frame is outside this version")
		}
		event.Frame = change.Frame
	case "approve", "revoke":
		if change.Kind == "approve" {
			if len(c.Conflicts) != 0 {
				return Review{}, fmt.Errorf("resolve this version's decisions before approving it: %w", ErrConflicts)
			}
			if change.Expect != key {
				return Review{}, fmt.Errorf("playback changed; reload before approving: %w", store.ErrStale)
			}
			if blocker != "" {
				return Review{}, fmt.Errorf("%w: %s", ErrApprovalRequired, blocker)
			}
			event.Fingerprint = key
		}
		previous, ok := approvalEvents(events)[r.Author]
		if ok && previous.Kind == event.Kind && previous.Fingerprint == event.Fingerprint {
			return reviewView(c, r.Author, key, blocker, events), nil
		}
		if ok && !previous.Time.Before(now) {
			event.Time = previous.Time.Add(time.Nanosecond)
		}
	default:
		return Review{}, errors.New("review action must be note, approve, or revoke")
	}
	events[event.ID] = event
	if err := r.S.WriteReviewLocked(c.Hash, tl.Canon(events)); err != nil {
		return Review{}, err
	}
	return reviewView(c, r.Author, key, blocker, events), nil
}
