// Package otio converts between OpenTimelineIO JSON (.otio, written by
// Resolve, Premiere via adapters, FCP via otio-fcpx, Avid, etc.) and vgit
// timelines.
//
// Import is lossless: every OTIO field vgit does not model is kept in item
// Props ("otio.<field>") or timeline/lane Extra and written back on export.
// vgit identity and anchors ride along in metadata.vgit, but the positions
// in the file always win: an anchor is only trusted if it still places the
// item exactly where the editing app put it.
package otio

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"sort"
	"strings"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

type obj map[string]json.RawMessage

func (o obj) str(k string) string {
	var s string
	json.Unmarshal(o[k], &s)
	return s
}

func (o obj) schema() string {
	s := o.str("OTIO_SCHEMA")
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return s[:i]
	}
	return s
}

func (o obj) sub(k string) obj {
	var m obj
	json.Unmarshal(o[k], &m)
	return m
}

func (o obj) list(k string) []obj {
	var l []obj
	json.Unmarshal(o[k], &l)
	return l
}

// raw encodes v canonically: sorted keys, no spacing, numbers in Go's
// shortest form, so the same OTIO value always stores as the same bytes no
// matter which app or library wrote the file.
func raw(v any) json.RawMessage {
	b := tl.Canon(v)
	var x any
	if json.Unmarshal(b, &x) != nil {
		return b
	}
	return bytes.TrimRight(tl.Canon(x), "\n")
}

// ---- time ----

type rtime struct {
	Value float64 `json:"value"`
	Rate  float64 `json:"rate"`
}

// Rate recognises NTSC rates exactly: 23.976 -> 24000/1001, 29.97 -> 30000/1001.
func Rate(f float64) (tl.Rat, error) {
	if !(f > 0) || math.IsInf(f, 0) || f > Flick {
		return tl.Rat{}, fmt.Errorf("bad rate %v", f)
	}
	if r := math.Round(f); math.Abs(f-r) < 1e-9 {
		return tl.I(int64(r)), nil
	}
	if n := math.Round(f * 1001 / 1000); math.Abs(f-n*1000/1001) < 1e-3 {
		return tl.R(int64(n)*1000, 1001), nil
	}
	return ratOf(f), nil
}

// ratOf turns a float into the simplest fraction within 1e-9 (denominator
// at most 1e6). Frame counts in OTIO are nearly always integers.
func ratOf(f float64) tl.Rat {
	if r := math.Round(f); math.Abs(f-r) < 1e-6 {
		return tl.I(int64(r))
	}
	// continued fractions
	h0, h1, k0, k1 := int64(0), int64(1), int64(1), int64(0)
	x := f
	for i := 0; i < 40; i++ {
		a := int64(math.Floor(x))
		h0, h1 = h1, a*h1+h0
		k0, k1 = k1, a*k1+k0
		if k1 > 1e6 {
			h1, k1 = h0, k0
			break
		}
		if math.Abs(float64(h1)/float64(k1)-f) < 1e-9 {
			break
		}
		x = 1 / (x - float64(a))
		if math.IsInf(x, 0) {
			break
		}
	}
	return tl.R(h1, k1)
}

func (r rtime) secs() (sec, rate tl.Rat, err error) {
	rate, err = Rate(r.Rate)
	if err != nil {
		return
	}
	if math.IsNaN(r.Value) || math.IsInf(r.Value, 0) || math.Abs(r.Value/r.Rate) > maxSecs {
		return sec, rate, fmt.Errorf("time %v at %v fps is out of range (over 30 years)", r.Value, r.Rate)
	}
	err = tl.Try(func() { sec = Snap(ratOf(r.Value).Div(rate)) })
	return
}

// Flick is 1/705,600,000 s: it divides every standard frame rate (24, 25,
// 30, 48, 50, 60, 120 and their /1001 NTSC versions) and audio rate (8k to
// 192k) exactly. Imported times that are not already on it are rounded to
// it (under 1.5 ns), so sums of times can never overflow.
const Flick = 705600000

const maxSecs = 1e9 // ~31 years; far beyond any timeline, far below overflow

// Snap rounds a time to the flick grid when it is not exact already.
func Snap(t tl.Rat) tl.Rat {
	if Flick%t.D == 0 {
		return t
	}
	f := math.Round(t.Float() * Flick)
	return tl.R(int64(f), Flick)
}

func timeObj(sec, rate tl.Rat) json.RawMessage {
	var v float64
	exact := false
	tl.Try(func() {
		x := sec.Mul(rate)
		v, exact = x.Float(), x.D == 1
	})
	if !exact && Flick%sec.D == 0 {
		// not a whole frame at this rate: write flicks, an integer, so it
		// reads back to the same exact time
		rate = tl.I(Flick)
		v = float64(sec.N * (Flick / sec.D))
	}
	return raw(map[string]any{"OTIO_SCHEMA": "RationalTime.1", "value": v, "rate": rate.Float()})
}

func rangeObj(start, dur, rate tl.Rat) json.RawMessage {
	return raw(map[string]any{"OTIO_SCHEMA": "TimeRange.1", "start_time": timeObj(start, rate), "duration": timeObj(dur, rate)})
}

// ---- import (single pass: the file is decoded once into plain values) ----

type imp map[string]any

func (o imp) str(k string) string { s, _ := o[k].(string); return s }

func (o imp) schema() string {
	s := o.str("OTIO_SCHEMA")
	if i := strings.IndexByte(s, '.'); i >= 0 {
		s = s[:i]
	}
	if s == "Sequence" { // OTIO's old name for Track
		return "Track"
	}
	return s
}

func (o imp) sub(k string) imp { m, _ := o[k].(map[string]any); return m }

func (o imp) list(k string) []imp {
	l, _ := o[k].([]any)
	out := make([]imp, 0, len(l))
	for _, x := range l {
		m, _ := x.(map[string]any)
		out = append(out, m)
	}
	return out
}

