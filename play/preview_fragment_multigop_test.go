package play

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
)

// File produced by an ordinary multi-GOP encoder, including a final shorter
// GOP. The first moof alone is valid but is not the entire video. Never
// shortcut at its sample count; compare the fallback with decoded frames.
func TestPreviewMultiFragmentShortTailUsesWholeFile(t *testing.T) {
	need(t)
	path := filepath.Join(t.TempDir(), "closed-gops.mp4")
	ff(t, "-f", "lavfi", "-i", "testsrc2=s=96x54:r=25:d=0.52", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo:d=0.52",
		"-c:v", "libx264", "-threads", "1", "-g", "6", "-keyint_min", "6", "-sc_threshold", "0", "-c:a", "aac",
		"-movflags", "frag_keyframe+empty_moov+default_base_moof", path)
	b, err := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_frames", "-show_entries", "frame=key_frame", "-of", "json", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Frames []struct {
			Key int `json:"key_frame"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Frames) != 13 {
		t.Fatalf("decoded %d, expected 13", len(decoded.Frames))
	}
	for i, f := range decoded.Frames {
		want := 0
		if i%6 == 0 {
			want = 1
		}
		if f.Key != want {
			t.Fatalf("unexpected keyframe cadence at %d", i)
		}
	}
	if n, fast, err := fragmentPictures(path); err != nil || fast {
		t.Fatalf("multi-fragment file must use demuxer: count=%d fast=%v err=%v", n, fast, err)
	}
	ctx := context.Background()
	if err := checkPreviewPictureCount(ctx, path, 13); err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []int64{1, 6, 12, 14} {
		if err := checkPreviewPictureCount(ctx, path, wrong); err == nil {
			t.Fatalf("accepted %d: must count both full GOPs and last picture", wrong)
		}
	}
}
