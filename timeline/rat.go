package timeline

import (
	"errors"
	"fmt"
	"math/bits"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// Rat is an exact rational number of seconds. No floats anywhere in the
// engine: 24000/1001 fps and 48 kHz audio stay exact. The zero value is 0.
type Rat struct{ N, D int64 }

// ErrOverflow is panicked by Rat arithmetic that would overflow int64.
// Use Try at trust boundaries (import) to turn it into an error.
var ErrOverflow = errors.New("vgit: rational overflow")

// Try runs f and converts an ErrOverflow panic into an error.
// Safe runs f and turns any panic into an error, so one bad input can never
// take a process (or a server) down.
func Safe(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error: %v", r)
			if os.Getenv("VGIT_DEBUG") != "" {
				os.Stderr.Write(debug.Stack())
			}
		}
	}()
	return f()
}

func Try(f func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok && errors.Is(e, ErrOverflow) {
				err = e
				return
			}
			panic(r)
		}
	}()
	f()
	return nil
}

func R(n, d int64) Rat {
	if d == 0 {
		panic("vgit: zero denominator")
	}
	return Rat{n, d}.norm()
}

func I(n int64) Rat { return Rat{n, 1} }

func gcd(a, b int64) int64 {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func (a Rat) norm() Rat {
	if a.D == 0 {
		a.D = 1
	}
	if a.D < 0 {
		a.N, a.D = -a.N, -a.D
	}
	if g := gcd(a.N, a.D); g > 1 {
		a.N /= g
		a.D /= g
	}
	if a.N == 0 {
		a.D = 1
	}
	return a
}

func mul(a, b int64) int64 {
	neg := (a < 0) != (b < 0)
	ua, ub := uint64(a), uint64(b)
	if a < 0 {
		ua = uint64(-a)
	}
	if b < 0 {
		ub = uint64(-b)
	}
	hi, lo := bits.Mul64(ua, ub)
	if hi != 0 || lo > 1<<63-1 {
		panic(ErrOverflow)
	}
	if neg {
		return -int64(lo)
	}
	return int64(lo)
}

func add(a, b int64) int64 {
	c := a + b
	if (a > 0 && b > 0 && c < 0) || (a < 0 && b < 0 && c >= 0) {
		panic(ErrOverflow)
	}
	return c
}

func (a Rat) Add(b Rat) Rat {
	a, b = a.norm(), b.norm()
	g := gcd(a.D, b.D)
	return Rat{add(mul(a.N, b.D/g), mul(b.N, a.D/g)), mul(a.D/g, b.D)}.norm()
}

func (a Rat) Neg() Rat      { a = a.norm(); return Rat{-a.N, a.D} }
func (a Rat) Sub(b Rat) Rat { return a.Add(b.Neg()) }
func (a Rat) Mul(b Rat) Rat {
	a, b = a.norm(), b.norm()
	// cancel across first so intermediate products stay small
	if g := gcd(a.N, b.D); g > 1 {
		a.N, b.D = a.N/g, b.D/g
	}
	if g := gcd(b.N, a.D); g > 1 {
		b.N, a.D = b.N/g, a.D/g
	}
	return Rat{mul(a.N, b.N), mul(a.D, b.D)}.norm()
}
func (a Rat) IsZero() bool   { return a.N == 0 }
func (a Rat) Float() float64 { a = a.norm(); return float64(a.N) / float64(a.D) }

func (a Rat) Div(b Rat) Rat {
	b = b.norm()
	if b.N == 0 {
		panic("vgit: divide by zero")
	}
	return a.Mul(Rat{b.D, b.N})
}

// Cmp returns -1, 0, 1. It is exact for every pair of values (128-bit
// cross products), so comparing times can never fail.
func (a Rat) Cmp(b Rat) int {
	a, b = a.norm(), b.norm()
	sa, sb := sign(a.N), sign(b.N)
	if sa != sb {
		if sa < sb {
			return -1
		}
		return 1
	}
	if sa == 0 {
		return 0
	}
	lh, ll := bits.Mul64(abs64(a.N), uint64(b.D))
	rh, rl := bits.Mul64(abs64(b.N), uint64(a.D))
	c := 0
	switch {
	case lh < rh || lh == rh && ll < rl:
		c = -1
	case lh > rh || lh == rh && ll > rl:
		c = 1
	}
	return c * sa
}

func sign(x int64) int {
	switch {
	case x < 0:
		return -1
	case x > 0:
		return 1
	}
	return 0
}

func abs64(x int64) uint64 {
	if x < 0 {
		return uint64(-x)
	}
	return uint64(x)
}

func (a Rat) Less(b Rat) bool { return a.Cmp(b) < 0 }
func (a Rat) Eq(b Rat) bool   { return a.norm() == b.norm() }

// Frame returns floor(a * rate): the frame index at the given frame rate.
func (a Rat) Frame(rate Rat) int64 {
	p := a.Mul(rate)
	q := p.N / p.D
	if p.N < 0 && p.N%p.D != 0 {
		q--
	}
	return q
}

func (a Rat) String() string {
	a = a.norm()
	if a.D == 1 {
		return strconv.FormatInt(a.N, 10)
	}
	return fmt.Sprintf("%d/%d", a.N, a.D)
}

func ParseRat(s string) (Rat, error) {
	n, d, found := strings.Cut(s, "/")
	ni, err := strconv.ParseInt(n, 10, 64)
	if err != nil {
		return Rat{}, fmt.Errorf("bad rational %q", s)
	}
	di := int64(1)
	if found {
		if di, err = strconv.ParseInt(d, 10, 64); err != nil || di == 0 {
			return Rat{}, fmt.Errorf("bad rational %q", s)
		}
	}
	return Rat{ni, di}.norm(), nil
}

func (a Rat) MarshalJSON() ([]byte, error) { return []byte(`"` + a.String() + `"`), nil }

func (a *Rat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	r, err := ParseRat(s)
	if err != nil {
		return err
	}
	*a = r
	return nil
}
