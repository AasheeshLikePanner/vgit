package play

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"os/exec"
	"strings"
)

type SequenceReviewInput struct {
	Kind   string
	Frames int64
	Input  OverlayPreviewInput
}

type silenceCounter struct {
	size    int64
	nonzero bool
}

func (w *silenceCounter) Write(p []byte) (int, error) {
	w.size += int64(len(p))
	if !w.nonzero {
		for _, b := range p {
			if b != 0 {
				w.nonzero = true
				break
			}
		}
	}
	return len(p), nil
}

// RenderPremiereSequenceReview keeps the original 720p/24 review profile.
func RenderPremiereSequenceReview(ctx context.Context, output string, steps []SequenceReviewInput, total int64) error {
	return RenderPremiereSequenceAtRaster(ctx, output, steps, total, PreviewRaster{1280, 720})
}

// RenderPremiereSequenceAtRaster accepts a bounded plan with private staged inputs.
func RenderPremiereSequenceAtRaster(ctx context.Context, output string, steps []SequenceReviewInput, total int64, raster PreviewRaster) error {
	return RenderPremiereSequenceAtRate(ctx, output, steps, total, raster, tl.I(24))
}

// RenderPremiereSequenceAtRate emits one silent review on the declared source frame grid.
func RenderPremiereSequenceAtRate(ctx context.Context, output string, steps []SequenceReviewInput, total int64, raster PreviewRaster, rate tl.Rat) error {
	if !validPreviewRate(rate) {
		return errors.New("unsupported review clock")
	}
	if !raster.valid() || len(steps) < 2 || len(steps) > 16 || total < 3 || total > min(int64(1800), 60*rate.N/rate.D) {
		return errors.New("invalid sequence review recipe")
	}
	// Compute the complete cut on its exact rational grid, not per-frame samples.
	samples := tl.R(total*48000*rate.D, rate.N)
	if samples.D != 1 {
		return errors.New("sequence end is not an integral 48 kHz sample boundary")
	}
	wantSamples := samples.N
	args := []string{"-hide_banner", "-v", "error", "-xerror", "-nostdin", "-y", "-filter_complex_threads", "1"}
	var graph []string
	var labels strings.Builder
	checked := map[string]int64{}
	inputs, overs, blacks := 0, 0, 0
	var sum int64
	for j, step := range steps {
		n := step.Frames
		s := step.Input
		if n < 1 || n > total {
			return errors.New("invalid step length")
		}
		sum += n
		out := fmt.Sprintf("[s%d]", j)
		labels.WriteString(out)
		switch step.Kind {
		case "black":
			if j != len(steps)-1 || s != (OverlayPreviewInput{}) {
				return errors.New("black generator only supported as final step")
			}
			blacks++
			graph = append(graph, fmt.Sprintf("color=c=black:s=%dx%d:r=%s,trim=end_frame=%d,setpts=PTS-STARTPTS,format=yuv420p%s", raster.Width, raster.Height, rate.String(), n, out))
		case "source", "overlay":
			if s.In < 0 || s.Out <= s.In || s.Out-s.In != n || s.File == "" {
				return errors.New("invalid source step")
			}
			if step.Kind == "overlay" {
				overs++
				if s.In != 0 || s.Out > min(int64(300), 10*rate.N/rate.D) {
					return errors.New("invalid Overlay window")
				}
			}
			bound, ok := checked[s.File]
			if !ok {
				var err error
				bound, err = overlayInputFrames(ctx, s.File, raster, rate)
				if err != nil {
					return err
				}
				checked[s.File] = bound
			}
			if err := s.checkFrameCount(bound); err != nil {
				return err
			}
			if s.Out > bound {
				return errors.New("source does not cover requested frames")
			}
			args = append(args, "-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0", "-threads", "1", "-noautorotate", "-i", s.File)
			graph = append(graph, fmt.Sprintf("[%d:v:0]trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,format=yuv420p%s", inputs, s.In, s.Out, out))
			inputs++
		default:
			return errors.New("unsupported sequence review step")
		}
	}
	if sum != total || overs != 1 || blacks != 1 {
		return errors.New("incomplete sequence review recipe")
	}
	graph = append(graph, fmt.Sprintf("%sconcat=n=%d:v=1:a=0,settb=%d/%d,setpts=N[v]", labels.String(), len(steps), rate.D, rate.N), fmt.Sprintf("anullsrc=r=48000:cl=stereo,atrim=end_sample=%d,asetpts=PTS-STARTPTS[a]", wantSamples))
	// Reset H.264 picture prediction at the exact cut to the generated black
	// matte; otherwise a lossy inter-frame encoder can leave residual color.
	firstBlack := total - steps[len(steps)-1].Frames
	args = append(args, "-filter_complex", strings.Join(graph, ";"), "-map", "[v]", "-map", "[a]", "-r", rate.String(), "-fps_mode", "cfr", "-c:v", "libx264", "-threads:v", "2", "-preset", "fast", "-crf", "12", "-force_key_frames", fmt.Sprintf("expr:eq(n,%d)", firstBlack), "-forced-idr", "1", "-pix_fmt", "yuv420p", "-c:a", "aac", "-threads:a", "1", "-ar", "48000", "-ac", "2", "-movie_timescale", "240000", "-video_track_timescale", "120000", "-movflags", "+faststart", "-f", "mp4", output)
	b, err := exec.CommandContext(ctx, "ffmpeg", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("render sequence review: %w: %s", err, strings.TrimSpace(string(b)))
	}
	probe, err := media.ProbeReviewRender(ctx, output, media.ReviewProfile{Width: raster.Width, Height: raster.Height, Rate: rate, Frames: total, AudioCh: 2, AudioHz: 48000})
	if err != nil {
		return fmt.Errorf("verify sequence timing/coverage: %w", err)
	}
	want := tl.R(total*rate.D, rate.N)
	if !probe.AudioStreamDuration.Eq(want) || probe.DecodedAudioSamples < wantSamples || probe.DecodedAudioSamples-wantSamples >= 1024 {
		return errors.New("silent AAC coverage does not exactly span the sequence")
	}
	if probe.VideoCodec != "h264" || probe.AudioCodec != "aac" {
		return errors.New("incorrect output codecs")
	}
	var counter silenceCounter
	var diagnostic bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-threads", "1", "-i", output, "-map", "0:a:0", "-c:a", "pcm_s16le", "-f", "s16le", "-")
	cmd.Stdout = &counter
	cmd.Stderr = &diagnostic
	if e := cmd.Run(); e != nil {
		return fmt.Errorf("verify silence: %w: %s", e, diagnostic.String())
	}
	if counter.nonzero || counter.size != probe.DecodedAudioSamples*4 {
		return errors.New("output did not decode to verified stereo silence")
	}
	return nil
}
