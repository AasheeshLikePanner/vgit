package play

import (
	"context"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOverlayPreviewKeepsExactFrameBoundaryAndExposedBase(t *testing.T) {
	need(t)
	d := t.TempDir()
	makeVideo := func(name, color string, colorTag bool) string {
		t.Helper()
		p := filepath.Join(d, name+".mp4")
		args := []string{"-f", "lavfi", "-i", "color=" + color + ":s=1280x720:r=24:d=1", "-c:v", "libx264", "-threads", "2", "-pix_fmt", "yuv420p"}
		if colorTag {
			args = append(args, "-colorspace", "bt709")
		}
		ff(t, append(args, p)...)
		return p
	}
	// Limit inputs via a one-second filter source duration; only the narrow
	// planned spans enter the result.
	red := makeVideo("red", "red", false)
	blue := makeVideo("blue", "blue", false)
	white := makeVideo("white", "white", false)
	const dy = -76
	output := filepath.Join(d, "preview.mp4")
	base := []OverlayPreviewInput{{File: red, In: 2, Out: 8, FileFrames: 24}, {File: blue, In: 3, Out: 9, FileFrames: 24}}
	top := OverlayPreviewInput{File: white, In: 0, Out: 12, FileFrames: 24}
	if err := RenderPremiereOverlayPreview(context.Background(), output, base, top, 0, dy); err != nil {
		t.Fatal(err)
	}
	b, err := exec.Command("ffmpeg", "-v", "error", "-i", output, "-vf", "crop=2:2:10:690,scale=1:1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
	if err != nil || len(b) != 36 {
		t.Fatalf("expected 12 decoded frames, got %d (%v)", len(b)/3, err)
	}
	for n := 0; n < len(b)/3; n++ {
		r, g, blue := b[3*n], b[3*n+1], b[3*n+2]
		if n < 6 && (r < 220 || g > 20 || blue > 20) || n >= 6 && (blue < 220 || r > 20 || g > 20) {
			t.Fatalf("wrong exposed base color on frame %d: %d,%d,%d", n, r, g, blue)
		}
	}
	// A source may cover the requested trim yet contradict the XML file duration.
	// Use the same already-probed file on the top track to exercise the cache path.
	mismatched := OverlayPreviewInput{File: red, Out: 12, FileFrames: 25}
	if err := RenderPremiereOverlayPreview(context.Background(), filepath.Join(d, "mismatch.mp4"), base, mismatched, 0, dy); err == nil || !strings.Contains(err.Error(), "source has 24 frames; declared duration is 25") {
		t.Fatalf("conflicting duration accepted for reused source: %v", err)
	}
	tagged := makeVideo("tagged", "white", true)
	top.File = tagged
	if err := RenderPremiereOverlayPreview(context.Background(), output, base, top, 0, dy); err == nil || !strings.Contains(err.Error(), "untagged") {
		t.Fatalf("tagged input accepted: %v", err)
	}
}

// A correct duration is not enough: both sources must advance on every frame,
// even when a lower edit contributes only one frame to the requested window.
func TestOverlayOneFrameLowerCutDoesNotHoldMovingUpper(t *testing.T) {
	need(t)
	d := t.TempDir()
	lower, upper := filepath.Join(d, "gray.mp4"), filepath.Join(d, "blinks.mp4")
	makeInput := func(path, filter string) {
		t.Helper()
		ff(t, "-f", "lavfi", "-i", filter, "-frames:v", "3", "-c:v", "libx264", "-threads", "1", "-pix_fmt", "yuv420p", path)
	}
	makeInput(lower, "color=c=gray:s=1280x720:r=24")
	makeInput(upper, "color=c=black:s=1280x720:r=24,drawbox=c=white:t=fill:enable='eq(n,1)'")
	path := filepath.Join(d, "out.mp4")
	err := RenderPremiereOverlayPreview(context.Background(), path,
		[]OverlayPreviewInput{{File: lower, In: 0, Out: 1, FileFrames: 3}, {File: lower, In: 1, Out: 3, FileFrames: 3}},
		OverlayPreviewInput{File: upper, In: 0, Out: 3, FileFrames: 3}, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := exec.Command("ffmpeg", "-v", "error", "-threads", "1", "-i", path, "-vf", "crop=2:2:100:100,scale=1:1", "-pix_fmt", "gray", "-threads", "1", "-f", "rawvideo", "-").Output()
	if err != nil || len(data) != 3 || data[0] > 20 || data[1] < 230 || data[2] > 20 {
		t.Fatalf("upper blink should be black/white/black across lower cut, got %v (%v)", data, err)
	}
}

func TestHighRateReviewDoesNotMultiplyPictureBudget(t *testing.T) {
	r := PreviewRaster{1920, 1080}
	ctx := context.Background()
	base := []OverlayPreviewInput{{File: "not-read", Out: 301, FileFrames: 301}}
	if e := RenderPremiereOverlayAtRate(ctx, "not-written", base, base[0], 0, 0, r, tl.I(60)); e == nil || !strings.Contains(e.Error(), "geometry or range") {
		t.Fatalf("HFR raised the 300-picture limit: %v", e)
	}
	steps := []SequenceReviewInput{{Kind: "source", Frames: 1800}, {Kind: "black", Frames: 1}}
	if e := RenderPremiereSequenceAtRate(ctx, "not-written", steps, 1801, r, tl.I(60)); e == nil || !strings.Contains(e.Error(), "invalid sequence review recipe") {
		t.Fatalf("HFR raised the 1800-picture limit: %v", e)
	}
}
