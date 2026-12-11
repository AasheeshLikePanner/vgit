// vgit-kdenlive saves an editor export and attaches frames drawn by Kdenlive's
// native renderer. The .kdenlive project remains the editor's working copy.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/otio"
	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

type projectProfile struct {
	Width       int   `xml:"width,attr"`
	Height      int   `xml:"height,attr"`
	Numerator   int64 `xml:"frame_rate_num,attr"`
	Denominator int64 `xml:"frame_rate_den,attr"`
	Frames      int64 `xml:"-"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "vgit-kdenlive:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("vgit-kdenlive", flag.ContinueOnError)
	projectRoot := fs.String("repo", ".", "vgit repository")
	meltPath := fs.String("melt", "melt", "MLT melt executable from the Kdenlive installation")
	message := fs.String("m", "", "version message")
	retry := fs.String("resume", "", "exact saved version to finish rendering")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: vgit-kdenlive [options] project.kdenlive timeline.otio")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 || fs.Arg(0) == "" || fs.Arg(1) == "" {
		fs.Usage()
		return errors.New("supply the saved Kdenlive project and its OpenTimelineIO export")
	}
	if *retry != "" && *message != "" {
		return errors.New("-resume finishes an existing version, so omit -m")
	}
	melt, err := exec.LookPath(*meltPath)
	if err != nil {
		return fmt.Errorf("find Kdenlive's melt executable: %w", err)
	}
	melt, err = filepath.Abs(melt)
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return fmt.Errorf("find ffprobe: %w", err)
	}
	r, err := repo.Open(*projectRoot)
	if err != nil {
		return err
	}
	nativePath, cutPath := fs.Arg(0), fs.Arg(1)
	if !strings.EqualFold(filepath.Ext(nativePath), ".kdenlive") || !strings.EqualFold(filepath.Ext(cutPath), ".otio") {
		return errors.New("use a .kdenlive project and its .otio export")
	}
	native, err := os.ReadFile(nativePath)
	if err != nil {
		return err
	}
	cut, err := os.ReadFile(cutPath)
	if err != nil {
		return err
	}
	profile, err := readProfile(native)
	if err != nil {
		return err
	}
	// This conservatively invalidates attachments for any change to either
	// editor file. External media and plugins still come from the editor.
	state := fmt.Sprintf("kdenlive:v1:%x:%x", sha256.Sum256(native), sha256.Sum256(cut))

	var t *tl.Timeline
	var c *store.Commit
	if *retry != "" {
		t, c, err = r.Load(*retry)
		if err != nil {
			return err
		}
		if string(c.Hash) != *retry || c.RenderState() != state || len(c.Conflicts) != 0 {
			return errors.New("-resume requires the full hash of the version saved with these exact editor files")
		}
		// An agent commit can inherit the native fingerprint while changing
		// the cut. Check the actual target timeline before using its render.
		imported, err := otio.Import(cut, t, func(url string) tl.MediaID {
			p := media.PathOf(url)
			if !filepath.IsAbs(p) && !strings.Contains(url, "://") {
				p = filepath.Join(filepath.Dir(cutPath), p)
			}
			return r.Media.ID(p)
		})
		if err != nil {
			return err
		}
		if !tl.Equal(t, imported) {
			return errors.New("the saved version no longer matches the editor export")
		}
	} else {
		t, err = otio.Import(cut, nil, nil)
		if err != nil {
			return err
		}
		if err := profile.checkTimeline(t); err != nil {
			return err
		}
		if _, current, _, err := r.Head(); err != nil {
			return err
		} else if current != nil && len(current.Conflicts) != 0 {
			return errors.New("resolve this branch's open merge decisions before saving a native render")
		}
		path, clean, err := snapshot(cutPath, cut)
		if err != nil {
			return err
		}
		defer clean()
		saved, err := r.SaveOTIO(path, *message, repo.SaveOptions{AppState: &state})
		if err != nil {
			return err
		}
		t, c = saved.Timeline, saved.Commit
		fmt.Printf("Saved %s on %s\n", c.Hash, saved.Branch)
	}
	if err := render(ctx, r, t, c, profile, melt, nativePath, native); err != nil {
		return fmt.Errorf("could not finish native render for %s (retry with -resume %s): %w", c.Hash, c.Hash, err)
	}
	return nil
}

func readProfile(b []byte) (projectProfile, error) {
	type tractor struct {
		ID         string `xml:"id,attr"`
		Properties []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:",chardata"`
		} `xml:"property"`
		Tracks []struct {
			Producer string `xml:"producer,attr"`
		} `xml:"track"`
	}
	var project struct {
		XMLName  xml.Name       `xml:"mlt"`
		Bin      string         `xml:"producer,attr"`
		Profile  projectProfile `xml:"profile"`
		Tractors []tractor      `xml:"tractor"`
	}
	if err := xml.Unmarshal(b, &project); err != nil {
		return project.Profile, fmt.Errorf("read Kdenlive project: %w", err)
	}
	p := project.Profile
	if project.Bin != "main_bin" || p.Width < 2 || p.Height < 2 || p.Numerator < 1 || p.Denominator < 1 || len(project.Tractors) == 0 {
		return p, errors.New("Kdenlive project has no usable render profile")
	}
	// Current Kdenlive wraps the active sequence in the last tractor. Other
	// tractors can report padded lengths used for editing rather than playback.
	wrapper := project.Tractors[len(project.Tractors)-1]
	active := ""
	for _, prop := range wrapper.Properties {
		if prop.Name == "kdenlive:projectTractor" && prop.Value == "1" && len(wrapper.Tracks) == 1 {
			active = wrapper.Tracks[0].Producer
		}
	}
	for _, tr := range project.Tractors[:len(project.Tractors)-1] {
		if active == "" || tr.ID != active {
			continue
		}
		for _, prop := range tr.Properties {
			if prop.Name == "kdenlive:maxduration" {
				p.Frames, _ = strconv.ParseInt(strings.TrimSpace(prop.Value), 10, 64)
				if p.Frames > 0 {
					return p, nil
				}
			}
		}
	}
	return p, errors.New("no active sequence with a known duration; open and save the project in a current Kdenlive release")
}

