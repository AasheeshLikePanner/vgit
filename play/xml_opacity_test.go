package play

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// The base's luma encodes its frame number; the white overlay occupies
// five frames. Compare decoded luma to arithmetic, not another compositor.
func TestXMLStaticOpacityDecodedFrames(t *testing.T) {
	e := setup(t)
	seen := map[string]bool{}
	for _, tc := range []struct {
		p      string
		weight float64
	}{{"0", 0}, {"50", 0.5}, {"100", 1}} {
		e.tl.Items["title"].Props = map[string]json.RawMessage{tl.XMLOpacityProp: json.RawMessage(tc.p)}
		if err := e.tl.Err(); err != nil {
			t.Fatal(err)
		}
		p := Pieces(e.tl)[0]
		if seen[p.Hash()] {
			t.Fatal("opacity values share cache key")
		}
		seen[p.Hash()] = true
		path, err := e.r.Render(context.Background(), p, "mp4")
		if err != nil {
			t.Fatal(err)
		}
		ys := lumas(t, path)
		if len(ys) != 50 {
			t.Fatalf("decoded %d frames", len(ys))
		}
		for i, y := range ys {
			want := codeOf(30 + i)
			if i >= 10 && i < 15 {
				want = want*(1-tc.weight) + 235*tc.weight
			}
			if math.Abs(y-want) > 3 {
				t.Fatalf("opacity %s frame %d: %g vs %g", tc.p, i, y, want)
			}
		}
	}
}
