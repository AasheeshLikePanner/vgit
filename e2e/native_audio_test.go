package e2e

import (
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAttachedAudioStaysAlignedAcrossExportPieces(t *testing.T) {
	source, err := filepath.Abs("../demo/media/base.mp4")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	s := sh{t, root}
	cut := timeline(track("V1", "Video", clip("Tears of Steel", source, 0, 100)))
	if err := os.WriteFile(filepath.Join(root, "cut.otio"), cut, 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("save", "-m", "save dialogue cut")
	s.vgit("attach", "HEAD", source, "-app", "reference")
	rendered := filepath.Join(root, "rendered.mp4")
	s.vgit("render", "-o", rendered)

	decode := func(path string) []byte {
		t.Helper()
		cmd := exec.Command("ffmpeg", "-v", "error", "-i", path, "-vn", "-ac", "1", "-af", "aresample=8000,atrim=end_sample=32000", "-f", "s16le", "pipe:1")
		pcm, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if len(pcm) != 2*32000 {
			t.Fatalf("%s decoded to %d samples, want 32000", path, len(pcm)/2)
		}
		return pcm
	}
	expected, actual := decode(source), decode(rendered)
	for _, span := range [][2]int{{400, 15600}, {16400, 31600}} {
		var cross, wantPower, gotPower float64
		for i := span[0]; i < span[1]; i++ {
			want := float64(int16(binary.LittleEndian.Uint16(expected[2*i:])))
			got := float64(int16(binary.LittleEndian.Uint16(actual[2*i:])))
			cross += want * got
			wantPower += want * want
			gotPower += got * got
		}
		if score := cross / math.Sqrt(wantPower*gotPower); !(score > 0.97) {
			t.Fatalf("audio drifted in samples %v (waveform correlation %.4f)", span, score)
		}
	}
}
