package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No relink directory exists. Over-limit declarations must fail at XML
// admission, while valid declarations and unused clips must reach relinking.
func TestPreviewRefusesDeclaredSourceOverBudgetBeforeOpeningMedia(t *testing.T) {
	b, err := os.ReadFile("../../xmeml/testdata/workflow-showcase/premiere-synthetic.xml")
	if err != nil {
		t.Fatal(err)
	}
	for _, clock := range []struct {
		base, limit int
		ticks       int64
	}{{24, 2880, 10584000000}, {60, 3600, 4233600000}} {
		xml := strings.NewReplacer("<timebase>24</timebase>", fmt.Sprintf("<timebase>%d</timebase>", clock.base),
			"<pproTicksOut>762048000000</pproTicksOut>", fmt.Sprintf("<pproTicksOut>%d</pproTicksOut>", 72*clock.ticks),
			"<pproTicksOut>254016000000</pproTicksOut>", fmt.Sprintf("<pproTicksOut>%d</pproTicksOut>", 24*clock.ticks)).Replace(string(b))
		for _, tc := range []struct {
			id                            string
			extra                         int
			rejectSequence, rejectOverlay bool
		}{
			{"file-7", 0, false, false}, {"file-7", 1, true, true}, // shared active lower source
			{"file-10", 1, true, true},   // upper Overlay
			{"file-9", 1, true, false},   // used only after Overlay
			{"file-11", 1, false, false}, // unrendered disabled upper clip
		} {
			t.Run(fmt.Sprintf("%d_%s_%d", clock.base, tc.id, tc.extra), func(t *testing.T) {
				_, tail, ok := strings.Cut(xml, `<file id="`+tc.id+`">`)
				if !ok {
					t.Fatal("missing file definition")
				}
				def, _, ok := strings.Cut(tail, "</file>")
				if !ok || strings.Count(def, "<duration>144</duration>") != 1 {
					t.Fatal("unexpected file shape")
				}
				newdef := strings.Replace(def, "<duration>144</duration>", fmt.Sprintf("<duration>%d</duration>", clock.limit+tc.extra), 1)
				work := t.TempDir()
				path := filepath.Join(work, "cut.xml")
				missing := filepath.Join(work, "no-media")
				out := filepath.Join(work, "output.mp4")
				if err := os.WriteFile(path, []byte(strings.Replace(xml, def, newdef, 1)), 0600); err != nil {
					t.Fatal(err)
				}
				args := []string{path, "-media-dir", missing, "-o", out}
				check := func(err error, want bool) {
					t.Helper()
					if err == nil {
						t.Fatal("expected refusal")
					}
					s := fmt.Sprintf("source declares %d frames; maximum at %d fps is %d", clock.limit+tc.extra, clock.base, clock.limit)
					if (want && !strings.Contains(err.Error(), s)) || (!want && !os.IsNotExist(err)) {
						t.Fatalf("wrong refusal: %v", err)
					}
				}
				check(cmdPremiereSequenceReview(args), tc.rejectSequence)
				check(cmdPremiereOverlayPreview(append(args, "-start-frame", "48", "-end-frame", "120")), tc.rejectOverlay)
				files, e := os.ReadDir(work)
				if e != nil || len(files) != 1 {
					t.Fatalf("created output or staging: %v, %v", files, e)
				}
			})
		}
	}
}
