// Package play makes any commit playable in a second, without exporting.
//
// A timeline is cut into short pieces (2 s). Each piece is rendered on
// demand by one ffmpeg filter graph that stacks the proxies of every clip in
// it, and cached by a hash of exactly what is in it. Two commits that share a
// stretch of edit share its pieces, so after one render, playing any version
// is mostly cache hits. Pieces are MPEG-TS with continuous timestamps, so a
// list of them is an HLS playlist any player can stream.
package play

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"github.com/AasheeshLikePanner/vgit/xmeml"
)

// PieceLen is the length of one playable piece.
var PieceLen = tl.I(2)

const (
	W, H = 960, 540
)

// Layer is one clip's contribution to one piece.
type Layer struct {
	Media            tl.MediaID `json:"m"`
	Src              tl.Rat     `json:"s"` // seconds into the media file
	Dur              tl.Rat     `json:"d"`
	At               tl.Rat     `json:"a"` // seconds into the piece
	Lane             int        `json:"l"`
	Video            bool       `json:"v,omitempty"`
	Audio            bool       `json:"au,omitempty"`
	AudioIn          int        `json:"ai,omitempty"` // one-based split-channel source
	AudioOut         int        `json:"ao,omitempty"` // one-based stereo destination
	XMLOpacity       *float64   `json:"xo,omitempty"`
	StaticAudioLevel string     `json:"xml_level,omitempty"`
	Fades            []Fade     `json:"f,omitempty"`
	// Fx fingerprints the clip's effects, including ones only the editing app
	// can draw (grades, plug-ins): two versions that differ only there must
	// not share an app render.
	Fx string `json:"fx,omitempty"`
	// Speed is the OTIO time scalar (0 means normal speed, 1); negative plays
	// backwards. Freeze holds the frame at Src for the whole layer.
	Speed  float64 `json:"sp,omitempty"`
	Freeze bool    `json:"fz,omitempty"`
	// Look is the clip's placement, opacity and volume (nil: fitted, full, unchanged);
	// ClipAt is how far into the clip this layer starts, for its keyframes.
	Look    *Look  `json:"lk,omitempty"`
	ClipAt  tl.Rat `json:"ca,omitempty"`
	ClipLen tl.Rat `json:"cl,omitempty"` // the clip's length on the timeline, for fade-outs
}

// timeWarp reads an item's OTIO time effects: LinearTimeWarp (a speed;
// negative plays backwards) and FreezeFrame. As in OTIO, a time effect does
// not change how long the item lasts on the timeline, only which source
// frames fill it. Several warps multiply.
func timeWarp(it *tl.Item) (speed float64, freeze bool) {
	speed = 1
	var effs []struct {
		Schema string   `json:"OTIO_SCHEMA"`
		Scalar *float64 `json:"time_scalar"`
	}
	if b, ok := it.Props["otio.effects"]; ok {
		json.Unmarshal(b, &effs)
	}
	for _, e := range effs {
		switch strings.SplitN(e.Schema, ".", 2)[0] {
		case "FreezeFrame":
			freeze = true
		case "LinearTimeWarp":
			if e.Scalar != nil && !math.IsNaN(*e.Scalar) && !math.IsInf(*e.Scalar, 0) {
				speed *= *e.Scalar
			}
		}
	}
	if speed == 0 {
		freeze = true
	}
	return speed, freeze
}

func ratOf(x float64) tl.Rat { return tl.R(int64(math.Round(x*1e6)), 1e6) }

// Fade ramps a layer in or out over [St, St+D) in timeline seconds: picture
// by alpha (a dissolve over what lies below), sound by gain.
type Fade struct {
	Out   bool   `json:"o,omitempty"`
	Video bool   `json:"v,omitempty"`
	Audio bool   `json:"a,omitempty"`
	St    tl.Rat `json:"s"`
	D     tl.Rat `json:"d"`
}

// Piece is everything needed to render one stretch of timeline. Its hash is
// its cache key: same layers, same pixels.
type Piece struct {
	V      int     `json:"v"`
	Index  int     `json:"i"`
	Start  tl.Rat  `json:"t"` // timeline seconds
	Dur    tl.Rat  `json:"d"`
	Rate   tl.Rat  `json:"r"`
	Layers []Layer `json:"layers"`
}

// renderVer versions the shared renderer. Version narrower output changes
// separately so unaffected renders and their review fingerprints stay valid.
const renderVer = "16"
const freezeRenderVer = ":freeze-1"
const mixSampleRate = 48000

func (l Layer) hasSplitAudioRoute() bool {
	return l.Audio && !l.Freeze && (l.AudioIn != 0 || l.AudioOut != 0)
}

func (l Layer) splitAudioSource(pr *media.Probe) (stream, channel int, err error) {
	if l.AudioIn < 1 || l.AudioIn > 2 || l.AudioOut < 1 || l.AudioOut > 2 {
		return 0, 0, fmt.Errorf("unsupported split audio route %d → %d", l.AudioIn, l.AudioOut)
	}
	if pr != nil && pr.Audio && pr.AStreams > 0 {
		if pr.Channels == 1 && pr.AStreams >= l.AudioIn {
			return l.AudioIn - 1, 0, nil // separate mono streams
		}
		if pr.Channels >= l.AudioIn {
			return 0, l.AudioIn - 1, nil // channels of the first audio stream
		}
	}
	return 0, 0, fmt.Errorf("split audio input %d is not available", l.AudioIn)
}

func nearestMixSample(t tl.Rat) int64 {
	p := t.Mul(tl.I(mixSampleRate))
	q, r := p.N/p.D, p.N%p.D
	if r >= p.D-r {
		return q + 1
	}
	if r < 0 && -r >= p.D+r {
		return q - 1
	}
	return q
}

func (p *Piece) audioDelaySamples(at tl.Rat) int64 {
	if at.IsZero() {
		return 0
	}
	// Anchor both ends to the global mix grid rather than independently
	// rounding an offset within a piece whose start may be fractional.
	return nearestMixSample(p.Start.Add(at)) - nearestMixSample(p.Start)
}

