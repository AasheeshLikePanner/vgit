package play

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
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
func exactPictureFrames(p *Piece) (int64, bool) {
	if p.Rate.N <= 0 || p.Dur.N <= 0 || len(p.Layers) == 0 {
		return 0, false
	}
	picture := false
	for _, l := range p.Layers {
		picture = picture || l.Video
	}
	if !picture {
		return 0, false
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
	return probeMP4PictureCount(ctx, path, want, true)
}

// CheckFullExportPictureCount validates a completed, untrimmed export before
// publication. The muxer copies the full piece pictures, so integral counts
// add. A ranged/off-grid cut has different rounding rules, not this contract.
func CheckFullExportPictureCount(ctx context.Context, path string, pieces []*Piece) error {
	if len(pieces) == 0 {
		return nil
	}
	var total int64
	for _, p := range pieces {
		n, ok := exactPictureFrames(p)
		if !ok || !p.Rate.Eq(pieces[0].Rate) || n > math.MaxInt64-total {
			return nil
		}
		total += n
	}
	return probeMP4PictureCount(ctx, path, total, false)
}

func probeMP4PictureCount(ctx context.Context, path string, want int64, packets bool) error {
	label := "final export picture"
	args := []string{"-v", "error", "-protocol_whitelist", "file", "-nofind_stream_info", "-f", "mov"}
	if packets {
		label = "preview picture"
		args = append(args, "-count_packets")
	}
	// Flat MP4 has the muxer's finalized per-stream sample table (nb_frames).
	// Read it once rather than rescanning a feature-length export's payload.
	args = append(args, "-show_entries", "stream=codec_type,codec_name,sample_rate,channels,nb_frames,nb_read_packets", "-of", "json", path)
	cmd := exec.CommandContext(ctx, "ffprobe", args...)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	b, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%s: cannot read output: %w: %s", label, err, strings.TrimSpace(diagnostic.String()))
	}
	if diagnostic.Len() != 0 {
		return fmt.Errorf("%s: damaged output: %s", label, strings.TrimSpace(diagnostic.String()))
	}
	var data struct {
		Streams []struct {
			Type     string `json:"codec_type"`
			Codec    string `json:"codec_name"`
			Packets  string `json:"nb_read_packets"`
			Frames   string `json:"nb_frames"`
			Rate     string `json:"sample_rate"`
			Channels int    `json:"channels"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	var picture, sound bool
	for _, s := range data.Streams {
		raw := s.Frames
		if packets {
			raw = s.Packets
		}
		n, e := strconv.ParseInt(raw, 10, 64)
		switch s.Type {
		case "video":
			if picture || s.Codec != "h264" || e != nil || n != want {
				return fmt.Errorf("%s: %s count %q, want %d H.264 pictures", label, s.Codec, raw, want)
			}
			picture = true
		case "audio":
			// Nonempty AAC plus stereo format is verifiable; AAC access unit
			// count is NOT an exact decoded timeline length (priming/padding).
			if sound || s.Codec != "aac" || s.Rate != "48000" || s.Channels != 2 || e != nil || n <= 0 {
				return fmt.Errorf("%s: missing or unexpected AAC stereo soundtrack", label)
			}
			sound = true
		default:
			return fmt.Errorf("%s: unexpected %s stream", label, s.Type)
		}
	}
	if !picture || !sound {
		return fmt.Errorf("%s: expected H.264 picture and AAC stereo soundtrack", label)
	}
	return nil
}