func (p projectProfile) checkTimeline(t *tl.Timeline) error {
	rate := tl.R(p.Numerator, p.Denominator)
	if !t.Rate.Eq(rate) {
		return fmt.Errorf("Kdenlive profile is %s fps but the OTIO export is %s fps", rate, t.Rate)
	}
	end := t.Duration()
	for _, span := range t.Derive() {
		if end.Less(span.End) {
			end = span.End
		}
	}
	if !end.Mul(rate).Eq(tl.I(p.Frames)) {
		return fmt.Errorf("Kdenlive's active sequence has %d frames but the OTIO export covers %s frames; export the saved active sequence again", p.Frames, end.Mul(rate))
	}
	return nil
}

// Put each snapshot beside its source so project-relative media still resolve.
func snapshot(path string, b []byte) (string, func(), error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(abs), ".vgit-kdenlive-*"+filepath.Ext(abs))
	if err != nil {
		return "", nil, err
	}
	clean := func() { os.Remove(f.Name()) }
	_, writeErr := f.Write(b)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		clean()
		return "", nil, err
	}
	return f.Name(), clean, nil
}

func render(ctx context.Context, r *repo.Repo, t *tl.Timeline, c *store.Commit, p projectProfile, melt, nativePath string, native []byte) error {
	if err := p.checkTimeline(t); err != nil {
		return err
	}
	if len(c.Conflicts) != 0 {
		return errors.New("resolve this version's open merge decisions before rendering")
	}
	spans, err := r.Unrendered(t, c)
	if err != nil {
		return err
	}
	if len(spans) == 0 {
		fmt.Printf("No missing native renders for %s\n", c.Hash)
		return nil
	}
	projectFile, clean, err := snapshot(nativePath, native)
	if err != nil {
		return err
	}
	defer clean()
	dir, err := os.MkdirTemp("", "vgit-kdenlive-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for i, span := range spans {
		start, out, err := renderFrames(span, t.Rate)
		if err != nil {
			return err
		}
		result := filepath.Join(dir, fmt.Sprintf("render-%d.mov", i))
		fmt.Printf("Rendering frames %d–%d with Kdenlive's MLT renderer\n", start, out)
		cmd := exec.CommandContext(ctx, melt, projectFile, fmt.Sprintf("in=%d", start), fmt.Sprintf("out=%d", out),
			"-consumer", "avformat:"+result, "vcodec=libx264", "crf=18", "preset=fast", "acodec=pcm_s16le", "real_time=-1")
		cmd.Dir = filepath.Dir(projectFile)
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("melt: %w", err)
		}
		probe, err := media.ProbeFile(ctx, result)
		if err != nil {
			return err
		}
		expected := tl.I(out - start + 1).Div(t.Rate).Float()
		if !probe.Video || !probe.Audio || !probe.Rate.Eq(t.Rate) || probe.Width != p.Width || probe.Height != p.Height ||
			math.Abs(probe.VideoDuration-expected) > 0.001 {
			return fmt.Errorf("melt returned %dx%d at %s fps for %.3fs with audio=%t; expected %dx%d at %s fps for %.3fs with audio",
				probe.Width, probe.Height, probe.Rate, probe.VideoDuration, probe.Audio, p.Width, p.Height, t.Rate, expected)
		}
		pieces, err := r.Attach(string(c.Hash), result, span[0], "kdenlive")
		if err != nil {
			return err
		}
		fmt.Printf("Attached %d native playback pieces to %s\n", pieces, c.Hash)
	}
	left, err := r.Unrendered(t, c)
	if err != nil {
		return err
	}
	if len(left) != 0 {
		return fmt.Errorf("%d stretch(es) still need a native render", len(left))
	}
	return nil
}

func renderFrames(span [2]tl.Rat, rate tl.Rat) (start, out int64, err error) {
	first, last := span[0].Mul(rate), span[1].Mul(rate)
	start, out = first.Frame(tl.I(1)), last.Frame(tl.I(1))
	if !first.Eq(tl.I(start)) || start < 0 || !span[0].Less(span[1]) {
		return 0, 0, errors.New("native playback range has no valid first frame")
	}
	if last.Eq(tl.I(out)) {
		out-- // MLT's out is inclusive.
	}
	return start, out, nil
}
