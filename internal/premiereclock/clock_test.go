package premiereclock

import (
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"testing"
)

func TestExactCommonClocks(t *testing.T) {
	for _, v := range []struct {
		base, ntsc         string
		r                  tl.Rat
		ticks, fiveSamples int64
	}{
		{"24", "FALSE", tl.I(24), 10584000000, 10000},
		{"24", "TRUE", tl.R(24000, 1001), 10594584000, 10010},
		{"25", "FALSE", tl.I(25), 10160640000, 9600},
		{"30", "FALSE", tl.I(30), 8467200000, 8000},
		{"30", "TRUE", tl.R(30000, 1001), 8475667200, 8008},
		{"50", "FALSE", tl.I(50), 5080320000, 4800},
		{"60", "FALSE", tl.I(60), 4233600000, 4000},
		{"60", "TRUE", tl.R(60000, 1001), 4237833600, 4004},
	} {
		r, ok := FromXML(v.base, v.ntsc)
		if !ok || r != v.r || !Supported(r) || 254016000000*r.D != r.N*v.ticks || 5*48000*r.D != r.N*v.fiveSamples {
			t.Fatalf("clock %s/%s: %v", v.base, v.ntsc, r)
		}
	}
	for _, v := range [][2]string{{"25", "TRUE"}, {"50", "TRUE"}, {"48", "TRUE"}, {"60", "true"}, {"060", "FALSE"}, {"59.94", "FALSE"}, {"120", "FALSE"}} {
		if _, ok := FromXML(v[0], v[1]); ok {
			t.Fatalf("accepted ambiguous or untested clock: %v", v)
		}
	}
}

func TestSourceAdmissionLimits(t *testing.T) {
	for _, tc := range []struct {
		rate tl.Rat
		want int64
	}{
		{tl.I(24), 2880}, {tl.R(24000, 1001), 2877}, {tl.I(25), 3000},
		{tl.I(30), 3600}, {tl.R(30000, 1001), 3596}, {tl.I(50), 3600}, {tl.I(60), 3600}, {tl.R(60000, 1001), 3600}, {tl.Rat{}, 0},
	} {
		if got := MaxSourceFrames(tc.rate); got != tc.want {
			t.Fatalf("%+v: got %d; want %d", tc.rate, got, tc.want)
		}
	}
}
