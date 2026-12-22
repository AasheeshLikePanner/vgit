package e2e

import (
	"bytes"
	"encoding/binary"

	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Limit only the actual encoder being tested. Let real FFmpeg return success;
// the guard must decide based on the artifact, without clobbering a good export.
func TestMixedPictureLengthAndFinalPublication(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX FFmpeg coordination shim")
	}
	ffbin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	fixtures := t.TempDir()
	cam := filepath.Join(fixtures, "camera.mov")
	voice := filepath.Join(fixtures, "voice.wav")
	ff(t, "-f", "lavfi", "-i", "testsrc2=s=96x54:r=25:d=2.24", "-an", "-c:v", "libx264", "-threads", "1", cam)
	ff(t, "-f", "lavfi", "-i", "aevalsrc=0.20*sin(2*PI*400*t)|0.30*sin(2*PI*1000*t):s=48000:d=2.24", "-c:a", "pcm_s16le", voice)
	wrap := `#!/bin/sh
set -eu
out=""
for x do out=$x;done
case "$MODE:$out" in
 preview:*.mp4.*.part|final:*/.vgit-export-*/render.mp4)
  if [ "$FAULT" = "mute" ];then
   "$FF" "$@"; "$FF" -y -v error -i "$out" -map 0:v -c:v copy -movflags +faststart -f mp4 "$out.repack"; mv "$out.repack" "$out";exit 0
  fi
  n=$#;while [ "$n" -gt 1 ];do a=$1;shift;set -- "$@" "$a";n=$((n-1));done;out=$1;shift
  exec "$FF" "$@" -frames:v "$LIMIT" "$out";;
esac
exec "$FF" "$@"
`
	if err := os.WriteFile(filepath.Join(fixtures, "ffmpeg"), []byte(wrap), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FF", ffbin)
	t.Setenv("PATH", fixtures+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct{ phase, fault string }{{"preview", "short"}, {"final", "short"}, {"preview", "mute"}, {"final", "mute"}} {
		phase := tc.phase
		t.Run(phase+"-"+tc.fault, func(t *testing.T) {
			t.Setenv("FAULT", tc.fault)
			dir := t.TempDir()
			s := sh{t, dir}
			data := timeline(track("V1", "Video", clip("picture", cam, 0, 56)), track("A1", "Audio", clip("dialogue", voice, 0, 56)))
			if err := os.WriteFile(filepath.Join(dir, "cut.otio"), data, 0644); err != nil {
				t.Fatal(err)
			}
			s.vgit("init", "cut.otio")
			s.vgit("save", "-m", "mixed cut")
			t.Setenv("MODE", phase)
			t.Setenv("LIMIT", "5")
			args := []string{"prepare-review"}
			dst := filepath.Join(dir, "deliver.mp4")
			old := []byte("previous deliverable")
			if phase == "final" {
				args = []string{"render", "-o", dst}
				t.Setenv("LIMIT", "55")
				if err := os.WriteFile(dst, old, 0600); err != nil {
					t.Fatal(err)
				}
			}
			msg, err := s.try(args...)
			if err == nil {
				files := []string{dst}
				if phase == "preview" {
					files, _ = filepath.Glob(filepath.Join(dir, ".vgit", "cache", "*.mp4"))
				}
				var observed []string
				for _, f := range files {
					b, _ := exec.Command("ffprobe", "-v", "error", "-count_packets", "-show_entries", "stream=codec_type,nb_read_packets", "-of", "csv=p=0", f).Output()
					observed = append(observed, strings.TrimSpace(string(b)))
				}
				t.Fatalf("invalid %s published: streams/packet counts %q; %s", phase, observed, msg)
			}
			if !strings.Contains(msg, "picture") {
				t.Fatalf("unrelated refusal: %v %s", err, msg)
			}
			if phase == "final" {
				if v, e := os.ReadFile(dst); e != nil || !bytes.Equal(v, old) {
					t.Fatal("failed export overwrote previous file", e)
				}
			} else {
				if files, _ := filepath.Glob(filepath.Join(dir, ".vgit", "cache", "*.mp4")); len(files) != 0 {
					t.Fatal("short segment cached", files)
				}
			}
			t.Setenv("MODE", "normal")
			s.vgit(args...)
			files := []string{dst}
			if phase == "preview" {
				files, _ = filepath.Glob(filepath.Join(dir, ".vgit", "cache", "*.mp4"))
				if len(files) != 2 {
					t.Fatalf("got %d segments, want 2", len(files))
				}
			}
			fc := 0
			for _, file := range files {
				hashes, err := exec.Command(ffbin, "-v", "error", "-i", file, "-map", "0:v:0", "-fps_mode", "passthrough", "-f", "framehash", "-").CombinedOutput()
				if err != nil {
					t.Fatalf("%v: %s", err, hashes)
				}
				fc += bytes.Count(hashes, []byte("\n0,"))
				pcm, err := exec.Command(ffbin, "-v", "error", "-i", file, "-map", "0:a:0", "-ac", "2", "-ar", "48000", "-f", "s16le", "-").Output()
				if err != nil {
					t.Fatal(err)
				}
				// A full interior 50ms is away from AAC encoder delay and final padding.
				const n = 2400
				if len(pcm) < 4*n*2 {
					t.Fatal("no interior stereo content")
				}
				tone := func(ch int, hz float64) float64 {
					var x, y float64
					for i := 0; i < n; i++ {
						v := float64(int16(binary.LittleEndian.Uint16(pcm[(i+n)*4+ch*2:]))) / 32768
						angle := 2 * math.Pi * hz * float64(i) / 48000
						x += v * math.Cos(angle)
						y += v * math.Sin(angle)
					}
					return 2 * math.Hypot(x, y) / n
				}
				if l, r := tone(0, 400), tone(1, 1000); l < 0.13 || r < 0.2 || tone(1, 400) > 0.03 || tone(0, 1000) > 0.03 {
					t.Fatalf("expected isolated stereo tones; got %.4f/%.4f", l, r)
				}
			}
			if fc != 56 {
				t.Fatalf("decoded %d frames, want 56", fc)
			}
		})
	}
}
