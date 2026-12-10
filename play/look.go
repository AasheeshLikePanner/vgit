package play

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Look is how a clip is placed and heard, from the editing app's own clip
// settings: DaVinci Resolve's Transform, Composite and clip Volume, as its OTIO
// export writes them. The meaning of each number follows measurements of
// Resolve's renders (Resolve Studio 21; see DECISIONS.md):
//   - Zoom X/Y scale the fitted picture (1 = fitted).
//   - Pan moves it right in picture widths, Tilt up in picture heights.
//   - Rotation is in degrees, counter-clockwise, about the middle.
//   - Opacity is 0..100. Volume is in dB.
//   - A keyframe's number counts timeline frames from the clip's first frame;
//     an ease is a Bezier handle [frames, value] from its keyframe.
type Look struct {
	ZoomX   *Curve `json:"zx,omitempty"`
	ZoomY   *Curve `json:"zy,omitempty"`
	Pan     *Curve `json:"px,omitempty"`
	Tilt    *Curve `json:"py,omitempty"`
	Rot     *Curve `json:"r,omitempty"`
	Opacity *Curve `json:"o,omitempty"`
	GainDB  *Curve `json:"g,omitempty"`
}

// Curve is a value, or keyframes that animate it.
type Curve struct {
	V    float64 `json:"v"`
	Keys []Key   `json:"k,omitempty"`
}

type Key struct {
	F   float64     `json:"f"` // frames from the clip's first frame
	V   float64     `json:"v"`
	In  *[2]float64 `json:"i,omitempty"` // Bezier handle before the key: [frames, value] from it
	Out *[2]float64 `json:"o,omitempty"` // after it
}

func (c *Curve) animated() bool { return c != nil && len(c.Keys) > 1 }

// At is the value at frame f of the clip.
func (c *Curve) At(f float64) float64 {
	if c == nil {
		return 0
	}
	ks := c.Keys
	switch {
	case len(ks) == 0:
		return c.V
	case f <= ks[0].F:
		return ks[0].V
	case f >= ks[len(ks)-1].F:
		return ks[len(ks)-1].V
	}
	i := sort.Search(len(ks), func(i int) bool { return ks[i].F > f }) - 1
	a, b := ks[i], ks[i+1]
	if a.Out == nil && b.In == nil {
		return a.V + (b.V-a.V)*(f-a.F)/(b.F-a.F)
	}
	// cubic Bezier through (a.F,a.V) and (b.F,b.V); a missing handle sits on its key
	x0, y0, x3, y3 := a.F, a.V, b.F, b.V
	x1, y1, x2, y2 := x0, y0, x3, y3
	if a.Out != nil {
		x1, y1 = x0+a.Out[0], y0+a.Out[1]
	}
	if b.In != nil {
		x2, y2 = x3+b.In[0], y3+b.In[1]
	}
	bez := func(p0, p1, p2, p3, s float64) float64 {
		u := 1 - s
		return u*u*u*p0 + 3*u*u*s*p1 + 3*u*s*s*p2 + s*s*s*p3
	}
	lo, hi := 0.0, 1.0 // x(s) rises with s for handles inside the gap: bisect for s
	for n := 0; n < 50; n++ {
		m := (lo + hi) / 2
		if bez(x0, x1, x2, x3, m) < f {
			lo = m
		} else {
			hi = m
		}
	}
	return bez(y0, y1, y2, y3, (lo+hi)/2)
}

