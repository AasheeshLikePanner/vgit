package play

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// Differential check the fast path against FFmpeg's demuxer. Includes reversed
// track ordering, whole valid but unsupported layouts, and physically missing
// sample bytes, not only a forged frame count inside metadata.
func TestPreviewFragmentExtentsAndFallback(t *testing.T) {
	need(t)
	d := t.TempDir()
	ctx := context.Background()
	for _, tc := range []struct {
		name                       string
		videoFirst, fragment, fast bool
	}{{"normal", true, true, true}, {"audio-first", false, true, true}, {"unfragmented", true, false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(d, tc.name+".mp4")
			args := []string{"-f", "lavfi", "-i", "testsrc2=s=96x54:r=25:d=0.48", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo:d=0.48"}
			maps := []string{"-map", "0:v", "-map", "1:a"}
			if !tc.videoFirst {
				maps = []string{"-map", "1:a", "-map", "0:v"}
			}
			args = append(args, maps...)
			args = append(args, "-c:v", "libx264", "-threads", "1", "-c:a", "aac")
			if tc.fragment {
				args = append(args, "-movflags", "frag_keyframe+empty_moov+default_base_moof")
			}
			ff(t, append(args, path)...)
			n, ok, err := fragmentPictures(path)
			if err != nil || ok != tc.fast || ok && n != 12 {
				t.Fatalf("count=%d, fast:%v error:%v", n, ok, err)
			}
			if e := probePictureCount(ctx, path, 12); e != nil {
				t.Fatal("ffprobe control", e)
			}
			if e := checkPreviewPictureCount(ctx, path, 12); e != nil {
				t.Fatal("whole file", e)
			}
			if e := checkPreviewPictureCount(ctx, path, 13); e == nil {
				t.Fatal("accepted one missing picture")
			}
			if !tc.fragment {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			off := 0
			for off+8 <= len(data) && string(data[off+4:off+8]) != "mdat" {
				n := int(binary.BigEndian.Uint32(data[off:]))
				if n < 8 || n > len(data)-off {
					t.Fatal("invalid fixture")
				}
				off += n
			}
			if off+8 > len(data) {
				t.Fatal("missing mdat")
			}
			sz := int(binary.BigEndian.Uint32(data[off:]))
			if sz < 12 || off+sz > len(data) {
				t.Fatal("bad mdat")
			}
			// Truncate the actual media payload, leaving the trun counts intact.
			short := filepath.Join(d, tc.name+"-cut.mp4")
			if err := os.WriteFile(short, data[:off+sz-1], 0600); err != nil {
				t.Fatal(err)
			}
			if e := checkPreviewPictureCount(ctx, short, 12); e == nil {
				t.Fatal("accepted physically truncated mdat")
			}
			// Even when the box length is rewritten to look self-consistent, the
			// samples declared in the two runs no longer fit inside the payload.
			binary.BigEndian.PutUint32(data[off:], uint32(sz-1))
			if err := os.WriteFile(short, data[:off+sz-1], 0600); err != nil {
				t.Fatal(err)
			}
			if e := checkPreviewPictureCount(ctx, short, 12); e == nil {
				t.Fatal("accepted short payload with rewritten box size")
			}
		})
	}
}
