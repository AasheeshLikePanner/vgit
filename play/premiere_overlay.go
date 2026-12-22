package play

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/AasheeshLikePanner/vgit/internal/premiereclock"
	"os/exec"
	"strconv"
	"strings"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// OverlayPreviewInput describes a half-open frame range of a private local source snapshot.
type OverlayPreviewInput struct {
	File       string
	In, Out    int64
	FileFrames int64
}

// XML-backed preview sources use the source clock, not the edit's trimmed span.
// A short substitute can cover the whole edit but still contradict the source declaration.
func (s OverlayPreviewInput) checkFrameCount(actual int64) error {
	if s.FileFrames != actual {
		return fmt.Errorf("source has %d frames; declared duration is %d", actual, s.FileFrames)
	}
	return nil
}

// PreviewRaster is always a matched square-pixel progressive input/output raster.
type PreviewRaster struct{ Width, Height int }

func (r PreviewRaster) valid() bool {
	return r == (PreviewRaster{1280, 720}) || r == (PreviewRaster{1920, 1080})
}

// RenderPremiereOverlayPreview is a narrow picture-only renderer, not Premiere.
// This compatibility entry point keeps the original 720p/24 profile.
func RenderPremiereOverlayPreview(ctx context.Context, output string, base []OverlayPreviewInput, upper OverlayPreviewInput, dx, dy int) error {
	return RenderPremiereOverlayAtRaster(ctx, output, base, upper, dx, dy, PreviewRaster{1280, 720})
}

// RenderPremiereOverlayAtRaster accepts only the two fixed-size SDR rasters at 24 fps.
func RenderPremiereOverlayAtRaster(ctx context.Context, output string, base []OverlayPreviewInput, upper OverlayPreviewInput, dx, dy int, raster PreviewRaster) error {
	return RenderPremiereOverlayAtRate(ctx, output, base, upper, dx, dy, raster, tl.I(24))
}
func validPreviewRate(rate tl.Rat) bool {
	return premiereclock.Supported(rate)
}

// RenderPremiereOverlayAtRate composes only source frames on the same exact clock.
func RenderPremiereOverlayAtRate(ctx context.Context, output string, base []OverlayPreviewInput, upper OverlayPreviewInput, dx, dy int, raster PreviewRaster, rate tl.Rat) error {
	if !validPreviewRate(rate) {
		return fmt.Errorf("unsupported review clock")
	}
	tb := fmt.Sprintf("%d/%d", rate.D, rate.N)
	fps := rate.String()
	w, h := raster.Width, raster.Height
	if !raster.valid() || len(base) == 0 || len(base) > 4 || dx != 0 || dy < -h/2 || dy > h/2 || dy%2 != 0 ||
		upper.In < 0 || upper.Out <= upper.In || upper.Out-upper.In > min(int64(300), 10*rate.N/rate.D) {
		return fmt.Errorf("unsupported static overlay preview geometry or range")
	}
	length := int64(0)
	for _, s := range base {
		if s.In < 0 || s.Out <= s.In || s.Out-s.In > 10*rate.N/rate.D {
			return fmt.Errorf("invalid lower source range")
		}
		length += s.Out - s.In
	}
	if length != upper.Out-upper.In {
		return fmt.Errorf("overlay source ranges do not cover the same frames")
	}
	inputs := append(append([]OverlayPreviewInput(nil), base...), upper)
	checked := map[string]int64{}
	args := []string{"-hide_banner", "-v", "error", "-xerror", "-nostdin", "-y", "-filter_complex_threads", "1"}
	var graph []string
	var lower strings.Builder
	for i, s := range inputs {
		n, ok := checked[s.File]
		if !ok {
			var err error
			n, err = overlayInputFrames(ctx, s.File, raster, rate)
			if err != nil {
				return fmt.Errorf("preview source %d: %w", i+1, err)
			}
			checked[s.File] = n
		}
		if err := s.checkFrameCount(n); err != nil {
			return fmt.Errorf("preview source %d: %w", i+1, err)
		}
		if s.Out > n {
			return fmt.Errorf("preview source %d is shorter than frame %d", i+1, s.Out)
		}
		// FFmpeg otherwise sizes each input decoder for the full host.
		args = append(args, "-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0", "-threads", "2", "-noautorotate", "-i", s.File)
		graph = append(graph, fmt.Sprintf("[%d:v:0]trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,format=gbrp[s%d]", i, s.In, s.Out, i))
		if i < len(base) {
			fmt.Fprintf(&lower, "[s%d]", i)
		}
	}
	// A one-picture concat segment has zero inferred duration. Before
	// framesync joins the other source, stamp the cut by validated frame
	// count; otherwise one upper frame is held across the lower edit.
	if len(base) > 1 {
		graph = append(graph, fmt.Sprintf("%sconcat=n=%d:v=1:a=0,settb=%s,setpts=N[lower]", lower.String(), len(base), tb))
	} else {
		graph = append(graph, lower.String()+"null[lower]")
	}
	graph = append(graph,
		"[lower]split=2[ground][back]",
		fmt.Sprintf("[back]crop=%d:%d:0:%d[region]", w, h-absOverlay(dy), max(0, dy)),
		fmt.Sprintf("[s%d]crop=%d:%d:0:%d[top]", len(base), w, h-absOverlay(dy), max(0, -dy)),
		"[region][top]blend=all_mode=overlay:shortest=1[patch]",
		fmt.Sprintf("[ground][patch]overlay=x=0:y=%d:format=gbrp:shortest=1,format=yuv420p,settb=%s,setpts=N,fps=fps=%s:eof_action=pass[out]", max(0, dy), tb, fps),
	)
	args = append(args, "-filter_complex", strings.Join(graph, ";"), "-map", "[out]", "-an",
		"-r", fps, "-fps_mode", "cfr", "-c:v", "libx264", "-threads", "2", "-preset", "fast", "-crf", "12",
		"-movie_timescale", "240000", "-video_track_timescale", "120000", "-movflags", "+faststart", "-f", "mp4", output)
	b, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("render static overlay preview: %w: %s", err, strings.TrimSpace(string(b)))
	}
	_, err = media.ProbeReviewRender(ctx, output, media.ReviewProfile{Width: w, Height: h, Rate: rate, Frames: length})
	if err != nil {
		return fmt.Errorf("verify picture-only preview: %w", err)
	}
	return nil
}

