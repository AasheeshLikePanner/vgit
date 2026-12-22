package play

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Exercise both public scrub paths. The empty case is a real FFmpeg process
// with an empty frame selection and a successful exit, not a failed subprocess.
func TestScrubRejectsBadJPEGAndRecovers(t *testing.T) {
	need(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX FFmpeg output controls")
	}
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	ff(t, "-f", "lavfi", "-i", fmt.Sprintf("testsrc2=s=%dx%d:r=25:d=0.04", W, H), "-frames:v", "1", "-pix_fmt", "yuvj420p", "-threads", "1", filepath.Join(temp, "good.jpg"))
	good, err := os.ReadFile(filepath.Join(temp, "good.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	// Truncate part of the scan, not the header, then restore the end marker.
	damaged := append(bytes.Clone(good[:len(good)/2]), 0xff, 0xd9)
	if _, err := jpeg.DecodeConfig(bytes.NewReader(damaged)); err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(damaged)); err == nil {
		t.Fatal("damaged control still decodes")
	}
	t.Run("verified-bytes-change-at-same-length", func(t *testing.T) {
		r := NewRenderer(t.TempDir(), nil, nil)
		path := filepath.Join(r.Dir, "checked.jpg")
		if _, ok, err := r.sharedFrame(context.Background(), path, func(context.Context) ([]byte, bool, error) { return good, true, nil }); err != nil || !ok {
			t.Fatal("did not accept healthy JPEG", err)
		}
		sameSize := bytes.Clone(good)
		// Early EOI midway through the scan; keep original dimensions, byte
		// length, header, trailing EOI, and name.
		copy(sameSize[len(sameSize)/2:], []byte{0xff, 0xd9})
		if err := os.WriteFile(path, sameSize, 0600); err != nil {
			t.Fatal(err)
		}
		unavailable := errors.New("decoder unavailable")
		if b, ok, err := r.sharedFrame(context.Background(), path, func(context.Context) ([]byte, bool, error) { return nil, false, unavailable }); !errors.Is(err, unavailable) || ok || b != nil {
			t.Fatal("prior valid bytes incorrectly trusted after the scan changed")
		}
	})
	ff(t, "-f", "lavfi", "-i", "color=red:s=16x16:r=25:d=0.04", "-frames:v", "1", "-pix_fmt", "yuvj420p", "-threads", "1", filepath.Join(temp, "small.jpg"))
	for name, data := range map[string][]byte{"broken": damaged, "truncated": good[:len(good)-2]} {
		if err := os.WriteFile(filepath.Join(temp, name+".jpg"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A real VGit prepared piece, not a dummy path used solely to enter that branch.
	p := &Piece{V: 1, Rate: tl.I(25), Dur: tl.R(1, 25)}
	src := NewRenderer(t.TempDir(), nil, nil)
	path, err := src.Render(context.Background(), p, "mp4")
	if err != nil {
		t.Fatal(err)
	}
	mp4, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wrapper := `#!/bin/sh
case "$VGIT_TEST_SCRUB_MODE" in
 empty) exec "$VGIT_TEST_REAL_FFMPEG" -hide_banner -loglevel error -f lavfi -i color=s=16x16:r=25:d=0.04 -vf 'format=yuvj420p,select=0' -threads 1 -frames:v 1 -f mjpeg - ;;
 broken|truncated|small) exec cat "$VGIT_TEST_JPEG_DIR/$VGIT_TEST_SCRUB_MODE.jpg" ;;
 *) exec "$VGIT_TEST_REAL_FFMPEG" "$@" ;;
esac
`
	if err := os.WriteFile(filepath.Join(temp, "ffmpeg"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VGIT_TEST_REAL_FFMPEG", real)
	t.Setenv("VGIT_TEST_JPEG_DIR", temp)
	t.Setenv("PATH", temp+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, mode := range []string{"empty", "broken", "truncated", "small", "warm-broken", "warm-empty"} {
		for _, prepared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/prepared=%v", mode, prepared), func(t *testing.T) {
				r := NewRenderer(t.TempDir(), nil, nil)
				cache := filepath.Join(r.Dir, p.Hash()+".jpg")
				if prepared {
					if err := os.WriteFile(r.Path(p, "mp4"), mp4, 0600); err != nil {
						t.Fatal(err)
					}
					cache = filepath.Join(r.Dir, fmt.Sprintf("%s.review-0.jpg", p.Hash()))
				}
				render := func(ctx context.Context) ([]byte, bool, error) {
					if prepared {
						b := r.PreparedFrame(ctx, []*Piece{p}, tl.I(0))
						return b, len(b) != 0, nil
					}
					return r.FrameInWithStatus(ctx, []*Piece{p}, p.Rate, tl.I(0))
				}
				if mode == "warm-broken" || mode == "warm-empty" {
					stale := damaged
					if mode == "warm-empty" {
						stale = nil
					}
					if err := os.WriteFile(cache, stale, 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					t.Setenv("VGIT_TEST_SCRUB_MODE", mode)
					b, complete, e := render(context.Background())
					if len(b) != 0 || complete || (!prepared && e == nil) {
						t.Fatalf("invalid %s accepted: %d bytes, complete=%v, err=%v", mode, len(b), complete, e)
					}
					if _, e := os.Stat(cache); !errors.Is(e, os.ErrNotExist) {
						t.Fatalf("invalid scrub published: %v", e)
					}
				}
				t.Setenv("VGIT_TEST_SCRUB_MODE", "normal")
				c, stop := context.WithCancel(context.Background())
				stop()
				if b, ok, _ := render(c); len(b) != 0 || ok {
					t.Fatal("canceled call supplied an image")
				}
				b, ok, e := render(context.Background())
				if !ok || e != nil {
					t.Fatalf("healthy retry: %d bytes, complete=%v, err=%v", len(b), ok, e)
				}
				im, err := jpeg.Decode(bytes.NewReader(b))
				if err != nil || im.Bounds().Dx() != W || im.Bounds().Dy() != H {
					t.Fatalf("invalid recovery JPEG: %v", err)
				}
				cached, err := os.ReadFile(cache)
				if err != nil || !bytes.Equal(b, cached) {
					t.Fatalf("healthy artifact not visible: %v", err)
				}
			})
		}
	}
}