func (p *Piece) Hash() string {
	b, _ := json.Marshal(p)
	b = append(b, renderVer...)
	for _, layer := range p.Layers {
		if layer.Video && layer.Freeze {
			b = append(b, freezeRenderVer...)
			break
		}
	}
	for _, layer := range p.Layers {
		if layer.Audio && !layer.Freeze &&
			p.audioDelaySamples(layer.At) != (mixSampleRate/1000)*int64(layer.At.Float()*1000+0.5) {
			b = append(b, ":audio-delay-1"...)
			break
		}
	}
	for _, layer := range p.Layers {
		if layer.hasSplitAudioRoute() {
			b = append(b, ":split-audio-validation-1"...)
			break
		}
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

// mediaStart is the source time of the file's first frame, from the
// reference's available_range (e.g. 3600 s for timecode 01:00:00:00).
func mediaStart(m *tl.Media) tl.Rat {
	if m == nil || m.Extra == nil {
		return tl.Rat{}
	}
	var ar struct {
		Start struct {
			Value float64 `json:"value"`
			Rate  float64 `json:"rate"`
		} `json:"start_time"`
	}
	if json.Unmarshal(m.Extra["available_range"], &ar) != nil || ar.Start.Rate <= 0 {
		return tl.Rat{}
	}
	var r tl.Rat
	tl.Try(func() { r = tl.R(int64(ar.Start.Value*1000+0.5), 1000).Div(tl.R(int64(ar.Start.Rate*1000+0.5), 1000)) })
	return r
}

func debugCmd(c *exec.Cmd) {
	if os.Getenv("VGIT_DEBUG") != "" {
		fmt.Fprintln(os.Stderr, "vgit:", strings.Join(c.Args, " "))
	}
}

// holdFor is how long a layer that fades out runs past the end of its file.
func holdFor(l Layer, pr *media.Probe) float64 {
	if pr == nil || pr.Duration <= 0 {
		return 0
	}
	out := false
	for _, f := range l.Fades {
		out = out || f.Out
	}
	if !out {
		return 0
	}
	return l.Dur.Float() - (pr.Duration - fileTime(l.Src, pr).Float())
}

// transitionOffsets splits a transition's length into the part before the
// cut (in_offset) and after it (out_offset); centred unless the OTIO said so.
func transitionOffsets(tr *tl.Item) (in, out tl.Rat) {
	in = tr.Out.Div(tl.I(2))
	var rt struct{ Value, Rate float64 }
	if json.Unmarshal(tr.Props["otio.in_offset"], &rt) == nil && rt.Rate > 0 && rt.Value >= 0 {
		// Use the exact timeline clock for integer frame offsets expressed at that
		// clock. Rounding 24000/1001 to 23.976 shifts a 12-frame handle.
		if tr.Rate.N > 0 && rt.Rate == tr.Rate.Float() && rt.Value == math.Trunc(rt.Value) && rt.Value <= 1e9 {
			var x tl.Rat
			if tl.Try(func() { x = tl.I(int64(rt.Value)).Div(tr.Rate) }) == nil && !tr.Out.Less(x) {
				return x, tr.Out.Sub(x)
			}
		}
		var x tl.Rat
		if tl.Try(func() {
			x = tl.R(int64(math.Round(rt.Value*1000)), 1000).Div(tl.R(int64(math.Round(rt.Rate*1000)), 1000))
		}) == nil && !tr.Out.Less(x) {
			in = x
		}
	}
	return in, tr.Out.Sub(in)
}

// fadeChain builds the filters for a layer's fades. ffmpeg fades cannot start
// before a stream does, so the clock is shifted by k (so every fade starts at
// or after zero), faded, and shifted back.
func fadeChain(l Layer, layerStart tl.Rat, video bool) string {
	var fs []Fade
	for _, f := range l.Fades {
		if (video && f.Video) || (!video && f.Audio) {
			fs = append(fs, f)
		}
	}
	if len(fs) == 0 {
		return ""
	}
	k := tl.Rat{}
	for _, f := range fs {
		if st := f.St.Sub(layerStart); st.Less(k.Neg()) {
			k = st.Neg()
		}
	}
	pfx, name, alpha := "", "fade", ":alpha=1"
	if !video {
		pfx, name, alpha = "a", "afade", ""
	}
	parts := []string{fmt.Sprintf("%ssetpts=PTS-STARTPTS+%s/TB", pfx, secs(k))}
	if video {
		parts = append(parts, "format=yuva420p")
	}
	for _, f := range fs {
		dir := "in"
		if f.Out {
			dir = "out"
		}
		parts = append(parts, fmt.Sprintf("%s=t=%s:st=%s:d=%s%s", name, dir, secs(f.St.Sub(layerStart).Add(k)), secs(f.D), alpha))
	}
	return strings.Join(parts, ",") + "," + pfx + "setpts=PTS-STARTPTS,"
}

// fileTime maps a source time to a time in the file. Cuts that give no
// available_range use the camera's timecode (01:00:00:00 = 3600 s) as source
// time; such a time lies past the end of the file, so the file's start
// timecode is taken off.
// FileTime is the time to seek in the media file for source time src.
func FileTime(src tl.Rat, pr *media.Probe) tl.Rat { return fileTime(src, pr) }

func fileTime(src tl.Rat, pr *media.Probe) tl.Rat {
	if pr == nil || pr.TCStart <= 0 || pr.Duration <= 0 {
		return src
	}
	f := src.Float()
	if f >= pr.Duration && f-pr.TCStart > -0.001 && f-pr.TCStart < pr.Duration+0.001 {
		var r tl.Rat
		if tl.Try(func() { r = src.Sub(tl.R(int64(math.Round(pr.TCStart*1e6)), 1e6)) }) == nil {
			return r
		}
	}
	return src
}

// heard decides which clips are heard. Clips on sound tracks always are. A
// clip on a picture track carries its own sound unless that recording is
// also on a sound track, in sync (same file, same offset between source and
// timeline, overlapping): that is how editing apps export linked sound, and
// it must not play twice. Other sound, even another part of the same file
// (music from the credits), leaves the picture clip's own sound playing.
func heard(t *tl.Timeline, sp map[tl.ItemID]tl.Span) (isAudio func(lane int) bool, synced map[tl.ItemID]bool) {
	isAudio = func(l int) bool {
		if ln, ok := t.Lanes[l]; ok && ln.Kind != "" {
			return ln.Kind == "Audio"
		}
		return l < 0
	}
	laneOf := func(it *tl.Item) int {
		if it.Anchor == nil {
			return 0
		}
		return it.Anchor.Lane
	}
	type sound struct {
		s, e, off tl.Rat
	}
	sounds := map[tl.MediaID][]sound{}
	for id, s := range sp {
		if it := t.Items[id]; it.Kind == tl.KClip && isAudio(laneOf(it)) {
			sounds[it.Media] = append(sounds[it.Media], sound{s.Start, s.End, it.In.Sub(s.Start)})
		}
	}
	synced = map[tl.ItemID]bool{}
	for id, s := range sp {
		it := t.Items[id]
		if it.Kind != tl.KClip || isAudio(laneOf(it)) {
			continue
		}
		off := it.In.Sub(s.Start)
		for _, o := range sounds[it.Media] { // ponytail: clips x sounds of one file; index by offset if a file is used thousands of times
			if o.off.Eq(off) && o.s.Less(s.End) && s.Start.Less(o.e) {
				synced[id] = true
				break
			}
		}
	}
	return isAudio, synced
}

// Pieces cuts a timeline into renderable pieces.
func Pieces(t *tl.Timeline) []*Piece {
	sp := t.Derive()
	dur := t.Duration()
	for _, s := range sp {
		if dur.Less(s.End) {
			dur = s.End // floating items can run past the storyline
		}
	}
	isAudio, synced := heard(t, sp)
	// FCP7 XML lists the audio placements explicitly. A video clip must not
	// pull in its embedded audio when that audio was not placed on the cut.
	// The importer preserves the xmeml sequence metadata through save/checkout.
	var sourceMeta map[string]json.RawMessage
	_ = json.Unmarshal(t.Extra["otio.metadata"], &sourceMeta)
	_, explicitAudio := sourceMeta["xmeml"]
	type span struct {
		audioLevel string
		id         tl.ItemID
		s, e       tl.Rat
		lane       int
		in         tl.Rat // source time at s
		fades      []Fade
	}
	idx := map[tl.ItemID]int{}
	var all []span
	for id, s := range sp {
		it := t.Items[id]
		if it.Kind != tl.KClip || !s.Start.Less(s.End) {
			continue
		}
		lane := 0
		if it.Anchor != nil {
			lane = it.Anchor.Lane
		}
		if string(it.Props["otio.enabled"]) == "false" || string(t.Lanes[lane].Extra["otio.enabled"]) == "false" {
			continue
		}
		idx[id] = len(all)
		level := ""
		if raw := it.Props["otio.metadata"]; bytes.Contains(raw, []byte("filter")) || bytes.Contains(raw, []byte("effect")) || bytes.Contains(raw, []byte("transitionitem")) {
			var err error
			level, err = xmeml.ItemAudioLevel(raw)
			if err != nil {
				level = "invalid"
			}
		}
		all = append(all, span{id: id, s: s.Start, e: s.End, lane: lane, in: it.In, audioLevel: level})
	}
	// transitions: clip A runs on past the cut by out_offset, clip B starts
	// in_offset early and dissolves in over A; sound crossfades.
	for i, id := range t.Storyline {
		tr := t.Items[id]
		if tr.Kind != tl.KTransition || tr.Out.IsZero() {
			continue
		}
		cut := sp[id].Start
		inOff, outOff := transitionOffsets(tr)
		var a, b *span
		if i > 0 {
			if k, ok := idx[t.Storyline[i-1]]; ok {
				a = &all[k]
			}
		}
		if i+1 < len(t.Storyline) {
			if k, ok := idx[t.Storyline[i+1]]; ok {
				b = &all[k]
			}
		}
		if b != nil { // B can only start early as far as its media has frames
			if h := b.in.Sub(mediaStart(t.Media[t.Items[b.id].Media])); h.Less(inOff) {
				inOff = maxR(h, tl.Rat{})
			}
		}
		st, d := cut.Sub(inOff), inOff.Add(outOff)
		if d.IsZero() {
			continue
		}
		if a != nil {
			a.e = a.e.Add(outOff) // runs past its out point on handles (clamped to the file when rendered)
			a.fades = append(a.fades, Fade{Out: true, Audio: true, Video: b == nil, St: st, D: d})
		}
		if b != nil {
			b.s, b.in = b.s.Sub(inOff), b.in.Sub(inOff)
			b.fades = append(b.fades, Fade{Video: true, Audio: true, St: st, D: d})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].lane != all[j].lane {
			return all[i].lane < all[j].lane
		}
		if !all[i].s.Eq(all[j].s) {
			return all[i].s.Less(all[j].s)
		}
		return all[i].id < all[j].id
	})
	// Walk start times once. Active indexes refer to the compositor order
	// above, so a time sweep cannot change which layers draw over others.
	starts := make([]int, len(all))
	for i := range starts {
		starts[i] = i
	}
	sort.Slice(starts, func(i, j int) bool { return all[starts[i]].s.Less(all[starts[j]].s) })
	var active []int
	next := 0
	// a piece is a whole number of frames: 2 s at 23.976 fps is 47.95 frames, and
	// rounding each piece separately adds a frame every so often (A/V drift)
	step := PieceLen
	if t.Rate.N > 0 {
		n := int64(math.Round(PieceLen.Float() * t.Rate.Float()))
		if n < 1 {
			n = 1
		}
		step = tl.I(n).Div(t.Rate)
	}
	var out []*Piece
	for i, p0 := 0, (tl.Rat{}); p0.Less(dur); i++ {
		p1 := p0.Add(step)
		if dur.Less(p1) {
			p1 = dur
		}
		pc := &Piece{V: 1, Index: i, Start: p0, Dur: p1.Sub(p0), Rate: t.Rate, Layers: []Layer{}}
		kept := active[:0]
		for _, k := range active {
			if p0.Less(all[k].e) {
				kept = append(kept, k)
			}
		}
		active = kept
		before := len(active)
		for next < len(starts) && all[starts[next]].s.Less(p1) {
			k := starts[next]
			if p0.Less(all[k].e) {
				active = append(active, k)
			}
			next++
		}
		if len(active) != before {
			sort.Ints(active)
		}
		for _, k := range active {
			a := all[k]
			s, e := maxR(a.s, p0), minR(a.e, p1)
			if !s.Less(e) {
				continue
			}
			it := t.Items[a.id]
			v, au := !isAudio(a.lane), isAudio(a.lane) || (!explicitAudio && !synced[a.id])
			var fades []Fade
			for _, f := range a.fades {
				if f.St.Less(e) && s.Less(f.St.Add(f.D)) { // only fades that touch this piece
					fades = append(fades, f)
				}
			}
			L := Layer{StaticAudioLevel: a.audioLevel, Media: it.Media, Dur: e.Sub(s), At: s.Sub(p0), Lane: a.lane, Video: v, Audio: au, Fades: fades}
			if fx := it.Props["otio.effects"]; len(fx) > 0 {
				h := sha256.Sum256(fx)
				L.Fx = hex.EncodeToString(h[:8])
			}
			if au {
				_ = json.Unmarshal(it.Props["xmeml.audio_input"], &L.AudioIn)
				_ = json.Unmarshal(it.Props["xmeml.audio_output"], &L.AudioOut)
			}
			L.XMLOpacity, _ = tl.XMLOpacity(it) // validated on admission
			if L.Look = lookOf(it); L.Look != nil {
				L.ClipAt, L.ClipLen = s.Sub(a.s), a.e.Sub(a.s)
			}
			src := a.in.Add(s.Sub(a.s))
			if sp, fz := timeWarp(it); fz {
				src, L.Freeze = a.in, true
			} else if sp != 1 {
				src, L.Speed = a.in.Add(ratOf(s.Sub(a.s).Float()*sp)), sp
			}
			L.Src = src.Sub(mediaStart(t.Media[it.Media]))
			pc.Layers = append(pc.Layers, L)
		}
		out = append(out, pc)
		p0 = p1
	}
	return out
}

func maxR(a, b tl.Rat) tl.Rat {
	if a.Less(b) {
		return b
	}
	return a
}

func minR(a, b tl.Rat) tl.Rat {
	if a.Less(b) {
		return a
	}
	return b
}

func secs(r tl.Rat) string { return fmt.Sprintf("%.6f", r.Float()) }

// ---- renderer ----

type Renderer struct {
	// Background lets a render that falls back to an original also start building
	// its proxy for next time. A server keeps running to finish it; a one-shot
	// command must not, or its ffmpeg outlives it and leaves a .part file behind.
	Background bool
	Dir        string // cache directory
	Proxies    *media.Proxies
	Reg        *media.Registry

	mu          sync.Mutex
	inflight    map[string]*flight
	checkedJPEG [64]jpegReceipt // protected by mu; bounded independently of the number of scrub frames
	sem         chan struct{}
}

type flight struct {
	image    []byte
	complete bool
	done     chan struct{}
	path     string
	err      error
	waiters  int
	cancel   context.CancelFunc
}

func NewRenderer(dir string, reg *media.Registry, px *media.Proxies) *Renderer {
	os.MkdirAll(dir, 0o755)
	n := runtime.NumCPU() / 2
	if n < 2 {
		n = 2
	}
	return &Renderer{Background: true, Dir: dir, Reg: reg, Proxies: px, inflight: map[string]*flight{}, sem: make(chan struct{}, n)}
}

// source says where to read media id from for a layer that needs file time
// [at, at+dur): the proxy if it exists, else the original while the proxy builds in
// the background (first play never waits for a proxy). Long sources use a proxy
// window; off is the file time at which that proxy starts.
type source struct {
	Path  string
	Off   float64
	Still bool
	Proxy bool // already square-pixel, deinterlaced, 540p
	OK    bool
}

func (r *Renderer) source(id tl.MediaID, video bool, at, dur float64) source {
	if media.IsRenderAsset(id) {
		// probes has already verified the asset. Give ffmpeg the archive
		// path directly so a concurrent removal fails instead of rendering a slate.
		path, err := r.Reg.RenderAssetPath(id)
		return source{Path: path, OK: err == nil}
	}
	e := r.Reg.Entry(id)
	still := e != nil && e.Probe != nil && e.Probe.StillImage
	if video && e != nil && e.Probe != nil && e.Probe.HasAlpha() {
		// an H.264 proxy has no transparency: pictures with it are read as they are
		src, err := r.Reg.Readable(id)
		if err != nil {
			return source{}
		}
		return source{Path: src, Still: still, OK: true}
	}
	if e.Windowed() {
		var window int64
		canProxy := dur <= media.MaxWinClip && at >= 0 && at < e.Probe.Duration
		if canProxy {
			window = media.Window(at)
			if p := r.Proxies.WinPath(id, window, video); fileExists(p) {
				return source{p, media.WindowStart(window, e.Probe), false, true, true}
			}
		}
		src, err := r.Reg.Readable(id) // long-GOP files seek fast; no whole-file proxy of a long source
		if err != nil {
			return source{}
		}
		// A window may read minutes of footage. Starting one from a hover or
		// playback request competes with the current frame for cloud reads.
		// Explicitly prepared cloud proxies are still used above.
		if canProxy && r.Background && !media.IsURL(src) {
			go tl.Safe(func() error { return r.Proxies.EnsureWindow(context.Background(), id, window) })
		}
		return source{Path: src, OK: true}
	}
	p := r.Proxies.AudioPath(id)
	if video {
		p = r.Proxies.VideoPath(id)
	}
	if fileExists(p) {
		return source{p, 0, still, true, true}
	}
	src, err := r.Reg.Readable(id)
	if err != nil {
		return source{}
	}
	if r.Background {
		go tl.Safe(func() error { _, _, err := r.Proxies.Ensure(context.Background(), id); return err })
	}
	return source{Path: src, Still: still, OK: true}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// With multiple segment renders active, an automatic thread pool for each
// original 1080p H.264 input can do more work than the requested single JPEG.
// Keep FFmpeg's normal decoder for solo scrubs and unmeasured paths. The slot
// count is only a load hint; nothing waits or changes ownership here.
func (r *Renderer) useBusyScrubDecoder(frameOnly bool, sc source, pr *media.Probe) bool {
	return frameOnly && runtime.GOOS == "linux" && cap(r.sem) >= 3 && len(r.sem) >= 2 &&
		pr != nil && pr.VCodec == "h264" && pr.Width == 1920 && pr.Height == 1080 &&
		pr.PixFmt == "yuv420p" && pr.Field == "progressive" && sc.OK && !sc.Proxy && !media.IsURL(sc.Path)
}

// args builds the ffmpeg command and identifies any substituted or muted inputs.
func (r *Renderer) args(p *Piece, out string, frameOnly, indexedSeek bool, probes map[tl.MediaID]*media.Probe) ([]string, string, *h264Seek) {
	rate := fmt.Sprintf("%d/%d", p.Rate.N, p.Rate.D)
	d := secs(p.Dur)
	// The black ground, the silence and offline slates are made inside the
	// filter graph, not as extra -f lavfi inputs: with those inputs FFmpeg's
	// scheduler deadlocked about 1 run in 160 under load (two of its threads
	// waiting on each other forever; 0 hangs in 600 runs this way, same bytes).
	a := []string{"-hide_banner", "-loglevel", "error", "-y"}
	in := 0
	fg := []string{fmt.Sprintf("color=c=black:s=%dx%d:r=%s:d=%s[bg]", W, H, rate, d)}
	vlast := "[bg]"
	var audio []string
	var missing strings.Builder
	var seek *h264Seek
	if !frameOnly {
		fg = append(fg, fmt.Sprintf("anullsrc=r=48000:cl=stereo:d=%s[sil]", d))
		audio = append(audio, "[sil]")
	}
	// a layer that fills the frame, opaque, for the whole piece hides everything
	// below it: those layers are not decoded at all (their sound still plays)
	covered := -1
	for li, l := range p.Layers {
		pr := probes[l.Media]
		if l.Video && (pr == nil || pr.Video) && l.Look == nil && l.XMLOpacity == nil && len(l.Fades) == 0 && !pr.HasAlpha() &&
			l.At.IsZero() && l.Dur.Eq(p.Dur) && holdFor(l, pr) == 0 {
			covered = li
		}
	}
	for li, l := range p.Layers {
		if frameOnly && !l.At.IsZero() {
			continue
		}
		pr := probes[l.Media]
		if l.Video && (pr == nil || pr.Video) && li >= covered {
			fsrc := fileTime(l.Src, pr).Float()
			need, needDur := l.window(fsrc, srcFrame(pr)) // the stretch of the file this layer reads
			sc := r.source(l.Media, true, need, needDur)
			path, still, ok := sc.Path, sc.Still, sc.OK
			vin := fmt.Sprintf("[%d:v]", in)
			if !ok {
				fmt.Fprintf(&missing, "v%d;", li)
				// offline media: a dark red slate in its place, never a crash
				fg = append(fg, fmt.Sprintf("color=c=0x5a0000:s=%dx%d:r=%s:d=%s[sl%d]", W, H, rate, secs(l.Dur), li))
				vin = fmt.Sprintf("[sl%d]", li)
			} else if still {
				a = append(a, "-stream_loop", "-1", "-t", secs(l.Dur), "-i", path)
			} else {
				src := need
				if h := holdFor(l, pr); h > 0 && pr.Duration-src < 0.1 {
					src = math.Max(0, pr.Duration-0.1) // past the last frame: start from it so there is one to hold
				}
				start := fmt.Sprintf("%.6f", math.Max(0, src-sc.Off))
				if indexedSeek && pr != nil && pr.VCodec == "h264" && media.IsURL(path) &&
					strings.EqualFold(filepath.Ext(path), ".mp4") {
					// The MP4 sample table already describes the stream and keyframes.
					// Avoid reading packets at the head of a remote file before seeking.
					if len(p.Layers) == 1 && l.Speed == 0 && !l.Freeze && l.At.IsZero() && holdFor(l, pr) == 0 &&
						pr.Width >= 3840 && pr.Field == "progressive" && pr.PixFmt == "yuv420p" && pr.Rotation == 0 &&
						(pr.ColorRange == "tv" || pr.ColorRange == "unknown" || pr.ColorRange == "") &&
						(pr.SAR == 0 || pr.SAR == 1) && !pr.Rate.IsZero() {
						seek = &h264Seek{path: path, at: start, firstArg: len(a), probe: pr}
					}
					a = append(a, "-nofind_stream_info")
				}
				if r.useBusyScrubDecoder(frameOnly, sc, pr) {
					a = append(a, "-threads:v", "2")
				}
				a = append(a, "-ss", start, "-t", fmt.Sprintf("%.6f", needDur), "-i", path)
				if seek != nil {
					seek.lastArg = len(a)
				}
			}
			fmtOut := "format=yuv420p"
			norm := ""
			if !sc.Proxy {
				norm = pr.Normalize() // proxies are already normalized; originals are not
			}
			warp := l.videoWarp(p.Rate)
			fw, fh := fitted(pr)
			alpha := pr.HasAlpha() || l.XMLOpacity != nil
			if l.XMLOpacity != nil {
				norm += "format=yuva420p,"
			} // allocate alpha before padding
			if (l.Look != nil || alpha) && fmtOut == "format=yuv420p" {
				fmtOut = "format=yuva420p" // a placed or transparent picture leaves the rest of the frame to the layers below
			}
			fc := fadeChain(l, p.Start.Add(l.At), true)
			if hold := holdFor(l, pr); ok && !still && hold > 0 {
				// the outgoing side of a dissolve ran out of handle: hold its last frame
				// tpad clones the last decoded frame; trim keeps the layer exactly its length
				fc = fmt.Sprintf("tpad=stop_mode=clone:stop_duration=%.6f,trim=duration=%s,", hold+0.1, secs(l.Dur)) + fc
				if !strings.Contains(fc, "setpts") {
					fc += "setpts=PTS-STARTPTS,"
				}
			}
			alphaFilter := ""
			if l.XMLOpacity != nil && *l.XMLOpacity != 100 {
				alphaFilter = fmt.Sprintf(",lutyuv=a='round(val*%s/100)'", strconv.FormatFloat(*l.XMLOpacity, 'f', -1, 64))
			}
			if fc != "" {
				fmtOut = "format=yuva420p"
				fg = append(fg, fmt.Sprintf("%s%s%snull[f%d]", vin, warp, fc, li))
				place, _ := l.placement(fw, fh, p.Rate.Float(), fmtOut, true)
				fg = append(fg, fmt.Sprintf("[f%d]%ssetpts=PTS-STARTPTS+%s/TB,%s[v%d]",
					li, norm, secs(l.At), place+alphaFilter, li))
			} else {
				place, _ := l.placement(fw, fh, p.Rate.Float(), fmtOut, alpha)
				fg = append(fg, fmt.Sprintf("%s%s%ssetpts=PTS-STARTPTS+%s/TB,%s[v%d]",
					vin, warp, norm, secs(l.At), place+alphaFilter, li))
			}
			_, at := l.placement(fw, fh, p.Rate.Float(), fmtOut, true)
			fg = append(fg, fmt.Sprintf("%s[v%d]overlay=eof_action=pass:repeatlast=0%s[o%d]", vlast, li, at, li))
			vlast = fmt.Sprintf("[o%d]", li)
			if ok {
				in++
			}
		}
		if !frameOnly && l.Audio && !l.Freeze && pr == nil {
			fmt.Fprintf(&missing, "a%d;", li)
		}
		if l.Audio && !l.Freeze && !frameOnly && pr != nil && pr.Audio { // a frozen picture is silent
			aneed, aneedDur := l.window(fileTime(l.Src, pr).Float(), srcFrame(pr))
			routed := l.hasSplitAudioRoute()
			var sc source
			if routed {
				path, err := r.Reg.Readable(l.Media)
				sc = source{Path: path, OK: err == nil}
			} else {
				sc = r.source(l.Media, false, aneed, aneedDur)
			}
			if sc.OK {
				path := sc.Path
				delay := p.audioDelaySamples(l.At)
				start := fmt.Sprintf("%.6f", math.Max(0, aneed-sc.Off))
				// An explicit seek to zero can bypass AAC priming metadata.
				if start != "0.000000" {
					a = append(a, "-ss", start)
				}
				a = append(a, "-t", fmt.Sprintf("%.6f", aneedDur), "-i", path)
				mix := fmt.Sprintf("[%d:a]", in)
				if routed {
					stream, channel, _ := l.splitAudioSource(pr) // validated for every audio layer before building args
					mix = fmt.Sprintf("[%d:a:%d]pan=stereo|c%d=c%d,", in, stream, l.AudioOut-1, channel)
				} else if !sc.Proxy { // a proxy is already the mix of every stream
					mix = pr.AudioMix(in)
				}
				fg = append(fg, fmt.Sprintf("%s%saresample=48000,aformat=channel_layouts=stereo,%s%sadelay=%dS:all=1[a%d]", mix, l.audioWarp(), l.gain(p.Rate.Float()), fadeChain(l, p.Start.Add(l.At), false), delay, li))
				audio = append(audio, fmt.Sprintf("[a%d]", li))
				in++
			} else {
				fmt.Fprintf(&missing, "a%d;", li)
			}
		}
	}
	// The base layer already supplies the timeline frame clock. A second
	// fps filter can drop the final frame at overlay EOF on FFmpeg 6.
	fg = append(fg, vlast+"format=yuv420p[vout]")
	if !frameOnly {
		fg = append(fg, fmt.Sprintf("%samix=inputs=%d:normalize=0:duration=first[aout]", strings.Join(audio, ""), len(audio)))
	}
	a = append(a, "-filter_complex", strings.Join(fg, ";"), "-map", "[vout]")
	if frameOnly {
		return append(a, "-frames:v", "1", "-q:v", "4", "-f", "mjpeg", out), missing.String(), seek
	}
	a = append(a, "-map", "[aout]", "-t", d,
		"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-crf", "26", "-g", "250",
		"-profile:v", "high", "-level", "4.1", "-ar", "48000")
	if strings.Contains(filepath.Base(out), ".mov") {
		// The export joins PCM before encoding AAC once for the whole cut.
		return append(a, "-c:a", "pcm_s16le", "-f", "mov", out), missing.String(), nil
	}
	a = append(a, "-c:a", "aac", "-b:a", "128k")
	if strings.Contains(filepath.Base(out), ".mp4") {
		// fragmented MP4 for browsers (Media Source Extensions); times start at
		// 0 and the player places each piece at its start
		return append(a, "-movflags", "frag_keyframe+empty_moov+default_base_moof", "-f", "mp4", out), missing.String(), nil
	}
	return append(a, "-output_ts_offset", secs(p.Start), "-muxdelay", "0", "-muxpreload", "0", "-f", "mpegts", out), missing.String(), nil
}

// probes finds which streams each media in the piece has (cached in the
// registry after the first look). Offline media has no probe.
func (r *Renderer) probes(ctx context.Context, p *Piece) (map[tl.MediaID]*media.Probe, error) {
	m := map[tl.MediaID]*media.Probe{}
	for _, l := range p.Layers {
		if _, ok := m[l.Media]; ok {
			continue
		}
		pr, err := r.Proxies.Probe(ctx, l.Media)
		if err != nil {
			if media.IsRenderAsset(l.Media) {
				return nil, err
			}
			pr = nil
		}
		if os.Getenv("VGIT_DEBUG") != "" {
			fmt.Fprintf(os.Stderr, "vgit: probe %s: %+v %v\n", l.Media, pr, err)
		}
		m[l.Media] = pr
	}
	return m, nil
}

// Path returns where a piece is cached for HLS, browsers or file export.
func (r *Renderer) Path(p *Piece, ext string) string {
	if ext != "mp4" && ext != "mov" {
		ext = "ts"
	}
	return filepath.Join(r.Dir, p.Hash()+"."+ext)
}

// Render returns the path of the rendered piece, rendering it if needed.
// Concurrent requests share one ffmpeg; it is killed when nobody waits.
func (r *Renderer) Render(ctx context.Context, p *Piece, ext string) (string, error) {
	out := r.Path(p, ext)
	if _, err := os.Stat(out); err == nil {
		touch(out)
		return out, nil
	}
	f, err := r.share(ctx, out, func(ctx context.Context, f *flight) error {
		var err error
		f.path, err = r.run(ctx, p, out)
		return err
	})
	if err != nil {
		return "", err
	}
	return f.path, nil
}

// Cold segment and frame requests share only an identical output key. Cancel
// the encoder when the last viewer leaves; one viewer must not cancel another.
func (r *Renderer) share(ctx context.Context, key string, run func(context.Context, *flight) error) (*flight, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	f := r.inflight[key]
	// The last waiter cancels its encoder. It may still be reaping the
	// process, but a new request must never join that canceled flight.
	if f == nil || f.waiters == 0 {
		fctx, cancel := context.WithCancel(context.Background())
		f = &flight{done: make(chan struct{}), cancel: cancel}
		r.inflight[key] = f
		go func() {
			f.err = tl.Safe(func() error { return run(fctx, f) })
			cancel()
			r.mu.Lock()
			if r.inflight[key] == f {
				delete(r.inflight, key) // do not evict a newer retry
			}
			r.mu.Unlock()
			close(f.done)
		}()
	}
	f.waiters++
	r.mu.Unlock()
	select {
	case <-f.done:
		return f, f.err
	case <-ctx.Done():
		r.mu.Lock()
		f.waiters--
		if f.waiters == 0 {
			f.cancel()
		}
		r.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (r *Renderer) run(ctx context.Context, p *Piece, out string) (string, error) {
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if fileExists(out) {
		touch(out)
		return out, nil
	}
	os.MkdirAll(r.Dir, 0o755) // survive the cache being cleared while serving
	var stderr bytes.Buffer
	probes, err := r.probes(ctx, p)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	for _, l := range p.Layers {
		if l.StaticAudioLevel == "invalid" {
			return "", fmt.Errorf("piece %d: unsupported saved Premiere XML processing; native rendering is required", p.Index)
		}
		if l.StaticAudioLevel != "" {
			pr := probes[l.Media]
			v, err := strconv.ParseFloat(l.StaticAudioLevel, 64)
			if err != nil || math.IsNaN(v) || v < 0 || v > 3.98109 || !l.Audio || l.Video || l.Freeze || l.hasSplitAudioRoute() || pr == nil || !pr.Audio || pr.AStreams != 1 || pr.Channels != 2 {
				return "", fmt.Errorf("piece %d: static Premiere Audio Levels requires one unmapped stereo stream", p.Index)
			}
		}
		if !l.hasSplitAudioRoute() {
			continue
		}
		if _, _, err := l.splitAudioSource(probes[l.Media]); err != nil {
			return "", fmt.Errorf("piece %d, lane %d, media %s: %w", p.Index, l.Lane, l.Media, err)
		}
		if _, err := r.Reg.Readable(l.Media); err != nil {
			return "", fmt.Errorf("piece %d, lane %d: split audio source %s: %w", p.Index, l.Lane, l.Media, err)
		}
	}
	args, missing, _ := r.args(p, out, false, false, probes)
	if missing != "" {
		// A partial render never occupies the key for the full piece. Resolve
		// sources again on the next request so it recovers when they return.
		sum := sha256.Sum256([]byte(missing))
		ext := filepath.Ext(out)
		out = strings.TrimSuffix(out, ext) + "-offline-" + hex.EncodeToString(sum[:8]) + ext
		if fileExists(out) {
			touch(out)
			return out, nil
		}
	}
	// Renderers coalesce requests per instance, but preview and export can
	// use independent instances in the same process and cache directory.
	// Reserve a private file on the destination filesystem before encoding;
	// one writer must never truncate or remove another writer's output.
	part, err := os.CreateTemp(r.Dir, filepath.Base(out)+".*.part")
	if err != nil {
		return "", err
	}
	tmp := part.Name()
	defer os.Remove(tmp)
	if err := part.Close(); err != nil {
		return "", err
	}
	args[len(args)-1] = tmp
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	debugCmd(cmd)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("render piece %d: %v: %s", p.Index, err, strings.TrimSpace(stderr.String()))
	}
	if missing == "" && filepath.Ext(out) == ".mp4" {
		if n, exact := exactPictureFrames(p); exact {
			if err := checkPreviewPictureCount(ctx, tmp, n); err != nil {
				return "", err
			}
		}
	}
	if err := os.Rename(tmp, out); err != nil {
		return "", err
	}
	return out, nil
}

// Frame renders the picture at timeline time t as JPEG.
func (r *Renderer) Frame(ctx context.Context, tline *tl.Timeline, at tl.Rat) ([]byte, error) {
	return r.FrameIn(ctx, Pieces(tline), tline.Rate, at)
}

// FrameIn is Frame from pieces already cut (app renders included).
func (r *Renderer) FrameIn(ctx context.Context, ps []*Piece, rate tl.Rat, at tl.Rat) ([]byte, error) {
	img, _, err := r.FrameInWithStatus(ctx, ps, rate, at)
	return img, err
}

// PreparedFrame reads the displayed frame from a complete browser piece
// when that piece is already cached. It never opens the source footage.
func (r *Renderer) PreparedFrame(ctx context.Context, ps []*Piece, at tl.Rat) []byte {
	p := pieceAt(ps, at)
	if p == nil {
		return nil
	}
	path := r.Path(p, "mp4")
	if !fileExists(path) {
		return nil
	}
	frame := at.Sub(p.Start).Frame(p.Rate)
	cache := filepath.Join(r.Dir, fmt.Sprintf("%s.review-%d.jpg", p.Hash(), frame))
	img, _, _ := r.sharedFrame(ctx, cache, func(ctx context.Context) ([]byte, bool, error) {
		data, err := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-i", path,
			"-an", "-vf", fmt.Sprintf("select=eq(n\\,%d)", frame), "-frames:v", "1", "-q:v", "4", "-f", "mjpeg", "-").Output()
		if err != nil {
			return nil, false, err
		}
		touch(path)
		return data, true, nil
	})
	return img
}

func pieceAt(ps []*Piece, at tl.Rat) *Piece {
	index := sort.Search(len(ps), func(i int) bool { return at.Less(ps[i].Start.Add(ps[i].Dur)) })
	if index == len(ps) || at.Less(ps[index].Start) {
		return nil
	}
	return ps[index]
}

// FrameInWithStatus reports whether the frame used all required picture inputs.
func (r *Renderer) FrameInWithStatus(ctx context.Context, ps []*Piece, rate tl.Rat, at tl.Rat) ([]byte, bool, error) {
	// a one-frame piece starting at t
	one := tl.I(1).Div(rate)
	p := pieceAt(ps, at)
	if p == nil {
		return nil, false, fmt.Errorf("time %s is outside the timeline", at)
	}
	pc := &Piece{V: 1, Start: at, Dur: one, Rate: p.Rate}
	off := at.Sub(p.Start)
	for _, l := range p.Layers {
		if off.Less(l.At) || !off.Less(l.At.Add(l.Dur)) {
			continue
		}
		l2 := l
		d := off.Sub(l.At)
		if l.Freeze {
			d = tl.Rat{}
		} else if l.Speed != 0 {
			d = ratOf(d.Float() * l.Speed)
		}
		l2.Src = l.Src.Add(d)
		if l.Look != nil {
			l2.ClipAt = l.ClipAt.Add(off.Sub(l.At))
		}
		l2.At = tl.Rat{}
		l2.Dur = minR(one, l.Dur.Sub(off.Sub(l.At)))
		pc.Layers = append(pc.Layers, l2)
	}
	os.MkdirAll(r.Dir, 0o755)
	cache := filepath.Join(r.Dir, pc.Hash()+".jpg")
	return r.sharedFrame(ctx, cache, func(ctx context.Context) ([]byte, bool, error) { return r.decodeFrame(ctx, pc) })
}

func (r *Renderer) decodeFrame(ctx context.Context, pc *Piece) ([]byte, bool, error) {
	var out, stderr bytes.Buffer
	probes, err := r.probes(ctx, pc)
	if err != nil {
		return nil, false, err
	}
	args, missing, seek := r.args(pc, "-", true, true, probes)
	if image := videoToolboxFrame(ctx, args, seek); len(image) != 0 {
		return image, true, nil
	}
	run := func(args []string) error {
		out.Reset()
		stderr.Reset()
		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		debugCmd(cmd)
		cmd.Stdout, cmd.Stderr = &out, &stderr
		return cmd.Run()
	}
	err = run(args)
	if err != nil && ctx.Err() == nil && slices.Contains(args, "-nofind_stream_info") {
		// A damaged or unusually authored file may still need packet probing.
		args, missing, _ = r.args(pc, "-", true, false, probes)
		err = run(args)
	}
	if err != nil {
		return nil, false, fmt.Errorf("frame: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), missing == "", nil
}

func (r *Renderer) sharedFrame(ctx context.Context, cache string, decode func(context.Context) ([]byte, bool, error)) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	read := func() ([]byte, bool) {
		data := r.readScrubJPEG(cache)
		if data == nil {
			return nil, false
		}
		touch(cache)
		return data, true
	}
	if b, ok := read(); ok {
		return b, true, nil
	}
	f, err := r.share(ctx, cache, func(ctx context.Context, f *flight) error {
		// An earlier writer may have completed between the cache lookup
		// and joining. Do not launch another decoder in that window.
		if b, ok := read(); ok {
			f.image, f.complete = b, true
			return nil
		}
		var e error
		f.image, f.complete, e = decode(ctx)
		if e != nil {
			return e
		}
		if err := r.validateScrubJPEG(f.image); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.complete {
			cacheFrame(cache, f.image)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	// Each caller owns the returned bytes, as it does on a disk cache hit.
	return bytes.Clone(f.image), f.complete, nil
}

func cacheFrame(path string, data []byte) {
	f, err := os.CreateTemp(filepath.Dir(path), "frame-*.part")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if closeErr := f.Close(); writeErr == nil && closeErr == nil {
		_ = os.Rename(f.Name(), path)
	}
}

// Playlist writes an HLS VOD playlist; piece i is fetched from url(i).
func Playlist(ps []*Piece, url func(i int) string) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	target := int(PieceLen.Float() + 0.999)
	for _, p := range ps {
		if d := int(math.Ceil(p.Dur.Float() - 1e-9)); d > target {
			target = d
		}
	}
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n", target)
	for i, p := range ps {
		fmt.Fprintf(&b, "#EXTINF:%.6f,\n%s\n", p.Dur.Float(), url(i))
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

// Region is a stretch of time that differs between two versions.
type Region struct {
	Item   tl.ItemID `json:"item"`
	Kind   string    `json:"kind"`
	What   string    `json:"what"`
	Before *Span     `json:"before,omitempty"` // where it was in a
	After  *Span     `json:"after,omitempty"`  // where it is in b
}

type Span struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Changes says where to look and listen to see what changed from a to b:
// for each change, the span in the old version and in the new one, so a
// player can show them side by side ("play the change").
func Changes(a, b *tl.Timeline) []Region {
	sa, sb := a.Derive(), b.Derive()
	var out []Region
	for _, c := range tl.Diff(a, b) {
		r := Region{Item: c.Item, Kind: c.Kind, What: c.Describe()}
		if s, ok := sa[c.Item]; ok {
			r.Before = &Span{s.Start.Float(), s.End.Float()}
		}
		if s, ok := sb[c.Item]; ok {
			r.After = &Span{s.Start.Float(), s.End.Float()}
		}
		out = append(out, r)
	}
	return out
}

// Same counts the pieces of b that are byte-identical to a piece of a, i.e.
// already rendered if a was played: the cost of switching from a to b.
func Same(a, b []*Piece) (shared int) {
	seen := map[string]bool{}
	for _, p := range a {
		seen[p.Hash()] = true
	}
	for _, p := range b {
		if seen[p.Hash()] {
			shared++
		}
	}
	return
}

// touch marks a cache file as just used, so trimming evicts the least
// recently watched pieces first.
func touch(p string) {
	now := time.Now()
	os.Chtimes(p, now, now)
}

// TrimCache deletes leftovers of killed renders and then the least recently
// used pieces until the cache is at most max bytes. It returns bytes freed.
func TrimCache(dir string, max int64) (int64, error) {
	es, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	type f struct {
		p    string
		size int64
		t    time.Time
	}
	var fs []f
	var total, freed int64
	for _, e := range es {
		fi, err := e.Info()
		if err != nil || e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if strings.HasSuffix(p, ".part") {
			if time.Since(fi.ModTime()) > 10*time.Minute && os.Remove(p) == nil {
				freed += fi.Size()
			}
			continue
		}
		fs = append(fs, f{p, fi.Size(), fi.ModTime()})
		total += fi.Size()
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].t.Before(fs[j].t) })
	for _, x := range fs {
		if total <= max {
			break
		}
		if os.Remove(x.p) == nil {
			total -= x.size
			freed += x.size
		}
	}
	return freed, nil
}

// Peaks returns n loudness values (0..1) across one item's audio, for
// drawing a waveform on the timeline. The result is cached on disk.
func (r *Renderer) Peaks(ctx context.Context, t *tl.Timeline, id tl.ItemID, n int) ([]byte, error) {
	it := t.Items[id]
	if it == nil || it.Media == "" || it.Kind == tl.KTransition {
		return nil, fmt.Errorf("item %s has no audio", id)
	}
	if n < 8 || n > 2000 {
		return nil, fmt.Errorf("n must be 8..2000")
	}
	pr, _ := r.Proxies.Probe(ctx, it.Media)
	if pr != nil && !pr.Audio {
		return nil, fmt.Errorf("item %s has no audio", id)
	}
	start := fileTime(it.In.Sub(mediaStart(t.Media[it.Media])), pr).Float()
	dur := it.Dur().Float()
	sc := r.source(it.Media, false, start, dur)
	if !sc.OK {
		return nil, fmt.Errorf("media of %s is offline", id)
	}
	path := sc.Path
	start = math.Max(0, start-sc.Off)
	if !(dur > 0) {
		return nil, fmt.Errorf("item %s is empty", id)
	}
	// Re-recording into the same filename changes its media ID, not its
	// path. A waveform from the previous recording must not win the cache.
	// Keep the path as well: original and proxy samples can differ.
	sum := sha256.Sum256([]byte(fmt.Sprintf("pk2|%q|%q|%.6f|%.6f|%d", it.Media, path, start, dur, n)))
	cache := filepath.Join(r.Dir, hex.EncodeToString(sum[:8])+".pk")
	if b, err := os.ReadFile(cache); err == nil && len(b) == n {
		touch(cache)
		return b, nil
	}
	r.sem <- struct{}{}
	defer func() { <-r.sem }()
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-ss", fmt.Sprintf("%.6f", start),
		"-t", fmt.Sprintf("%.6f", dur), "-i", path, "-vn", "-ac", "1", "-ar", "8000", "-f", "s16le", "-")
	debugCmd(cmd)
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("waveform: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	raw := out.Bytes()
	samples := len(raw) / 2
	peaks := make([]byte, n)
	for i := 0; i < n && samples > 0; i++ {
		lo, hi := i*samples/n, (i+1)*samples/n
		if hi <= lo {
			hi = lo + 1
		}
		var m int
		for j := lo; j < hi && j < samples; j++ {
			v := int(int16(uint16(raw[2*j]) | uint16(raw[2*j+1])<<8))
			if v < 0 {
				v = -v
			}
			if v > m {
				m = v
			}
		}
		peaks[i] = byte(m * 255 / 32768)
	}
	os.WriteFile(cache, peaks, 0o644)
	return peaks, nil
}

// window is the stretch of the file a layer reads, given the file time of its
// first frame: longer or shorter under a speed change, ending at src when
// playing backwards, a single frame when frozen.
func (l Layer) window(src, frame float64) (from, dur float64) {
	d := l.Dur.Float()
	switch {
	case l.Freeze:
		return src, 0.25
	case l.Speed < 0: // backwards from the frame at src: include it, stop half a frame after it
		return math.Max(0, src+d*l.Speed+frame/2), d * -l.Speed
	case l.Speed != 0:
		return src, d*l.Speed + frame
	}
	return src, d
}

// srcFrame is one frame of the media, for windows that must include an edge frame.
func srcFrame(pr *media.Probe) float64 {
	if pr != nil && pr.Rate.N > 0 && pr.Rate.D > 0 {
		return 1 / pr.Rate.Float()
	}
	return 1.0 / 24
}

// videoWarp retimes the decoded frames to the layer's length. Output frame at
// time T shows the source frame on screen at media time start+T*speed. When two
// source frames land in one output slot the fps filter keeps the later one, so
// rounding up leaves each slot the earlier, correct frame;
// the end is padded and trimmed so the layer is exactly its length.
func (l Layer) videoWarp(rate tl.Rat) string {
	pad := fmt.Sprintf("fps=%s:round=up,tpad=stop_mode=clone:stop_duration=0.25,trim=duration=%s,setpts=PTS-STARTPTS,", rate, secs(l.Dur))
	switch {
	case l.Freeze:
		// A one-frame trim can yield a zero-duration frame, which tpad
		// does not reliably extend. Cache that frame and generate
		// the exact number of frames on the project clock instead.
		frames := -l.Dur.Neg().Frame(rate)
		return fmt.Sprintf("trim=end_frame=1,loop=loop=-1:size=1:start=0,settb=expr=1/(%s),setpts=N,trim=end_frame=%d,", rate, frames)
	case l.Speed < 0:
		return fmt.Sprintf("reverse,setpts=(PTS-STARTPTS)/%.9g,", -l.Speed) + pad
	case l.Speed != 0:
		return fmt.Sprintf("setpts=(PTS-STARTPTS)/%.9g,", l.Speed) + pad
	}
	return ""
}

// audioWarp changes the sound's speed keeping its pitch (atempo accepts 0.5x
// to 100x per stage, so slow speeds chain stages); backwards is reversed.
func (l Layer) audioWarp() string {
	if l.Speed == 0 || l.Speed == 1 {
		return ""
	}
	f := ""
	if l.Speed < 0 {
		f = "areverse,"
	}
	k := math.Abs(l.Speed)
	for k < 0.5 {
		f += "atempo=0.5,"
		k *= 2
	}
	for k > 100 {
		f += "atempo=100,"
		k /= 100
	}
	if math.Abs(k-1) > 1e-9 {
		f += fmt.Sprintf("atempo=%.9g,", k)
	}
	return f
}

// fitted is the size of a picture fitted into the frame (square pixels, turned
// upright), the size Resolve's zoom of 1 and its pan and tilt are measured on.
func fitted(pr *media.Probe) (float64, float64) {
	w, h := float64(W), float64(H)
	if pr != nil && pr.Width > 0 && pr.Height > 0 {
		w, h = float64(pr.Width), float64(pr.Height)
		if pr.SAR > 0 {
			w *= pr.SAR
		}
		if pr.Rotation == 90 || pr.Rotation == 270 {
			w, h = h, w
		}
	}
	k := math.Min(float64(W)/w, float64(H)/h)
	return w * k, h * k
}
