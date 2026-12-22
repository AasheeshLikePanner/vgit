package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// ReviewProfile is the narrow, single-file MP4/MOV review export contract.
// Native-project and preset identity are not things a media probe can establish.
type ReviewProfile struct {
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Rate    tl.Rat `json:"frame_rate"`
	Frames  int64  `json:"frames"`
	AudioCh int    `json:"audio_channels"`
	AudioHz int    `json:"audio_sample_rate"`
}

type ReviewProbe struct {
	ReviewProfile
	VideoCodec          string `json:"video_codec"`
	AudioCodec          string `json:"audio_codec,omitempty"`
	DecodedAudioSamples int64  `json:"decoded_audio_samples,omitempty"`
	AudioStreamDuration tl.Rat `json:"audio_stream_duration"`
	VideoStreamDuration tl.Rat `json:"video_stream_duration"`
}

type reviewStream struct {
	Index       int    `json:"index"`
	Type        string `json:"codec_type"`
	Codec       string `json:"codec_name"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	AvgRate     string `json:"avg_frame_rate"`
	TimeBase    string `json:"time_base"`
	StartPTS    *int64 `json:"start_pts"`
	Duration    *int64 `json:"duration_ts"`
	Channels    int    `json:"channels"`
	SampleRate  string `json:"sample_rate"`
	Disposition struct {
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
}

// ProbeReviewRender checks actual decoded frame timestamps, not just nb_frames
// or a rounded nominal frame rate. The supplied path should be a private, local
// snapshot. Restrict the demuxer to MP4/MOV with no external media references.
func ProbeReviewRender(ctx context.Context, path string, expected ReviewProfile) (*ReviewProbe, error) {
	return probeReview(ctx, path, expected, reviewArtifact)
}

// ProbeReviewVideoSource validates only the picture of a local MP4/MOV
// source. Embedded audio is not decoded or admitted to the review output.
// Use ProbeReviewRender, not this helper, to verify final artifacts.
func ProbeReviewVideoSource(ctx context.Context, path string, expected ReviewProfile) (*ReviewProbe, error) {
	if expected.AudioCh != 0 || expected.AudioHz != 0 {
		return nil, errors.New("picture source verification cannot request audio")
	}
	return probeReview(ctx, path, expected, reviewPicture)
}

// ProbeUntaggedPreviewSource checks the Premiere preview's narrowly supported
// pixel/color profile on every decoded picture, including midstream changes.
func ProbeUntaggedPreviewSource(ctx context.Context, path string, expected ReviewProfile) (*ReviewProbe, error) {
	if expected.AudioCh != 0 || expected.AudioHz != 0 {
		return nil, errors.New("picture source verification cannot request audio")
	}
	return probeReview(ctx, path, expected, reviewUntaggedPicture)
}

type reviewMode int

const (
	reviewArtifact reviewMode = iota
	reviewPicture
	reviewUntaggedPicture
)

func probeReview(ctx context.Context, path string, expected ReviewProfile, mode reviewMode) (*ReviewProbe, error) {
	if expected.Frames < 1 || expected.Rate.N <= 0 || expected.Rate.D <= 0 || expected.Width < 1 || expected.Height < 1 {
		return nil, errors.New("invalid expected video profile")
	}
	if expected.AudioCh < 0 || expected.AudioCh > 2 || expected.AudioCh > 0 && expected.AudioHz <= 0 ||
		expected.AudioCh == 0 && expected.AudioHz != 0 {
		return nil, errors.New("expected audio profile must be silent, mono, or stereo")
	}
	expectedDuration := tl.I(expected.Frames).Div(expected.Rate)
	header := reviewFFProbe(ctx, path, "-of", "json", "-show_entries",
		"stream=index,codec_type,codec_name,width,height,avg_frame_rate,time_base,start_pts,duration_ts,sample_rate,channels:stream_disposition=attached_pic")
	diagnostics := &probeDiagnostics{}
	header.Stderr = diagnostics
	b, err := header.Output()
	if err != nil || diagnostics.Len() > 0 {
		return nil, probeFailure("read stream headers", err, diagnostics.String())
	}
	var streams struct {
		Streams []reviewStream `json:"streams"`
	}
	if err := json.Unmarshal(b, &streams); err != nil {
		return nil, fmt.Errorf("read stream headers: %w", err)
	}
	var video, audio *reviewStream
	for i := range streams.Streams {
		s := &streams.Streams[i]
		switch s.Type {
		case "video":
			if video != nil || s.Disposition.AttachedPic != 0 {
				return nil, errors.New("the review render must contain exactly one timed video stream and no cover art")
			}
			video = s
		case "audio":
			if mode != reviewArtifact {
				continue
			}
			if audio != nil || expected.AudioCh == 0 {
				return nil, errors.New("unexpected audio stream; review render must match the selected audio mix")
			}
			audio = s
		default:
			if mode != reviewArtifact {
				return nil, fmt.Errorf("unsupported picture source stream type %q", s.Type)
			}
		}
	}
	if video == nil {
		return nil, errors.New("the review render has no timed video")
	}
	if video.Width != expected.Width || video.Height != expected.Height {
		return nil, fmt.Errorf("video dimensions %dx%d, expected %dx%d", video.Width, video.Height, expected.Width, expected.Height)
	}
	if rate, err := tl.ParseRat(video.AvgRate); err != nil || !rate.Eq(expected.Rate) {
		return nil, fmt.Errorf("video average frame rate %s, expected %s", video.AvgRate, expected.Rate)
	}
	videoTB, videoDur, err := reviewTiming(video)
	if err != nil {
		return nil, err
	}
	if !videoDur.Eq(expectedDuration) {
		return nil, fmt.Errorf("video duration %s seconds, expected %s; wrong frame count or incomplete render", videoDur, expectedDuration)
	}
	out := &ReviewProbe{ReviewProfile: expected, VideoCodec: video.Codec, VideoStreamDuration: videoDur}
	var audioTB tl.Rat
	if expected.AudioCh > 0 {
		if audio == nil {
			return nil, errors.New("the expected audio mix is missing")
		}
		if hz, err := strconv.Atoi(audio.SampleRate); err != nil || hz != expected.AudioHz || audio.Channels != expected.AudioCh {
			return nil, fmt.Errorf("audio has %d channels at %s Hz, expected %d at %d Hz", audio.Channels, audio.SampleRate, expected.AudioCh, expected.AudioHz)
		}
		audioTB, out.AudioStreamDuration, err = reviewTiming(audio)
		if err != nil {
			return nil, err
		}
		out.AudioCodec = audio.Codec
	}
	counts, err := reviewFrames(ctx, path, expected, video.Index, videoTB, audio, audioTB, mode)
	if err != nil {
		return nil, err
	}
	if counts.video != expected.Frames {
		return nil, fmt.Errorf("decoded %d video frames, expected %d", counts.video, expected.Frames)
	}
	out.Frames = counts.video
	out.DecodedAudioSamples = counts.audio
	if audio != nil {
		if counts.audio == 0 {
			return nil, errors.New("the expected audio stream decoded no samples")
		}
		// AAC and similar codecs pad the last coded block, while a MOV/MP4
		// edit list may trim that block. Require the declared range to match
		// within 1ms, and allow at most one observed block of decoded padding.
		decodedDuration := tl.R(counts.audio, int64(expected.AudioHz))
		if !closeReviewTime(out.AudioStreamDuration, expectedDuration, tl.R(1, 1000)) ||
			decodedDuration.Add(tl.R(1, 1000)).Less(expectedDuration) ||
			expectedDuration.Add(tl.R(counts.audioBlock, int64(expected.AudioHz))).Add(tl.R(1, 1000)).Less(decodedDuration) {
			return nil, fmt.Errorf("audio coverage is wrong: %s seconds declared, %s decoded, expected %s", out.AudioStreamDuration, decodedDuration, expectedDuration)
		}
	}
	return out, nil
}

func reviewTiming(s *reviewStream) (base, dur tl.Rat, err error) {
	base, err = tl.ParseRat(s.TimeBase)
	if err != nil || base.N <= 0 || s.StartPTS == nil || *s.StartPTS != 0 || s.Duration == nil || *s.Duration <= 0 {
		return tl.Rat{}, tl.Rat{}, fmt.Errorf("%s stream needs known timing, zero start, and a positive duration", s.Type)
	}
	return base, tl.I(*s.Duration).Mul(base), nil
}

func closeReviewTime(actual, want, tol tl.Rat) bool {
	return !actual.Add(tol).Less(want) && !want.Add(tol).Less(actual)
}

type reviewCounts struct {
	video, audio, audioBlock int64
}

func reviewFrames(parent context.Context, path string, p ReviewProfile, video int, videoTB tl.Rat, audio *reviewStream, audioTB tl.Rat, mode reviewMode) (counts reviewCounts, err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	fields := "frame=stream_index,best_effort_timestamp,nb_samples"
	if mode == reviewUntaggedPicture {
		fields += ",width,height,pix_fmt,sample_aspect_ratio,interlaced_frame,color_range,color_space,color_primaries,color_transfer"
	}
	opts := []string{"-of", "compact=p=1:nk=0", "-show_frames", "-show_entries", fields}
	if mode != reviewArtifact {
		opts = append(opts, "-select_streams", "v:0", "-threads", "2")
	}
	cmd := reviewFFProbe(ctx, path, opts...)
	diagnostics := &probeDiagnostics{}
	cmd.Stderr = diagnostics
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return counts, err
	}
	if err := cmd.Start(); err != nil {
		return counts, err
	}
	drained := false
	defer func() {
		if !drained || err != nil {
			cancel()
		}
		waitErr := cmd.Wait()
		if err == nil && (waitErr != nil || diagnostics.Len() > 0) {
			err = probeFailure("decode render", waitErr, diagnostics.String())
		}
	}()
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 4096), 1<<20)
	for scan.Scan() {
		line, yes := strings.CutPrefix(scan.Text(), "frame|")
		if !yes {
			continue
		}
		var profileFields uint16
		stream, stamp, samples := int64(-1), int64(-1), int64(0)
		for line != "" {
			part, rest, _ := strings.Cut(line, "|")
			line = rest
			key, value, _ := strings.Cut(part, "=")
			if mode == reviewUntaggedPicture {
				bit, valid := untaggedPictureField(key, value, p)
				if !valid {
					return counts, fmt.Errorf("video frame %d unsupported source profile: %s", counts.video, key)
				}
				profileFields |= bit
			}
			switch key {
			case "stream_index":
				stream = probeInt(value, -1)
			case "best_effort_timestamp":
				stamp = probeInt(value, -1)
			case "nb_samples":
				samples = probeInt(value, 0)
			}
		}
		if stream == int64(video) {
			if mode == reviewUntaggedPicture && profileFields != (1<<9)-1 {
				return counts, fmt.Errorf("video frame %d missing source picture profile", counts.video)
			}
			expect := tl.I(counts.video).Div(p.Rate)
			if counts.video >= p.Frames || stamp < 0 || !tl.I(stamp).Mul(videoTB).Eq(expect) {
				return counts, fmt.Errorf("video frame %d not on the expected %s fps grid (timestamp %d)", counts.video, p.Rate, stamp)
			}
			counts.video++
		} else if audio != nil && stream == int64(audio.Index) {
			if stamp < 0 || samples <= 0 || !tl.I(stamp).Mul(audioTB).Eq(tl.R(counts.audio, int64(p.AudioHz))) {
				return counts, fmt.Errorf("audio timeline has a gap, overlap, or missing timestamp at sample %d", counts.audio)
			}
			counts.audio += samples
			counts.audioBlock = max(counts.audioBlock, samples)
		} else {
			return counts, fmt.Errorf("unexpected decoded stream %d", stream)
		}
	}
	err = scan.Err()
	drained = err == nil
	return counts, err
}

// ffprobe compact output explicitly reports unknown color characteristics.
// Missing required fields, like unknown field order, are not positive proof.
func untaggedPictureField(key, value string, p ReviewProfile) (uint16, bool) {
	switch key {
	case "width":
		return 1 << 0, probeInt(value, -1) == int64(p.Width)
	case "height":
		return 1 << 1, probeInt(value, -1) == int64(p.Height)
	case "pix_fmt":
		return 1 << 2, value == "yuv420p"
	case "sample_aspect_ratio":
		return 1 << 3, value == "1:1"
	case "interlaced_frame":
		return 1 << 4, value == "0"
	case "color_range":
		return 1 << 5, value == "unknown"
	case "color_space":
		return 1 << 6, value == "unknown"
	case "color_primaries":
		return 1 << 7, value == "unknown"
	case "color_transfer":
		return 1 << 8, value == "unknown"
	default:
		return 0, true
	}
}

func probeInt(s string, fallback int64) int64 {
	i, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fallback
	}
	return i
}

func reviewFFProbe(ctx context.Context, path string, options ...string) *exec.Cmd {
	args := append([]string{"-v", "error", "-protocol_whitelist", "file", "-f", "mov", "-enable_drefs", "0", "-use_absolute_path", "0"}, options...)
	return exec.CommandContext(ctx, "ffprobe", append(args, "-i", path)...)
}

func probeFailure(phase string, err error, diagnostics string) error {
	if diagnostics = strings.TrimSpace(diagnostics); diagnostics != "" {
		return fmt.Errorf("%s: ffprobe reported errors: %s", phase, diagnostics)
	}
	if err == nil {
		return fmt.Errorf("%s: ffprobe wrote unexpected diagnostics", phase)
	}
	return fmt.Errorf("%s: %w", phase, err)
}

// Limit repeated decoder errors on a damaged file without making ffprobe
// exit early or allocating in proportion to the input.
type probeDiagnostics struct{ bytes.Buffer }

func (b *probeDiagnostics) Write(p []byte) (int, error) {
	const cap = 8192
	if left := cap - b.Len(); left > 0 {
		b.Buffer.Write(p[:min(left, len(p))])
	}
	return len(p), nil
}
