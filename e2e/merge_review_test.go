package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestReviewedMergeRejectsChangedBranchTips(t *testing.T) {
	film, err := filepath.Abs("../demo/media/base.mp4")
	if err != nil {
		t.Fatal(err)
	}
	s := sh{t, t.TempDir()}
	cut := timeline(track("V1", "Video", clip("opening", film, 0, 48), clip("ending", film, 48, 48)))
	if err := os.WriteFile(filepath.Join(s.dir, "cut.otio"), cut, 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("save", "-m", "shared cut")
	s.vgit("branch", "proposal")

	read := func(rev string) (store.Hash, *tl.Timeline) {
		t.Helper()
		var version struct {
			Hash     store.Hash
			Timeline *tl.Timeline
		}
		if err := json.Unmarshal([]byte(s.vgit("show", rev, "-json")), &version); err != nil {
			t.Fatal(err)
		}
		return version.Hash, version.Timeline
	}
	edit := func(branch string, change tl.Edit) {
		t.Helper()
		tip, _ := read(branch)
		data, err := json.Marshal([]tl.Edit{change})
		if err != nil {
			t.Fatal(err)
		}
		if out, err := s.stdin(string(data), "apply", "-branch", branch, "-expect", string(tip)); err != nil {
			t.Fatalf("apply: %v: %s", err, out)
		}
	}
	_, original := read("HEAD")
	first, second := original.Storyline[0], original.Storyline[1]
	edit("main", tl.Edit{Op: "rename", ID: first, Name: "editor opening"})
	previewFile := filepath.Join(s.dir, "preview.json")
	preview := func() repo.MergePreview {
		t.Helper()
		data := []byte(s.vgit("merge", "proposal", "-preview", "-json"))
		if err := os.WriteFile(previewFile, data, 0o644); err != nil {
			t.Fatal(err)
		}
		var result repo.MergePreview
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	reject := func() {
		t.Helper()
		before, _ := read("HEAD")
		if out, err := s.try("merge", "proposal", "-review", previewFile); err == nil || !strings.Contains(out, "changed since the merge preview") {
			t.Fatalf("expected stale review: %v: %s", err, out)
		}
		if after, _ := read("HEAD"); before != after {
			t.Fatalf("stale review advanced main from %s to %s", before, after)
		}
	}
	edit("proposal", tl.Edit{Op: "rename", ID: second, Name: "proposal ending"})
	preview()
	edit("proposal", tl.Edit{Op: "rename", ID: second, Name: "newer proposal ending"})
	reject()
	preview()
	edit("main", tl.Edit{Op: "rename", ID: first, Name: "newer editor opening"})
	reject()

	before, _ := read("HEAD")
	plan := preview()
	if after, _ := read("HEAD"); after != before || plan.Commit == before {
		t.Fatalf("preview must be detached: tip %s, preview %s", after, plan.Commit)
	}
	s.vgit("merge", "proposal", "-review", previewFile)
	_, merged := read("HEAD")
	if merged.Items[first].Name != "newer editor opening" || merged.Items[second].Name != "newer proposal ending" {
		t.Fatalf("reviewed merge lost a change: %+v", merged.Items)
	}
	if diff := strings.TrimSpace(s.vgit("diff", string(plan.Commit), "HEAD", "-json")); diff != "null" && diff != "[]" {
		t.Fatalf("published cut differs from the preview: %s", diff)
	}
	s.vgit("fsck")
}

// A merge reviewed with its conflicts decided lands with those decisions: the
// preview plays the chosen cut, and applying it commits exactly that cut with
// no conflicts left. A choice for a conflict this merge doesn't have is refused.
func TestReviewedMergeSavesChoices(t *testing.T) {
	film, err := filepath.Abs("../demo/media/base.mp4")
	if err != nil {
		t.Fatal(err)
	}
	s := sh{t, t.TempDir()}
	cut := timeline(track("V1", "Video", clip("opening", film, 0, 48), clip("ending", film, 48, 48)))
	if err := os.WriteFile(filepath.Join(s.dir, "cut.otio"), cut, 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("save", "-m", "shared cut")
	s.vgit("branch", "proposal")
	show := func(rev string) (store.Hash, *tl.Timeline, []tl.Conflict) {
		t.Helper()
		var v struct {
			Hash     store.Hash
			Timeline *tl.Timeline
			Commit   struct{ Conflicts []tl.Conflict }
		}
		if err := json.Unmarshal([]byte(s.vgit("show", rev, "-json")), &v); err != nil {
			t.Fatal(err)
		}
		return v.Hash, v.Timeline, v.Commit.Conflicts
	}
	_, base, _ := show("HEAD")
	opening := base.Storyline[0]
	trim := func(branch string, frames int64) {
		t.Helper()
		tip, _, _ := show(branch)
		out := tl.I(frames).Div(tl.I(24))
		data, _ := json.Marshal([]tl.Edit{{Op: "trim", ID: opening, Out: &out}})
		if o, err := s.stdin(string(data), "apply", "-branch", branch, "-expect", string(tip)); err != nil {
			t.Fatalf("apply: %v: %s", err, o)
		}
	}
	trim("main", 40)     // the editor trims the opening's end to frame 40
	trim("proposal", 30) // the agent trims the same end to frame 30

	var plain repo.MergePreview
	if err := json.Unmarshal([]byte(s.vgit("merge", "proposal", "-preview", "-json")), &plain); err != nil {
		t.Fatal(err)
	}
	if len(plain.Conflicts) != 1 {
		t.Fatalf("want one conflict on the opening's end, got %+v", plain.Conflicts)
	}
	id := plain.Conflicts[0].ID

	if out, err := s.try("merge", "proposal", "-preview", "-choose", "nosuch=theirs"); err == nil {
		t.Fatalf("a choice for a conflict this merge doesn't have was accepted: %s", out)
	}

	data := s.vgit("merge", "proposal", "-preview", "-json", "-choose", id+"=theirs")
	var decided repo.MergePreview
	if err := json.Unmarshal([]byte(data), &decided); err != nil {
		t.Fatal(err)
	}
	if len(decided.Conflicts) != 0 || decided.Review.Choices[id] != "theirs" {
		t.Fatalf("the preview should carry the choice and have nothing left to decide: %+v", decided)
	}
	_, previewed, _ := show(string(decided.Commit))
	if got := previewed.Items[opening].Out; !got.Eq(tl.I(30).Div(tl.I(24))) {
		t.Fatalf("the preview plays the editor's trim, not the chosen one: out %s", got)
	}

	review := filepath.Join(s.dir, "decided.json")
	if err := os.WriteFile(review, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("merge", "proposal", "-review", review)
	_, merged, left := show("main")
	if len(left) != 0 {
		t.Fatalf("the applied merge still has %d conflicts to resolve", len(left))
	}
	if !bytes.Equal(tl.Canon(merged), tl.Canon(previewed)) {
		t.Fatal("the merge applied a different cut from the one previewed")
	}
	s.vgit("fsck")
}
