package play

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func need(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
}

func ff(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
}

func TestFractionalRatePieceKeepsLastFrame(t *testing.T) {
	need(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "source.mp4")
	ff(t, "-f", "lavfi", "-i", "color=red:s=64x36:r=60000/1001:d=3",
		"-c:v", "libx264", "-preset", "ultrafast", source)
	reg, err := media.OpenRegistry(filepath.Join(dir, "media.json"))
	if err != nil {
		t.Fatal(err)
	}
	rate := tl.R(24000, 1001)
	dur := tl.I(48).Div(rate)
	renderer := NewRenderer(filepath.Join(dir, "cache"), reg, media.NewProxies(filepath.Join(dir, "proxy"), reg, 1))
	for _, tc := range []struct {
		name   string
		freeze bool
	}{{"normal", false}, {"freeze", true}} {
		t.Run(tc.name, func(t *testing.T) {
			piece := &Piece{Rate: rate, Start: dur, Dur: dur, Layers: []Layer{
				{Media: reg.ID(source), Video: true, Dur: dur, Freeze: tc.freeze},
			}}
			path, err := renderer.Render(context.Background(), piece, "ts")
			if err != nil {
				t.Fatal(err)
			}
			got := lumas(t, path)
			if len(got) != 48 {
				t.Fatalf("decoded %d frames, want 48", len(got))
			}
			for i, y := range got {
				if y < 60 || y > 100 { // red is near 81; the black canvas is 16
					t.Fatalf("frame %d luma %.1f, want red source picture", i, y)
				}
			}
		})
	}
}

// codeOf is the brightness source frame n is painted with.
func codeOf(n int) float64 { return float64(n%8)*24 + 20 }

type env struct {
	r      *Renderer
	reg    *media.Registry
	a, w   tl.MediaID
	dir    string
	tl     *tl.Timeline
	f      func(int64) tl.Rat
	expect []float64
}

