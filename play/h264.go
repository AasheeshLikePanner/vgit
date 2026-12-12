package play

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/AasheeshLikePanner/vgit/media"
)

type h264Seek struct {
	path, at          string
	firstArg, lastArg int
	probe             *media.Probe
}

// videoToolboxFrame asks the optional native helper to decode the GOP in
// hardware. Only its selected frame enters the existing FFmpeg filter graph.
func videoToolboxFrame(ctx context.Context, args []string, seek *h264Seek) []byte {
	if seek == nil || runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" ||
		os.Getenv("VGIT_VIDEO_TOOLBOX") == "off" {
		return nil
	}
	exe, err := exec.LookPath("vgit-h264-frame")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	decoder := exec.CommandContext(ctx, exe, seek.path, seek.at)
	stream, err := decoder.StdoutPipe()
	if err != nil {
		return nil
	}
	if err := decoder.Start(); err != nil {
		stream.Close()
		return nil
	}
	waited := false
	defer func() {
		cancel()
		_ = stream.Close()
		if !waited {
			_ = decoder.Wait()
		}
	}()

	reader := bufio.NewReaderSize(stream, 512)
	header, err := reader.ReadSlice('\n')
	if err != nil {
		return nil
	}
	fields := strings.Fields(string(header))
	pr := seek.probe
	if len(fields) != 3 || fields[0] != "vgit-h264-v1" ||
		fields[1] != fmt.Sprint(pr.Width) || fields[2] != fmt.Sprint(pr.Height) {
		return nil
	}
	input := []string{"-f", "rawvideo", "-pixel_format", "yuv420p",
		"-video_size", fmt.Sprintf("%dx%d", pr.Width, pr.Height),
		"-framerate", fmt.Sprintf("%d/%d", pr.Rate.N, pr.Rate.D)}
	for _, setting := range [][2]string{{"-color_range", pr.ColorRange}, {"-colorspace", pr.ColorSpace},
		{"-color_primaries", pr.ColorPrimaries}, {"-color_trc", pr.ColorTransfer}, {"-chroma_sample_location", pr.ChromaLocation}} {
		if value := setting[1]; value != "" && value != "unknown" && value != "unspecified" {
			input = append(input, setting[0], value)
		}
	}
	video := append([]string{}, args[:seek.firstArg]...)
	video = append(video, input...)
	video = append(video, "-i", "pipe:0")
	video = append(video, args[seek.lastArg:]...)
	render := exec.CommandContext(ctx, "ffmpeg", video...)
	render.Stdin = reader
	image, err := render.Output()
	if err != nil || len(image) == 0 {
		return nil
	}
	err = decoder.Wait()
	waited = true
	if err != nil {
		return nil
	}
	if os.Getenv("VGIT_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "vgit: VideoToolbox decoded source frame at %s\n", seek.at)
	}
	return image
}
