package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image/jpeg"
	"io"
	"math"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/server"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Eight actual HTTP calls, four distinct resources: clients scrub two points
// and play two mixed-media segments. Record FFmpeg invocations; wall time is
// diagnostic, not an assertion about host capacity.
func TestConcurrentScrubAndPlay(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX encoder counter")
	}
	d := t.TempDir()
	src, voice := filepath.Join(d, "picture.mov"), filepath.Join(d, "voice.wav")
	ff(t, "-f", "lavfi", "-i", "color=c=red:r=25:s=96x54:d=2.24", "-vf", "drawbox=w=iw:h=ih:color=blue:t=fill:enable='gte(t,2)'", "-an", "-c:v", "libx264", "-threads", "1", src)
	ff(t, "-f", "lavfi", "-i", "aevalsrc=0.20*sin(2*PI*400*t)|0.30*sin(2*PI*1000*t):s=48000:d=2.24", "-c:a", "pcm_s16le", voice)
	s := sh{t, d}
	data := timeline(track("V1", "Video", clip("color", src, 0, 56)), track("A1", "Audio", clip("voice", voice, 0, 56)))
	if err := os.WriteFile(filepath.Join(d, "cut.otio"), data, 0644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("save", "-m", "concurrent preview")
	rr, err := repo.Open(d)
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(rr, 1)
	// Prepare the two input proxies first. The cold cache below is the rendered
	// segment/frame cache, not on-demand background proxy generation.
	for _, path := range []string{src, voice} {
		if _, _, err := srv.Play.Proxies.Ensure(context.Background(), rr.Media.ID(path)); err != nil {
			t.Fatal(err)
		}
	}
	h := httptest.NewServer(srv.Handler())
	defer h.Close()
	client := h.Client()
	client.Timeout = 60 * time.Second
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	// Independent serial renderer in a separate cache. Compare ALL decoded
	// video/PCM blocks and timestamps (including AAC priming/padding) with
	// the parallel output. This is VGit-vs-VGit, not an Adobe reference.
	control := play.NewRenderer(t.TempDir(), rr.Media, srv.Play.Proxies)
	control.Background = false
	timelineRef, rev, e := rr.Load("HEAD")
	if e != nil {
		t.Fatal(e)
	}
	pieces, e := rr.PlayPieces(timelineRef, rev)
	if e != nil || len(pieces) != 2 {
		t.Fatalf("unexpected reference pieces: %v", e)
	}
	fullHash := func(path string) []byte {
		v, e := exec.Command(bin, "-v", "error", "-i", path, "-map", "0:v:0", "-map", "0:a:0", "-fps_mode", "passthrough", "-f", "framehash", "-hash", "sha256", "-").CombinedOutput()
		if e != nil {
			t.Fatalf("serial comparison: %v: %s", e, v)
		}
		return v
	}
	var referenceAV [2][]byte
	referenceJPEG := map[string][32]byte{}
	for i, p := range pieces {
		file, e := control.Render(context.Background(), p, "mp4")
		if e != nil {
			t.Fatal(e)
		}
		referenceAV[i] = fullHash(file)
		frame := []int64{10, 53}[i]
		ep := []string{"/api/frame/HEAD?t=0.40", "/api/frame/HEAD?t=2.12"}[i]
		at := tl.I(frame).Div(timelineRef.Rate)
		img, e := control.FrameIn(context.Background(), pieces, timelineRef.Rate, at)
		if e != nil {
			t.Fatal(e)
		}
		referenceJPEG[ep] = sha256.Sum256(img)
		img = control.PreparedFrame(context.Background(), pieces, at)
		if len(img) == 0 {
			t.Fatal("serial prepared frame missing")
		}
		referenceJPEG[ep+"&review=1"] = sha256.Sum256(img)
	}
	logPath := filepath.Join(d, "encodes.log")
	wrap := `#!/bin/sh
set -eu
for last do :;done
case "$last" in -) type=jpeg;; *.part) type=segment;; *) type=other;;esac
printf '%s\n' "$type" >> "$COUNTER"
exec "$REAL_FF" "$@"
`
	if err := os.WriteFile(filepath.Join(d, "ffmpeg"), []byte(wrap), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COUNTER", logPath)
	t.Setenv("REAL_FF", bin)
	t.Setenv("PATH", d+string(os.PathListSeparator)+os.Getenv("PATH"))
	direct := []string{"/api/frame/HEAD?t=0.40", "/api/frame/HEAD?t=2.12"}
	play := []string{"/api/play/HEAD/0.mp4", "/api/play/HEAD/1.mp4"}
	type result struct {
		endpoint string
		b        []byte
		lat      time.Duration
		err      error
	}
	previous := map[string][32]byte{}
	segments := map[string][]byte{}
	wave := func(label string, frames []string, wantJ, wantS int) {
		t.Helper()
		os.WriteFile(logPath, nil, 0600)
		ids := []string{frames[0], play[0], frames[0], play[0], frames[1], play[1], frames[0], play[0]}
		ready := make(chan struct{}, len(ids))
		goNow := make(chan struct{})
		done := make(chan result, len(ids))
		for _, endpoint := range ids {
			go func() {
				ready <- struct{}{}
				<-goNow
				tick := time.Now()
				var b []byte
				res, e := client.Get(h.URL + endpoint)
				if e == nil {
					b, e = io.ReadAll(res.Body)
					res.Body.Close()
					if e == nil && (res.StatusCode != 200 || res.Header.Get("X-Vgit-Playback-Incomplete") != "") {
						e = fmt.Errorf("HTTP %s, incomplete=%s", res.Status, res.Header.Get("X-Vgit-Playback-Incomplete"))
					}
					if strings.Contains(endpoint, "review=1") && res.Header.Get("X-Vgit-Frame-Source") != "playback" {
						e = fmt.Errorf("prepared frame fallback")
					}
				}
				done <- result{endpoint, b, time.Since(tick), e}
			}()
		}
		for range ids {
			<-ready
		}
		close(goNow)
		var latency []time.Duration
		for range ids {
			v := <-done
			if v.err != nil {
				t.Fatal(v.err)
			}
			latency = append(latency, v.lat)
			sum := sha256.Sum256(v.b)
			if old, ok := previous[v.endpoint]; ok && old != sum {
				t.Fatalf("different bytes for %s", v.endpoint)
			}
			previous[v.endpoint] = sum
			if strings.Contains(v.endpoint, "/frame/") {
				if ref, ok := referenceJPEG[v.endpoint]; !ok || ref != sum {
					t.Fatalf("scrub frame differs from independent serial render: %s", v.endpoint)
				}
				im, e := jpeg.Decode(bytes.NewReader(v.b))
				if e != nil {
					t.Fatal(e)
				}
				x, y := im.Bounds().Dx()/2, im.Bounds().Dy()/2
				r, _, b, _ := im.At(x, y).RGBA()
				red := strings.Contains(v.endpoint, "0.40")
				if red && r <= b+20000 || !red && b <= r+20000 {
					t.Fatalf("wrong scrub frame %s: red=%d blue=%d", v.endpoint, r, b)
				}
			} else {
				segments[v.endpoint] = v.b
			}
		}
		calls, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		j, s := bytes.Count(calls, []byte("jpeg\n")), bytes.Count(calls, []byte("segment\n"))
		slices.Sort(latency)
		t.Logf("%s: clients=8 JPEG=%d segment=%d, p50=%s p95=max=%s", label, j, s, latency[3], latency[7])
		if j != wantJ || s != wantS {
			t.Errorf("%s: started %d JPEG, %d segment encoders; expected %d/%d", label, j, s, wantJ, wantS)
		}
	}
	wave("source cold", direct, 2, 2)
	wave("source warm", direct, 0, 0)
	prepared := []string{direct[0] + "&review=1", direct[1] + "&review=1"}
	wave("prepared cold", prepared, 2, 0)
	wave("prepared warm", prepared, 0, 0)
	for i, url := range play {
		f := filepath.Join(d, fmt.Sprintf("served-%d.mp4", i))
		if err := os.WriteFile(f, segments[url], 0600); err != nil {
			t.Fatal(err)
		}
		if got := fullHash(f); !bytes.Equal(got, referenceAV[i]) {
			t.Fatalf("segment %d differs from serial output in decoded video/audio/timing", i)
		}
		// Every decoded output frame, not only representative thumbnails.
		rgb, err := exec.Command(bin, "-v", "error", "-i", f, "-map", "0:v", "-vf", "scale=1:1", "-pix_fmt", "rgb24", "-fps_mode", "passthrough", "-f", "rawvideo", "-").Output()
		if err != nil {
			t.Fatal(err)
		}
		n := []int{50, 6}[i]
		if len(rgb) != n*3 {
			t.Fatalf("segment %d has %d frames", i, len(rgb)/3)
		}
		for k := 0; k < n; k++ {
			r, b := int(rgb[3*k]), int(rgb[3*k+2])
			if i == 0 && r < b+90 || i == 1 && b < r+90 {
				t.Fatalf("segment %d frame %d: got %v", i, k, rgb[k*3:k*3+3])
			}
		}
		pcm, err := exec.Command(bin, "-v", "error", "-i", f, "-map", "0:a", "-ac", "2", "-ar", "48000", "-f", "s16le", "-").Output()
		if err != nil || len(pcm) < 19200 {
			t.Fatalf("sound segment %d: %v %d bytes", i, err, len(pcm))
		}
		tone := func(ch int, hz float64) float64 {
			var re, im float64
			for j := 0; j < 2400; j++ {
				v := float64(int16(binary.LittleEndian.Uint16(pcm[(j+2400)*4+2*ch:]))) / 32768
				ang := 2 * math.Pi * hz * float64(j) / 48000
				re += v * math.Cos(ang)
				im += v * math.Sin(ang)
			}
			return 2 * math.Hypot(re, im) / 2400
		}
		if tone(0, 400) < 0.13 || tone(1, 1000) < 0.2 || tone(1, 400) > .03 || tone(0, 1000) > .03 {
			t.Fatalf("wrong stereo mix in segment %d", i)
		}
	}
}
