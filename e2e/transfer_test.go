package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestConcurrentPushAndDelayedUpdate(t *testing.T) {
	root := t.TempDir()
	origin := sh{t, root}
	cut := timeline(track("V1", "Video",
		clip("opening", "footage.mov", 0, 100),
		clip("ending", "footage.mov", 150, 100),
	))
	if err := os.WriteFile(filepath.Join(root, "cut.otio"), cut, 0o644); err != nil {
		t.Fatal(err)
	}
	origin.vgit("init", "cut.otio")
	origin.vgit("save", "-m", "shared cut")

	read := func(repo sh, rev string) (string, *tl.Timeline) {
		t.Helper()
		var result struct {
			Hash     string
			Timeline *tl.Timeline
		}
		if err := json.Unmarshal([]byte(repo.vgit("show", rev, "-json")), &result); err != nil || result.Hash == "" || result.Timeline == nil {
			t.Fatalf("reading %s: %v", rev, err)
		}
		return result.Hash, result.Timeline
	}
	base, original := read(origin, "HEAD")
	editors := []sh{{t, filepath.Join(root, "first")}, {t, filepath.Join(root, "second")}}
	names := []string{"new opening", "new ending"}
	tips := make([]string, len(editors))
	for i, editor := range editors {
		origin.vgit("clone", root, editor.dir)
		edit, err := json.Marshal([]tl.Edit{{Op: "rename", ID: original.Storyline[i], Name: names[i]}})
		if err != nil {
			t.Fatal(err)
		}
		if out, err := editor.stdin(string(edit), "apply", "-branch", "main", "-expect", base, "-m", names[i]); err != nil {
			t.Fatalf("apply editor %d: %v: %s", i, err, out)
		}
		tips[i], _ = read(editor, "HEAD")
	}

	type push struct {
		editor int
		output string
		err    error
	}
	start := make(chan struct{})
	results := make(chan push, len(editors))
	for i, editor := range editors {
		go func() {
			<-start
			out, err := editor.try("push", root, "main")
			results <- push{i, out, err}
		}()
	}
	close(start)
	winner, loser := -1, -1
	for range editors {
		result := <-results
		if result.err == nil {
			if winner >= 0 {
				t.Fatal("both divergent pushes succeeded")
			}
			winner = result.editor
		} else if strings.Contains(result.output, "cannot move forward") {
			loser = result.editor
		} else {
			t.Fatalf("push editor %d: %v: %s", result.editor, result.err, result.output)
		}
	}
	if winner < 0 || loser < 0 {
		t.Fatalf("expected one successful push and one divergence, got winner %d, loser %d", winner, loser)
	}
	if received, _ := read(origin, "HEAD"); received != tips[winner] {
		t.Fatalf("remote tip %s, want %s", received, tips[winner])
	}

	// Preserve both edits, then deliver the winning update again after the merge.
	editors[loser].vgit("push", root, "main", "-into", "incoming")
	origin.vgit("merge", "incoming")
	merged, result := read(origin, "HEAD")
	if len(result.Storyline) != len(original.Storyline) {
		t.Fatalf("merged storyline has %d clips, want %d", len(result.Storyline), len(original.Storyline))
	}
	for i, id := range result.Storyline {
		if id != original.Storyline[i] || result.Items[id].Name != names[i] {
			t.Fatalf("clip %d has identity %q and name %q, want %q and %q", i, id, result.Items[id].Name, original.Storyline[i], names[i])
		}
	}
	var conflicts []json.RawMessage
	if out := origin.vgit("conflicts", "-json"); json.Unmarshal([]byte(out), &conflicts) != nil || len(conflicts) != 0 {
		t.Fatalf("independent edits should merge without conflicts: %s", out)
	}
	if out, err := editors[winner].try("push", root, "main"); err == nil || !strings.Contains(out, "cannot move forward") {
		t.Fatalf("delayed push must fail: %v: %s", err, out)
	}
	if head, _ := read(origin, "HEAD"); head != merged {
		t.Fatalf("delayed push changed the merged tip to %s", head)
	}
	origin.vgit("fsck")
}
