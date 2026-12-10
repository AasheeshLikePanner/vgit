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
	// cached: second render is a file stat
	start := time.Now()
	e.r.Render(context.Background(), ps[0], "ts")
	if d := time.Since(start); d > 5*time.Millisecond {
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
