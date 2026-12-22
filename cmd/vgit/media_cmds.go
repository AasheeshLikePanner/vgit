package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/repo"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func newRenderer(r *repo.Repo) *play.Renderer {
	px := media.NewProxies(r.S.Path("proxies"), r.Media, runtime.NumCPU()/2+1)
	rd := play.NewRenderer(r.S.Path("cache"), r.Media, px)
	rd.Background = false // one-shot: nothing may outlive this process
	return rd
}

// parseTime reads seconds ("12.5"), "m:ss", "h:mm:ss(.ms)" or timecode "h:mm:ss:ff" at rate.
func parseTime(s string, rate tl.Rat) (float64, error) {
	s = strings.TrimSpace(s)
	if !strings.ContainsAny(s, ":;") {
		var v float64
		if _, err := fmt.Sscan(s, &v); err != nil || v < 0 || v > 1e7 || v != v {
			return 0, fmt.Errorf("bad time %q (seconds, m:ss, h:mm:ss or h:mm:ss:ff)", s)
		}
		return v, nil
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == ';' })
	var n [4]float64
	if len(parts) > 4 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	for i, p := range parts {
		if _, err := fmt.Sscan(p, &n[i]); err != nil || n[i] < 0 {
			return 0, fmt.Errorf("bad time %q", s)
		}
	}
	switch len(parts) {
	case 2:
		return n[0]*60 + n[1], nil
	case 3:
		return n[0]*3600 + n[1]*60 + n[2], nil
	default:
		if rate.N <= 0 {
			return 0, errors.New("timecode needs a frame rate")
		}
		return n[0]*3600 + n[1]*60 + n[2] + n[3]/rate.Float(), nil
	}
}

