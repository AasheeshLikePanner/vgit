package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/xmeml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func cmdPremiereSequenceReview(args []string) error {
	const usage = "usage: vgit premiere preview-sequence cut.xml -media-dir clips -o new-review.mp4"
	if len(args) < 2 || !strings.EqualFold(filepath.Ext(args[0]), ".xml") {
		return fmt.Errorf("%s", usage)
	}
	fs := flag.NewFlagSet("preview-sequence", flag.ContinueOnError)
	dir := fs.String("media-dir", "", "directory containing input media")
	out := fs.String("o", "", "new matched frame-rate and raster MP4 with a silent stereo track")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 || *dir == "" || !strings.EqualFold(filepath.Ext(*out), ".mp4") {
		return fmt.Errorf("%s", usage)
	}
	if _, err := os.Lstat(*out); !os.IsNotExist(err) {
		return fmt.Errorf("destination must be new: %s", *out)
	}
	info, err := os.Stat(args[0])
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 8<<20 {
		return fmt.Errorf("sequence review requires a regular XML file of at most 8 MiB")
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	before, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if !os.SameFile(info, before) || !before.Mode().IsRegular() {
		f.Close()
		return fmt.Errorf("XML changed before reading")
	}
	data, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	after, statErr := f.Stat()
	f.Close()
	if err != nil {
		return err
	}
	if statErr != nil {
		return statErr
	}
	if len(data) > 8<<20 || int64(len(data)) != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return fmt.Errorf("XML changed during capture or exceeds 8 MiB")
	}
	plan, err := xmeml.PlanSequenceReview(data)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(*dir)
	if err != nil {
		return err
	}
	defer root.Close()
	stage, err := os.MkdirTemp(filepath.Dir(*out), ".vgit-sequence-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	snapshot := previewSnapshotter(root, stage)
	var lower []play.OverlayPreviewInput
	for _, s := range plan.Overlay.Base {
		p, e := snapshot(s)
		if e != nil {
			return e
		}
		lower = append(lower, p)
	}
	upper, err := snapshot(plan.Overlay.Upper)
	if err != nil {
		return err
	}
	var steps []play.SequenceReviewInput
	overlay := filepath.Join(stage, "overlay.mp4")
	for _, s := range plan.Steps {
		p := play.SequenceReviewInput{Kind: s.Kind, Frames: s.Frames}
		switch s.Kind {
		case "source":
			p.Input, err = snapshot(s.Source)
			if err != nil {
				return err
			}
		case "overlay":
			p.Input = play.OverlayPreviewInput{File: overlay, Out: s.Frames, FileFrames: s.Frames}
		}
		steps = append(steps, p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	raster := play.PreviewRaster{Width: plan.Overlay.Width, Height: plan.Overlay.Height}
	if err := play.RenderPremiereOverlayAtRate(ctx, overlay, lower, upper, plan.Overlay.OffsetX, plan.Overlay.OffsetY, raster, plan.Overlay.Rate); err != nil {
		return err
	}
	result := filepath.Join(stage, "sequence.mp4")
	if err := play.RenderPremiereSequenceAtRate(ctx, result, steps, plan.Frames, raster, plan.Overlay.Rate); err != nil {
		return err
	}
	if err := os.Link(result, *out); err != nil {
		return fmt.Errorf("publish new sequence review: %w", err)
	}
	fmt.Printf("%s: %d frames, %dx%d at %s fps, silent 48 kHz stereo; read-only offline review (not an Adobe export or editable import)\n", *out, plan.Frames, raster.Width, raster.Height, plan.Overlay.Rate)
	return nil
}