func setup(t *testing.T) *env {
	need(t)
	d := t.TempDir()
	a := filepath.Join(d, "coded.mov")
	// every frame's luma encodes its frame number; 440 Hz tone
	ff(t, "-f", "lavfi", "-i", "nullsrc=s=640x360:r=25:d=8,geq=lum='mod(N,8)*24+20':cb=128:cr=128",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=8", "-c:v", "libx264", "-preset", "ultrafast", "-qp", "0", "-g", "50", "-c:a", "aac", "-shortest", a)
	w := filepath.Join(d, "white.png")
	ff(t, "-f", "lavfi", "-i", "color=c=white:s=320x180", "-frames:v", "1", w)
	reg, _ := media.OpenRegistry(filepath.Join(d, "m.json"))
	px := media.NewProxies(filepath.Join(d, "px"), reg, 2)
	e := &env{reg: reg, dir: d, a: reg.ID(a), w: reg.ID(w)}
	for _, id := range []tl.MediaID{e.a, e.w} {
		if _, _, err := px.Ensure(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	e.r = NewRenderer(filepath.Join(d, "cache"), reg, px)
	f := func(n int64) tl.Rat { return tl.R(n, 25) }
	e.f = f
	x := tl.New("t", tl.I(25))
	x.Media[e.a] = &tl.Media{ID: e.a, Rate: tl.I(25)}
	x.Media[e.w] = &tl.Media{ID: e.w, Rate: tl.I(25)}
	x.Lanes[1] = tl.Lane{Name: "V2", Kind: "Video"}
	x.Items["c1"] = &tl.Item{ID: "c1", Kind: tl.KClip, Media: e.a, In: f(30), Out: f(80), Rate: tl.I(25)}
	x.Items["c2"] = &tl.Item{ID: "c2", Kind: tl.KClip, Media: e.a, In: f(100), Out: f(130), Rate: tl.I(25)}
	x.Storyline = []tl.ItemID{"c1", "c2"}
	// white title over 5 frames, anchored 10 frames into c1
	x.Items["title"] = &tl.Item{ID: "title", Kind: tl.KClip, Media: e.w, In: f(0), Out: f(5), Rate: tl.I(25),
		Anchor: &tl.Anchor{Parent: "c1", Offset: f(40), Lane: 1, How: "explicit"}}
	e.tl = x
	for k := 0; k < 50; k++ {
		e.expect = append(e.expect, codeOf(30+k))
	}
	for k := 10; k < 15; k++ {
		e.expect[k] = 235
	}
	for k := 0; k < 30; k++ {
		e.expect = append(e.expect, codeOf(100+k))
	}
	return e
}

var yRe = regexp.MustCompile(`YAVG=([0-9.]+)`)

func lumas(t *testing.T, files ...string) []float64 {
	list := filepath.Join(t.TempDir(), "list.txt")
	var b strings.Builder
	for _, f := range files {
		b.WriteString("file '" + f + "'\n")
	}
	os.WriteFile(list, []byte(b.String()), 0o644)
	out, _ := exec.Command("ffmpeg", "-hide_banner", "-f", "concat", "-safe", "0", "-i", list,
		"-vf", "signalstats,metadata=print:key=lavfi.signalstats.YAVG:file=-", "-an", "-f", "null", "-").Output()
	var ys []float64
	for _, m := range yRe.FindAllStringSubmatch(string(out), -1) {
		y, _ := strconv.ParseFloat(m[1], 64)
		ys = append(ys, y)
	}
	return ys
}

func TestPiecesFrameAccurate(t *testing.T) {
	e := setup(t)
	ps := Pieces(e.tl)
	if len(ps) != 2 || !ps[0].Dur.Eq(tl.I(2)) || !ps[1].Dur.Eq(tl.R(6, 5)) {
		t.Fatalf("pieces %d", len(ps))
	}
	var files []string
	for _, p := range ps {
		start := time.Now()
		f, err := e.r.Render(context.Background(), p, "ts")
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("piece %d rendered in %v", p.Index, time.Since(start).Round(time.Millisecond))
		files = append(files, f)
	}
	ys := lumas(t, files...)
	if len(ys) != len(e.expect) {
		t.Fatalf("got %d frames, want %d", len(ys), len(e.expect))
	}
	for i, y := range ys {
		if math.Abs(y-e.expect[i]) > 8 {
			t.Fatalf("frame %d: luma %.1f, want %.0f (whole: %v)", i, y, e.expect[i], ys)
		}
	}
	// audio is there and the right length
	out, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "a:0", "-show_entries", "stream=codec_name", "-of", "csv=p=0", files[0]).Output()
	if !strings.Contains(string(out), "aac") {
		t.Fatal("no audio in piece")
	}
	// cached: second render is a file stat, not an ffmpeg run (which takes 100 ms or more);
	// the bound leaves room for a busy machine
	start := time.Now()
	e.r.Render(context.Background(), ps[0], "ts")
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("cache hit took %v", d)
	}
}

func TestFrameStill(t *testing.T) {
	e := setup(t)
	for _, c := range []struct {
		at   int64
		want float64
	}{{0, codeOf(30)}, {12, 235}, {49, codeOf(79)}, {50, codeOf(100)}, {79, codeOf(129)}} {
		start := time.Now()
		b, err := e.r.Frame(context.Background(), e.tl, e.f(c.at))
		if err != nil {
			t.Fatal(err)
		}
		el := time.Since(start)
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		ycc, ok := img.(*image.YCbCr)
		if !ok {
			t.Fatalf("jpeg is %T", img)
		}
		got := float64(ycc.Y[ycc.YOffset(W/2, H/2)])
		want := (c.want - 16) * 255 / 219 // JPEG is full range
		if math.Abs(got-want) > 10 {
			t.Fatalf("frame at %d: %.0f want %.0f", c.at, got, want)
		}
		t.Logf("frame %d in %v", c.at, el.Round(time.Millisecond))
	}
	if _, err := e.r.Frame(context.Background(), e.tl, e.f(500)); err == nil {
		t.Fatal("frame past the end")
	}
}

func TestOfflineMediaAndCancel(t *testing.T) {
	e := setup(t)
	x := e.tl.Clone()
	x.Media["sha256:gone"] = &tl.Media{ID: "sha256:gone", Rate: tl.I(25)}
	x.Items["c1"].Media = "sha256:gone"
	ps := Pieces(x)
	f, err := e.r.Render(context.Background(), ps[0], "ts")
	if err != nil {
		t.Fatal("offline media must render a slate, not fail:", err)
	}
	if ys := lumas(t, f); len(ys) != 50 {
		t.Fatalf("slate piece has %d frames", len(ys))
	}
	// cancel: every waiter leaves, ffmpeg is killed, nothing half-written stays
	y := e.tl.Clone()
	y.Items["c2"].Out = e.f(400)
	p := Pieces(y)[3]
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); e.r.Render(ctx, p, "ts") }()
	}
	time.Sleep(20 * time.Millisecond)
	cancel()
	wg.Wait()
	time.Sleep(300 * time.Millisecond)
	parts, _ := filepath.Glob(filepath.Join(e.dir, "cache", "*.part"))
	if len(parts) != 0 {
		t.Fatal("partial files left after cancel", parts)
	}
	// and the same piece still renders fine afterwards
	if _, err := e.r.Render(context.Background(), p, "ts"); err != nil {
		t.Fatal(err)
	}
}

