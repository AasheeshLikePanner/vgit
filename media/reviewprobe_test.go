package media

import (
	"context"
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
	_, err := reviewFrames(context.Background(), path, p, 0, tl.R(1, 30000), nil, tl.Rat{}, false)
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
