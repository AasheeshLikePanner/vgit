package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/xmeml"
)

func cmdPremiereOverlayPreview(args []string) error {
	const usage = "usage: vgit premiere preview-overlay cut.xml -media-dir clips -start-frame 48 -end-frame 120 -o picture.mp4"
	if len(args) < 2 || !strings.EqualFold(filepath.Ext(args[0]), ".xml") {
		return fmt.Errorf("%s", usage)
	}
	fs := flag.NewFlagSet("preview-overlay", flag.ContinueOnError)
	mediaDir := fs.String("media-dir", "", "directory holding selected MP4 source files")
	start := fs.Int64("start-frame", -1, "first included sequence frame (zero-based)")
	end := fs.Int64("end-frame", -1, "first excluded sequence frame")
	out := fs.String("o", "", "new picture-only MP4")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *start < 0 || *end <= *start || *end-*start > 240 || *mediaDir == "" ||
		!strings.EqualFold(filepath.Ext(*out), ".mp4") {
		return fmt.Errorf("%s", usage)
	}
	if _, err := os.Lstat(*out); !os.IsNotExist(err) {
		return fmt.Errorf("preview destination must not already exist or be inaccessible: %s", *out)
	}
	xml, err := os.Open(args[0])
	if err != nil {
		return err
	}
	const xmlLimit = 8 * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(xml, xmlLimit+1))
	xml.Close()
	if err != nil {
		return err
	}
	if len(data) > xmlLimit {
		return fmt.Errorf("overlay preview requires XML no larger than 8 MiB")
	}
	plan, err := xmeml.PlanOverlayPreview(data, *start, *end)
	if err != nil {
		return err
	}
	if plan.Width != 1280 || plan.Height != 720 || plan.FPS != 24 {
		return fmt.Errorf("the static Overlay preview requires exactly 1280x720 at 24 fps")
	}
	root, err := os.OpenRoot(*mediaDir)
	if err != nil {
		return err
	}
	defer root.Close()
	stage, err := os.MkdirTemp(filepath.Dir(*out), ".vgit-overlay-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	snapshot := previewSnapshotter(root, stage)
	base := make([]play.OverlayPreviewInput, 0, len(plan.Base))
	for _, s := range plan.Base {
		input, err := snapshot(s)
		if err != nil {
			return err
		}
		base = append(base, input)
	}
	upper, err := snapshot(plan.Upper)
	if err != nil {
		return err
	}
	stop, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	mp4 := filepath.Join(stage, "picture.mp4")
	if err := play.RenderPremiereOverlayPreview(stop, mp4, base, upper, plan.OffsetX, plan.OffsetY); err != nil {
		return err
	}
	// Publish only a fully verified file and do not clobber an existing or
	// concurrently created path. Private staging is on the same filesystem.
	if err := os.Link(mp4, *out); err != nil {
		return fmt.Errorf("publish a new overlay preview: %w", err)
	}
	fmt.Printf("%s: %d-frame picture-only local preview (not an Adobe export)\n", *out, *end-*start)
	return nil
}

func copyOverlayInput(root *os.Root, name, destination string, remaining int64) (int64, error) {
	f, err := root.Open(name)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	start, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !start.Mode().IsRegular() || start.Size() < 1 || start.Size() > remaining {
		return 0, fmt.Errorf("require regular MP4 files within a 256 MiB total snapshot budget")
	}
	// O_EXCL also prevents reusing an unexpected preexisting temp path.
	dst, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(dst, io.LimitReader(f, start.Size()+1))
	closeErr := dst.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	finish, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if n != start.Size() || finish.Size() != n || !finish.ModTime().Equal(start.ModTime()) {
		return 0, fmt.Errorf("source changed during the preview snapshot")
	}
	return n, nil
}

func previewSnapshotter(root *os.Root, stage string) func(xmeml.OverlayPreviewSource) (play.OverlayPreviewInput, error) {
	files := make(map[string]string)
	urls := make(map[string]string)
	var total int64
	return func(s xmeml.OverlayPreviewSource) (play.OverlayPreviewInput, error) {
		u, err := url.Parse(s.Path)
		if err != nil || u.Scheme != "file" || u.Host != "" && !strings.EqualFold(u.Host, "localhost") ||
			u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || !path.IsAbs(u.Path) {
			return play.OverlayPreviewInput{}, fmt.Errorf("only local MP4 source URLs are supported")
		}
		n := path.Base(u.Path)
		if !filepath.IsLocal(n) || strings.ContainsAny(n, "/\\:") || !strings.EqualFold(filepath.Ext(n), ".mp4") {
			return play.OverlayPreviewInput{}, fmt.Errorf("unsupported source filename %q", n)
		}
		k := strings.ToLower(n)
		if old, ok := urls[k]; ok && old != u.Path {
			return play.OverlayPreviewInput{}, fmt.Errorf("multiple paths use the same source filename %q", n)
		}
		urls[k] = u.Path
		target := files[k]
		if target == "" {
			target = filepath.Join(stage, fmt.Sprintf("source-%d.mp4", len(files)))
			used, err := copyOverlayInput(root, n, target, 256*1024*1024-total)
			if err != nil {
				return play.OverlayPreviewInput{}, fmt.Errorf("copy preview source %q: %w", n, err)
			}
			total += used
			files[k] = target
		}
		return play.OverlayPreviewInput{File: target, In: s.In, Out: s.Out, FileFrames: s.FileFrames}, nil
	}
}