func TestPlaybackRecoversAfterFootageReturns(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.r.Background = false
	if err := os.Remove(e.r.Proxies.VideoPath(e.a)); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(e.dir, "coded.mov")
	moved := filepath.Join(e.dir, "offline.mov")
	if err := os.Rename(src, moved); err != nil {
		t.Fatal(err)
	}
	p := Pieces(e.tl)[0]
	at := e.f(3)
	offlineFrame, err := e.r.Frame(ctx, e.tl, at)
	if err != nil {
		t.Fatal(err)
	}
	offlinePiece, err := e.r.Render(ctx, p, "mp4")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, src); err != nil {
		t.Fatal(err)
	}
	onlineFrame, err := e.r.Frame(ctx, e.tl, at)
	if err != nil || bytes.Equal(offlineFrame, onlineFrame) {
		t.Fatalf("the restored footage must replace the cached slate frame: %v", err)
	}
	onlinePiece, err := e.r.Render(ctx, p, "mp4")
	if err != nil || onlinePiece == offlinePiece {
		t.Fatalf("the restored footage must replace the cached slate piece: %v", err)
	}
}

func TestPlaylistAndChanges(t *testing.T) {
	e := setup(t)
	pl := Playlist(Pieces(e.tl), func(i int) string { return strconv.Itoa(i) + ".ts" })
	if !strings.Contains(pl, "#EXTINF:1.200000,\n1.ts") || !strings.HasSuffix(pl, "#EXT-X-ENDLIST\n") {
		t.Fatal(pl)
	}
	b, _ := e.tl.Apply([]tl.Edit{{Op: "trim", ID: "c2", Out: ptr(e.f(120))}})
	rs := Changes(e.tl, b)
	if len(rs) != 1 || rs[0].Before == nil || rs[0].After == nil || rs[0].After.End >= rs[0].Before.End {
		t.Fatalf("%+v", rs)
	}
	if n := Same(Pieces(e.tl), Pieces(b)); n != 1 {
		t.Fatalf("trimming the last clip should keep piece 0 cached, shared=%d", n)
	}
}

func ptr(r tl.Rat) *tl.Rat { return &r }

