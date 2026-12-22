package play

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// A viewer seeks away and immediately back to the same preview piece while the
// abandoned encoder is being reaped. The replacement cannot inherit its error,
// and late cleanup must not unpublish the replacement from the in-flight map.
func TestRenderRetryDuringCanceledEncoderCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX encoder coordination")
	}
	need(t)
	d := t.TempDir()
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(d, "camera.mov"), filepath.Join(d, "insert.mov")
	makeClip := func(path, pattern, tone string) {
		ff(t, "-f", "lavfi", "-i", pattern, "-f", "lavfi", "-i", "sine=frequency="+tone+":sample_rate=48000:duration=0.5", "-c:v", "libx264", "-threads", "1", "-c:a", "pcm_s16le", path)
	}
	makeClip(a, "testsrc2=s=96x54:r=24:d=0.5", "440")
	makeClip(b, "color=c=blue:s=96x54:r=24:d=0.5", "1300")
	reg, err := media.OpenRegistry(filepath.Join(d, "reg.json"))
	if err != nil {
		t.Fatal(err)
	}
	px := media.NewProxies(filepath.Join(d, "px"), reg, 1)
	aid, bid := reg.ID(a), reg.ID(b)
	p := &Piece{Rate: tl.I(24), Dur: tl.R(1, 2), Layers: []Layer{
		{Media: aid, Video: true, Dur: tl.R(1, 2)}, {Media: bid, Video: true, Lane: 1, At: tl.R(1, 6), Dur: tl.R(1, 6)},
		{Media: aid, Audio: true, Lane: -1, Dur: tl.R(1, 2)}, {Media: bid, Audio: true, Lane: -2, At: tl.R(1, 4), Dur: tl.R(1, 4)},
	}}
	makeRenderer := func(cache string) *Renderer {
		r := NewRenderer(filepath.Join(d, cache), reg, px)
		r.Background = false
		return r
	}
	ctx, end := context.WithTimeout(context.Background(), 45*time.Second)
	defer end()
	hash := func(path string) []byte {
		b, err := exec.CommandContext(ctx, bin, "-v", "error", "-i", path, "-map", "0:v", "-map", "0:a", "-f", "framehash", "-hash", "sha256", "-").CombinedOutput()
		if err != nil {
			t.Fatalf("decode: %v %s", err, b)
		}
		return b
	}
	controlRenderer := makeRenderer("control")
	coldStart := time.Now()
	control, e := controlRenderer.Render(ctx, p, "ts")
	if e != nil {
		t.Fatal(e)
	}
	cold := time.Since(coldStart)
	warmStart := time.Now()
	if hit, err := controlRenderer.Render(ctx, p, "ts"); err != nil || hit != control {
		t.Fatalf("repeat preview: %s, %v", hit, err)
	}
	t.Logf("four-track preview: cold=%v warm=%v", cold, time.Since(warmStart))
	want := hash(control)
	if n := bytes.Count(want, []byte("\n0,")); n != 12 {
		t.Fatalf("control has %d frames, want 12", n)
	}
	if !bytes.Contains(want, []byte("\n1,")) {
		t.Fatal("control has no decoded audio")
	}
	// The first real encode completes its writes, but cancellation still has to
	// wait for an open stderr pipe. Keeping the pipe open reproduces this normally
	// short window deterministically. Bound every shell wait even if the test dies.
	wrapper := `#!/bin/sh
set -eu
waitmark() {
  i=0; while [ ! -f "$S/$1" ]; do i=$((i+1)); [ "$i" -lt 2000 ] || return 1; sleep 0.01; done
}
if mkdir "$S/first" 2>/dev/null; then
  "$REAL_FFMPEG" "$@"
  (waitmark drain) &
  touch "$S/armed"
  waitmark drain
elif mkdir "$S/second" 2>/dev/null; then
  waitmark publish
  exec "$REAL_FFMPEG" "$@"
else
  touch "$S/unexpected-third"
  exit 91
fi
`
	if err := os.WriteFile(filepath.Join(d, "ffmpeg"), []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("S", d)
	t.Setenv("REAL_FFMPEG", bin)
	t.Setenv("PATH", d+string(os.PathListSeparator)+os.Getenv("PATH"))
	mark := func(name string) {
		if err := os.WriteFile(filepath.Join(d, name), nil, 0644); err != nil {
			t.Error(err)
		}
	}
	defer mark("drain")
	defer mark("publish")
	r := makeRenderer("candidate")
	key := r.Path(p, "ts")
	type result struct {
		path string
		err  error
	}
	start := func(ctx context.Context) <-chan result {
		ch := make(chan result, 1)
		go func() { v, e := r.Render(ctx, p, "ts"); ch <- result{v, e} }()
		return ch
	}
	await := func(c <-chan result) result {
		select {
		case r := <-c:
			return r
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return result{}
		}
	}
	until := func(f func() bool, limit time.Duration) bool {
		stop := time.Now().Add(limit)
		for !f() {
			if time.Now().After(stop) || ctx.Err() != nil {
				return false
			}
			time.Sleep(time.Millisecond)
		}
		return true
	}
	has := func(name string) bool { _, err := os.Stat(filepath.Join(d, name)); return err == nil }
	firstCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	aDone := start(firstCtx)
	if !until(func() bool { return has("armed") }, 25*time.Second) {
		t.Fatal("first encoder never armed")
	}
	r.mu.Lock()
	old := r.inflight[key]
	r.mu.Unlock()
	if old == nil {
		t.Fatal("first flight not retained")
	}
	cancel()
	if v := await(aDone); !errors.Is(v.err, context.Canceled) {
		t.Fatalf("old waiter: %v", v.err)
	}
	bDone := start(ctx)
	// The in-flight decision is made under the mutex before the expensive encode.
	// Either the fresh request starts a new flight or it registers on the stale one.
	if !until(func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.inflight[key] != old || old.waiters > 0 }, 10*time.Second) {
		t.Fatal("replacement never registered")
	}
	mark("drain")
	select {
	case <-old.done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	r.mu.Lock()
	replacement := r.inflight[key]
	r.mu.Unlock()
	if replacement == nil || replacement == old {
		mark("publish")
		t.Fatalf("late cleanup removed the retry or retry joined canceled encoder: %v", await(bDone).err)
	}
	cDone := start(ctx)
	if !until(func() bool { r.mu.Lock(); defer r.mu.Unlock(); return replacement.waiters == 2 }, 10*time.Second) {
		t.Fatal("third viewer did not share the replacement")
	}
	mark("publish")
	for _, c := range []<-chan result{bDone, cDone} {
		res := await(c)
		if res.err != nil || res.path != key {
			t.Fatalf("retry: path %q, error %v", res.path, res.err)
		}
	}
	if has("unexpected-third") {
		t.Error("third viewer started a redundant encoder")
	}
	if got := hash(key); !bytes.Equal(want, got) {
		t.Error("replacement differs from control in decoded video, audio or timestamps")
	}
	if parts, _ := filepath.Glob(filepath.Join(r.Dir, "*.part")); len(parts) > 0 {
		t.Errorf("leftover files: %v", parts)
	}
}