func cmdFrame(r *repo.Repo, fs *flag.FlagSet, args []string) error {
	at := fs.String("t", "0", "time: seconds, m:ss or h:mm:ss:ff")
	o := fs.String("o", "frame.jpg", "output .jpg")
	pos := parse(fs, args)
	rev := "HEAD"
	if len(pos) > 0 {
		rev = pos[0]
	}
	t, c, err := r.Load(rev)
	if err != nil {
		return err
	}
	sec, err := parseTime(*at, t.Rate)
	if err != nil {
		return err
	}
	if d := t.Duration().Float(); sec >= d && d > 0 {
		return fmt.Errorf("%s is past the end of the cut (%.2fs)", *at, d)
	}
	start := time.Now()
	pieces, err := r.PlayPieces(t, c)
	if err != nil {
		return err
	}
	b, err := newRenderer(r).FrameIn(context.Background(), pieces, t.Rate, tl.I(int64(sec*t.Rate.Float())).Div(t.Rate))
	if err != nil {
		return err
	}
	if err := os.WriteFile(*o, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s  %s @ %.3fs  %d bytes  %.2fs\n", *o, short(c.Hash), sec, len(b), time.Since(start).Seconds())
	return nil
}

func cmdPrepareReview(r *repo.Repo, fs *flag.FlagSet, args []string) error {
	rev := "HEAD"
	pos := parse(fs, args)
	if len(pos) > 1 {
		return errors.New("prepare-review accepts one version")
	}
	if len(pos) == 1 {
		rev = pos[0]
	}
	t, c, err := r.Load(rev)
	if err != nil {
		return err
	}
	pieces, err := r.PlayPieces(t, c)
	if err != nil {
		return err
	}
	if len(pieces) == 0 {
		return errors.New("version has no playback pieces")
	}
	renderer := newRenderer(r)
	for i, piece := range pieces {
		file, err := renderer.Render(context.Background(), piece, "mp4")
		if err != nil {
			return fmt.Errorf("prepare piece %d: %w", i+1, err)
		}
		if file != renderer.Path(piece, "mp4") {
			return fmt.Errorf("piece %d has offline footage", i+1)
		}
	}
	fmt.Printf("Prepared %d playback pieces for %s\n", len(pieces), short(c.Hash))
	return nil
}

func cmdRender(r *repo.Repo, fs *flag.FlagSet, args []string) error {
	o := fs.String("o", "", "output .mp4 (default <rev>.mp4)")
	from := fs.String("from", "", "start (seconds or timecode)")
	to := fs.String("to", "", "end (seconds or timecode)")
	pos := parse(fs, args)
	rev := "HEAD"
	if len(pos) > 0 {
		rev = pos[0]
	}
	t, c, err := r.Load(rev)
	if err != nil {
		return err
	}
	out := *o
	if out == "" {
		out = short(c.Hash) + ".mp4"
	}
	lo, hi := 0.0, t.Duration().Float()
	if *from != "" {
		if lo, err = parseTime(*from, t.Rate); err != nil {
			return err
		}
	}
	if *to != "" {
		if hi, err = parseTime(*to, t.Rate); err != nil {
			return err
		}
	}
	if !(lo < hi) || lo >= t.Duration().Float() {
		return fmt.Errorf("nothing to render between %.2fs and %.2fs (the cut is %.2fs)", lo, hi, t.Duration().Float())
	}
	var ps []*play.Piece
	pieces, err := r.PlayPieces(t, c)
	if err != nil {
		return err
	}
	for _, p := range pieces {
		if p.Start.Float()+p.Dur.Float() > lo && p.Start.Float() < hi {
			ps = append(ps, p)
		}
	}
	if len(ps) == 0 {
		return errors.New("the cut has no pieces in that range")
	}
	rd := newRenderer(r)
	start := time.Now()
	files := make([]string, len(ps))
	errs := make([]error, len(ps))
	var wg sync.WaitGroup
	var mu sync.Mutex
	done, ready := 0, 0
	gate := make(chan struct{}, runtime.NumCPU()) // Renderer caps ffmpeg itself; this just bounds goroutines
	for i, p := range ps {
		wg.Add(1)
		gate <- struct{}{}
		go func() {
			defer func() { <-gate; wg.Done() }()
			files[i], errs[i] = rd.Render(context.Background(), p, "mov")
			mu.Lock()
			done++
			// A cached or freshly rendered full piece is ready; an offline
			// review slate or a failed render is not an exportable piece.
			if errs[i] == nil && files[i] == rd.Path(p, "mov") {
				ready++
			}
			if done%max(1, len(ps)/10) == 0 || done == len(ps) {
				fmt.Fprintf(os.Stderr, "  ready %d/%d pieces", ready, len(ps))
				if failed := done - ready; failed > 0 {
					fmt.Fprintf(os.Stderr, " (%d unavailable)", failed)
				}
				fmt.Fprintln(os.Stderr)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			return fmt.Errorf("piece %d (%.2fs): %w", i, ps[i].Start.Float(), e)
		}
		if files[i] != rd.Path(ps[i], "mov") {
			// Interactive review can use a slate or silence for unavailable
			// sources. An explicit MP4 export must not present that as final.
			return fmt.Errorf("piece %d (%.2fs) has offline footage; relink the missing media before exporting", i, ps[i].Start.Float())
		}
	}
	list, err := os.CreateTemp(r.S.Path("tmp"), "concat-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(list.Name())
	for i, f := range files {
		// Each piece contributes its timeline duration, including at fractional rates.
		fmt.Fprintf(list, "file '%s'\nduration %.6f\n", strings.ReplaceAll(f, "'", `'\''`), ps[i].Dur.Float())
	}
	list.Close()
	if os.Getenv("VGIT_DEBUG") != "" {
		b, _ := os.ReadFile(list.Name())
		os.WriteFile(out+".list", b, 0o644)
	}
	args2 := []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "concat", "-safe", "0", "-i", list.Name()}
	if *from != "" || *to != "" {
		// pieces are whole; cut to the exact range inside the filters (an output -ss would
		// apply after them). Trim the picture by frame count and the sound by duration.
		// Set the final frame duration on the timeline clock: some FFmpeg
		// versions otherwise mux the last frame outside the MP4 video edit list.
		st := lo - ps[0].Start.Float()
		args2 = append(args2,
			"-vf", fmt.Sprintf("setpts=PTS-STARTPTS,trim=start=%.6f,setpts=PTS-STARTPTS,trim=end_frame=%d,fps=%s:eof_action=pass", st-0.5/t.Rate.Float(), int((hi-lo)*t.Rate.Float()+0.5), t.Rate),
			"-af", fmt.Sprintf("asetpts=PTS-STARTPTS,atrim=start=%.6f:duration=%.6f,asetpts=PTS-STARTPTS", st, hi-lo),
			"-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-c:a", "aac", "-b:a", "192k")
	} else {
		args2 = append(args2, "-c:v", "copy", "-c:a", "aac", "-b:a", "192k")
	}
	// Keep each export in its own directory on the destination filesystem.
	// Multiple processes can export to the same path without sharing a writer
	// or removing another export's partial file on failure.
	stage, err := os.MkdirTemp(filepath.Dir(out), ".vgit-export-")
	if err != nil {
		return fmt.Errorf("stage final export: %w", err)
	}
	defer os.RemoveAll(stage)
	tmp := filepath.Join(stage, "render.mp4")
	args2 = append(args2, "-movflags", "+faststart", tmp)
	var stderr bytes.Buffer
	cmd := exec.Command("ffmpeg", args2...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("joining pieces: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	if *from == "" && *to == "" {
		if err := play.CheckFullExportPictureCount(context.Background(), tmp, ps); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, out); err != nil {
		return fmt.Errorf("publish final export: %w", err)
	}
	fi, _ := os.Stat(out)
	fmt.Printf("%s  %s  %.2fs of video  %s  in %.1fs\n", out, short(c.Hash), hi-lo, human(fi.Size()), time.Since(start).Seconds())
	return nil
}

type mediaRow struct {
	ID      string       `json:"id"`
	File    string       `json:"file,omitempty"`
	Online  bool         `json:"online"`
	Size    int64        `json:"size,omitempty"`
	Used    int          `json:"used"`
	Probe   *media.Probe `json:"probe,omitempty"`
	ProxyV  int64        `json:"proxy_video,omitempty"`
	ProxyA  int64        `json:"proxy_audio,omitempty"`
	Problem string       `json:"problem,omitempty"`
}

// cmdVerify checks the original media, rather than relying on cached probes or
// proxies: it is intended for preflight checks and automated workflows.
func cmdVerify(r *repo.Repo, fs *flag.FlagSet, asJSON *bool, args []string) error {
	pos := parse(fs, args)
	if len(pos) > 1 {
		return errors.New("verify takes at most one version")
	}
	rev := "HEAD"
	if len(pos) == 1 {
		rev = pos[0]
	}
	t, c, err := r.Load(rev)
	if err != nil {
		return err
	}
	used := map[tl.MediaID]int{}
	for _, item := range t.Items {
		if item.Media != "" {
			used[item.Media]++
		}
	}
	renders, err := r.RenderMedia(t, c)
	if err != nil {
		return err
	}
	for id, count := range renders {
		used[id] += count
	}
	ids := make([]tl.MediaID, 0, len(used))
	for id := range used {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	rows := make([]mediaRow, 0, len(ids))
	problems := 0
	for _, id := range ids {
		row := mediaRow{ID: string(id), Used: used[id]}
		path, err := r.Media.Locate(id)
		if err == nil {
			row.Online, row.File = true, path
			row.Probe, err = media.ProbeFile(context.Background(), path)
		} else if m := t.Media[id]; m != nil {
			row.File = m.URL
		}
		if err != nil {
			row.Problem = err.Error()
			problems++
		}
		rows = append(rows, row)
	}
	out(*asJSON, rows, func() {
		for _, row := range rows {
			if row.Problem != "" {
				fmt.Printf("PROBLEM %s %s: %s\n", row.ID, row.File, row.Problem)
			} else {
				fmt.Printf("OK %s %s\n", row.ID, row.File)
			}
		}
		fmt.Printf("checked %d media file(s); %d problem(s)\n", len(rows), problems)
	})
	if problems > 0 {
		return fmt.Errorf("%d media file(s) unavailable or unreadable", problems)
	}
	return nil
}

func cmdMedia(r *repo.Repo, fs *flag.FlagSet, asJSON *bool, args []string) error {
	rev := fs.String("rev", "HEAD", "version whose footage to list")
	verify := fs.Bool("verify", false, "hash every byte of each file once (slow) and report files that share an id")
	parse(fs, args)
	if *verify {
		start := time.Now()
		n, problems := r.Media.VerifyFull(context.Background(), func(p string, size int64) {
			fmt.Fprintf(os.Stderr, "  hashing %s (%s)\n", filepath.Base(p), human(size))
		})
		if err := r.Media.Save(); err != nil {
			return err
		}
		fmt.Printf("checked %d file(s) in %.1fs\n", n, time.Since(start).Seconds())
		for _, p := range problems {
			fmt.Println("  PROBLEM:", p)
		}
		if len(problems) > 0 {
			return fmt.Errorf("%d problem(s)", len(problems))
		}
	}
	t, _, err := r.Load(*rev)
	if err != nil {
		return err
	}
	used := map[tl.MediaID]int{}
	for _, it := range t.Items {
		if it.Media != "" {
			used[it.Media]++
		}
	}
	ids := map[tl.MediaID]bool{}
	for id := range used {
		ids[id] = true
	}
	var list []tl.MediaID
	for id := range ids {
		list = append(list, id)
	}
	sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
	px := media.NewProxies(r.S.Path("proxies"), r.Media, 2)
	var rows []mediaRow
	for _, id := range list {
		row := mediaRow{ID: string(id), Used: used[id]}
		if p, err := r.Media.Locate(id); err == nil {
			row.Online, row.File = true, p
			if fi, err := os.Stat(p); err == nil {
				row.Size = fi.Size()
			} else if e := r.Media.Entry(id); e != nil {
				row.Size = e.Size // footage at a URL
			}
			if pr, err := px.Probe(context.Background(), id); err == nil {
				row.Probe = pr
			} else {
				row.Problem = err.Error()
			}
		} else {
			row.Problem = err.Error()
			if m := t.Media[id]; m != nil {
				row.File = m.URL
			}
		}
		if es, err := os.ReadDir(px.Dir); err == nil { // whole-file proxies and windows alike
			for _, e := range es {
				if strings.HasPrefix(e.Name(), media.ProxyKey(id)+".") && !strings.Contains(e.Name(), ".part") {
					if fi, err := e.Info(); err == nil {
						if strings.HasSuffix(e.Name(), ".wav") {
							row.ProxyA += fi.Size()
						} else {
							row.ProxyV += fi.Size()
						}
					}
				}
			}
		}
		rows = append(rows, row)
	}
	r.Media.Save()
	out(*asJSON, rows, func() {
		fmt.Printf("%-14s %-8s %-9s %-9s %-26s %-22s %-9s %s\n", "MEDIA", "STATE", "SIZE", "LENGTH", "VIDEO", "AUDIO", "PROXY", "FILE")
		for _, m := range rows {
			state, vid, aud, length := "online", "-", "-", "-"
			if !m.Online {
				state = "OFFLINE"
			} else if m.Problem != "" {
				state = "UNREADABLE"
			}
			if p := m.Probe; p != nil {
				length = fmt.Sprintf("%.1fs", p.Duration)
				if p.Video {
					vid = fmt.Sprintf("%s %dx%d", p.VCodec, p.Width, p.Height)
					if !p.Rate.IsZero() {
						vid += fmt.Sprintf(" %.3gfps", p.Rate.Float())
					}
					if p.StillImage {
						vid += " still"
					}
					if p.Interlaced() {
						vid += " interlaced"
					}
					if p.SAR > 0 && (p.SAR < 0.999 || p.SAR > 1.001) {
						vid += fmt.Sprintf(" sar%.2f", p.SAR)
					}
					if p.Rotation != 0 {
						vid += fmt.Sprintf(" rot%d", p.Rotation)
					}
				}
				if p.Audio {
					aud = fmt.Sprintf("%s %dch %dHz", p.ACodec, p.Channels, p.Hz)
					if p.AStreams > 1 {
						aud += fmt.Sprintf(" x%d", p.AStreams) // e.g. one stream per microphone, all heard
					}
				}
			}
			file := m.File
			if m.Problem != "" {
				file += "  (" + m.Problem + ")"
			}
			px := "-"
			if m.ProxyV+m.ProxyA > 0 {
				px = human(m.ProxyV + m.ProxyA)
			}
			fmt.Printf("%-14s %-8s %-9s %-9s %-26s %-22s %-9s %s\n", strings.TrimPrefix(m.ID, "sha256:")[:12], state, human(m.Size), length, vid, aud, px, file)
		}
		if len(rows) == 0 {
			fmt.Println("this version uses no footage")
		}
	})
	return nil
}

// doctor checks everything vgit needs from the machine before something fails halfway.
func cmdDoctor() error {
	bad := 0
	check := func(name string, err error, detail string) {
		if err != nil {
			bad++
			fmt.Printf("  FAIL  %-22s %v\n", name, err)
			return
		}
		fmt.Printf("  ok    %-22s %s\n", name, detail)
	}
	ver := func(bin string) (string, error) {
		b, err := exec.Command(bin, "-version").Output()
		if err != nil {
			return "", fmt.Errorf("%s not found on PATH (install ffmpeg)", bin)
		}
		return strings.SplitN(string(b), "\n", 2)[0], nil
	}
	v, err := ver("ffmpeg")
	check("ffmpeg", err, v)
	v, err = ver("ffprobe")
	check("ffprobe", err, v)
	if err == nil {
		enc, _ := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
		for _, e := range []string{"libx264", "aac"} {
			var err error
			if !bytes.Contains(enc, []byte(" "+e+" ")) {
				err = fmt.Errorf("this ffmpeg has no %s encoder; playback cannot render", e)
			}
			check("encoder "+e, err, "available")
		}
		var se bytes.Buffer
		cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc2=s=128x72:d=0.2", "-c:v", "libx264", "-f", "null", "-")
		cmd.Stderr = &se
		var e2 error
		if cmd.Run() != nil {
			e2 = fmt.Errorf("test encode failed: %s", strings.TrimSpace(se.String()))
		}
		check("test encode", e2, "h264 encode works")
	}
	if r, err := repo.Open("."); err == nil {
		for _, d := range []string{"cache", "proxies"} {
			var total int64
			filepath.WalkDir(r.S.Path(d), func(p string, de os.DirEntry, err error) error {
				if err == nil && !de.IsDir() {
					if fi, err := de.Info(); err == nil {
						total += fi.Size()
					}
				}
				return nil
			})
			fmt.Printf("  info  %-22s %s\n", d, human(total))
		}
		if free, err := freeSpace(r.S.Path()); err == nil {
			var e error
			if free < 2<<30 {
				e = fmt.Errorf("only %s free: proxies and renders need room (vgit gc frees cache)", human(int64(free)))
			}
			check("disk space", e, human(int64(free))+" free")
		}
	} else {
		fmt.Println("  info  (not inside a vgit repository: skipped repo checks)")
	}
	if bad > 0 {
		return fmt.Errorf("%d check(s) failed", bad)
	}
	fmt.Println("everything vgit needs is here")
	return nil
}

// spanOf is where an item plays in a version (seconds), ok=false if it is not in it.
func spanOf(r *repo.Repo, rev string, item tl.ItemID) (float64, float64, bool) {
	t, _, err := r.Load(rev)
	if err != nil {
		return 0, 0, false
	}
	s, ok := t.Derive()[item]
	if !ok {
		return 0, 0, false
	}
	return s.Start.Float(), s.End.Float(), true
}

// vgit preview <conflict> <ours|theirs|base>: render the disputed moment as it
// would be with that choice, without choosing. Compare the files, then resolve.
func cmdPreview(r *repo.Repo, fs *flag.FlagSet, args []string) error {
	rev := fs.String("rev", "HEAD", "version with the conflict")
	o := fs.String("o", "", "output .mp4 (default preview-<conflict>-<choice>.mp4)")
	pad := fs.Float64("pad", 1.5, "seconds of context before and after")
	pos := parse(fs, args)
	if len(pos) != 2 {
		return errors.New("usage: vgit preview <conflict-id> <ours|theirs|base> [-o file.mp4]")
	}
	h, cf, err := r.Preview(*rev, pos[0], pos[1])
	if err != nil {
		return err
	}
	a, b, ok := spanOf(r, string(h), cf.Item)
	where := "where it plays with this choice"
	if !ok { // the choice removes the item: show where it was
		if a, b, ok = spanOf(r, *rev, cf.Item); !ok {
			a, b = 0, 0
		}
		where = "it is gone with this choice; this is where it was"
	}
	out := *o
	if out == "" {
		out = fmt.Sprintf("preview-%s-%s.mp4", cf.ID[:min(8, len(cf.ID))], pos[1])
	}
	fmt.Printf("%s %s: %s %s -> preview %s, %.2fs-%.2fs (%s)\n", pos[1], cf.Kind, cf.Item, cf.Field, short(h), a, b, where)
	t, _, err := r.Load(string(h))
	if err != nil {
		return err
	}
	lo, hi := math.Max(0, a-*pad), math.Min(t.Duration().Float(), b+*pad)
	if hi <= lo {
		hi = math.Min(t.Duration().Float(), lo+3)
	}
	return cmdRender(r, flag.NewFlagSet("render", flag.ExitOnError), []string{string(h), "-o", out, "-from", fmt.Sprint(lo), "-to", fmt.Sprint(hi)})
}

// vgit attach [rev] render.mov [-from t] [-app name]: the editing app's own
// render of a stretch of a version (its grades and effects, which only it can
// draw). Every piece it fully covers plays and renders from it from now on.
func cmdAttach(r *repo.Repo, fs *flag.FlagSet, args []string) error {
	from := fs.String("from", "0", "where the render starts on the version's timeline")
	app := fs.String("app", "", "which app rendered it (resolve, premiere, ...)")
	pos := parse(fs, args)
	rev, file := "HEAD", ""
	switch len(pos) {
	case 1:
		file = pos[0]
	case 2:
		rev, file = pos[0], pos[1]
	default:
		return errors.New("usage: vgit attach [version] render.mov [-from t] [-app name]")
	}
	t, c, err := r.Load(rev)
	if err != nil {
		return err
	}
	at, err := parseTime(*from, t.Rate)
	if err != nil {
		return err
	}
	fromFrame := tl.I(int64(math.Round(at * t.Rate.Float()))).Div(t.Rate)
	n, err := r.Attach(string(c.Hash), file, fromFrame, *app)
	if err != nil {
		return err
	}
	left, err := r.Unrendered(t, c)
	if err != nil {
		return err
	}
	fmt.Printf("attached %s to %s: %d piece(s) now play from it; %d stretch(es) still have no app render\n", filepath.Base(file), short(c.Hash), n, len(left))
	return nil
}

// vgit changed [rev]: the stretches of a version with no app render yet, the
// least an app plugin has to render (piece-aligned, in timeline seconds).
func cmdChanged(r *repo.Repo, fs *flag.FlagSet, asJSON *bool, args []string) error {
	pos := parse(fs, args)
	rev := "HEAD"
	if len(pos) > 0 {
		rev = pos[0]
	}
	t, c, err := r.Load(rev)
	if err != nil {
		return err
	}
	type span struct {
		From float64 `json:"from"`
		To   float64 `json:"to"`
	}
	out := []span{}
	total := 0.0
	unrendered, err := r.Unrendered(t, c)
	if err != nil {
		return err
	}
	for _, s := range unrendered {
		out = append(out, span{s[0].Float(), s[1].Float()})
		total += s[1].Float() - s[0].Float()
	}
	outJSON := map[string]any{"commit": c.Hash, "duration": t.Duration().Float(), "to_render": out}
	(func() {
		if *asJSON {
			b, _ := json.MarshalIndent(outJSON, "", "  ")
			fmt.Println(string(b))
			return
		}
		if len(out) == 0 {
			fmt.Printf("every piece of %s has an app render\n", short(c.Hash))
			return
		}
		fmt.Printf("%s: %.2fs of %.2fs to render in the editing app\n", short(c.Hash), total, t.Duration().Float())
		for _, s := range out {
			fmt.Printf("  %.3f - %.3f\n", s.From, s.To)
		}
	})()
	return nil
}