// rawv encodes an already-decoded value canonically (same bytes raw gives).
func rawv(v any) json.RawMessage { return bytes.TrimRight(tl.Canon(v), "\n") }

// into copies a decoded value into a typed struct (small things only).
func into(v any, dst any) {
	if v == nil {
		return
	}
	json.Unmarshal(rawv(v), dst)
}

func rtimeOf(v any) (rtime, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return rtime{}, false
	}
	val, ok1 := m["value"].(float64)
	rate, ok2 := m["rate"].(float64)
	return rtime{val, rate}, ok1 && ok2
}

func parseRange(v any) (start, dur, rate tl.Rat, ok bool, err error) {
	m, isMap := v.(map[string]any)
	if !isMap {
		if v != nil {
			err = errors.New("time range is not an object")
		}
		return
	}
	st, ok1 := rtimeOf(m["start_time"])
	du, ok2 := rtimeOf(m["duration"])
	if !ok2 {
		return start, dur, rate, false, errors.New("time range without a duration")
	}
	var r2 tl.Rat
	if ok1 {
		if start, rate, err = st.secs(); err != nil {
			return
		}
	}
	if dur, r2, err = du.secs(); err != nil {
		return
	}
	if !ok1 || st.Rate == 0 {
		rate = r2
	}
	return start, dur, rate, true, nil
}

// MediaFunc maps a media reference's target_url to a media id (the repo
// passes its content-hash registry). nil means "path:<url>".
type MediaFunc func(url string) tl.MediaID

type vgitMeta struct {
	ID               tl.ItemID                  `json:"id,omitempty"`
	Anchor           *tl.Anchor                 `json:"anchor,omitempty"`
	Lane             *int                       `json:"lane,omitempty"`
	Props            map[string]json.RawMessage `json:"props,omitempty"`
	Rate             *tl.Rat                    `json:"rate,omitempty"`
	ImplicitLaneName string                     `json:"implicit_lane_name,omitempty"`
}

// piece is an imported element before ids are assigned.
type piece struct {
	it       *tl.Item
	want     tl.ItemID // id from metadata.vgit
	anchor   *tl.Anchor
	lane     int
	start    tl.Rat
	story    bool
	trackIdx int
}

// Import reads OTIO JSON. prev (may be nil) is the last committed timeline:
// clips whose vgit ids were lost (copied in the app, or the app dropped
// metadata) are matched back to it by source media and range.
func Import(data []byte, prev *tl.Timeline, mf MediaFunc) (*tl.Timeline, error) {
	return importDocument(data, prev, mf, false)
}

// ImportWithStrictClipIdentity is for an adapter whose external clip IDs
// cannot identify repeated edit occurrences across exports. It refuses
// ambiguous reconciliation instead of choosing the first source match.
func ImportWithStrictClipIdentity(data []byte, prev *tl.Timeline, mf MediaFunc) (*tl.Timeline, error) {
	return importDocument(data, prev, mf, true)
}

func importDocument(data []byte, prev *tl.Timeline, mf MediaFunc, strictIdentity bool) (out *tl.Timeline, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("otio: %v", r)
			if os.Getenv("VGIT_DEBUG") != "" {
				os.Stderr.Write(debug.Stack())
			}
		}
	}()
	var root any
	if err := json.Unmarshal(protectNonFinite(data), &root); err != nil {
		return nil, fmt.Errorf("otio: not JSON: %w", err)
	}
	top, _ := root.(map[string]any)
	if imp(top).schema() != "Timeline" {
		return nil, fmt.Errorf("otio: top-level schema is %q, want Timeline", imp(top).str("OTIO_SCHEMA"))
	}
	return importTimeline(imp(top), prev, mf, strictIdentity)
}

