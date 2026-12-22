package media

import (
	"bytes"
	"context"
	"encoding/binary"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// An editor replaces dialogue.wav between dispatch and opening FFmpeg's input.
// A successful decode of the new recording proves nothing about the old ID.
// Use real FFmpeg (or ffprobe), preserving both file length and timestamp.
func TestProxyRejectsReplacementDuringDecode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX launcher for deterministic concurrent replacement")
	}
	for _, mode := range []string{"whole", "window", "probe"} {
		t.Run(mode, func(t *testing.T) {
			d := t.TempDir()
			active := filepath.Join(d, "dialogue.wav")
			alternate := filepath.Join(d, "new.wav")
			wav := func(path, ampl string) {
				ffmpeg(t, "-f", "lavfi", "-i", "aevalsrc="+ampl+"*sin(2*PI*700*t):s=48000:d=0.25", "-c:a", "pcm_s16le", path)
			}
			wav(active, "0.03")
			wav(alternate, "0.8")
			before, err := os.Stat(active)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(alternate, before.ModTime(), before.ModTime()); err != nil {
				t.Fatal(err)
			}
			orig, err := os.ReadFile(active)
			if err != nil {
				t.Fatal(err)
			}
			reg, err := OpenRegistry(filepath.Join(d, "reg.json"))
			if err != nil {
				t.Fatal(err)
			}
			id, err := reg.Add(active)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			px := NewProxies(filepath.Join(d, "px"), reg, 1)
			tool := "ffmpeg"
			if mode == "probe" {
				tool = "ffprobe"
			}
			real, err := exec.LookPath(tool)
			if err != nil {
				t.Skip(err)
			}
			ffbin, err := exec.LookPath("ffmpeg")
			if err != nil {
				t.Skip(err)
			}
			wrapper := `#!/bin/sh
set -eu
if [ -f "$VGIT_NEXT_TAKE" ]; then mv "$VGIT_NEXT_TAKE" "$VGIT_CURRENT_TAKE"; fi
exec "$VGIT_REAL_DECODER" "$@"
`
			if err := os.WriteFile(filepath.Join(d, tool), []byte(wrapper), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("VGIT_NEXT_TAKE", alternate)
			t.Setenv("VGIT_CURRENT_TAKE", active)
			t.Setenv("VGIT_REAL_DECODER", real)
			t.Setenv("PATH", d+string(os.PathListSeparator)+os.Getenv("PATH"))
			path := func(id tl.MediaID) string {
				if mode == "window" {
					return px.WinPath(id, 0, false)
				}
				return px.AudioPath(id)
			}
			run := func(id tl.MediaID) error {
				switch mode {
				case "window":
					return px.EnsureWindow(ctx, id, 0)
				case "probe":
					_, err := px.Probe(ctx, id)
					return err
				default:
					_, _, err := px.Ensure(ctx, id)
					return err
				}
			}
			pcm := func(path string) []byte {
				b, err := exec.Command(ffbin, "-v", "error", "-i", path, "-ac", "1", "-f", "s16le", "-").Output()
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			peak := func(b []byte) int {
				v := 0
				for len(b) >= 2 {
					n := int(int16(binary.LittleEndian.Uint16(b)))
					v = max(v, n, -n)
					b = b[2:]
				}
				return v
			}
			originalPeak := peak(pcm(active))
			err = run(id)
			if err == nil && mode != "probe" {
				t.Fatalf("published the replacement as the old ID: proxy peak=%d original peak=%d", peak(pcm(path(id))), originalPeak)
			}
			if err == nil || !strings.Contains(err.Error(), "source changed") {
				t.Fatalf("expected changed source, got %v", err)
			}
			if _, err := os.Stat(path(id)); !os.IsNotExist(err) {
				t.Fatalf("old proxy exists: %v", err)
			}
			if mode == "probe" && reg.Entry(id).Probe != nil {
				t.Fatal("changed source poisoned old stream metadata")
			}
			if leftovers, _ := filepath.Glob(filepath.Join(px.Dir, "*.part*")); len(leftovers) > 0 {
				t.Fatal("abandoned partials", leftovers)
			}
			// A caller may retry before the editor registers its new recording.
			// The filename, length and mtime still match the old registry entry.
			if err := run(id); err == nil {
				t.Fatal("retry accepted the replacement under the old ID")
			}
			if _, err := os.Stat(path(id)); !os.IsNotExist(err) {
				t.Fatal("retry published the wrong proxy", err)
			}
			// New take and restored old take must both recover, without a manual cache clear.
			newID, err := reg.Add(active)
			if err != nil || newID == id {
				t.Fatal("replacement not identified", err)
			}
			if err := run(newID); err != nil {
				t.Fatal(err)
			}
			var replacement []byte
			if mode != "probe" {
				replacement = pcm(path(newID))
			}
			if err := os.WriteFile(active, orig, 0644); err != nil {
				t.Fatal(err)
			}
			if restored, err := reg.Add(active); err != nil || restored != id {
				t.Fatal("original not identified", err)
			}
			if err := run(id); err != nil {
				t.Fatal(err)
			}
			if mode != "probe" {
				old := pcm(path(id))
				if len(old) != 24000 || len(old) != len(replacement) || bytes.Equal(old, replacement) || peak(old) > 1500 || peak(replacement) < 16000 {
					t.Fatalf("restored and new proxies wrong: %d/%d bytes, %d/%d peak", len(old), len(replacement), peak(old), peak(replacement))
				}
			}
		})
	}
}