// Speed, reverse and freeze from OTIO time effects, checked frame by frame:
// each source frame shows its number as 8 black/white bars, every output frame
// is decoded, and it must be the frame OTIO defines (media = start + t*speed).
func TestTimeEffectsFrameExact(t *testing.T) {
	need(t)
	d := t.TempDir()
	src := filepath.Join(d, "bits.mp4")
	ff(t, "-f", "lavfi", "-i", `color=c=black:s=320x180:r=24:d=5.5,format=gray,geq=lum='255*mod(floor(N/pow(2\,floor(X/40)))\,2)'`,
		"-c:v", "libx264", "-qp", "0", "-pix_fmt", "yuv420p", src)
	reg, _ := media.OpenRegistry(filepath.Join(d, "m.json"))
	px := media.NewProxies(filepath.Join(d, "px"), reg, 2)
	r := NewRenderer(filepath.Join(d, "cache"), reg, px)
	r.Background = false
	id := reg.ID(src)
	f := func(n int64) tl.Rat { return tl.R(n, 24) }
	x := tl.New("speed", tl.I(24))
	x.Media[id] = &tl.Media{ID: id, Rate: tl.I(24)}
	warp := func(js string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"otio.effects": json.RawMessage(js)}
	}
	add := func(name string, start int64, props map[string]json.RawMessage) {
		x.Items[tl.ItemID(name)] = &tl.Item{ID: tl.ItemID(name), Kind: tl.KClip, Media: id, In: f(start), Out: f(start + 48), Rate: tl.I(24), Props: props}
		x.Storyline = append(x.Storyline, tl.ItemID(name))
	}
	add("normal", 0, nil)
	add("half", 10, warp(`[{"OTIO_SCHEMA":"LinearTimeWarp.1","time_scalar":0.5}]`))
	add("double", 20, warp(`[{"OTIO_SCHEMA":"LinearTimeWarp.1","time_scalar":2}]`))
	add("reverse", 100, warp(`[{"OTIO_SCHEMA":"LinearTimeWarp.1","time_scalar":-1}]`))
	add("freeze", 60, warp(`[{"OTIO_SCHEMA":"FreezeFrame.1","time_scalar":0}]`))
	var want []int
	for i := 0; i < 48; i++ {
		want = append(want, i)
	}
	for i := 0; i < 48; i++ {
		want = append(want, 10+i/2)
	}
	for i := 0; i < 48; i++ {
		want = append(want, 20+2*i)
	}
	for i := 0; i < 48; i++ {
		want = append(want, 100-i)
	}
	for i := 0; i < 48; i++ {
		want = append(want, 60)
	}
	// render and join exactly as vgit render does
	list := filepath.Join(d, "list.txt")
	var b strings.Builder
	for _, p := range Pieces(x) {
		out, err := r.Render(context.Background(), p, "ts")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "file '%s'\nduration %.6f\n", out, p.Dur.Float())
	}
	os.WriteFile(list, []byte(b.String()), 0o644)
	joined := filepath.Join(d, "out.mp4")
	ff(t, "-f", "concat", "-safe", "0", "-i", list, "-c", "copy", "-bsf:a", "aac_adtstoasc", joined)
	got := make([]int, len(want))
	for bit := 0; bit < 8; bit++ { // each bar: 120 px wide at 960x540
		out, err := exec.Command("ffprobe", "-v", "error", "-f", "lavfi", "-i",
			fmt.Sprintf("movie=%s,crop=60:100:%d:100,signalstats", joined, bit*120+30),
			"-show_entries", "frame_tags=lavfi.signalstats.YAVG", "-of", "csv=p=0").Output()
		if err != nil {
			t.Fatal(err)
		}
		lines := regexp.MustCompile(`(?m)^[\d.]+`).FindAllString(string(out), -1)
		if len(lines) != len(want) {
			t.Fatalf("rendered %d frames, want %d", len(lines), len(want))
		}
		for i, l := range lines {
			if v, _ := strconv.ParseFloat(l, 64); v > 128 {
				got[i] |= 1 << bit
			}
		}
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("output frame %d (%s) shows source frame %d, want %d", i, []string{"normal", "half", "double", "reverse", "freeze"}[i/48], got[i], want[i])
		}
	}
}

