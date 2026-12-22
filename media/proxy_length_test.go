package media

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Force the encoder to exit successfully after writing zero or too few PCM
// samples. This is controlled early EOF, not a reproduction of an FFmpeg race.
func TestProxyRejectsSuccessfulShortWAV(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX launcher")
	}
	for _, mode := range []string{"empty", "short", "one-sample-short-tail"} {
		t.Run(mode, func(t *testing.T) {
			d := t.TempDir()
			src := filepath.Join(d, "dialogue.wav")
			dur := "0.25"
			if mode == "one-sample-short-tail" {
				dur = "60.25"
			}
			ffmpeg(t, "-f", "lavfi", "-i", "sine=f=700:r=48000:d="+dur, "-c:a", "pcm_s16le", src)
			real, e := exec.LookPath("ffmpeg")
			if e != nil {
				t.Fatal(e)
			}
			realprobe, e := exec.LookPath("ffprobe")
			if e != nil {
				t.Fatal(e)
			}
			ctx := context.Background()
			reg, err := OpenRegistry(filepath.Join(d, "reg.json"))
			if err != nil {
				t.Fatal(err)
			}
			id, err := reg.Add(src)
			if err != nil {
				t.Fatal(err)
			}
			px := NewProxies(filepath.Join(d, "proxies"), reg, 1)
			key := px.AudioPath(id)
			k := int64(1)
			if mode == "one-sample-short-tail" {
				key = px.WinPath(id, k, false)
			}
			run := func() error {
				if mode == "one-sample-short-tail" {
					return px.EnsureWindow(ctx, id, k)
				}
				_, _, err := px.Ensure(ctx, id)
				return err
			}
			wrap := `#!/bin/sh
set -eu
for out in "$@"; do :; done
if [ -f "$MARK" ]; then
  exec "$FF" -nostdin -v error -y -f lavfi -i "anullsrc=r=48000:cl=stereo" -af "atrim=end_sample=$SAMPLES" -c:a pcm_s16le -f wav "$out"
fi
exec "$FF" "$@"
`
			t.Setenv("FF", real)
			t.Setenv("MARK", filepath.Join(d, "short"))
			samples := "0"
			if mode == "short" {
				samples = "6000"
			} else if mode == "one-sample-short-tail" {
				samples = "11999"
			}
			t.Setenv("SAMPLES", samples)
			t.Setenv("PATH", d+string(os.PathListSeparator)+os.Getenv("PATH"))
			if err := os.WriteFile(filepath.Join(d, "ffmpeg"), []byte(wrap), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d, "short"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := run(); err == nil {
				b, _ := exec.Command(realprobe, "-v", "error", "-show_entries", "stream=duration_ts", "-of", "csv=p=0", key).Output()
				t.Fatalf("published successful short PCM: expected 12000 samples, stream duration_ts=%s", b)
			} else if !strings.Contains(err.Error(), "PCM") {
				t.Fatalf("wrong error: %v", err)
			}
			if _, err := os.Stat(key); !os.IsNotExist(err) {
				t.Fatalf("invalid proxy published: %v", err)
			}
			if l, _ := filepath.Glob(filepath.Join(px.Dir, "*.part*")); len(l) != 0 {
				t.Fatal("partial remains", l)
			}
			if err := os.Remove(filepath.Join(d, "short")); err != nil {
				t.Fatal(err)
			}
			if err := run(); err != nil {
				t.Fatalf("valid retry rejected: %v", err)
			}
			b, err := exec.Command(real, "-v", "error", "-i", key, "-map", "0:a", "-ac", "2", "-f", "s16le", "-").Output()
			if err != nil {
				t.Fatal(err)
			}
			if len(b) != 12000*4 {
				t.Fatalf("valid %s has %d bytes, want 48000", mode, len(b))
			}
			maxAmp := 0
			for i := 0; i+2 <= len(b); i += 2 {
				n := int(int16(binary.LittleEndian.Uint16(b[i:])))
				maxAmp = max(maxAmp, n, -n)
			}
			if maxAmp < 1000 {
				t.Fatal("decoded retry is silent")
			}
		})
	}
}

// Header validation overhead on actual FFmpeg-written WAVs with warm file
// metadata. No encoder/decoder startup is included in the measured loop.
func BenchmarkPCMProxyHeaderCheck(b *testing.B) {
	d := b.TempDir()
	src := filepath.Join(d, "mono.wav")
	out := filepath.Join(d, "stereo.wav")
	ff, e := exec.LookPath("ffmpeg")
	if e != nil {
		b.Skip(e)
	}
	for i, path := range []string{src, out} {
		ch := []string{"1", "2"}[i]
		args := []string{"-v", "error", "-f", "lavfi", "-i", "sine=f=440:r=48000:d=0.25", "-ac", ch, "-c:a", "pcm_s16le", path}
		if v, err := exec.Command(ff, args...).CombinedOutput(); err != nil {
			b.Fatalf("%v: %s", err, v)
		}
	}
	st, e := os.Stat(src)
	if e != nil {
		b.Fatal(e)
	}
	check := checkPCMProxy(proxyInput{path: src, info: st}, 0, 0)
	if e := check(out); e != nil {
		b.Fatal(e)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := check(out); err != nil {
			b.Fatal(err)
		}
	}
}