// lookOf reads the Resolve clip settings of an item. nil: nothing changes the picture or sound.
func lookOf(it *tl.Item) *Look {
	b, ok := it.Props["otio.effects"]
	if !ok {
		return nil
	}
	var effs []struct {
		Meta struct {
			R *struct {
				Name    string `json:"Effect Name"`
				Enabled *bool  `json:"Enabled"`
				Params  []struct {
					ID    string                     `json:"Parameter ID"`
					Value any                        `json:"Parameter Value"`
					Keys  map[string]json.RawMessage `json:"Key Frames"`
				} `json:"Parameters"`
			} `json:"Resolve_OTIO"`
		} `json:"metadata"`
	}
	if json.Unmarshal(b, &effs) != nil {
		return nil
	}
	l := &Look{}
	set := false
	for _, e := range effs {
		r := e.Meta.R
		if r == nil || r.Enabled != nil && !*r.Enabled {
			continue
		}
		for _, p := range r.Params {
			var dst **Curve
			switch r.Name + "/" + p.ID {
			case "Transform/transformationZoomX":
				dst = &l.ZoomX
			case "Transform/transformationZoomY":
				dst = &l.ZoomY
			case "Transform/transformationPan":
				dst = &l.Pan
			case "Transform/transformationTilt":
				dst = &l.Tilt
			case "Transform/transformationRotationAngle":
				dst = &l.Rot
			case "Composite/opacity":
				dst = &l.Opacity
			case "Fairlight Clip Volume and Fades/volume":
				dst = &l.GainDB
			default:
				continue
			}
			c := &Curve{V: num(p.Value)}
			for k, raw := range p.Keys {
				f, err := strconv.ParseFloat(k, 64)
				if err != nil {
					continue
				}
				var kv struct {
					Value  any                         `json:"Value"`
					InBez  *struct{ InBez []float64 }  `json:"InBez"`
					OutBez *struct{ OutBez []float64 } `json:"OutBez"`
				}
				if json.Unmarshal(raw, &kv) != nil {
					continue
				}
				key := Key{F: f, V: num(kv.Value)}
				if kv.InBez != nil && len(kv.InBez.InBez) == 2 {
					key.In = &[2]float64{kv.InBez.InBez[0], kv.InBez.InBez[1]}
				}
				if kv.OutBez != nil && len(kv.OutBez.OutBez) == 2 {
					key.Out = &[2]float64{kv.OutBez.OutBez[0], kv.OutBez.OutBez[1]}
				}
				c.Keys = append(c.Keys, key)
			}
			sort.Slice(c.Keys, func(i, j int) bool { return c.Keys[i].F < c.Keys[j].F })
			if len(c.Keys) == 1 { // one key: a constant (with keys, Parameter Value is not a value of the curve)
				c.V, c.Keys = c.Keys[0].V, nil
			}
			*dst, set = c, true
		}
	}
	if !set {
		return nil
	}
	return l
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

// def is a curve's value, or d when the clip does not set it.
func (c *Curve) def(d float64) *Curve {
	if c == nil {
		return &Curve{V: d}
	}
	return c
}

// expr turns a curve into an ffmpeg expression of time variable tv (seconds
// into the layer, after subtracting t0): one value per output frame, chosen by
// a balanced tree of comparisons so a long layer stays a shallow expression.
func (c *Curve) expr(f0, rate float64, n int, tv string, t0 float64, conv func(float64) float64) string {
	vals := make([]float64, n+1)
	same := true
	for i := range vals {
		vals[i] = conv(c.At(f0 + float64(i)))
		same = same && math.Abs(vals[i]-vals[0]) < 1e-9
	}
	if !c.animated() || same {
		return fmt.Sprintf("%.6f", vals[0])
	}
	var node func(lo, hi int) string
	node = func(lo, hi int) string {
		if hi-lo <= 1 {
			return fmt.Sprintf("%.6f", vals[lo])
		}
		mid := (lo + hi) / 2
		return fmt.Sprintf("if(lt(%s-%.6f,%.6f),%s,%s)", tv, t0, (float64(mid)-0.5)/rate, node(lo, mid), node(mid, hi))
	}
	return node(0, len(vals))
}

// placement builds the filters that place a layer's picture on the frame, and
// the overlay position, for a picture whose fitted size in the frame is fw x fh.
// Without a Look: fit and centre, as before.
func (l Layer) placement(fw, fh, rate float64, fmtOut string, keepAlpha bool) (filters, at string) {
	lk := l.Look
	if lk == nil || (lk.ZoomX == nil && lk.ZoomY == nil && lk.Pan == nil && lk.Tilt == nil && lk.Rot == nil && lk.Opacity == nil) {
		pad := fmt.Sprintf("pad=%d:%d:(ow-iw)/2:(oh-ih)/2", W, H)
		if keepAlpha {
			pad += ":color=black@0"
		}
		return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,%s,%s", W, H, pad, fmtOut), ""
	}
	n := int(math.Ceil(l.Dur.Float()*rate)) + 1
	f0 := l.ClipAt.Float() * rate
	t0 := l.At.Float()
	id := func(v float64) float64 { return v }
	zx := lk.ZoomX.def(1).expr(f0, rate, n, "t", t0, id)
	zy := lk.ZoomY.def(1).expr(f0, rate, n, "t", t0, id)
	ev := ""
	if lk.ZoomX.animated() || lk.ZoomY.animated() {
		ev = ":eval=frame"
	}
	var f []string
	f = append(f, fmt.Sprintf("scale=%d:%d", even(fw), even(fh)), "format=yuva420p")
	if lk.Rot != nil {
		rot := lk.Rot.expr(f0, rate, n, "t", t0, func(d float64) float64 { return -d * math.Pi / 180 }) // rotate turns clockwise
		side := even(math.Hypot(fw, fh))
		f = append(f, fmt.Sprintf("rotate=a='%s':ow=%d:oh=%d:c=none", rot, side, side))
	}
	f = append(f, fmt.Sprintf("scale=w='max(2,trunc(iw*(%s)/2)*2)':h='max(2,trunc(ih*(%s)/2)*2)'%s", zx, zy, ev))
	if lk.Opacity != nil {
		if lk.Opacity.animated() {
			op := lk.Opacity.expr(f0, rate, n, "T", t0, func(v float64) float64 { return math.Max(0, math.Min(1, v/100)) })
			f = append(f, fmt.Sprintf("geq=lum='lum(X,Y)':cb='cb(X,Y)':cr='cr(X,Y)':a='alpha(X,Y)*(%s)'", op))
		} else {
			f = append(f, fmt.Sprintf("colorchannelmixer=aa=%.6f", math.Max(0, math.Min(1, lk.Opacity.V/100))))
		}
	}
	px := lk.Pan.def(0).expr(f0, rate, n, "t", t0, func(v float64) float64 { return v * fw })
	py := lk.Tilt.def(0).expr(f0, rate, n, "t", t0, func(v float64) float64 { return -v * fh }) // tilt is up
	oev := ""
	if lk.Pan.animated() || lk.Tilt.animated() || ev != "" {
		oev = ":eval=frame"
	}
	return strings.Join(f, ","), fmt.Sprintf(":x='(W-w)/2+(%s)':y='(H-h)/2+(%s)'%s", px, py, oev)
}

// gain is the audio filter for a layer's clip volume (nothing when unset).
func (l Layer) gain(rate float64) string {
	if l.Look == nil || l.Look.GainDB == nil {
		return ""
	}
	g := l.Look.GainDB
	if !g.animated() {
		return fmt.Sprintf("volume=%.4fdB,", g.V)
	}
	n := int(math.Ceil(l.Dur.Float()*rate)) + 1
	e := g.expr(l.ClipAt.Float()*rate, rate, n, "t", 0, func(db float64) float64 { return math.Pow(10, db/20) })
	return fmt.Sprintf("volume='%s':eval=frame,", e)
}

func even(x float64) int {
	n := int(math.Round(x))
	if n%2 == 1 {
		n++
	}
	if n < 2 {
		n = 2
	}
	return n
}
