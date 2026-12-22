package play

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Separate preview/export renderers may target the same content-addressed cache.
// Hold the first encoder just before it returns, then encode the same piece with
// the second renderer. This exercises the publication race without relying on
// timing, while keeping the real FFmpeg invocations sequential and small.
func TestSeparateRenderersPublishTheSamePiece(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX test wrapper")
	}
	need(t)
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "tiny.mov")
	ff(t, "-f", "lavfi", "-i", "testsrc2=s=64x36:r=24:d=0.25", "-f", "lavfi", "-i", "sine=frequency=877:sample_rate=48000:duration=0.25", "-c:v", "libx264", "-threads", "1", "-c:a", "pcm_s16le", src)
	reg, err := media.OpenRegistry(filepath.Join(dir, "reg.json"))
	if err != nil {
		t.Fatal(err)
	}
	px := media.NewProxies(filepath.Join(dir, "px"), reg, 1)
	piece := &Piece{Rate: tl.I(24), Dur: tl.R(1, 4), Layers: []Layer{{Media: reg.ID(src), Video: true, Audio: true, Dur: tl.R(1, 4)}}}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	mk := func(cache string) *Renderer {
		r := NewRenderer(filepath.Join(dir, cache), reg, px)
		r.Background = false
		return r
	}
	base, err := mk("control").Render(ctx, piece, "mov")
	if err != nil {
		t.Fatal(err)
	}
	decoded := func(path string) []byte {
		b, err := exec.CommandContext(ctx, bin, "-v", "error", "-i", path, "-map", "0:v", "-map", "0:a", "-f", "framehash", "-hash", "sha256", "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	want := decoded(base)
	wrapper := `#!/bin/sh
set -eu
if mkdir "$VGIT_TEST_SYNC/first"; then
  "$VGIT_TEST_FFMPEG" "$@"
  touch "$VGIT_TEST_SYNC/first-done"
  while [ ! -f "$VGIT_TEST_SYNC/second-done" ]; do sleep 0.02; done
else
  while [ ! -f "$VGIT_TEST_SYNC/first-done" ]; do sleep 0.02; done
  "$VGIT_TEST_FFMPEG" "$@"
  touch "$VGIT_TEST_SYNC/second-done"
fi
`
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VGIT_TEST_SYNC", dir)
	t.Setenv("VGIT_TEST_FFMPEG", bin)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	type result struct {
		path string
		err  error
	}
	c := make(chan result, 2)
	for i := 0; i < 2; i++ {
		r := mk("shared")
		go func() { p, e := r.Render(ctx, piece, "mov"); c <- result{p, e} }()
	}
	for i := 0; i < 2; i++ {
		res := <-c
		if res.err != nil {
			t.Errorf("render %d: %v", i, res.err)
			continue
		}
		if !bytes.Equal(want, decoded(res.path)) {
			t.Errorf("render %d: decoded picture/audio/timing differs from control", i)
		}
	}
	if leftovers, _ := filepath.Glob(filepath.Join(dir, "shared", "*.part")); len(leftovers) != 0 {
		t.Errorf("leftover partial renders: %v", leftovers)
	}
}
