package e2e

import (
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
