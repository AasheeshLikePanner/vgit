package play

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Coalescing a direct scrub is not allowed to turn an offline frame into a
// complete one. One departing caller also cannot cancel the other two or
// hand them the same mutable byte slice.
func TestSharedFrameOneViewerCancels(t *testing.T) {
	ctx, end := context.WithTimeout(context.Background(), 5*time.Second)
	defer end()
	r := NewRenderer(t.TempDir(), nil, nil)
	path := filepath.Join(r.Dir, "partial.jpg")
	var starts atomic.Int32
	var partial bytes.Buffer
	if err := jpeg.Encode(&partial, image.NewGray(image.Rect(0, 0, W, H)), nil); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	decoder := func(ctx context.Context) ([]byte, bool, error) {
		starts.Add(1)
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-release:
			return partial.Bytes(), false, nil
		}
	}
	type result struct {
		b        []byte
		complete bool
		e        error
	}
	start := func(c context.Context) <-chan result {
		ch := make(chan result, 1)
		go func() { v, ok, e := r.sharedFrame(c, path, decoder); ch <- result{v, ok, e} }()
		return ch
	}
	one, cancel := context.WithCancel(ctx)
	defer cancel()
	first, second, third := start(one), start(ctx), start(ctx)
	for {
		r.mu.Lock()
		f := r.inflight[path]
		joined := f != nil && f.waiters == 3
		r.mu.Unlock()
		if joined {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	if e := (<-first).e; !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	close(release)
	a, b := <-second, <-third
	if a.e != nil || b.e != nil || a.complete || b.complete || starts.Load() != 1 || !bytes.Equal(a.b, b.b) {
		t.Fatalf("incorrectly shared frame: %v %v started %d", a, b, starts.Load())
	}
	a.b[0] = 'x'
	if !bytes.Equal(b.b, partial.Bytes()) {
		t.Fatal("shared mutable result")
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("incomplete frame cached", e)
	}
	if _, ok, e := r.sharedFrame(ctx, path, decoder); e != nil || ok || starts.Load() != 2 {
		t.Fatal("offline frame not retried", e)
	}
}
