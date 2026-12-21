package play

import (
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestAudioDelayAnchorsToGlobalMixGrid(t *testing.T) {
	frame := tl.R(1001, 24000)
	for _, tc := range []struct {
		name  string
		start tl.Rat
		at    tl.Rat
		want  int64
	}{
		{"ntsc cue", tl.I(0), frame.Mul(tl.I(29)), 58058},
		{"later NTSC piece", frame.Mul(tl.I(48)), frame.Mul(tl.I(29)), 58058},
		{"half sample piece phase", tl.R(1, 96000), tl.R(1, 96000), 0},
		{"zero local offset", tl.R(1, 96000), tl.I(0), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			piece := Piece{Start: tc.start}
			if got := piece.audioDelaySamples(tc.at); got != tc.want {
				t.Fatalf("audio delay = %d samples, want %d", got, tc.want)
			}
		})
	}
}
