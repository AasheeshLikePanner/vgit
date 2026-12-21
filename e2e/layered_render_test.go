package e2e

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// TestLayeredRenderAcceptance exercises VGit's own compositor through the
// public CLI. Its inputs are generated, and this is not an Adobe render or
// evidence of fidelity for a native .prproj or an application-specific grade.
func TestLayeredRenderAcceptance(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	for _, color := range []string{"red", "blue", "lime"} {
		ff(t, "-f", "lavfi", "-i", "color=c="+color+":s=160x90:r=25:d=4",
			"-an", "-c:v", "libx264", "-preset", "ultrafast", filepath.Join(dir, color+".mov"))
	}
	// Tones have disjoint frequencies so the render must preserve both
	// contributors even when their timing overlaps.
	writeTone := func(name string, hz int, expression string) {
		t.Helper()
		ff(t, "-f", "lavfi", "-i", fmt.Sprintf("aevalsrc=0.22*sin(2*PI*%d*t)*(%s):s=48000:d=4", hz, expression),
			"-c:a", "pcm_s16le", filepath.Join(dir, name))
	}
	writeTone("a.wav", 1000, `between(t\,0.32\,0.55)+between(t\,1.72\,2.23)+between(t\,3.00\,3.30)`)
	writeTone("b.wav", 1700, `between(t\,0.56\,0.80)+between(t\,1.45\,1.81)+between(t\,2.94\,3.18)`)

	// These are the Resolve-flavored OTIO properties understood by the
	// VGit renderer. They're intentionally not labeled as Premiere effects.
	effect := func(name string, value float64, ids ...string) map[string]any {
		p := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			p = append(p, map[string]any{"Parameter ID": id, "Parameter Value": value})
		}
		return map[string]any{"OTIO_SCHEMA": "Effect.1", "effect_name": "Resolve Effect",
			"metadata": map[string]any{"Resolve_OTIO": map[string]any{
				"Effect Name": name, "Enabled": true, "Parameters": p,
			}},
		}
	}
	blue := clip("half-opacity blue", "blue.mov", 0, 50)
	blue["effects"] = []map[string]any{effect("Composite", 50, "opacity")}
	lime := clip("half-size lime", "lime.mov", 0, 20)
	lime["effects"] = []map[string]any{effect("Transform", 0.5, "transformationZoomX", "transformationZoomY")}
	audioB := clip("delayed 1700 Hz", "b.wav", 0, 90)
	content := timeline(
		track("V1", "Video", clip("red base", "red.mov", 0, 100)),
		track("V2", "Video", gap(20), blue),
		track("V3", "Video", gap(40), lime),
		track("A1", "Audio", clip("1000 Hz", "a.wav", 0, 100)),
		track("A2", "Audio", gap(10), audioB),
	)
	if err := os.WriteFile(filepath.Join(dir, "layered.otio"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "layered.otio")
	s.vgit("commit", "-m", "generated layered fixture")
	s.vgit("verify")
	s.vgit("render", "-o", "layered.mp4")
	decode := func(t *testing.T, path string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-i", path}, args...)...)
		data, err := cmd.Output()
		if err != nil {
			if err, ok := err.(*exec.ExitError); ok {
				t.Fatalf("decoding %v: %v: %s", args, err, err.Stderr)
			}
			t.Fatalf("decoding %v: %v", args, err)
		}
		return data
	}

	check := func(t *testing.T, file string, externalLook bool) {
		t.Helper()
		path := filepath.Join(dir, file)
		probe, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
			"-show_entries", "frame=best_effort_timestamp_time", "-of", "json", path).CombinedOutput()
		if err != nil {
			t.Fatalf("probing video timestamps: %v: %s", err, probe)
		}
		var timing struct {
			Frames []struct {
				PTS string `json:"best_effort_timestamp_time"`
			}
		}
		if err := json.Unmarshal(probe, &timing); err != nil || len(timing.Frames) != 100 {
			t.Fatalf("FFprobe reported %d frames, want 100: %v", len(timing.Frames), err)
		}
		for i, frame := range timing.Frames {
			want := float64(i) / 25
			if pts, err := strconv.ParseFloat(frame.PTS, 64); err != nil || math.Abs(pts-want) > 0.0001 {
				t.Fatalf("frame %d presentation time %q, want %.3fs: %v", i, frame.PTS, want, err)
			}
		}
		pixels := decode(t, path, "-map", "0:v:0", "-an", "-vf", "scale=16:9:flags=area", "-pix_fmt", "rgb24", "-fps_mode", "passthrough", "-f", "rawvideo", "-")
		const stride = 16 * 9 * 3
		if len(pixels) != 100*stride {
			t.Fatalf("decoded %d frame bytes, want %d (100 frames at 25 fps)", len(pixels), 100*stride)
		}
		red, purple, green := [3]int{255, 0, 0}, [3]int{128, 0, 128}, [3]int{0, 255, 0}
		for i := 0; i < 100; i++ {
			back := red
			if i >= 20 && i < 70 {
				back = purple
			}
			front := back
			if i >= 40 && i < 60 {
				front = green
			}
			for _, sample := range []struct {
				x, y int
				want [3]int
			}{{1, 1, back}, {8, 4, front}} {
				k := i*stride + 3*(sample.y*16+sample.x)
				got := pixels[k : k+3]
				want := sample.want
				if externalLook {
					want = [3]int{want[2], want[0], want[1]}
				}
				for c, expected := range want {
					// Color conversions and encoders can round differently.
					if math.Abs(float64(int(got[c])-expected)) > 30 {
						t.Fatalf("frame %d, pixel (%d,%d): got RGB %v, want near %v", i, sample.x, sample.y, got, want)
					}
				}
			}
		}

		pcm := decode(t, path, "-map", "0:a:0", "-vn", "-ac", "1", "-ar", "48000", "-c:a", "pcm_f32le", "-f", "f32le", "-")
		const samples = 48000
		// AAC may pad by up to a block; do not measure transition boundaries
		// by sample identity across codecs.
		if n := len(pcm) / 4; n < 4*samples || n > 4*samples+1024 {
			t.Fatalf("decoded %d audio samples, want 4s within one AAC block", n)
		}
		const window = samples / 50
		checkPulses := func(hz int, want [][2]float64) {
			t.Helper()
			var got [][2]float64
			on := false
			var start float64
			for i := 0; i < 4*samples; i += window {
				var sin, cos float64
				for j := 0; j < window; j++ {
					x := float64(math.Float32frombits(binary.LittleEndian.Uint32(pcm[4*(i+j):])))
					a := 2 * math.Pi * float64(hz*j) / samples
					sin += x * math.Sin(a)
					cos += x * math.Cos(a)
				}
				active := 2*math.Hypot(sin, cos)/window > 0.025
				at := float64(i) / samples
				if active && !on {
					start = at
				} else if on && !active {
					got = append(got, [2]float64{start, at})
				}
				on = active
			}
			if on {
				got = append(got, [2]float64{start, 4})
			}
			if len(got) != len(want) {
				t.Fatalf("%d Hz: got pulse windows %v, want %v", hz, got, want)
			}
			for i := range want {
				for j := 0; j < 2; j++ {
					if math.Abs(got[i][j]-want[i][j]) > 0.04 {
						t.Fatalf("%d Hz: got pulse windows %v, want %v (within 40ms)", hz, got, want)
					}
				}
			}
			t.Logf("%d Hz decoded pulse windows: %v", hz, got)
		}
		checkPulses(1000, [][2]float64{{0.32, 0.55}, {1.72, 2.23}, {3, 3.30}})
		checkPulses(1700, [][2]float64{{0.96, 1.20}, {1.85, 2.21}, {3.34, 3.58}})
		t.Log("100 decoded frames at 25 fps; center and corner match three-layer timing and color")
	}
	t.Run("VGitComposite", func(t *testing.T) { check(t, "layered.mp4", false) })
	t.Run("FFmpegReferenceAttachment", func(t *testing.T) {
		s := sh{t, dir}
		// Apply a deliberately visible channel rotation outside VGit. Only
		// picture is attached, so the two original audio layers must still
		// be mixed on the VGit timeline.
		ref := filepath.Join(dir, "ffmpeg-color-reference.mov")
		ff(t, "-i", filepath.Join(dir, "layered.mp4"), "-an", "-vf",
			"format=rgb24,colorchannelmixer=rr=0:rb=1:gg=0:gr=1:bb=0:bg=1",
			"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", ref)
		s.vgit("attach", ref, "-app", "ffmpeg-reference")
		s.vgit("render", "-o", "attached-color-reference.mp4")
		check(t, "attached-color-reference.mp4", true)
	})
}