// Resolve's clip settings (Transform, Composite, clip volume) render where
// Resolve puts them, as measured on Resolve Studio 21 (see docs/architecture.md): a white
// 1920x1080 picture over black, its box measured in each rendered frame.
func TestResolveLookPlacement(t *testing.T) {
	need(t)
	d := t.TempDir()
	src := filepath.Join(d, "white.mov")
	ff(t, "-f", "lavfi", "-i", "color=c=white:s=1920x1080:r=24:d=3", "-c:v", "libx264", "-preset", "ultrafast", src)
	reg, _ := media.OpenRegistry(filepath.Join(d, "m.json"))
	px := media.NewProxies(filepath.Join(d, "px"), reg, 2)
	r := NewRenderer(filepath.Join(d, "cache"), reg, px)
	r.Background = false
	id := reg.ID(src)
	p := func(pid string, v, def float64, keys string) string {
		return fmt.Sprintf(`{"Parameter ID":%q,"Parameter Value":%g,"Default Parameter Value":%g,"Key Frames":{%s},"Variant Type":"Double"}`, pid, v, def, keys)
	}
	eff := func(name string, params ...string) string {
		return fmt.Sprintf(`[{"OTIO_SCHEMA":"Effect.1","effect_name":"Resolve Effect","metadata":{"Resolve_OTIO":{"Effect Name":%q,"Enabled":true,"Parameters":[%s]}}}]`, name, strings.Join(params, ","))
	}
	half := []string{p("transformationZoomX", 0.5, 1, ""), p("transformationZoomY", 0.5, 1, "")}
	lin := `"0":{"Value":1.0},"24":{"Value":0.5}`
	ease := `"0":{"Value":1.0,"OutBez":{"OutBez":[8.0,0.0]}},"24":{"Value":0.5,"InBez":{"InBez":[-8.0,0.0]}}`
	cases := []struct {
		name       string
		fx         string
		frame      int
		w, h, x, y int // expected box (x, y: top left)
	}{
		{"zoom 0.5", eff("Transform", half...), 6, 480, 270, 240, 135},
		{"pan 0.25 tilt 0.1", eff("Transform", append(half, p("transformationPan", 0.25, 0, ""), p("transformationTilt", 0.1, 0, ""))...), 6, 480, 270, 480, 81},
		{"rotate 90", eff("Transform", append(half, p("transformationRotationAngle", 90, 0, ""))...), 6, 270, 480, 345, 30},
		{"zoom keys at frame 12", eff("Transform", p("transformationZoomX", 1, 1, lin), p("transformationZoomY", 1, 1, lin)), 12, 720, 405, 120, 68},
		{"eased zoom at frame 6", eff("Transform", p("transformationZoomX", 1, 1, ease), p("transformationZoomY", 1, 1, ease)), 6, 885, 498, 38, 21},
		{"zoom about an anchor point", eff("Transform", append(half, `{"Parameter ID":"transformationAnchorPoint","Parameter Value":[0.25,0.125],"Key Frames":{},"Variant Type":"POINTF"}`)...), 6, 480, 270, 360, 101},
		// zoom 0.3 turned 90 degrees about a point a quarter-width right of the middle:
		// the middle lands at A - R*S*A = (240, 72) from the frame centre, the picture 162x288
		{"turn about an anchor point", eff("Transform", p("transformationZoomX", 0.3, 1, ""), p("transformationZoomY", 0.3, 1, ""), p("transformationRotationAngle", 90, 0, ""), `{"Parameter ID":"transformationAnchorPoint","Parameter Value":[0.25,0.0],"Key Frames":{},"Variant Type":"POINTF"}`), 6, 162, 288, 639, 198},
		{"crop left 0.1", eff("Cropping", p("cropLeft", 0.1, 0, "")), 6, 864, 540, 96, 0},
	}
	x := tl.New("look", tl.I(24))
	x.Media[id] = &tl.Media{ID: id, Rate: tl.I(24)}
	for i, c := range cases {
		cid := tl.ItemID(fmt.Sprint("c", i))
		x.Items[cid] = &tl.Item{ID: cid, Kind: tl.KClip, Media: id, In: tl.I(0), Out: tl.I(1), Rate: tl.I(24),
			Props: map[string]json.RawMessage{"otio.effects": json.RawMessage(c.fx)}}
		x.Storyline = append(x.Storyline, cid)
	}
	for i, c := range cases {
		b, err := r.Frame(context.Background(), x, tl.R(int64(i*24+c.frame), 24))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		x0, y0, x1, y1 := 1<<30, 1<<30, -1, -1
		bd := img.Bounds()
		for yy := bd.Min.Y; yy < bd.Max.Y; yy++ {
			for xx := bd.Min.X; xx < bd.Max.X; xx++ {
				if g, _, _, _ := img.At(xx, yy).RGBA(); g > 0x8000 {
					x0, y0, x1, y1 = min(x0, xx), min(y0, yy), max(x1, xx), max(y1, yy)
				}
			}
		}
		w, h := x1-x0+1, y1-y0+1
		near := func(a, b int) bool { return a-b <= 3 && b-a <= 3 } // JPEG edges and even sizes
		if !near(w, c.w) || !near(h, c.h) || !near(x0, c.x) || !near(y0, c.y) {
			t.Errorf("%s: box %dx%d at (%d,%d), want %dx%d at (%d,%d)", c.name, w, h, x0, y0, c.w, c.h, c.x, c.y)
		}
	}
}