func importTimeline(top imp, prev *tl.Timeline, mf MediaFunc, strictIdentity bool) (*tl.Timeline, error) {
	stack := top.sub("tracks")
	if stack.schema() != "Stack" {
		return nil, errors.New("otio: timeline has no track stack")
	}
	if mf == nil {
		mf = func(u string) tl.MediaID { return tl.MediaID("path:" + u) }
	}
	t := tl.New(top.str("name"), tl.I(24))
	t.Extra = map[string]json.RawMessage{}
	keepRest(top, t.Extra, "name", "tracks", "OTIO_SCHEMA", "metadata")
	var topVM struct {
		Rate  *tl.Rat     `json:"rate"`
		Media []*tl.Media `json:"media"`
	}
	if md := stripVgit(top.sub("metadata"), &topVM); md != nil {
		t.Extra["otio.metadata"] = rawv(md)
	}
	stackRest := map[string]any{}
	for k, v := range stack {
		if k != "children" {
			stackRest[k] = v
		}
	}
	if string(rawv(stackRest)) != string(raw(defaultStack())) {
		t.Extra["otio.stack"] = rawv(stackRest)
	}

	tracks := stack.list("children")
	// lanes: metadata.vgit.lane wins; else first video track is the
	// storyline (0), other video 1,2,.. audio -1,-2,..
	lanes := make([]int, len(tracks))
	used := map[int]bool{}
	story := -1
	for i, tr := range tracks {
		if tr.schema() != "Track" {
			return nil, fmt.Errorf("otio: stack child %d is %q, want Track", i, tr.str("OTIO_SCHEMA"))
		}
		var vm vgitMeta
		into(tr.sub("metadata")["vgit"], &vm)
		// tracks may share a lane (packed overlaps), but only one is the storyline
		if vm.Lane != nil && *vm.Lane > -1000 && *vm.Lane < 1000 && !(*vm.Lane == 0 && story >= 0) {
			lanes[i] = *vm.Lane
			if *vm.Lane == 0 && story < 0 {
				story = i
			}
		} else {
			lanes[i] = math.MinInt32
		}
	}
	if story < 0 {
		for i, tr := range tracks {
			if lanes[i] == math.MinInt32 && tr.str("kind") != "Audio" {
				story, lanes[i] = i, 0
				break
			}
		}
	}
	if story < 0 {
		for i := range tracks {
			if lanes[i] == math.MinInt32 {
				story, lanes[i] = i, 0
				break
			}
		}
	}
	for _, l := range lanes {
		used[l] = true
	}
	nv, na := 1, -1
	for i, tr := range tracks {
		if lanes[i] != math.MinInt32 {
			continue
		}
		if tr.str("kind") == "Audio" {
			for used[na] {
				na--
			}
			lanes[i] = na
		} else {
			for used[nv] {
				nv++
			}
			lanes[i] = nv
		}
		used[lanes[i]] = true
	}

	rateSet := false
	var pieces []*piece
	for ti, tr := range tracks {
		lane := lanes[ti]
		extra := map[string]json.RawMessage{}
		keepRest(tr, extra, "name", "kind", "children", "OTIO_SCHEMA", "metadata")
		var vm vgitMeta
		if md := stripVgit(tr.sub("metadata"), &vm); md != nil {
			extra["otio.metadata"] = rawv(md)
		}
		implicit := vm.ImplicitLaneName != "" && vm.Lane != nil && *vm.Lane == lane &&
			vm.ImplicitLaneName == tr.str("name") && tr.str("kind") == defaultLaneKind(lane) && len(extra) == 0
		if _, ok := t.Lanes[lane]; !ok && !implicit {
			t.Lanes[lane] = tl.Lane{Name: tr.str("name"), Kind: tr.str("kind"), Extra: nilIfEmpty(extra)}
		}
		pos := tl.Rat{}
		var pendingTrans json.RawMessage
		var lastOnTrack *tl.Item
		for ci, ch := range tr.list("children") {
			if ch == nil {
				return nil, fmt.Errorf("otio: track %d item %d is not an object", ti, ci)
			}
			kind := ch.schema()
			if kind == "Transition" {
				if ti == story {
					in, ok1 := rtimeOf(ch["in_offset"])
					outo, ok2 := rtimeOf(ch["out_offset"])
					is, _, err1 := in.secs()
					os, _, err2 := outo.secs()
					if !ok1 || !ok2 || err1 != nil || err2 != nil || is.Less(tl.Rat{}) || os.Less(tl.Rat{}) {
						return nil, fmt.Errorf("otio: track %d transition %d: bad offsets", ti, ci)
					}
					it := &tl.Item{Kind: tl.KTransition, Name: ch.str("name"), Out: is.Add(os), Props: map[string]json.RawMessage{}}
					keepRest(ch, it.Props, "name", "OTIO_SCHEMA", "metadata", "in_offset", "out_offset")
					if !is.Eq(os) {
						it.Props["otio.in_offset"] = rawv(ch["in_offset"])
					}
					if ch.str("transition_type") == "SMPTE_Dissolve" {
						delete(it.Props, "otio.transition_type")
					}
					p := &piece{it: it, story: true, start: pos, trackIdx: ti}
					p.want, _, _ = readVgit(ch, it.Props)
					pieces = append(pieces, p)
				} else {
					pendingTrans = rawv(map[string]any(ch))
				}
				continue
			}
			start, dur, rate, ok, err := parseRange(ch["source_range"])
			if err != nil {
				return nil, fmt.Errorf("otio: track %d item %d: %w", ti, ci, err)
			}
			var mediaID tl.MediaID
			if kind == "Clip" || kind == "Stack" || kind == "Track" {
				var m *tl.Media
				var ar any
				mediaID, m, ar = mediaOf(ch, kind, mf)
				if !ok {
					start, dur, rate, ok, err = parseRange(ar)
					if err != nil || !ok {
						return nil, fmt.Errorf("otio: track %d item %d (%s) has no source range", ti, ci, ch.str("name"))
					}
				}
				if old := t.Media[mediaID]; old == nil {
					if m.Rate.IsZero() {
						m.Rate = rate
					}
					t.Media[mediaID] = m
				}
			} else if kind == "Gap" {
				if !ok {
					return nil, fmt.Errorf("otio: track %d gap %d has no duration", ti, ci)
				}
			} else {
				return nil, fmt.Errorf("otio: track %d item %d: unsupported schema %q", ti, ci, ch.str("OTIO_SCHEMA"))
			}
			if dur.Cmp(tl.Rat{}) < 0 {
				return nil, fmt.Errorf("otio: track %d item %d has negative duration", ti, ci)
			}
			if !rateSet && ti == story {
				t.Rate, rateSet = rate, true
			}
			if dur.IsZero() {
				continue // zero-length items carry no picture or sound
			}
			itemStart := pos
			pos = pos.Add(dur)
			if kind == "Gap" && ti != story {
				if pendingTrans != nil && lastOnTrack != nil { // a fade out before a gap belongs to the clip before it
					lastOnTrack.Props["otio.transition_after"] = pendingTrans
					pendingTrans = nil
				}
				continue // spacing on a secondary track
			}
			it := &tl.Item{Kind: tl.KClip, Name: ch.str("name"), Media: mediaID, In: start, Out: start.Add(dur), Rate: rate, Props: map[string]json.RawMessage{}}
			if kind == "Gap" {
				it.Kind, it.Media = tl.KGap, ""
			}
			keepRest(ch, it.Props, "name", "source_range", "media_reference", "media_references", "active_media_reference_key", "metadata", "children", "OTIO_SCHEMA")
			if kind == "Clip" && ch.str("OTIO_SCHEMA") != "Clip.2" {
				it.Props["otio.OTIO_SCHEMA"] = rawv(ch["OTIO_SCHEMA"])
			}
			p := &piece{it: it, lane: lane, start: itemStart, story: ti == story, trackIdx: ti}
			var vr *tl.Rat
			p.want, p.anchor, vr = readVgit(ch, it.Props)
			if vr != nil && vr.N > 0 && vr.D > 0 {
				it.Rate = *vr // the clip's own rate, exact even when times were written in flicks
			}
			if pendingTrans != nil {
				it.Props["otio.transition_before"] = pendingTrans
				pendingTrans = nil
			}
			if ti != story {
				lastOnTrack = it
			}
			pieces = append(pieces, p)
		}
		if pendingTrans != nil && lastOnTrack != nil { // a fade out at the end of a secondary track
			lastOnTrack.Props["otio.transition_after"] = pendingTrans
		}
	}
	for _, m := range topVM.Media { // media no clip uses right now
		if m != nil && m.ID != "" && t.Media[m.ID] == nil {
			t.Media[m.ID] = m
		}
	}
	switch gst, ok := rtimeOf(top["global_start_time"]); {
	case topVM.Rate != nil && topVM.Rate.N > 0 && topVM.Rate.D > 0:
		t.Rate = *topVM.Rate
	case ok && gst.Rate > 0:
		if r, err := Rate(gst.Rate); err == nil {
			t.Rate = r
		}
	}
	for _, p := range pieces {
		if p.it.Kind == tl.KTransition {
			p.it.Rate = t.Rate
		}
	}
	if err := assignIDs(pieces, prev, strictIdentity); err != nil {
		return nil, err
	}
	for _, p := range pieces {
		t.Items[p.it.ID] = p.it
		if p.story {
			t.Storyline = append(t.Storyline, p.it.ID)
		}
	}
	placeAnchors(t, pieces)
	if len(t.Extra) == 0 {
		t.Extra = nil
	}
	for _, it := range t.Items {
		if len(it.Props) == 0 {
			it.Props = nil
		}
	}
	return t, t.Err()
}

