package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestReviewFramesRejectsIrregularGridDespiteExpectedFrameCount(t *testing.T) {
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(name + " is not installed")
		}
	}
	path := filepath.Join(t.TempDir(), "irregular.mp4")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc2=s=64x48:r=30000/1001",
		"-frames:v", "30", "-vf", "settb=expr=1/30000,setpts=N*1001+if(between(N\\,1\\,28)\\,mod(N\\,2)*100\\,0)",
		"-fps_mode", "vfr", "-enc_time_base", "1/30000", "-video_track_timescale", "30000", "-c:v", "libx264", path)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make variable frame spacing: %v\n%s", err, b)
	}
	// The container still has 30 frames, but source time 1101/30000 at the
	// second frame is not 1001/30000. Exercise the actual decode gate directly.
	p := ReviewProfile{Width: 64, Height: 48, Rate: tl.R(30000, 1001), Frames: 30}
	_, err := reviewFrames(context.Background(), path, p, 0, tl.R(1, 30000), nil, tl.Rat{}, reviewArtifact)
	if err == nil || !strings.Contains(err.Error(), "video frame 1 not on") {
		t.Fatalf("irregular frame timestamps passed or failed for another reason: %v", err)
	}
}

func TestReviewVideoSourceIgnoresEmbeddedAudioWithoutWeakeningOutput(t *testing.T) {
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(name + " is not installed")
		}
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.mp4")
	makeMedia := func(args ...string) {
		t.Helper()
		cmd := exec.Command("ffmpeg", append([]string{"-nostdin", "-hide_banner", "-v", "error", "-y"}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
	}
	makeMedia("-f", "lavfi", "-i", "testsrc2=s=64x48:r=24:d=1", "-f", "lavfi", "-i", "sine=f=700:r=48000:d=1", "-c:v", "libx264", "-c:a", "aac", source)
	ctx := context.Background()
	expected := ReviewProfile{Width: 64, Height: 48, Rate: tl.I(24), Frames: 24}
	if p, err := ProbeReviewVideoSource(ctx, source, expected); err != nil || p.DecodedAudioSamples != 0 || p.VideoCodec != "h264" {
		t.Fatalf("picture probe: %+v %v", p, err)
	}
	if _, err := ProbeReviewRender(ctx, source, expected); err == nil || !strings.Contains(err.Error(), "unexpected audio") {
		t.Fatalf("silent receipt accepted unchanged AV source: %v", err)
	}
	output := filepath.Join(dir, "picture.mp4")
	makeMedia("-i", source, "-map", "0:v:0", "-an", "-c:v", "copy", output)
	if _, err := ProbeReviewRender(ctx, output, expected); err != nil {
		t.Fatalf("picture-only output: %v", err)
	}
	duplicate := filepath.Join(dir, "two-videos.mp4")
	makeMedia("-i", source, "-map", "0:v:0", "-map", "0:v:0", "-map", "0:a:0", "-c", "copy", duplicate)
	if _, err := ProbeReviewVideoSource(ctx, duplicate, expected); err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("multiple videos not rejected: %v", err)
	}
	shifted := filepath.Join(dir, "shifted.mp4")
	makeMedia("-i", source, "-map", "0:v:0", "-map", "0:a:0", "-c", "copy", "-output_ts_offset", "0.125", shifted)
	if _, err := ProbeReviewVideoSource(ctx, shifted, expected); err == nil || !strings.Contains(err.Error(), "zero start") {
		t.Fatalf("nonzero video start not rejected: %v", err)
	}
	poster := filepath.Join(dir, "poster.jpg")
	withPoster := filepath.Join(dir, "cover-art.mp4")
	makeMedia("-f", "lavfi", "-i", "color=c=red:s=64x48", "-frames:v", "1", "-c:v", "mjpeg", "-threads:v", "1", poster)
	makeMedia("-i", source, "-i", poster, "-map", "0:v:0", "-map", "0:a:0", "-map", "1:v:0", "-c", "copy", "-disposition:v:1", "attached_pic", withPoster)
	if _, err := ProbeReviewVideoSource(ctx, withPoster, expected); err == nil || !strings.Contains(err.Error(), "cover art") {
		t.Fatalf("attached picture not rejected: %v", err)
	}
}

func TestUntaggedPreviewRejectsColorChangeBehindOrdinaryHeader(t *testing.T) {
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(name + " is not installed")
		}
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("ffmpeg", append([]string{"-nostdin", "-v", "error", "-y"}, args...)...)
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("fixture: %v: %s", err, b)
		}
	}
	segment := func(name string, tags ...string) []byte {
		path := filepath.Join(dir, name+".264")
		a := []string{"-f", "lavfi", "-i", "testsrc2=s=64x48:r=24", "-frames:v", "3", "-threads", "1", "-c:v", "libx264", "-preset", "ultrafast", "-bf", "0"}
		run(append(append(a, tags...), "-f", "h264", path)...)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	plain := segment("plain")
	hdr := segment("hdr", "-colorspace", "bt2020nc", "-color_primaries", "bt2020", "-color_trc", "smpte2084")
	for _, tc := range []struct {
		name   string
		second []byte
		reject bool
	}{{"both-untagged", plain, false}, {"switch-to-pq", hdr, true}} {
		t.Run(tc.name, func(t *testing.T) {
			raw := filepath.Join(dir, tc.name+".264")
			mp4 := filepath.Join(dir, tc.name+".mp4")
			if err := os.WriteFile(raw, append(append([]byte(nil), plain...), tc.second...), 0600); err != nil {
				t.Fatal(err)
			}
			run("-r", "24", "-i", raw, "-c:v", "copy", mp4)
			// The first picture determines ffprobe's stream color attributes for
			// both clips. Their declared frame count, dimensions and clock match.
			b, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=color_space,color_transfer,color_primaries", "-of", "default=nw=1", mp4).Output()
			if err != nil || strings.Contains(string(b), "bt2020") || strings.Contains(string(b), "smpte2084") {
				t.Fatalf("header unexpectedly identifies change: %s %v", b, err)
			}
			p := ReviewProfile{Width: 64, Height: 48, Rate: tl.I(24), Frames: 6}
			ctx := context.Background()
			if _, err := ProbeReviewVideoSource(ctx, mp4, p); err != nil {
				t.Fatalf("ordinary picture clock gate: %v", err)
			}
			_, err = ProbeUntaggedPreviewSource(ctx, mp4, p)
			if tc.reject {
				if err == nil || !strings.Contains(err.Error(), "frame 3 unsupported source profile: color_") {
					t.Fatalf("expected actual profile switch on fourth picture: %v", err)
				}
			} else if err != nil {
				t.Fatalf("unchanged profile: %v", err)
			}
		})
	}
}
