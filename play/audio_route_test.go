package play

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestSplitAudioRenderRequiresTheRequestedSource(t *testing.T) {
	need(t)
	dir := t.TempDir()
	mono, stereo, dual, silent := filepath.Join(dir, "mono.wav"), filepath.Join(dir, "stereo.wav"), filepath.Join(dir, "dual.mka"), filepath.Join(dir, "no-audio.mp4")
	const left = "aevalsrc=0.10*sin(2*PI*440*t):s=48000:d=0.5"
	const right = "aevalsrc=0.25*sin(2*PI*880*t):s=48000:d=0.5"
	ff(t, "-f", "lavfi", "-i", left, mono)
	ff(t, "-f", "lavfi", "-i", "aevalsrc=0.10*sin(2*PI*440*t)|0.25*sin(2*PI*880*t):s=48000:d=0.5", stereo)
	ff(t, "-f", "lavfi", "-i", left, "-f", "lavfi", "-i", right, "-map", "0:a", "-map", "1:a", "-c:a", "pcm_s16le", dual)
	ff(t, "-f", "lavfi", "-i", "color=red:s=64x36:r=24:d=0.5", "-c:v", "libx264", silent)
	reg, err := media.OpenRegistry(filepath.Join(dir, "media.json"))
	if err != nil {
		t.Fatal(err)
	}
	rd := NewRenderer(filepath.Join(dir, "cache"), reg, media.NewProxies(filepath.Join(dir, "proxy"), reg, 1))
	for _, tc := range []struct {
		name, path string
		in, out    int
		errorText  string
	}{
		{"unavailable source channel", mono, 2, 1, "input 2 is not available"},
		{"no audio stream", silent, 1, 1, "input 1 is not available"},
		{"invalid output", mono, 1, 3, "unsupported split audio route"},
		{"mono to right", mono, 1, 2, ""},
		{"stereo second channel to left", stereo, 2, 1, ""},
		{"second audio stream to left", dual, 2, 1, ""},
		{"ordinary mono", mono, 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Piece{Rate: tl.I(24), Dur: tl.R(1, 2), Layers: []Layer{{Media: reg.ID(tc.path), Lane: 1, Audio: true, Dur: tl.R(1, 2), AudioIn: tc.in, AudioOut: tc.out}}}
			if tc.errorText != "" {
				// Zero-offset, non-frozen pieces used this exact key before the
				// route validation; a previously cached silent render must not win.
				key, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				oldHash := sha256.Sum256(append(key, renderVer...))
				oldPath := filepath.Join(rd.Dir, hex.EncodeToString(oldHash[:16])+".mov")
				if oldPath == rd.Path(p, "mov") {
					t.Fatal("previously cached broken audio can bypass split route validation")
				}
				if err := os.MkdirAll(rd.Dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(oldPath, []byte("previously cached artifact"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			path, err := rd.Render(context.Background(), p, "mov")
			if tc.errorText != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errorText) || path != "" {
					t.Fatalf("render path=%q err=%v, want %q and no output", path, err, tc.errorText)
				}
				if _, statErr := os.Stat(rd.Path(p, "mov")); !os.IsNotExist(statErr) {
					t.Fatalf("invalid route created a cache file: %v", statErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", "0:a:0", "-c:a", "pcm_s16le", "-f", "s16le", "pipe:1").Output()
			if err != nil {
				t.Fatal(err)
			}
			if len(b) != 24000*4 {
				t.Fatalf("unexpected stereo PCM size: %d", len(b))
			}
			var peak [2]int
			for i := 0; i < len(b); i += 2 {
				x := absSample(int(int16(binary.LittleEndian.Uint16(b[i:]))))
				peak[i/2%2] = max(peak[i/2%2], x)
			}
			if tc.out == 0 {
				if peak[0] < 2000 || peak[1] < 2000 {
					t.Fatalf("ordinary mono peak %v", peak)
				}
				return
			}
			want := 3277
			if tc.in == 2 {
				want = 8192
			}
			if absSample(peak[tc.out-1]-want) > 4 || peak[2-tc.out] > 1 {
				t.Fatalf("route peaks %v, want %d on channel %d only", peak, want, tc.out)
			}
		})
	}
}

func absSample(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
