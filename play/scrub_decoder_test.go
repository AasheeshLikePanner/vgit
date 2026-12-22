package play

import (
	"bytes"
	"context"
	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestBusyScrubDecoderScope(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux-specific decode policy")
	}
	r := &Renderer{sem: make(chan struct{}, 3)}
	probe := media.Probe{VCodec: "h264", Width: 1920, Height: 1080, PixFmt: "yuv420p", Field: "progressive"}
	src := source{Path: "/media/camera.mov", OK: true}
	check := func(want bool) {
		t.Helper()
		if got := r.useBusyScrubDecoder(true, src, &probe); got != want {
			t.Fatalf("scope=%v want %v", got, want)
		}
	}
	check(false)
	r.sem <- struct{}{}
	check(false)
	r.sem <- struct{}{}
	check(true)
	for _, change := range []func(*media.Probe){func(v *media.Probe) { v.Field = "tt" }, func(v *media.Probe) { v.VCodec = "hevc" }, func(v *media.Probe) { v.PixFmt = "yuv420p10le" }, func(v *media.Probe) { v.Width = 3840; v.Height = 2160 }} {
		v := probe
		change(&v)
		if r.useBusyScrubDecoder(true, src, &v) {
			t.Fatal("unmeasured source affected", v)
		}
	}
	if r.useBusyScrubDecoder(false, src, &probe) || r.useBusyScrubDecoder(true, src, nil) {
		t.Fatal("segment or unprobed changed")
	}
	for _, s := range []source{{Path: "https://example.invalid/clip.mp4", OK: true}, {Path: src.Path, Proxy: true, OK: true}, {Path: src.Path}} {
		if r.useBusyScrubDecoder(true, s, &probe) {
			t.Fatal("outside original-file path", s)
		}
	}
	small := &Renderer{sem: make(chan struct{}, 2)}
	small.sem <- struct{}{}
	small.sem <- struct{}{}
	if small.useBusyScrubDecoder(true, src, &probe) {
		t.Fatal("increased decoder workers on small pool")
	}
	<-r.sem
	check(false)
}
func TestBusyScrubDecoderMatchesSerialPicture(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux-specific decode policy")
	}
	need(t)
	d := t.TempDir()
	path := filepath.Join(d, "clip.mp4")
	ff(t, "-f", "lavfi", "-i", "testsrc2=s=1920x1080:r=24:d=2", "-c:v", "libx264", "-preset", "ultrafast", "-g", "48", "-threads", "2", "-pix_fmt", "yuv420p", path)
	reg, err := media.OpenRegistry(filepath.Join(d, "reg.json"))
	if err != nil {
		t.Fatal(err)
	}
	px := media.NewProxies(filepath.Join(d, "proxies"), reg, 1)
	id := reg.ID(path)
	p := &Piece{V: 1, Rate: tl.I(24), Dur: tl.I(2), Layers: []Layer{{Media: id, Video: true, Dur: tl.I(2)}}}
	ctx := context.Background()
	render := func(busy bool) []byte {
		t.Helper()
		r := NewRenderer(t.TempDir(), reg, px)
		r.Background = false
		r.sem = make(chan struct{}, 3)
		if busy {
			r.sem <- struct{}{}
			r.sem <- struct{}{}
		}
		probes, err := r.probes(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		args, missing, _ := r.args(p, "-", true, true, probes)
		ix := slices.Index(args, "-threads:v")
		if missing != "" || (ix >= 0) != busy {
			t.Fatalf("busy=%v missing=%v decoder arg at %d", busy, missing, ix)
		}
		if ix >= 0 && (args[ix+1] != "2" || ix > slices.Index(args, "-i")) {
			t.Fatal("limit not on input")
		}
		b, ok, err := r.FrameInWithStatus(ctx, []*Piece{p}, p.Rate, tl.R(37, 24))
		if err != nil || !ok || len(b) == 0 {
			t.Fatalf("busy=%v complete=%v err=%v", busy, ok, err)
		}
		return b
	}
	idle := render(false)
	busy := render(true)
	if !bytes.Equal(idle, busy) {
		t.Fatal("scrub bytes differ at a late frame in a two-second GOP")
	}
	if _, err := os.Stat(px.VideoPath(id)); !os.IsNotExist(err) {
		t.Fatal("test unexpectedly used a proxy", err)
	}
}