func defaultStack() obj {
	return obj{"OTIO_SCHEMA": raw("Stack.1"), "name": raw("tracks")}
}

// stripVgit removes metadata.vgit (decoding it into v when non-nil) and
// returns what is left, or nil if nothing is. It copies: the input is kept.
func stripVgit(md imp, v any) map[string]any {
	if md == nil {
		return nil
	}
	if v != nil {
		into(md["vgit"], v)
	}
	out := map[string]any{}
	for k, x := range md {
		if k != "vgit" {
			out[k] = x
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func nilIfEmpty(m map[string]json.RawMessage) map[string]json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	return m
}

func keepRest(o imp, dst map[string]json.RawMessage, skip ...string) {
outer:
	for k, v := range o {
		for _, s := range skip {
			if k == s {
				continue outer
			}
		}
		dst["otio."+k] = rawv(v)
	}
}

// readVgit pulls metadata.vgit out and keeps the rest of metadata in props.
func readVgit(o imp, props map[string]json.RawMessage) (tl.ItemID, *tl.Anchor, *tl.Rat) {
	var vm vgitMeta
	if md := stripVgit(o.sub("metadata"), &vm); md != nil {
		props["otio.metadata"] = rawv(md)
	}
	for k, v := range vm.Props {
		if !strings.HasPrefix(k, "otio.") {
			props[k] = v
		}
	}
	return vm.ID, vm.Anchor, vm.Rate
}

// mediaOf returns the clip's media and its available_range (decoded).
func mediaOf(ch imp, kind string, mf MediaFunc) (tl.MediaID, *tl.Media, any) {
	if kind == "Stack" || kind == "Track" {
		// nested sequence / compound clip (a Stack or a Track inside a track):
		// kept opaque, addressed by content, written back with its own schema
		b := rawv(map[string]any(ch))
		h := sha256.Sum256(rawv(map[string]any{"schema": kind, "children": ch["children"]}))
		id := tl.MediaID("otio-stack:" + hex.EncodeToString(h[:8]))
		return id, &tl.Media{ID: id, Extra: map[string]json.RawMessage{"otio.stack": b}}, nil
	}
	refs := ch.sub("media_references")
	var ref imp
	if refs != nil {
		key := ch.str("active_media_reference_key")
		if key == "" {
			key = "DEFAULT_MEDIA"
		}
		ref = refs.sub(key)
	} else {
		ref = ch.sub("media_reference")
	}
	var vm struct {
		Media *tl.Media `json:"media"`
		Synth bool      `json:"synth"`
	}
	var cleanRef map[string]any
	var ar any
	if ref != nil {
		cleanRef = map[string]any{}
		for k, v := range ref {
			cleanRef[k] = v
		}
		rmd := stripVgit(ref.sub("metadata"), &vm)
		if rmd == nil {
			rmd = map[string]any{}
		}
		cleanRef["metadata"] = rmd
		if x, ok := ref["available_range"]; ok && x != nil {
			ar = x
		}
	}
	// The file's bytes win over what the metadata remembers: a clip re-rendered
	// under the same name is new media. Metadata is used when the file is
	// offline (or matches).
	url := ref.str("target_url")
	if vm.Media != nil && url != "" {
		if id := mf(url); !strings.HasPrefix(string(id), "path:") && id != vm.Media.ID {
			vm.Media = nil
		}
	}
	if vm.Media != nil && vm.Media.ID != "" && (vm.Media.URL == "" || vm.Media.URL == url) {
		m := vm.Media
		if !vm.Synth {
			if m.Extra == nil {
				m.Extra = map[string]json.RawMessage{}
			}
			m.Extra["otio.ref"] = rawv(cleanRef)
		}
		return m.ID, m, ar
	}
	m := &tl.Media{Extra: map[string]json.RawMessage{}}
	if ref != nil {
		m.Extra["otio.ref"] = rawv(cleanRef)
		if ar != nil {
			m.Extra["available_range"] = rawv(ar)
			if _, _, r, ok, err := parseRange(ar); err == nil && ok {
				m.Rate = r
			}
		}
	}
	if ref.schema() == "ExternalReference" && url != "" {
		m.ID, m.URL = mf(url), url
	} else {
		// missing / generator / image-sequence reference: identity is its content
		h := sha256.Sum256(rawv(cleanRef))
		m.ID = tl.MediaID("ref:" + hex.EncodeToString(h[:8]))
		if ref == nil {
			m.ID = tl.MediaID("ref:none:" + ch.str("name"))
		}
	}
	return m.ID, m, ar
}

// assignIDs keeps metadata ids (first use wins when an app duplicated a clip
// together with its metadata), then matches the rest to prev by exact source
// range, then by overlapping range on the same media, then makes new ids.
func assignIDs(ps []*piece, prev *tl.Timeline, strict bool) error {
	taken := map[tl.ItemID]bool{}
	for _, p := range ps {
		if p.want != "" && !taken[p.want] && validID(p.want) {
			p.it.ID = p.want
			taken[p.want] = true
		}
	}
	if prev != nil {
		type key struct {
			k     tl.Kind
			m     tl.MediaID
			in, o string
			lane  int
			name  string
		}
		laneOf := func(it *tl.Item) int {
			if it.Anchor == nil {
				return 0
			}
			return it.Anchor.Lane
		}
		exact := map[key][]tl.ItemID{}
		pos := prev.Derive()
		ids := prev.SortedIDs()
		sort.SliceStable(ids, func(i, j int) bool { return pos[ids[i]].Start.Less(pos[ids[j]].Start) })
		for _, id := range ids {
			if taken[id] {
				continue
			}
			it := prev.Items[id]
			k := key{k: it.Kind, m: it.Media, in: it.In.String(), o: it.Out.String(), lane: laneOf(it)}
			for _, lane := range []int{k.lane, math.MinInt32} {
				k.lane, k.name = lane, ""
				exact[k] = append(exact[k], id)
				if it.Name != "" {
					k.name = it.Name
					exact[k] = append(exact[k], id)
				}
			}
		}
		keyFor := func(p *piece, byName, anyLane bool) key {
			k := key{k: p.it.Kind, m: p.it.Media, in: p.it.In.String(), o: p.it.Out.String(), lane: p.lane}
			if byName {
				k.name = p.it.Name
			}
			if anyLane {
				k.lane = math.MinInt32
			}
			return k
		}
		bind := func(p *piece, id tl.ItemID) { p.it.ID, taken[id] = id, true }
		ambiguous := func(p *piece) error {
			return fmt.Errorf("ambiguous clip identity for %q at %ss (lane %d, source %s–%ss); restore the original clip positions or provide an XML export with stable VGit clip IDs", p.it.Name, p.start, p.lane, p.it.In, p.it.Out)
		}
		// Same source alone identifies a clip only when exactly one prior
		// and one incoming occurrence remain. In strict mode, first bind
		// all unambiguous original slots in the exact-match bucket.
		// This preserves unchanged repeats and avoids order-dependent
		// matching when a moved occurrence is encountered before a fixed one.
		strictExact := func(byName, anyLane bool) error {
			groups := make(map[key][]*piece)
			var order []key
			for _, p := range ps {
				if p.it.Kind != tl.KClip || p.it.ID != "" || byName && p.it.Name == "" {
					continue
				}
				k := keyFor(p, byName, anyLane)
				if len(groups[k]) == 0 {
					order = append(order, k)
				}
				groups[k] = append(groups[k], p)
			}
			type slot struct {
				lane  int
				start tl.Rat
			}
			for _, k := range order {
				incoming := groups[k]
				var candidates []tl.ItemID
				for _, id := range exact[k] {
					if !taken[id] {
						candidates = append(candidates, id)
					}
				}
				if len(candidates) == 0 {
					continue
				}
				if len(incoming) == 1 && len(candidates) == 1 {
					bind(incoming[0], candidates[0])
					continue
				}
				at := make(map[slot][]tl.ItemID, len(candidates))
				for _, id := range candidates {
					s := slot{laneOf(prev.Items[id]), pos[id].Start}
					at[s] = append(at[s], id)
				}
				var pending []*piece
				for _, p := range incoming {
					s := slot{p.lane, p.start}
					if match := at[s]; len(match) == 1 && !taken[match[0]] {
						bind(p, match[0])
					} else {
						pending = append(pending, p)
					}
				}
				var left []tl.ItemID
				for _, id := range candidates {
					if !taken[id] {
						left = append(left, id)
					}
				}
				if len(pending) > 0 && len(left) > 0 {
					if len(pending) != 1 || len(left) != 1 {
						return ambiguous(pending[0])
					}
					bind(pending[0], left[0])
				}
			}
			return nil
		}
		// Prefer a surviving duplicate by name and lane before relaxing.
		for _, byName := range []bool{true, false} {
			for _, anyLane := range []bool{false, true} {
				if strict {
					if err := strictExact(byName, anyLane); err != nil {
						return err
					}
				}
				for _, p := range ps {
					if p.it.ID != "" || p.it.Kind == tl.KTransition || byName && p.it.Name == "" || strict && p.it.Kind == tl.KClip {
						continue
					}
					k := keyFor(p, byName, anyLane)
					for len(exact[k]) > 0 {
						id := exact[k][0]
						exact[k] = exact[k][1:]
						if !taken[id] {
							bind(p, id)
							break
						}
					}
				}
			}
		}
		var unmatched map[tl.MediaID][]clipRange
		for _, p := range ps {
			if p.it.ID != "" || p.it.Kind != tl.KClip {
				continue
			}
			if unmatched == nil {
				unmatched = make(map[tl.MediaID][]clipRange)
				for rank, id := range ids {
					q := prev.Items[id]
					if !taken[id] && q.Kind == tl.KClip {
						unmatched[q.Media] = append(unmatched[q.Media], clipRange{item: q, rank: rank})
					}
				}
				for _, ranges := range unmatched {
					sort.Slice(ranges, func(i, j int) bool { return ranges[i].item.In.Less(ranges[j].item.In) })
					indexClipRanges(ranges)
				}
			}
			var inOriginalSlot func(*tl.Item) bool
			if strict {
				inOriginalSlot = func(q *tl.Item) bool { return laneOf(q) == p.lane && pos[q.ID].Start.Eq(p.start) }
			}
			best, tied := matchClipRange(unmatched[p.it.Media], p.it, taken, inOriginalSlot)
			if strict && tied {
				return ambiguous(p)
			}
			if best != "" {
				bind(p, best)
			}
		}
		// A replace edit: the editor swapped what plays in a slot (a new
		// take, graphic or cue) and left the slot alone. A clip with new
		// media at the same track, start and length as exactly one unmatched
		// clip is that clip, so a merge sees one change, and two different
		// replacements meet as a conflict instead of stacking up.
		for _, p := range ps {
			if p.it.ID != "" || p.it.Kind != tl.KClip {
				continue
			}
			var match tl.ItemID
			n := 0
			for _, id := range ids {
				q := prev.Items[id]
				if !taken[id] && q.Kind == tl.KClip && laneOf(q) == p.lane && pos[id].Start.Eq(p.start) && q.Dur().Eq(p.it.Dur()) {
					match, n = id, n+1
				}
			}
			if n == 1 {
				p.it.ID, taken[match] = match, true
			}
		}
	}
	for i, p := range ps {
		if p.it.ID != "" {
			continue
		}
		h := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%d|%d", p.it.Kind, p.it.Media, p.it.In, p.it.Out, p.lane, i)))
		id := tl.ItemID("i" + hex.EncodeToString(h[:5]))
		for n := 2; taken[id]; n++ {
			id = tl.ItemID(fmt.Sprintf("i%s-%d", hex.EncodeToString(h[:5]), n))
		}
		p.it.ID, taken[id] = id, true
	}
	return nil
}

type clipRange struct {
	item   *tl.Item
	rank   int
	maxOut tl.Rat
}

// The midpoint of each sorted subrange stores its latest source out point.
// A lookup can skip whole subranges that cannot overlap the new clip.
func indexClipRanges(ranges []clipRange) tl.Rat {
	if len(ranges) == 0 {
		return tl.Rat{}
	}
	mid := len(ranges) / 2
	ranges[mid].maxOut = maxR(ranges[mid].item.Out, maxR(indexClipRanges(ranges[:mid]), indexClipRanges(ranges[mid+1:])))
	return ranges[mid].maxOut
}

func matchClipRange(ranges []clipRange, item *tl.Item, taken map[tl.ItemID]bool, inOriginalSlot func(*tl.Item) bool) (tl.ItemID, bool) {
	var best tl.ItemID
	var bestOverlap tl.Rat
	bestRank := math.MaxInt
	var bestInSlot, tied bool
	var visit func([]clipRange)
	visit = func(ranges []clipRange) {
		if len(ranges) == 0 || !ranges[0].item.In.Less(item.Out) {
			return
		}
		mid := len(ranges) / 2
		candidate := ranges[mid]
		if !item.In.Less(candidate.maxOut) {
			return
		}
		if q := candidate.item; !taken[q.ID] {
			overlap := minR(q.Out, item.Out).Sub(maxR(q.In, item.In))
			if overlap.N > 0 {
				inSlot := inOriginalSlot != nil && inOriginalSlot(q)
				switch overlap.Cmp(bestOverlap) {
				case 1:
					best, bestOverlap, bestRank, bestInSlot, tied = q.ID, overlap, candidate.rank, inSlot, false
				case 0:
					if inSlot && !bestInSlot {
						best, bestRank, bestInSlot, tied = q.ID, candidate.rank, true, false
					} else if inSlot == bestInSlot {
						tied = true
						if candidate.rank < bestRank {
							best, bestRank = q.ID, candidate.rank
						}
					}
				}
			}
		}
		visit(ranges[:mid])
		visit(ranges[mid+1:])
	}
	visit(ranges)
	return best, tied
}

func validID(id tl.ItemID) bool {
	return len(id) > 0 && len(id) <= 128 && !strings.ContainsAny(string(id), "\x00/\\")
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

// placeAnchors attaches every non-storyline item. A stored anchor is kept
// only if it reproduces the item's actual position; otherwise:
// linked (same media, same source moment as the clip under it), inferred
// (fits inside the clip under its start), or floating (spans several clips,
// like a music bed, or sits past the end).
func placeAnchors(t *tl.Timeline, ps []*piece) {
	sp := t.Derive()
	for _, p := range ps {
		if p.story {
			continue
		}
		it := p.it
		if a := p.anchor; a != nil {
			a2 := *a
			a2.Lane = p.lane
			if a2.Parent == "" && a2.Offset.Eq(p.start) {
				it.Anchor = &a2
				continue
			}
			if par := t.Items[a2.Parent]; par != nil && par.Anchor == nil && indexIn(t.Storyline, a2.Parent) &&
				sp[a2.Parent].Start.Add(a2.Offset.Sub(par.In)).Eq(p.start) {
				it.Anchor = &a2
				continue
			}
		}
		end := p.start.Add(it.Dur())
		var under tl.ItemID
		for _, id := range t.Storyline {
			s := sp[id]
			if t.Items[id].Kind != tl.KTransition && !p.start.Less(s.Start) && p.start.Less(s.End) {
				under = id
				break
			}
		}
		if under == "" {
			it.Anchor = &tl.Anchor{Offset: p.start, Lane: p.lane, How: "floating"}
			continue
		}
		par, s := t.Items[under], sp[under]
		off := par.In.Add(p.start.Sub(s.Start))
		switch {
		case par.Kind == tl.KClip && par.Media == it.Media && off.Eq(it.In):
			it.Anchor = &tl.Anchor{Parent: under, Offset: off, Lane: p.lane, How: "linked"}
		case !s.End.Less(end):
			it.Anchor = &tl.Anchor{Parent: under, Offset: off, Lane: p.lane, How: "inferred"}
		default:
			it.Anchor = &tl.Anchor{Offset: p.start, Lane: p.lane, How: "floating"}
		}
	}
}

func indexIn(s []tl.ItemID, id tl.ItemID) bool {
	for _, x := range s {
		if x == id {
			return true
		}
	}
	return false
}

// ---- export ----

// Export writes t as OTIO JSON that any OTIO reader can open. Items on the
// same lane that overlap are packed onto extra tracks (tagged with their
// lane so re-import folds them back).
func Export(t *tl.Timeline) ([]byte, error) {
	if err := t.Err(); err != nil {
		return nil, err
	}
	sp := t.Derive()
	top := obj{}
	restore(top, t.Extra)
	top["OTIO_SCHEMA"] = raw("Timeline.1")
	top["name"] = raw(t.Name)
	usedMedia := map[tl.MediaID]bool{}
	for _, it := range t.Items {
		usedMedia[it.Media] = true
	}
	var unused []*tl.Media
	for _, id := range sortedMedia(t) {
		if !usedMedia[id] {
			unused = append(unused, t.Media[id])
		}
	}
	vm := map[string]any{"rate": t.Rate}
	if unused != nil {
		vm["media"] = unused
	}
	top["metadata"] = withVgit(top["metadata"], vm)
	stack := defaultStack()
	if s, ok := t.Extra["otio.stack"]; ok {
		stack = obj{}
		json.Unmarshal(s, &stack)
	}

	byLane := map[int][]tl.ItemID{}
	spare := 1 // lane 0 is the storyline: anything else stored there goes above every lane
	for l := range t.Lanes {
		spare = max(spare, l+1)
	}
	for _, it := range t.Items {
		if it.Anchor != nil {
			spare = max(spare, it.Anchor.Lane+1)
		}
	}
	for _, id := range t.SortedIDs() {
		if a := t.Items[id].Anchor; a != nil {
			l := a.Lane
			if l == 0 {
				l = spare
			}
			byLane[l] = append(byLane[l], id)
		}
	}
	laneSet := map[int]bool{0: true}
	for l := range t.Lanes {
		laneSet[l] = true
	}
	for l := range byLane {
		laneSet[l] = true
	}
	var order []int
	for l := range laneSet {
		order = append(order, l)
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if (a >= 0) != (b >= 0) {
			return a >= 0
		}
		if a >= 0 {
			return a < b
		}
		return a > b
	})

	var tracks []json.RawMessage
	for _, lane := range order {
		ln, saved := t.Lanes[lane]
		if lane == 0 {
			var kids []json.RawMessage
			for _, id := range t.Storyline {
				kids = append(kids, itemObj(t, t.Items[id]))
			}
			tracks = append(tracks, trackObj(ln, lane, 0, kids, !saved))
			continue
		}
		ids := byLane[lane]
		sort.SliceStable(ids, func(i, j int) bool {
			a, b := sp[ids[i]], sp[ids[j]]
			if !a.Start.Eq(b.Start) {
				return a.Start.Less(b.Start)
			}
			return ids[i] < ids[j]
		})
		type sub struct {
			end  tl.Rat
			kids []json.RawMessage
		}
		var subs []*sub
		for _, id := range ids {
			s := sp[id]
			if s.Start.Less(tl.Rat{}) {
				return nil, fmt.Errorf("otio: %s starts before the timeline (%s)", id, s.Start)
			}
			var dst *sub
			for _, x := range subs {
				if !s.Start.Less(x.end) {
					dst = x
					break
				}
			}
			if dst == nil {
				dst = &sub{}
				subs = append(subs, dst)
			}
			if gap := s.Start.Sub(dst.end); !gap.IsZero() {
				dst.kids = append(dst.kids, gapObj(gap, t.Rate))
			}
			// a transition into this item follows whatever came before it, a gap included (a fade in from black)
			if tb, ok := t.Items[id].Props["otio.transition_before"]; ok && len(dst.kids) > 0 {
				dst.kids = append(dst.kids, tb)
			}
			dst.kids = append(dst.kids, itemObj(t, t.Items[id]))
			if ta, ok := t.Items[id].Props["otio.transition_after"]; ok {
				dst.kids = append(dst.kids, ta)
			}
			dst.end = s.End
		}
		if len(subs) == 0 {
			if saved {
				tracks = append(tracks, trackObj(ln, lane, 0, nil, false))
			}
		}
		for i, x := range subs {
			tracks = append(tracks, trackObj(ln, lane, i, x.kids, !saved))
		}
	}
	if tracks == nil {
		tracks = []json.RawMessage{}
	}
	stack["children"] = raw(tracks)
	top["tracks"] = raw(stack)
	b, err := json.MarshalIndent(top, "", "  ")
	return restoreNonFinite(b), err
}

// OTIO writes Inf, -Infinity and NaN as bare tokens (not legal JSON) in
// metadata. They travel through vgit as marked strings and come back out as
// the same tokens, so a file with them round-trips exactly.
const nonFinite = "__vgit_nonfinite__:"

func protectNonFinite(b []byte) []byte {
	if !bytes.ContainsAny(b, "IN") {
		return b
	}
	var out []byte
	inStr, esc := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			out = append(out, c)
			continue
		}
		for _, tok := range []string{"-Infinity", "Infinity", "-Inf", "Inf", "NaN"} {
			if bytes.HasPrefix(b[i:], []byte(tok)) && (i+len(tok) == len(b) || !isWordByte(b[i+len(tok)])) {
				out = append(out, '"')
				out = append(out, nonFinite+tok...)
				out = append(out, '"')
				i += len(tok) - 1
				c = 0
				break
			}
		}
		if c != 0 {
			out = append(out, c)
		}
	}
	return out
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func restoreNonFinite(b []byte) []byte {
	if !bytes.Contains(b, []byte(nonFinite)) {
		return b
	}
	for _, tok := range []string{"-Infinity", "Infinity", "-Inf", "Inf", "NaN"} {
		b = bytes.ReplaceAll(b, []byte(`"`+nonFinite+tok+`"`), []byte(tok))
	}
	return b
}

func sortedMedia(t *tl.Timeline) []tl.MediaID {
	var ids []tl.MediaID
	for id := range t.Media {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func withVgit(md json.RawMessage, v any) json.RawMessage {
	m := obj{}
	json.Unmarshal(md, &m)
	if m == nil {
		m = obj{}
	}
	m["vgit"] = raw(v)
	return raw(m)
}

func gapNeeded(end, start tl.Rat) bool { return !end.Eq(start) }

func restore(o obj, extra map[string]json.RawMessage) {
	for k, v := range extra {
		if strings.HasPrefix(k, "otio.") && k != "otio.stack" && k != "otio.transition_before" && k != "otio.transition_after" {
			o[strings.TrimPrefix(k, "otio.")] = v
		}
	}
}

func defaultLaneKind(lane int) string {
	if lane < 0 {
		return "Audio"
	}
	return "Video"
}

func trackObj(ln tl.Lane, lane, sub int, kids []json.RawMessage, implicit bool) json.RawMessage {
	o := obj{}
	restore(o, ln.Extra)
	o["OTIO_SCHEMA"] = raw("Track.1")
	name, kind := ln.Name, ln.Kind
	if kind == "" {
		kind = defaultLaneKind(lane)
	}
	if implicit {
		name = fmt.Sprintf("%c%d", kind[0], abs(lane)+boolInt(lane >= 0))
	}
	if sub > 0 {
		name = fmt.Sprintf("%s (%d)", name, sub+1)
	}
	o["name"], o["kind"] = raw(name), raw(kind)
	vm := vgitMeta{Lane: &lane}
	if implicit {
		vm.ImplicitLaneName = name
	}
	o["metadata"] = withVgit(o["metadata"], vm)
	if kids == nil {
		kids = []json.RawMessage{}
	}
	o["children"] = raw(kids)
	return raw(o)
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func gapObj(d, rate tl.Rat) json.RawMessage {
	return raw(map[string]any{"OTIO_SCHEMA": "Gap.1", "name": "", "source_range": rangeObj(tl.Rat{}, d, rate)})
}

func itemObj(t *tl.Timeline, it *tl.Item) json.RawMessage {
	o := obj{}
	md := obj{}
	for k, v := range it.Props {
		switch k {
		case "otio.metadata":
			json.Unmarshal(v, &md)
		case "otio.transition_before", "otio.transition_after":
		default:
			if strings.HasPrefix(k, "otio.") {
				o[strings.TrimPrefix(k, "otio.")] = v
			}
		}
	}
	// vgit-only props travel in metadata so they survive the round trip too
	vm := map[string]any{"id": it.ID}
	if it.Kind != tl.KTransition && !it.Rate.IsZero() {
		vm["rate"] = it.Rate
	}
	if it.Anchor != nil {
		vm["anchor"] = it.Anchor
	}
	var own map[string]json.RawMessage
	for k, v := range it.Props {
		if !strings.HasPrefix(k, "otio.") {
			if own == nil {
				own = map[string]json.RawMessage{}
			}
			own[k] = v
		}
	}
	if own != nil {
		vm["props"] = own
	}
	md["vgit"] = raw(vm)
	o["metadata"] = raw(md)
	o["name"] = raw(it.Name)
	rate := it.Rate
	if rate.IsZero() {
		rate = t.Rate
	}
	switch it.Kind {
	case tl.KTransition:
		o["OTIO_SCHEMA"] = raw("Transition.1")
		total := it.Out.Sub(it.In)
		in := total
		tl.Try(func() { in = total.Div(tl.I(2)) })
		if r, ok := it.Props["otio.in_offset"]; ok {
			var rt rtime
			json.Unmarshal(r, &rt)
			if v, _, err := rt.secs(); err == nil {
				in = v
			}
		}
		o["in_offset"], o["out_offset"] = timeObj(in, t.Rate), timeObj(total.Sub(in), t.Rate)
		if o["transition_type"] == nil {
			o["transition_type"] = raw("SMPTE_Dissolve")
		}
	case tl.KGap:
		o["OTIO_SCHEMA"] = raw("Gap.1")
		o["source_range"] = rangeObj(it.In, it.Dur(), rate)
	default:
		m := t.Media[it.Media]
		if st, ok := m.Extra["otio.stack"]; ok {
			var so obj
			json.Unmarshal(st, &so)
			for k, v := range o {
				if k != "OTIO_SCHEMA" {
					so[k] = v
				}
			}
			so["source_range"] = rangeObj(it.In, it.Dur(), rate)
			return raw(so)
		}
		if o["OTIO_SCHEMA"] == nil || obj(o).schema() != "Clip" {
			o["OTIO_SCHEMA"] = raw("Clip.2")
		}
		o["source_range"] = rangeObj(it.In, it.Dur(), rate)
		var ref obj
		mv := *m
		mv.Extra = map[string]json.RawMessage{}
		for k, v := range m.Extra {
			if k != "otio.ref" && k != "otio.stack" {
				mv.Extra[k] = v
			}
		}
		if len(mv.Extra) == 0 {
			mv.Extra = nil
		}
		vm := map[string]any{"media": mv}
		if r, ok := m.Extra["otio.ref"]; ok {
			json.Unmarshal(r, &ref)
		} else {
			ref = obj{"OTIO_SCHEMA": raw("ExternalReference.1"), "target_url": raw(m.URL), "available_range": raw(nil), "name": raw("")}
			vm["synth"] = true
		}
		ref["metadata"] = withVgit(ref["metadata"], vm)
		if obj(o).str("OTIO_SCHEMA") == "Clip.1" {
			o["media_reference"] = raw(ref)
		} else {
			o["media_references"] = raw(map[string]obj{"DEFAULT_MEDIA": ref})
			o["active_media_reference_key"] = raw("DEFAULT_MEDIA")
		}
	}
	return raw(o)
}
