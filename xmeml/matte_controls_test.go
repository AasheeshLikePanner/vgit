package xmeml

import (
	"os"
	"strings"
	"testing"
)

func TestProducerColorMatteControlsStayBlocked(t *testing.T) {
	tests := []struct {
		file string
		want MatteControls
	}{
		{"testdata/workflow-showcase/premiere-synthetic.xml", MatteControls{StartFrame: 288, EndFrame: 312}},
		{"testdata/otio-fcp-adapter/premiere_generators.xml", MatteControls{StartFrame: 383, EndFrame: 502, Blue: 255}},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			b, e := os.ReadFile(tc.file)
			if e != nil {
				t.Fatal(e)
			}
			assert := func(s string, want *MatteControls) {
				t.Helper()
				p, e := Inspect([]byte(s))
				if e != nil || p.Compatible {
					t.Fatalf("expected blocked: %v", e)
				}
				found := false
				for _, f := range p.Features {
					if f.Category == "generator" && f.Effect != nil && f.Effect.ID == "Color" {
						found = true
						m := f.Effect.Matte
						if f.Handling != blocked || (m == nil) != (want == nil) || m != nil && *m != *want {
							t.Fatalf("unexpected inventory %s %+v (want %+v)", f.Handling, m, want)
						}
					}
				}
				if !found {
					t.Fatal("missing generator blocker")
				}
			}
			s := string(b)
			assert(s, &tc.want)
			for _, pair := range [][2]string{{"<alpha>0</alpha>", "<alpha>0</alpha><alpha>255</alpha>"}, {"<alpha>0</alpha>", "<alpha>256</alpha>"}, {"<alpha>0</alpha>", ""}, {"<alpha>0</alpha>", "<alpha><keyframe>0</keyframe></alpha>"}, {"<parameterid>fillcolor</parameterid>", "<parameterid>fillcolor</parameterid><keyframe/>"}} {
				mutated := strings.ReplaceAll(s, pair[0], pair[1])
				if mutated == s {
					t.Fatal("fixture drift")
				}
				assert(mutated, nil)
			}
		})
	}
}
