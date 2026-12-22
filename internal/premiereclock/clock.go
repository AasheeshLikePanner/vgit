// Package premiereclock lists only the frame clocks calibrated for the
// bounded, progressive, no-authored-audio XML review.
package premiereclock

import tl "github.com/AasheeshLikePanner/vgit/timeline"

var accepted = [...]struct {
	base, ntsc string
	rate       tl.Rat
}{
	{"24", "FALSE", tl.I(24)}, {"24", "TRUE", tl.R(24000, 1001)},
	{"25", "FALSE", tl.I(25)}, {"30", "FALSE", tl.I(30)}, {"30", "TRUE", tl.R(30000, 1001)},
	{"50", "FALSE", tl.I(50)}, {"60", "FALSE", tl.I(60)}, {"60", "TRUE", tl.R(60000, 1001)},
}

// FromXML accepts exact XMEML rate fields, never rounded decimal aliases.
func FromXML(base, ntsc string) (tl.Rat, bool) {
	for _, c := range accepted {
		if base == c.base && ntsc == c.ntsc {
			return c.rate, true
		}
	}
	return tl.Rat{}, false
}

// Supported checks the reduced rational clock used by the decoded media.
func Supported(rate tl.Rat) bool {
	for _, c := range accepted {
		if rate == c.rate {
			return true
		}
	}
	return false
}

// MaxSourceFrames bounds each full source before trimming: no more than two
// minutes or 3,600 pictures, whichever is smaller. Unknown clocks fail closed.
func MaxSourceFrames(rate tl.Rat) int64 {
	if !Supported(rate) {
		return 0
	}
	return min(int64(3600), 120*rate.N/rate.D)
}
