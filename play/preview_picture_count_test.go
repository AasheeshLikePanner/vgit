package play

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// A controlled early stop on the actual VGit FFmpeg command produces a valid
// exit status but a too-short muxed picture stream. The retry is a normal
// encode of the same source, not a synthetic replacement MP4.
func TestPictureOnlyPreviewRejectsSuccessfulShortEncode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fault injection shim")
	}
	need(t)
	d := t.TempDir()
	ffbin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(d, "picture.mov")
	ff(t, "-f", "lavfi", "-i", "testsrc2=s=96x54:r=24000/1001:d=3", "-an", "-c:v", "libx264", "-threads", "1", source)
	reg, err := media.OpenRegistry(filepath.Join(d, "reg.json"))
	if err != nil {
		t.Fatal(err)
	}
	px := media.NewProxies(filepath.Join(d, "px"), reg, 1)
	id := reg.ID(source)
	rate := tl.R(24000, 1001)
	wrap := `#!/bin/sh
set -eu
if [ -f "$LIMITFILE" ]; then
 n=$#; while [ "$n" -gt 1 ]; do a=$1; shift; set -- "$@" "$a"; n=$((n-1)); done
 out=$1; shift
 exec "$FF" "$@" -frames:v "$(cat "$LIMITFILE")" "$out"
fi
exec "$FF" "$@"
`
	if err := os.WriteFile(filepath.Join(d, "ffmpeg"), []byte(wrap), 0755); err != nil {
		t.Fatal(err)
	}
	limits := filepath.Join(d, "limit")
	t.Setenv("FF", ffbin)
	t.Setenv("LIMITFILE", limits)
	t.Setenv("PATH", d+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, tc := range []struct {
		name, limit string
		count       int64
	}{{"zero-of-six", "0", 6}, {"five-of-six", "5", 6}, {"one-frame-tail", "", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRenderer(filepath.Join(d, tc.name), reg, px)
			r.Background = false
			dur := tl.I(tc.count).Div(rate)
			start := tl.I(48).Div(rate)
			p := &Piece{Rate: rate, Start: start, Dur: dur, Layers: []Layer{{Media: id, Video: true, Src: start, Dur: dur}}}
			key := r.Path(p, "mp4")
			if tc.limit != "" {
				if err := os.WriteFile(limits, []byte(tc.limit), 0600); err != nil {
					t.Fatal(err)
				}
				path, err := r.Render(ctx, p, "mp4")
				if err == nil {
					count, _ := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-select_streams", "v:0", "-count_packets", "-show_entries", "stream=nb_read_packets", "-of", "csv=p=0", path).Output()
					t.Fatalf("cached early-stopped preview: muxed packets=%q, want %d", strings.TrimSpace(string(count)), tc.count)
				}
				if !strings.Contains(err.Error(), "preview picture") {
					t.Fatalf("wrong refusal: %v", err)
				}
				if _, err := os.Stat(key); !os.IsNotExist(err) {
					t.Fatalf("short artifact published: %v", err)
				}
				if leftovers, _ := filepath.Glob(filepath.Join(r.Dir, "*.part")); len(leftovers) > 0 {
					t.Fatalf("partial artifacts: %v", leftovers)
				}
				if err := os.Remove(limits); err != nil {
					t.Fatal(err)
				}
			} else {
				_ = os.Remove(limits)
			}
			path, err := r.Render(ctx, p, "mp4")
			if err != nil {
				t.Fatal(err)
			}
			fast, known, err := fragmentPictures(path)
			if err != nil || !known || fast != tc.count {
				t.Fatalf("fast count=%d known=%v err=%v", fast, known, err)
			}
			if err := probePictureCount(ctx, path, tc.count); err != nil {
				t.Fatalf("independent ffprobe disagrees: %v", err)
			}
			data, err := exec.CommandContext(ctx, ffbin, "-v", "error", "-i", path, "-map", "0:v:0", "-fps_mode", "passthrough", "-f", "framehash", "-").CombinedOutput()
			if err != nil {
				t.Fatalf("decode: %v: %s", err, data)
			}
			entries := 0
			for _, l := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(l, "0,") {
					entries++
				}
			}
			if int64(entries) != tc.count {
				t.Fatalf("decoded %d frames, want %d", entries, tc.count)
			}
		})
	}
}

func TestPreviewFrameCountDoesNotRoundDurations(t *testing.T) {
	rate := tl.R(30000, 1001)
	for _, c := range []struct {
		name   string
		dur    tl.Rat
		layers []Layer
		want   int64
		exact  bool
	}{
		{"fractional FPS integral count", tl.I(47).Div(rate), []Layer{{Video: true}}, 47, true},
		{"half frame tail", tl.R(1, 2).Div(rate), []Layer{{Video: true}}, 0, false},
		{"mixed audio", tl.I(1).Div(rate), []Layer{{Video: true}, {Audio: true}}, 1, true},
		{"empty", tl.I(1).Div(rate), nil, 0, false},
		{"unrepresentable frame count", tl.I(math.MaxInt64), []Layer{{Video: true}}, 0, false},
	} {
		n, ok := exactPictureFrames(&Piece{Dur: c.dur, Rate: rate, Layers: c.layers})
		if ok != c.exact || ok && n != c.want {
			t.Errorf("%s: %d,%t", c.name, n, ok)
		}
	}
}

// Time a cold-write verification on an existing half-second browser fragment,
// not a decode or a timing claim about rendering the entire cutting session.
func BenchmarkPicturePreviewPacketCheck(b *testing.B) {
	d := b.TempDir()
	piece := filepath.Join(d, "12-frame.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=96x54:r=24:d=0.5", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo:d=0.5", "-c:v", "libx264", "-threads", "1", "-c:a", "aac", "-movflags", "frag_keyframe+empty_moov+default_base_moof", piece)
	if out, err := cmd.CombinedOutput(); err != nil {
		b.Fatalf("%v: %s", err, out)
	}
	b.ResetTimer()
	for b.Loop() {
		if err := checkPreviewPictureCount(context.Background(), piece, 12); err != nil {
			b.Fatal(err)
		}
	}
}

func TestFullExportCountSkipsUnprovenTimelines(t *testing.T) {
	r := tl.R(24000, 1001)
	p := func(d, rate tl.Rat, layer Layer) *Piece { return &Piece{Dur: d, Rate: rate, Layers: []Layer{layer}} }
	picture := Layer{Video: true, Audio: true}
	for _, pieces := range [][]*Piece{nil, {p(tl.R(3, 2).Div(r), r, picture)}, {p(tl.I(1).Div(r), r, picture), p(tl.R(1, 25), tl.I(25), picture)}, {p(tl.I(1), r, Layer{Audio: true})}} {
		if err := CheckFullExportPictureCount(context.Background(), filepath.Join(t.TempDir(), "does-not-exist.mp4"), pieces); err != nil {
			t.Fatalf("unproven time grid should not trigger a probed count: %v", err)
		}
	}
}
