package play

import (
	"encoding/json"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"testing"
)

func TestNTSCTransitionHandlesAreExact(t *testing.T) {
	rate := tl.R(24000, 1001)
	off, _ := json.Marshal(map[string]any{"value": 12, "rate": rate.Float()})
	tr := tl.Item{Rate: rate, Out: tl.I(25).Div(rate), Props: map[string]json.RawMessage{"otio.in_offset": off}}
	in, out := transitionOffsets(&tr)
	if !in.Eq(tl.R(1001, 2000)) || !out.Eq(tl.R(13013, 24000)) {
		t.Fatalf("got %s/%s", in, out)
	}
}