// A picture with transparency (a title PNG) composites over the layer below:
// where it is transparent the video shows, where it is opaque the title does.
func TestTransparentTitleOverVideo(t *testing.T) {
	need(t)
	d := t.TempDir()
	red, title := filepath.Join(d, "red.mov"), filepath.Join(d, "title.png")
	ff(t, "-f", "lavfi", "-i", "color=c=red:s=1920x1080:r=24:d=2", "-c:v", "libx264", "-preset", "ultrafast", red)
	ff(t, "-f", "lavfi", "-i", `color=c=white:s=1920x1080,format=rgba,geq=r=255:g=255:b=255:a='if(between(X\,760\,1160)*between(Y\,440\,640)\,255\,0)'`, "-frames:v", "1", title)
	reg, _ := media.OpenRegistry(filepath.Join(d, "m.json"))
	px := media.NewProxies(filepath.Join(d, "px"), reg, 2)
	r := NewRenderer(filepath.Join(d, "cache"), reg, px)
	r.Background = false
	rid, tid := reg.ID(red), reg.ID(title)
	for _, id := range []tl.MediaID{rid, tid} { // probes, as a commit would have them
		if _, err := px.Probe(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	x := tl.New("alpha", tl.I(24))
	x.Media[rid] = &tl.Media{ID: rid, Rate: tl.I(24)}
	x.Media[tid] = &tl.Media{ID: tid, Rate: tl.I(24)}
	x.Lanes[1] = tl.Lane{Name: "V2", Kind: "Video"}
	x.Items["v"] = &tl.Item{ID: "v", Kind: tl.KClip, Media: rid, In: tl.I(0), Out: tl.I(2), Rate: tl.I(24)}
	x.Storyline = []tl.ItemID{"v"}
	x.Items["t"] = &tl.Item{ID: "t", Kind: tl.KClip, Media: tid, In: tl.I(0), Out: tl.I(2), Rate: tl.I(24),
		Anchor: &tl.Anchor{Parent: "v", Offset: tl.I(0), Lane: 1, How: "explicit"}}
	b, err := r.Frame(context.Background(), x, tl.R(12, 24))
	if err != nil {
		t.Fatal(err)
	}
	img, _ := jpeg.Decode(bytes.NewReader(b))
	at := func(xx, yy int) (int, int, int) {
		cr, cg, cb, _ := img.At(xx, yy).RGBA()
		return int(cr >> 8), int(cg >> 8), int(cb >> 8)
	}
	if r0, g0, b0 := at(50, 50); r0 < 200 || g0 > 60 || b0 > 60 {
		t.Fatalf("transparent part of the title should show the red video, got %d,%d,%d", r0, g0, b0)
	}
	if r1, g1, b1 := at(480, 270); r1 < 200 || g1 < 200 || b1 < 200 {
		t.Fatalf("opaque part of the title should be white, got %d,%d,%d", r1, g1, b1)
	}
}

// Resolve's fade handles fade the picture by opacity and the sound by gain;
// Flip X mirrors the picture.
func TestResolveFadesAndFlip(t *testing.T) {
	need(t)
	d := t.TempDir()
	src := filepath.Join(d, "half.mov") // left half white, right half black, with a tone
	ff(t, "-f", "lavfi", "-i", "color=c=black:s=1920x1080:r=24:d=3,drawbox=x=0:y=0:w=960:h=1080:color=white:t=fill",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:d=3", "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "pcm_s16le", "-shortest", src)
	reg, _ := media.OpenRegistry(filepath.Join(d, "m.json"))
	px := media.NewProxies(filepath.Join(d, "px"), reg, 2)
	r := NewRenderer(filepath.Join(d, "cache"), reg, px)
	r.Background = false
	id := reg.ID(src)
	px.Probe(context.Background(), id)
	fx := func(name, params string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"otio.effects": json.RawMessage(fmt.Sprintf(`[{"OTIO_SCHEMA":"Effect.1","metadata":{"Resolve_OTIO":{"Effect Name":%q,"Enabled":true,"Parameters":[%s]}}}]`, name, params))}
	}
	x := tl.New("fades", tl.I(24))
	x.Media[id] = &tl.Media{ID: id, Rate: tl.I(24)}
	x.Items["fade"] = &tl.Item{ID: "fade", Kind: tl.KClip, Media: id, In: tl.I(0), Out: tl.I(1), Rate: tl.I(24),
		Props: fx("Video Faders", `{"Parameter ID":"videoFaderIn","Parameter Value":12.0,"Key Frames":{}}`)}
	x.Items["flip"] = &tl.Item{ID: "flip", Kind: tl.KClip, Media: id, In: tl.I(0), Out: tl.I(1), Rate: tl.I(24),
		Props: fx("Transform", `{"Parameter ID":"transformationFlipX","Parameter Value":true,"Key Frames":{}}`)}
	x.Storyline = []tl.ItemID{"fade", "flip"}
	lum := func(at tl.Rat, xx, yy int) int {
		b, err := r.Frame(context.Background(), x, at)
		if err != nil {
			t.Fatal(err)
		}
		img, _ := jpeg.Decode(bytes.NewReader(b))
		g, _, _, _ := img.At(xx, yy).RGBA()
		return int(g >> 8)
	}
	if v := lum(tl.R(6, 24), 240, 270); v < 110 || v > 150 { // half way through a 12-frame fade in: half bright
		t.Fatalf("fade in at frame 6 of 12: brightness %d, want about 128", v)
	}
	if v := lum(tl.R(18, 24), 240, 270); v < 240 { // after the fade: full
		t.Fatalf("after the fade in: brightness %d, want 255", v)
	}
	if l, rr := lum(tl.R(30, 24), 240, 270), lum(tl.R(30, 24), 720, 270); l > 30 || rr < 225 { // flipped: white on the right
		t.Fatalf("flip x: left %d right %d, want dark left and white right", l, rr)
	}
}

// A camera file with one microphone per audio stream: every stream is heard,
// from the original and from its proxy (before, only the first one was).
func TestEveryAudioStreamHeard(t *testing.T) {
	need(t)
	d := t.TempDir()
	src := filepath.Join(d, "cam.mov")
	ff(t, "-f", "lavfi", "-i", "color=c=gray:s=640x360:r=24:d=3", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:d=3",
		"-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=48000:d=3", "-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "libx264", "-preset", "ultrafast", "-c:a", "pcm_s16le", "-shortest", src)
	reg, _ := media.OpenRegistry(filepath.Join(d, "m.json"))
	px := media.NewProxies(filepath.Join(d, "px"), reg, 2)
	id := reg.ID(src)
	if pr, err := px.Probe(context.Background(), id); err != nil || pr.AStreams != 2 {
		t.Fatalf("probe should count 2 audio streams: %+v %v", pr, err)
	}
	x := tl.New("mics", tl.I(24))
	x.Media[id] = &tl.Media{ID: id, Rate: tl.I(24)}
	x.Items["c"] = &tl.Item{ID: "c", Kind: tl.KClip, Media: id, In: tl.I(0), Out: tl.I(2), Rate: tl.I(24)}
	x.Storyline = []tl.ItemID{"c"}
	level := func(file string, hz int) float64 {
		out, _ := exec.Command("ffmpeg", "-hide_banner", "-nostats", "-i", file, "-af", fmt.Sprintf("bandpass=f=%d:width_type=q:w=8,volumedetect", hz), "-vn", "-f", "null", "-").CombinedOutput()
		m := regexp.MustCompile(`mean_volume: ([-0-9.]+) dB`).FindSubmatch(out)
		if m == nil {
			t.Fatalf("no level: %s", out)
		}
		v, _ := strconv.ParseFloat(string(m[1]), 64)
		return v
	}
	for _, proxied := range []bool{false, true} {
		if proxied {
			if _, _, err := px.Ensure(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		}
		r := NewRenderer(filepath.Join(d, fmt.Sprint("cache", proxied)), reg, px)
		r.Background = false
		f, err := r.Render(context.Background(), Pieces(x)[0], "ts")
		if err != nil {
			t.Fatal(err)
		}
		a, b := level(f, 440), level(f, 1000)
		if a < -40 || b < -40 || math.Abs(a-b) > 3 {
			t.Fatalf("proxy=%v: mic 1 at %.1f dB, mic 2 at %.1f dB; both should be heard equally", proxied, a, b)
		}
	}
}

// A long source (proxy windows) at 29.97 fps, where window starts fall between
// frames: a frame read through a window proxy must be the same source frame as
// one read from the original. Each frame shows its number in 16 bars.
func TestProxyWindowFrameExact(t *testing.T) {
	if testing.Short() {
		t.Skip("makes an 11-minute video")
	}
	need(t)
	d := t.TempDir()
	src := filepath.Join(d, "long.mp4")
	// A 64x18 input keeps all 16 four-pixel bars and the same aspect ratio.
	// The seek window and decoded frame checks do not need a large raster.
	ff(t, "-f", "lavfi", "-i", `color=c=black:s=64x18:r=30000/1001:d=660,format=gray,geq=lum='255*mod(floor(N/pow(2\,floor(X/4)))\,2)'`,
		"-c:v", "libx264", "-preset", "ultrafast", "-qp", "0", "-pix_fmt", "yuv420p", "-g", "300", src)
	reg, _ := media.OpenRegistry(filepath.Join(d, "m.json"))
	px := media.NewProxies(filepath.Join(d, "px"), reg, 2)
	id := reg.ID(src)
	pr, err := px.Probe(context.Background(), id)
	if err != nil || pr.Duration < media.LongSource {
		t.Fatalf("want a long source: %+v %v", pr, err)
	}
	rate := tl.R(30000, 1001)
	x := tl.New("long", rate)
	x.Media[id] = &tl.Media{ID: id, Rate: rate}
	at := int64(19000) // 633.97 s in: window 10, which starts at 600 s, between two frames at 29.97 fps
	x.Items["c"] = &tl.Item{ID: "c", Kind: tl.KClip, Media: id, In: tl.I(at).Div(rate), Out: tl.I(at + 60).Div(rate), Rate: rate}
	x.Storyline = []tl.ItemID{"c"}
	decode := func(b []byte) int {
		img, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for bit := 0; bit < 16; bit++ { // 320x90 fitted to 960x270: bars 60 px wide, picture rows 135..405
			if g, _, _, _ := img.At(bit*60+30, 270).RGBA(); g > 0x8000 {
				n |= 1 << bit
			}
		}
		return n
	}
	frame := func(r *Renderer, i int64) int {
		b, err := r.Frame(context.Background(), x, tl.I(i).Div(rate))
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("VGIT_KEEP") != "" {
			os.WriteFile(filepath.Join(os.Getenv("VGIT_KEEP"), fmt.Sprintf("f%d.jpg", i)), b, 0o644)
		}
		return decode(b)
	}
	frames := []int64{0, 1, 17, 59}
	orig := NewRenderer(filepath.Join(d, "c1"), reg, px) // before the window exists: the original
	orig.Background = false
	var fromOrig []int
	for _, i := range frames {
		fromOrig = append(fromOrig, frame(orig, i))
	}
	if err := px.EnsureWindow(context.Background(), id, media.Window(float64(at)*1001/30000)); err != nil {
		t.Fatal(err)
	}
	prox := NewRenderer(filepath.Join(d, "c2"), reg, px)
	prox.Background = false
	for k, i := range frames {
		a, b := fromOrig[k], frame(prox, i)
		if a != int(at+i) || b != int(at+i) {
			t.Fatalf("timeline frame %d: original shows %d, proxy window shows %d, want %d", i, a, b, at+i)
		}
	}
}

// An app render is filed under the piece's content hash. A grade vgit cannot
// draw must still change that hash, or the app's render of one grade would
// play for another version with a different grade.
func TestAppOnlyEffectsChangeContentHash(t *testing.T) {
	grade := func(look string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`[{"OTIO_SCHEMA":"Effect.1","name":"Color Corrector","effect_name":"Color Corrector","metadata":{"look":%q}}]`, look))
	}
	hashes := func(fx json.RawMessage) string {
		x := tl.New("grade", tl.I(24))
		x.Media["m"] = &tl.Media{ID: "m", Rate: tl.I(24)}
		it := &tl.Item{ID: "c", Kind: tl.KClip, Media: "m", In: tl.I(0), Out: tl.I(4), Rate: tl.I(24)}
		if fx != nil {
			it.Props = map[string]json.RawMessage{"otio.effects": fx}
		}
		x.Items["c"], x.Storyline = it, []tl.ItemID{"c"}
		var s []string
		for _, p := range Pieces(x) {
			s = append(s, p.ContentHash())
		}
		return strings.Join(s, ",")
	}
	warm, teal, none := hashes(grade("warm")), hashes(grade("teal-orange")), hashes(nil)
	if warm == teal || warm == none {
		t.Fatal("two grades vgit cannot draw got the same pieces: their app renders would be mixed up")
	}
	if warm != hashes(grade("warm")) {
		t.Fatal("the same grade must give the same pieces, or app renders are never reused")
	}
}

// A shot keeps its own sound when a music track is added, even music cut
// from another part of the same file; it goes quiet only when its own
// recording is on a sound track in sync (linked sound), so it is not doubled.
func TestShotSoundWithMusicFromSameFile(t *testing.T) {
	heardShot := func(soundIn tl.Rat) bool {
		x := tl.New("mix", tl.I(24))
		x.Media["film"] = &tl.Media{ID: "film", Rate: tl.I(24)}
		x.Lanes[-1] = tl.Lane{Kind: "Audio"}
		x.Items["shot"] = &tl.Item{ID: "shot", Kind: tl.KClip, Media: "film", In: tl.I(118), Out: tl.I(121), Rate: tl.I(24)}
		x.Items["snd"] = &tl.Item{ID: "snd", Kind: tl.KClip, Media: "film", In: soundIn, Out: soundIn.Add(tl.I(3)), Rate: tl.I(24),
			Anchor: &tl.Anchor{Offset: tl.I(0), Lane: -1, How: "floating"}}
		x.Storyline = []tl.ItemID{"shot"}
		for _, l := range Pieces(x)[0].Layers {
			if l.Lane == 0 {
				return l.Audio
			}
		}
		t.Fatal("no picture layer")
		return false
	}
	if !heardShot(tl.I(660)) {
		t.Fatal("music from the credits of the same file muted the shot's dialogue")
	}
	if heardShot(tl.I(118)) {
		t.Fatal("the shot's own linked sound is on A1: the shot must not be heard twice")
	}
}