func absOverlay(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func overlayInputFrames(ctx context.Context, name string, raster PreviewRaster, rate tl.Rat) (int64, error) {
	b, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-f", "mov",
		"-enable_drefs", "0", "-use_absolute_path", "0", "-of", "json",
		"-select_streams", "v:0", "-show_entries", "stream=nb_frames,sample_aspect_ratio,pix_fmt,color_range,color_space,color_primaries,color_transfer,field_order:stream_side_data", name).Output()
	if err != nil {
		return 0, fmt.Errorf("read local MP4 source: %w", err)
	}
	var data struct {
		Streams []struct {
			Count   string            `json:"nb_frames"`
			SAR     string            `json:"sample_aspect_ratio"`
			Pixel   string            `json:"pix_fmt"`
			Range   string            `json:"color_range"`
			Matrix  string            `json:"color_space"`
			Primary string            `json:"color_primaries"`
			Gamma   string            `json:"color_transfer"`
			Field   string            `json:"field_order"`
			Side    []json.RawMessage `json:"side_data_list"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(b, &data); err != nil {
		return 0, err
	}
	if len(data.Streams) != 1 {
		return 0, fmt.Errorf("the preview requires one timed video stream")
	}
	s := data.Streams[0]
	n, nerr := strconv.ParseInt(s.Count, 10, 64)
	// This first preview supports the untagged SDR profile of the verified
	// producer samples. Explicit alternate profiles need independent evidence.
	unknown := func(k string) bool { return k == "" || k == "unknown" }
	if nerr != nil || n < 1 || n > premiereclock.MaxSourceFrames(rate) || s.SAR != "1:1" || s.Pixel != "yuv420p" || s.Field != "progressive" ||
		!unknown(s.Range) || !unknown(s.Matrix) || !unknown(s.Primary) || !unknown(s.Gamma) || len(s.Side) != 0 {
		return 0, fmt.Errorf("expected untagged progressive square-pixel SDR video no longer than two minutes or 3600 pictures")
	}
	if _, err := media.ProbeUntaggedPreviewSource(ctx, name, media.ReviewProfile{Width: raster.Width, Height: raster.Height, Rate: rate, Frames: n}); err != nil {
		return 0, err
	}
	return n, nil
}
