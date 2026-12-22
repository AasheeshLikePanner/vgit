package play

import (
	"context"
	"encoding/binary"
	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"github.com/AasheeshLikePanner/vgit/xmeml"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPremiereStaticStereoAudioPCM(t *testing.T) {
	need(t)
	d := t.TempDir()
	file := filepath.Join(d, "music.wav")
	if real := os.Getenv("VGIT_STEREO_LEVEL_SOURCE"); real != "" {
		ff(t, "-ss", "3", "-i", real, "-t", "1", "-map", "0:a:0", "-ar", "48000", "-ac", "2", "-c:a", "pcm_s16le", file)
	} else {
		ff(t, "-f", "lavfi", "-i", "aevalsrc=0.15*sin(2*PI*220*t)|0.12*sin(2*PI*330*t):s=48000:d=1", "-c:a", "pcm_s16le", file)
	}
	pcm := func(path string) []byte {
		b, e := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", "0:a:0", "-f", "s16le", "-c:a", "pcm_s16le", "-").Output()
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	source := pcm(file)
	if len(source) != 192000 {
		t.Fatalf("source bytes %d", len(source))
	}
	template, e := os.ReadFile("../xmeml/testdata/static-stereo-level.xml")
	if e != nil {
		t.Fatal(e)
	}
	reg, e := media.OpenRegistry(filepath.Join(d, "registry.json"))
	if e != nil {
		t.Fatal(e)
	}
	r := NewRenderer(filepath.Join(d, "cache"), reg, media.NewProxies(filepath.Join(d, "proxies"), reg, 1))
	hashes := map[string]bool{}
	for _, z := range []struct {
		literal string
		gain    float64
	}{{"0.5306540", 0.530654}, {"0", 0}, {"1", 1}, {"1.5", 1.5}} {
		t.Run(z.literal, func(t *testing.T) {
			doc := strings.Replace(string(template), "0.5306540", z.literal, 1)
			x, e := xmeml.Import([]byte(doc), nil, func(string) tl.MediaID { return reg.ID(file) })
			if e != nil {
				t.Fatal(e)
			}
			ps := Pieces(x)
			if len(ps) != 1 {
				t.Fatalf("%d pieces", len(ps))
			}
			if hashes[ps[0].Hash()] {
				t.Fatal("changed level shares cache key")
			}
			hashes[ps[0].Hash()] = true
			path, e := r.Render(context.Background(), ps[0], "mov")
			if e != nil {
				t.Fatal(e)
			}
			b := pcm(path)
			if len(b) != len(source) {
				t.Fatalf("PCM bytes %d, want %d", len(b), len(source))
			}
			maxerr, peak := 0, 0
			for i := 0; i < len(b); i += 2 {
				in := int(int16(binary.LittleEndian.Uint16(source[i:])))
				peak = max(peak, int(math.Abs(float64(in))))
				want := max(-32768, min(32767, int(math.Round(float64(in)*z.gain))))
				got := int(int16(binary.LittleEndian.Uint16(b[i:])))
				maxerr = max(maxerr, int(math.Abs(float64(got-want))))
			}
			if peak < 1000 || maxerr > 1 {
				t.Fatalf("PCM peak=%d max error=%d", peak, maxerr)
			}
			t.Logf("%d stereo frames, gain %g, maximum signed-16 error %d", len(b)/4, z.gain, maxerr)
		})
	}
	mono := filepath.Join(d, "mono.wav")
	ff(t, "-i", file, "-ac", "1", mono)
	x, e := xmeml.Import(template, nil, func(string) tl.MediaID { return reg.ID(mono) })
	if e != nil {
		t.Fatal(e)
	}
	if _, e := r.Render(context.Background(), Pieces(x)[0], "mov"); e == nil || !strings.Contains(e.Error(), "one unmapped stereo stream") {
		t.Fatalf("wrong mono result: %v", e)
	}
}
