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
// Resolve's renders (Resolve Studio 21; see docs/architecture.md):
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
	// AnchorX/Y: the point zoom and rotation turn about, from the middle, in
	// fractions of the picture, y up.
	AnchorX *Curve `json:"ax,omitempty"`
	AnchorY *Curve `json:"ay,omitempty"`
	FlipX   bool   `json:"fx,omitempty"`
	FlipY   bool   `json:"fy,omitempty"`
	// Crop: fractions of the picture cut off each side (the rest stays in place).
	CropL, CropR, CropT, CropB float64 `json:",omitempty"`
	// Fade handles, in timeline frames: picture by opacity, sound by gain.
	VFadeIn, VFadeOut, AFadeIn, AFadeOut float64 `json:",omitempty"`
}

func (l *Look) pictureSet() bool {
	return l != nil && (l.ZoomX != nil || l.ZoomY != nil || l.Pan != nil || l.Tilt != nil || l.Rot != nil || l.Opacity != nil ||
		l.AnchorX != nil || l.AnchorY != nil || l.FlipX || l.FlipY || l.CropL+l.CropR+l.CropT+l.CropB > 0 || l.VFadeIn+l.VFadeOut > 0)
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
			case "Transform/transformationAnchorPoint":
				ax, ay := &Curve{}, &Curve{}
				if pt, ok := p.Value.([]any); ok && len(pt) == 2 {
					ax.V, ay.V = num(pt[0]), num(pt[1])
				}
				for k, raw := range p.Keys {
					f, err := strconv.ParseFloat(k, 64)
					var kv struct{ Value []float64 }
					if err == nil && json.Unmarshal(raw, &kv) == nil && len(kv.Value) == 2 {
						ax.Keys = append(ax.Keys, Key{F: f, V: kv.Value[0]})
						ay.Keys = append(ay.Keys, Key{F: f, V: kv.Value[1]})
					}
				}
				for _, c := range []*Curve{ax, ay} {
					sort.Slice(c.Keys, func(i, j int) bool { return c.Keys[i].F < c.Keys[j].F })
					if len(c.Keys) == 1 {
						c.V, c.Keys = c.Keys[0].V, nil
					}
				}
				l.AnchorX, l.AnchorY, set = ax, ay, true
				continue
			case "Transform/transformationFlipX":
				l.FlipX, set = p.Value == true, set || p.Value == true
				continue
			case "Transform/transformationFlipY":
				l.FlipY, set = p.Value == true, set || p.Value == true
				continue
			case "Cropping/cropLeft", "Cropping/cropRight", "Cropping/cropTop", "Cropping/cropBottom":
				v := math.Max(0, math.Min(1, num(p.Value)))
				switch p.ID {
				case "cropLeft":
					l.CropL = v
				case "cropRight":
					l.CropR = v
				case "cropTop":
					l.CropT = v
				default:
					l.CropB = v
				}
				set = set || v > 0
				continue
			case "Video Faders/videoFaderIn", "Video Faders/videoFaderOut", "Fairlight Clip Volume and Fades/faderIn", "Fairlight Clip Volume and Fades/faderOut":
				v := math.Max(0, num(p.Value))
				switch p.ID {
				case "videoFaderIn":
					l.VFadeIn = v
				case "videoFaderOut":
					l.VFadeOut = v
				case "faderIn":
					l.AFadeIn = v
				default:
					l.AFadeOut = v
				}
				set = set || v > 0
				continue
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

// sampled turns one value per output frame into an ffmpeg expression of time
// variable tv (seconds into the layer after subtracting t0): a constant when
// they are all equal, else a balanced tree of comparisons, so a long layer stays
// a shallow expression.
func sampled(vals []float64, tv string, t0, rate float64) string {
	same := true
	for _, v := range vals {
		same = same && math.Abs(v-vals[0]) < 1e-9
	}
	if same {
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

// fadeAt is the fade handles' factor at frame f of a clip of n frames.
func fadeAt(f, n, in, out float64) float64 {
	k := 1.0
	if in > 0 {
		k *= math.Min(1, math.Max(0, f/in))
	}
	if out > 0 {
		k *= math.Min(1, math.Max(0, (n-f)/out))
	}
	return k
}

// placement builds the filters that place a layer's picture on the frame, and
// the overlay position, for a picture whose fitted size in the frame is fw x fh.
// Without a Look: fit and centre, as before. With one, each frame's zoom, turn,
// position and opacity are computed here (Resolve's order: crop and flip the
// picture, then zoom and turn it about the anchor point, then move it by pan and
// tilt; the middle lands at A - R*S*A + pan) and handed to ffmpeg as numbers.
func (l Layer) placement(fw, fh, rate float64, fmtOut string, keepAlpha bool) (filters, at string) {
	lk := l.Look
	if !lk.pictureSet() {
		pad := fmt.Sprintf("pad=%d:%d:(ow-iw)/2:(oh-ih)/2", W, H)
		if keepAlpha {
			pad += ":color=black@0"
		}
		return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease,%s,%s", W, H, pad, fmtOut), ""
	}
	n := int(math.Ceil(l.Dur.Float()*rate)) + 1
	f0 := l.ClipAt.Float() * rate
	clipN := l.ClipLen.Float() * rate
	t0 := l.At.Float()
	zxs, zys, rots, ops, pxs, pys := make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)
	for i := 0; i < n; i++ {
		f := f0 + float64(i)
		zx, zy := lk.ZoomX.def(1).At(f), lk.ZoomY.def(1).At(f)
		th := lk.Rot.def(0).At(f) * math.Pi / 180
		ax, ay := lk.AnchorX.def(0).At(f)*fw, -lk.AnchorY.def(0).At(f)*fh // screen pixels from the middle, y down
		// R*S*A with R turning counter-clockwise on screen (y down)
		sx, sy := zx*ax, zy*ay
		rx, ry := sx*math.Cos(th)+sy*math.Sin(th), -sx*math.Sin(th)+sy*math.Cos(th)
		zxs[i], zys[i], rots[i] = zx, zy, -th
		pxs[i] = ax - rx + lk.Pan.def(0).At(f)*fw
		pys[i] = ay - ry - lk.Tilt.def(0).At(f)*fh
		ops[i] = math.Max(0, math.Min(1, lk.Opacity.def(100).At(f)/100)) * fadeAt(f, clipN, lk.VFadeIn, lk.VFadeOut)
	}
	var fl []string
	fl = append(fl, fmt.Sprintf("scale=%d:%d", even(fw), even(fh)), "format=yuva420p")
	if c := lk.CropL + lk.CropR + lk.CropT + lk.CropB; c > 0 { // cut edges become transparent; the picture stays put
		cw, ch := even(fw*(1-lk.CropL-lk.CropR)), even(fh*(1-lk.CropT-lk.CropB))
		fl = append(fl, fmt.Sprintf("crop=%d:%d:%d:%d,pad=%d:%d:%d:%d:color=black@0", max(2, cw), max(2, ch), int(fw*lk.CropL), int(fh*lk.CropT),
			even(fw), even(fh), int(fw*lk.CropL), int(fh*lk.CropT)))
	}
	if lk.FlipX {
		fl = append(fl, "hflip")
	}
	if lk.FlipY {
		fl = append(fl, "vflip")
	}
	if r := sampled(rots, "t", t0, rate); r != "0.000000" {
		side := even(math.Hypot(fw, fh))
		fl = append(fl, fmt.Sprintf("rotate=a='%s':ow=%d:oh=%d:c=none", r, side, side))
	}
	zx, zy := sampled(zxs, "t", t0, rate), sampled(zys, "t", t0, rate)
	ev := ""
	if strings.HasPrefix(zx, "if") || strings.HasPrefix(zy, "if") {
		ev = ":eval=frame"
	}
	fl = append(fl, fmt.Sprintf("scale=w='max(2,trunc(iw*(%s)/2)*2)':h='max(2,trunc(ih*(%s)/2)*2)'%s", zx, zy, ev))
	switch op := sampled(ops, "T", t0, rate); {
	case strings.HasPrefix(op, "if"):
		fl = append(fl, fmt.Sprintf("geq=lum='lum(X,Y)':cb='cb(X,Y)':cr='cr(X,Y)':a='alpha(X,Y)*(%s)'", op))
	case op != "1.000000":
		fl = append(fl, "colorchannelmixer=aa="+op)
	}
	px, py := sampled(pxs, "t", t0, rate), sampled(pys, "t", t0, rate)
	oev := ""
	if ev != "" || strings.HasPrefix(px, "if") || strings.HasPrefix(py, "if") {
		oev = ":eval=frame"
	}
	return strings.Join(fl, ","), fmt.Sprintf(":x='(W-w)/2+(%s)':y='(H-h)/2+(%s)'%s", px, py, oev)
}

// gain is the audio filter for a layer's clip volume and fade handles (nothing when unset).
func (l Layer) gain(rate float64) string {
	prefix := ""
	if l.StaticAudioLevel != "" {
		v, err := strconv.ParseFloat(l.StaticAudioLevel, 64)
		if err == nil {
			prefix = "volume=" + strconv.FormatFloat(v, 'f', -1, 64) + ":precision=double,"
		}
	}
	lk := l.Look
	if lk == nil || lk.GainDB == nil && lk.AFadeIn+lk.AFadeOut == 0 {
		return prefix
	}
	n := int(math.Ceil(l.Dur.Float()*rate)) + 1
	f0, clipN := l.ClipAt.Float()*rate, l.ClipLen.Float()*rate
	vals := make([]float64, n)
	for i := range vals {
		f := f0 + float64(i)
		vals[i] = math.Pow(10, lk.GainDB.def(0).At(f)/20) * fadeAt(f, clipN, lk.AFadeIn, lk.AFadeOut)
	}
	e := sampled(vals, "t", 0, rate)
	if !strings.HasPrefix(e, "if") {
		return prefix + fmt.Sprintf("volume=%s,", e)
	}
	return prefix + fmt.Sprintf("volume='%s':eval=frame,", e)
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
