package otio

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

var ntsc = tl.R(24000, 1001)

func fr(n int64) tl.Rat { return tl.I(n).Div(ntsc) }

func load(t *testing.T) (*tl.Timeline, []byte) {
	b, err := os.ReadFile("testdata/resolve_like.otio")
	if err != nil {
		t.Fatal(err)
	}
	x, err := Import(b, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return x, b
}

func byName(x *tl.Timeline, name string, lane int) *tl.Item {
	for _, id := range x.SortedIDs() {
		it := x.Items[id]
		l := 0
		if it.Anchor != nil {
			l = it.Anchor.Lane
		}
		if it.Name == name && l == lane {
			return it
		}
	}
	return nil
}

func TestImportResolveLike(t *testing.T) {
	x, _ := load(t)
	if !x.Rate.Eq(ntsc) {
		t.Fatalf("rate %s", x.Rate)
	}
	if len(x.Storyline) != 5 {
		t.Fatalf("storyline %v", x.Storyline)
	}
	if !x.Duration().Eq(fr(240)) {
		t.Fatalf("duration %s want %s", x.Duration(), fr(240))
	}
	lower := byName(x, "Lower third", 1)
	b002 := byName(x, "B002.mov", 0)
	if lower == nil || lower.Anchor.Parent != b002.ID || lower.Anchor.How != "inferred" || !lower.Anchor.Offset.Eq(fr(114)) {
		t.Fatalf("lower third anchor %+v", lower.Anchor)
	}
	sync := byName(x, "A001.mov", -1)
	if sync == nil || sync.Anchor.How != "linked" {
		t.Fatalf("sync audio %+v", sync)
	}
	song := byName(x, "song.wav", -2)
	if song == nil || song.Anchor.Parent != "" || song.Anchor.How != "floating" || !song.Dur().Eq(fr(240)) {
		t.Fatalf("music bed should float: %+v", song)
	}
	if x.Media[sync.Media] == nil || x.Media[sync.Media].URL != "file:///footage/A001.mov" {
		t.Fatal("media url")
	}
	if !x.Media[sync.Media].Rate.Eq(ntsc) {
		t.Fatal("media rate from available_range")
	}
}

func TestRoundTripExactAndLossless(t *testing.T) {
	x, src := load(t)
	out, err := Export(x)
	if err != nil {
		t.Fatal(err)
	}
	y, err := Import(out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !tl.Equal(x, y) {
		t.Fatalf("round trip changed the timeline:\n%s\n%s", tl.Canon(x), tl.Canon(y))
	}
	// Everything Resolve wrote that vgit does not model is still there.
	for _, s := range []string{`"laugh"`, `"Clip Color"`, `"Resolve OTIO Meta Version"`, `"Jane Doe"`, `"global_start_time"`, `"Locked"`, `"available_image_bounds"`, `"Cross Dissolve"`} {
		if !bytes.Contains(out, []byte(s)) {
			t.Errorf("lost %s on export", s)
		}
	}
	_ = src
	out2, _ := Export(y)
	if !bytes.Equal(out, out2) {
		t.Fatal("export not stable")
	}
}

// strip removes every metadata.vgit, like an app that drops custom metadata.
func strip(v any) any {
	switch x := v.(type) {
	case map[string]any:
		delete(x, "vgit")
		for k, c := range x {
			x[k] = strip(c)
		}
	case []any:
		for i, c := range x {
			x[i] = strip(c)
		}
	}
	return v
}

func edit(t *testing.T, b []byte, f func(map[string]any)) []byte {
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	f(v)
	out, _ := json.Marshal(v)
	return out
}

func tracks(v map[string]any) []any { return v["tracks"].(map[string]any)["children"].([]any) }
func kids(tr any) []any             { return tr.(map[string]any)["children"].([]any) }

func TestIDsSurviveAppThatDropsMetadata(t *testing.T) {
	x, _ := load(t)
	out, _ := Export(x)
	bare := edit(t, out, func(v map[string]any) { strip(v) })
	y, err := Import(bare, x, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Items) != len(x.Items) {
		t.Fatal("item count")
	}
	for id := range x.Items {
		if y.Items[id] == nil {
			t.Fatalf("id %s not matched back", id)
		}
	}
	if d := tl.Diff(x, y); len(d) != 0 {
		t.Fatalf("no-op edit through a metadata-dropping app should diff empty, got %v", d)
	}
}

func TestDuplicatedClipGetsNewID(t *testing.T) {
	x, _ := load(t)
	out, _ := Export(x)
	dup := edit(t, out, func(v map[string]any) {
		v1 := tracks(v)[0].(map[string]any)
		ch := v1["children"].([]any)
		v1["children"] = append(ch, ch[0]) // copy-paste, metadata and all
	})
	y, err := Import(dup, x, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Items) != len(x.Items)+1 {
		t.Fatalf("want one new item, got %d -> %d", len(x.Items), len(y.Items))
	}
	d := tl.Diff(x, y)
	if len(d) != 1 || d[0].Kind != "insert" {
		t.Fatalf("diff %v", d)
	}
}

func TestDeletingOneDuplicateKeepsSurvivingClipID(t *testing.T) {
	x := tl.New("duplicates", tl.I(25))
	x.Media["path:/camera.mov"] = &tl.Media{ID: "path:/camera.mov", URL: "/camera.mov", Rate: tl.I(25)}
	for _, id := range []tl.ItemID{"first-clip", "second-clip"} {
		x.Items[id] = &tl.Item{ID: id, Kind: tl.KClip, Name: string(id), Media: "path:/camera.mov", Out: tl.I(2), Rate: tl.I(25)}
		x.Storyline = append(x.Storyline, id)
	}
	out, err := Export(x)
	if err != nil {
		t.Fatal(err)
	}
	bare := edit(t, out, func(v map[string]any) {
		strip(v)
		track := tracks(v)[0].(map[string]any)
		track["children"] = kids(track)[1:]
	})
	y, err := Import(bare, x, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Storyline) != 1 || y.Storyline[0] != "second-clip" {
		t.Fatalf("deletion inherited the wrong clip identity: %v", y.Storyline)
	}
}

func BenchmarkMatchTrimmedClips(b *testing.B) {
	const size = 7000
	prev := tl.New("trimmed cuts", tl.I(25))
	clips := make([]tl.Item, size)
	for i := range clips {
		id := tl.ItemID(fmt.Sprintf("clip-%d", i))
		start := tl.I(int64(i * 3))
		clip := &tl.Item{ID: id, Kind: tl.KClip, Media: "one-source", In: start, Out: start.Add(tl.I(2)), Rate: tl.I(25)}
		prev.Items[id] = clip
		prev.Storyline = append(prev.Storyline, id)
		clips[i] = *clip
		clips[i].In = start.Add(tl.R(1, 25))
		clips[i].ID = ""
	}
	pp := make([]*piece, size)
	for i := range pp {
		pp[i] = &piece{it: &clips[i]}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range clips {
			clips[j].ID = ""
		}
		if err := assignIDs(pp, prev, false); err != nil {
			b.Fatal(err)
		}
		if clips[size-1].ID != prev.Storyline[size-1] {
			b.Fatal("trim lost its clip ID")
		}
	}
}

func TestMovedInAppReanchors(t *testing.T) {
	x, _ := load(t)
	out, _ := Export(x)
	moved := edit(t, out, func(v map[string]any) {
		// V2: shorten the leading gap from 110 to 100 frames
		g := kids(tracks(v)[1])[0].(map[string]any)
		g["source_range"].(map[string]any)["duration"].(map[string]any)["value"] = 100.0
	})
	y, err := Import(moved, x, nil)
	if err != nil {
		t.Fatal(err)
	}
	lower := byName(y, "Lower third", 1)
	if !lower.Anchor.Offset.Eq(fr(104)) || y.Derive()[lower.ID].Start != fr(100) {
		t.Fatalf("anchor should follow the app's position: %+v", lower.Anchor)
	}
	d := tl.Diff(x, y)
	if len(d) != 1 || d[0].Kind != "anchor" || d[0].Item != lower.ID {
		t.Fatalf("diff %v", d)
	}
}

func TestLanePacking(t *testing.T) {
	x := tl.New("p", tl.I(25))
	x.Media["m"] = &tl.Media{ID: "m", URL: "file:///m.mov", Rate: tl.I(25)}
	x.Lanes[0] = tl.Lane{Name: "V1", Kind: "Video"}
	x.Lanes[1] = tl.Lane{Name: "V2", Kind: "Video"}
	x.Items["s"] = &tl.Item{ID: "s", Kind: tl.KClip, Media: "m", In: tl.I(0), Out: tl.I(10), Rate: tl.I(25)}
	x.Storyline = []tl.ItemID{"s"}
	for i, off := range []int64{1, 2, 3} {
		id := tl.ItemID(fmt.Sprintf("o%d", i))
		x.Items[id] = &tl.Item{ID: id, Kind: tl.KClip, Media: "m", In: tl.I(0), Out: tl.I(3), Rate: tl.I(25),
			Anchor: &tl.Anchor{Parent: "s", Offset: tl.I(off), Lane: 1, How: "explicit"}}
	}
	out, err := Export(x)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(out), `"OTIO_SCHEMA": "Track.1"`); n != 4 {
		t.Fatalf("3 overlapping items on V2 need 3 tracks (+V1), got %d", n)
	}
	y, err := Import(out, nil, nil)
	if err != nil || !tl.Equal(x, y) {
		t.Fatalf("packed lanes did not fold back: %v\n%s\n%s", err, tl.Canon(x), tl.Canon(y))
	}
}

func TestBadInputNeverPanics(t *testing.T) {
	x, _ := load(t)
	good, _ := Export(x)
	cases := map[string][]byte{
		"empty":     {},
		"not json":  []byte("{"),
		"array":     []byte("[]"),
		"wrong top": []byte(`{"OTIO_SCHEMA":"Clip.2"}`),
		"no tracks": []byte(`{"OTIO_SCHEMA":"Timeline.1"}`),
		"bad child": []byte(`{"OTIO_SCHEMA":"Timeline.1","tracks":{"OTIO_SCHEMA":"Stack.1","children":[{"OTIO_SCHEMA":"Clip.2"}]}}`),
		"zero rate": bytes.Replace(good, []byte(`"rate": 23.976023976023978`), []byte(`"rate": 0`), -1),
		"neg dur": edit(t, good, func(v map[string]any) {
			kids(tracks(v)[0])[0].(map[string]any)["source_range"].(map[string]any)["duration"].(map[string]any)["value"] = -5.0
		}),
		"huge value": edit(t, good, func(v map[string]any) {
			kids(tracks(v)[0])[0].(map[string]any)["source_range"].(map[string]any)["duration"].(map[string]any)["value"] = 1e300
		}),
		"no range":    edit(t, good, func(v map[string]any) { delete(kids(tracks(v)[0])[2].(map[string]any), "source_range") }),
		"unknown kid": edit(t, good, func(v map[string]any) { kids(tracks(v)[0])[0].(map[string]any)["OTIO_SCHEMA"] = "Wormhole.1" }),
	}
	for name, b := range cases {
		if _, err := Import(b, nil, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Randomly corrupted bytes: error or valid timeline, never a panic.
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 2000; i++ {
		b := append([]byte(nil), good...)
		for j := 0; j < 1+r.Intn(4); j++ {
			b[r.Intn(len(b))] = byte(" 0123456789.-{}[]\",:aeE"[r.Intn(23)])
		}
		if y, err := Import(b, x, nil); err == nil {
			if err := y.Err(); err != nil {
				t.Fatalf("import returned an invalid timeline: %v", err)
			}
		}
	}
}

func TestRates(t *testing.T) {
	for f, want := range map[float64]tl.Rat{
		24: tl.I(24), 25: tl.I(25), 23.976: ntsc, 23.976023976023978: ntsc, 29.97: tl.R(30000, 1001),
		59.94: tl.R(60000, 1001), 47.952: tl.R(48000, 1001), 119.88: tl.R(120000, 1001), 48000: tl.I(48000), 12.5: tl.R(25, 2),
	} {
		if got, err := Rate(f); err != nil || !got.Eq(want) {
			t.Errorf("Rate(%v) = %v, want %v", f, got, want)
		}
	}
	for _, bad := range []float64{0, -24} {
		if _, err := Rate(bad); err == nil {
			t.Errorf("Rate(%v) accepted", bad)
		}
	}
}

// Random vgit timelines survive export -> import exactly.
func TestRoundTripFuzz(t *testing.T) {
	rates := []tl.Rat{tl.I(24), tl.I(25), ntsc, tl.R(30000, 1001), tl.I(60)}
	for seed := int64(0); seed < 500; seed++ {
		r := rand.New(rand.NewSource(seed))
		rate := rates[r.Intn(len(rates))]
		f := func(n int) tl.Rat { return tl.I(int64(n)).Div(rate) }
		x := tl.New(fmt.Sprintf("fuzz %d", seed), rate)
		x.Media["sha256:aa"] = &tl.Media{ID: "sha256:aa", URL: "file:///a.mov", Rate: rate, Size: 123}
		x.Media["sha256:bb"] = &tl.Media{ID: "sha256:bb", URL: "file:///b.wav", Rate: tl.I(48000)}
		x.Lanes[0] = tl.Lane{Name: "V1", Kind: "Video"}
		x.Lanes[1] = tl.Lane{Name: "V2", Kind: "Video"}
		x.Lanes[-1] = tl.Lane{Name: "A1", Kind: "Audio"}
		n := 1 + r.Intn(8)
		for i := 0; i < n; i++ {
			id := tl.ItemID(fmt.Sprintf("s%d", i))
			it := &tl.Item{ID: id, Kind: tl.KClip, Media: "sha256:aa", In: f(r.Intn(100)), Rate: rate, Name: string(id)}
			if r.Intn(5) == 0 {
				it.Kind, it.Media = tl.KGap, ""
			}
			if i > 0 && r.Intn(6) == 0 {
				it.Kind, it.Media, it.In = tl.KTransition, "", tl.Rat{}
				it.Out = f(2 * (1 + r.Intn(6)))
			} else {
				it.Out = it.In.Add(f(1 + r.Intn(50)))
			}
			if r.Intn(3) == 0 {
				it.Props = map[string]json.RawMessage{"color": json.RawMessage(`"red"`)}
			}
			x.Items[id] = it
			x.Storyline = append(x.Storyline, id)
		}
		sp := x.Derive()
		for i := 0; i < r.Intn(6); i++ {
			id := tl.ItemID(fmt.Sprintf("a%d", i))
			lane := []int{1, -1}[r.Intn(2)]
			it := &tl.Item{ID: id, Kind: tl.KClip, Media: "sha256:bb", In: tl.Rat{}, Out: f(1 + r.Intn(20)), Rate: tl.I(48000)}
			p := x.Items[x.Storyline[r.Intn(len(x.Storyline))]]
			if p.Kind != tl.KTransition && r.Intn(3) > 0 {
				it.Anchor = &tl.Anchor{Parent: p.ID, Offset: p.In.Add(f(r.Intn(int(p.Dur().Frame(rate))))), Lane: lane, How: "explicit"}
			} else {
				it.Anchor = &tl.Anchor{Offset: f(r.Intn(int(x.Duration().Frame(rate)) + 1)), Lane: lane, How: "floating"}
			}
			_ = sp
			x.Items[id] = it
		}
		if err := x.Err(); err != nil {
			t.Fatal(err)
		}
		out, err := Export(x)
		if err != nil {
			t.Fatalf("seed %d export: %v", seed, err)
		}
		y, err := Import(out, nil, nil)
		if err != nil {
			t.Fatalf("seed %d import: %v", seed, err)
		}
		if !tl.Equal(x, y) {
			t.Fatalf("seed %d round trip:\n%s\n%s", seed, tl.Canon(x), tl.Canon(y))
		}
	}
}

// Real timelines written by other tools must import, and a round trip through
// vgit (import, export, import) must change nothing: no clip moved or lost, no
// transition, effect or marker dropped, nested sequences keep their identity.
func TestRealSamples(t *testing.T) {
	files, _ := filepath.Glob("testdata/otio-samples/*.otio")
	if len(files) < 13 {
		t.Fatalf("expected the OpenTimelineIO samples, found %d", len(files))
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			a, err := Import(data, nil, nil)
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			out, err := Export(a)
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			b, err := Import(out, a, nil)
			if err != nil {
				t.Fatalf("re-import: %v\n%s", err, out)
			}
			if ch := tl.Diff(a, b); len(ch) > 0 {
				t.Fatalf("round trip changed the timeline: %s", tl.Summarize(ch))
			}
			if bytes.Contains(data, []byte("Transition")) && bytes.Count(out, []byte(`"Transition.`)) < bytes.Count(data, []byte(`"Transition.`)) {
				t.Fatalf("transitions lost: %d -> %d", bytes.Count(data, []byte(`"Transition.`)), bytes.Count(out, []byte(`"Transition.`)))
			}
			nf := regexp.MustCompile(`[:\[,]\s*(-?Infinity|-?Inf|NaN)\s*[,\]}\n]`)
			count := func(b []byte) map[string]int {
				m := map[string]int{}
				for _, x := range nf.FindAllSubmatch(b, -1) {
					m[string(x[1])]++
				}
				return m
			}
			if a, b := count(data), count(out); fmt.Sprint(a) != fmt.Sprint(b) {
				t.Fatalf("non-finite values not kept: %v -> %v", a, b)
			}
		})
	}
}

// A fade in from black on a secondary track (gap, transition, clip) and a fade
// out to black (clip, transition, gap) must both survive a round trip; real
// exports from Resolve-style tools and players use both.
func TestFadesAroundGapsOnSecondaryTrack(t *testing.T) {
	rt := func(v float64) string { return fmt.Sprintf(`{"OTIO_SCHEMA":"RationalTime.1","rate":24,"value":%g}`, v) }
	rng := func(s, d float64) string {
		return fmt.Sprintf(`{"OTIO_SCHEMA":"TimeRange.1","start_time":%s,"duration":%s}`, rt(s), rt(d))
	}
	clip := func(name string, s, d float64) string {
		return fmt.Sprintf(`{"OTIO_SCHEMA":"Clip.2","name":%q,"source_range":%s,"active_media_reference_key":"DEFAULT_MEDIA","media_references":{"DEFAULT_MEDIA":{"OTIO_SCHEMA":"ExternalReference.1","target_url":"%s.mov"}}}`, name, rng(s, d), name)
	}
	gap := func(d float64) string { return fmt.Sprintf(`{"OTIO_SCHEMA":"Gap.1","source_range":%s}`, rng(0, d)) }
	tr := fmt.Sprintf(`{"OTIO_SCHEMA":"Transition.1","name":"Fade","transition_type":"SMPTE_Dissolve","in_offset":%s,"out_offset":%s}`, rt(0), rt(12))
	tr2 := fmt.Sprintf(`{"OTIO_SCHEMA":"Transition.1","name":"Fade","transition_type":"SMPTE_Dissolve","in_offset":%s,"out_offset":%s}`, rt(12), rt(0))
	doc := fmt.Sprintf(`{"OTIO_SCHEMA":"Timeline.1","name":"fades","tracks":{"OTIO_SCHEMA":"Stack.1","children":[
		{"OTIO_SCHEMA":"Track.1","name":"V1","kind":"Video","children":[%s]},
		{"OTIO_SCHEMA":"Track.1","name":"V2","kind":"Video","children":[%s,%s,%s,%s,%s,%s]}]}}`,
		clip("main", 0, 240),
		gap(24), tr, clip("title", 0, 48), tr2, gap(24), clip("end", 0, 24))
	a, err := Import([]byte(doc), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Export(a)
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(out, []byte(`"Transition.`)); n != 2 {
		t.Fatalf("want both fades kept, got %d transitions\n%s", n, out)
	}
	b, err := Import(out, a, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ch := tl.Diff(a, b); len(ch) > 0 {
		t.Fatalf("round trip changed: %s", tl.Summarize(ch))
	}
}

// A replace edit (a new graphic, take or cue in the same slot) is the same
// clip with new media. When both versions replace it differently, the merge
// must ask, not keep both on top of each other.
func TestReplaceEditIsOneClip(t *testing.T) {
	cut := func(title string) []byte {
		rt := func(v float64) map[string]any {
			return map[string]any{"OTIO_SCHEMA": "RationalTime.1", "rate": 24, "value": v}
		}
		clip := func(name, url string, in, dur float64) map[string]any {
			return map[string]any{"OTIO_SCHEMA": "Clip.2", "name": name,
				"source_range":               map[string]any{"OTIO_SCHEMA": "TimeRange.1", "start_time": rt(in), "duration": rt(dur)},
				"media_references":           map[string]any{"DEFAULT_MEDIA": map[string]any{"OTIO_SCHEMA": "ExternalReference.1", "target_url": url}},
				"active_media_reference_key": "DEFAULT_MEDIA"}
		}
		b, _ := json.Marshal(map[string]any{"OTIO_SCHEMA": "Timeline.1", "name": "t", "tracks": map[string]any{"OTIO_SCHEMA": "Stack.1", "children": []any{
			map[string]any{"OTIO_SCHEMA": "Track.1", "kind": "Video", "children": []any{clip("Shot", "shot.mov", 0, 96)}},
			map[string]any{"OTIO_SCHEMA": "Track.1", "kind": "Video", "children": []any{
				map[string]any{"OTIO_SCHEMA": "Gap.1", "source_range": map[string]any{"OTIO_SCHEMA": "TimeRange.1", "start_time": rt(0), "duration": rt(6)}},
				clip("Lower third", title, 0, 60)}}}}})
		return b
	}
	media := func(u string) tl.MediaID { return tl.MediaID("path:" + u) }
	imp := func(b []byte, prev *tl.Timeline) *tl.Timeline {
		x, err := Import(b, prev, media)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	base := imp(cut("title-a.png"), nil)
	ours, theirs := imp(cut("title-b.png"), base), imp(cut("title-c.png"), base)
	if d := tl.Diff(base, ours); len(d) != 1 || d[0].Kind != "media_swap" {
		t.Fatalf("replacing the title should be one changed clip, got %+v", d)
	}
	m := tl.Merge(base, ours, theirs)
	titles := 0
	for _, it := range m.T.Items {
		if it.Name == "Lower third" {
			titles++
		}
	}
	if titles != 1 || len(m.Conflicts) != 1 || m.Conflicts[0].Field != "media" {
		t.Fatalf("two different replacements of one title: want 1 title and a media conflict, got %d titles, %+v", titles, m.Conflicts)
	}
}
