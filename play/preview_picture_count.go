package play

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Each libx264 access unit muxed by our fragmented MP4 renderer is one
// picture. The renderer starts its own constant-rate clock per piece. An
// integral duration*rate therefore gives the exact count, even for the
// last (shorter) piece of the timeline. Do not round off-grid durations or
// use this narrow check to make an assertion about an audio mix.
func exactPictureOnlyFrames(p *Piece) (int64, bool) {
	if p.Rate.N <= 0 || p.Dur.N <= 0 || len(p.Layers) == 0 {
		return 0, false
	}
	for _, l := range p.Layers {
		if !l.Video || l.Audio {
			return 0, false
		}
	}
	var n tl.Rat
	if err := tl.Try(func() { n = p.Dur.Mul(p.Rate) }); err != nil {
		return 0, false // no exact representable count
	}
	if n.D != 1 || n.N <= 0 {
		return 0, false
	}
	return n.N, true
}

// Inspect the file that would be published, not the encoder's progress log.
// Read sample tables for known layouts, or demux compressed packets without
// decoding images. Fragmented MP4 need not store a stream-wide nb_frames.
func checkPreviewPictureCount(ctx context.Context, path string, want int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if got, ok, err := fragmentPictures(path); err != nil {
		return fmt.Errorf("preview picture: %w", err)
	} else if ok {
		if got != want {
			return fmt.Errorf("preview picture: output has %d packets, want %d", got, want)
		}
		return nil
	}
	return probePictureCount(ctx, path, want)
}

func probePictureCount(ctx context.Context, path string, want int64) error {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-nofind_stream_info", "-f", "mov", "-select_streams", "v", "-count_packets", "-show_entries", "stream=codec_name,nb_read_packets", "-of", "json", path)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	b, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("preview picture: cannot read output: %w: %s", err, strings.TrimSpace(diagnostic.String()))
	}
	if diagnostic.Len() != 0 {
		return fmt.Errorf("preview picture: damaged output: %s", strings.TrimSpace(diagnostic.String()))
	}
	var data struct {
		Streams []struct {
			Codec string `json:"codec_name"`
			Count string `json:"nb_read_packets"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return fmt.Errorf("preview picture: %w", err)
	}
	if len(data.Streams) != 1 || data.Streams[0].Codec != "h264" {
		return fmt.Errorf("preview picture: expected exactly one H.264 stream")
	}
	count, err := strconv.ParseInt(data.Streams[0].Count, 10, 64)
	if err != nil || count != want {
		return fmt.Errorf("preview picture: output has %q packets, want %d", data.Streams[0].Count, want)
	}
	return nil
}
