// vgit: version control for video edits.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/server"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

const usage = `vgit - version control for video edits

Your editing app is the working copy. Use OpenTimelineIO (.otio) or Premiere\nFinal Cut Pro XML (.xml) for supported timeline edits. Native Premiere projects\n(.prproj) are separate local snapshots, not interchangeable cuts or renders.

In editing words (the git names in brackets also work):
  vgit save [-m msg]                save a version            (commit)
  vgit versions                     the history               (log)
  vgit compare [a] [b]              what changed              (diff)
  vgit try <idea>                   try an idea on its own    (switch -c)
  vgit bring <idea>                 bring an idea in          (merge)
  vgit take <version>               take one change from it   (cherry-pick)
  vgit undo <version>               undo one change           (revert)

Everything:

  vgit init [cut.otio|cut.xml]      start a repo (and remember the file you export)
  vgit status [cut.otio|cut.xml]    what changed since the last commit
  vgit commit [cut.otio|cut.xml] [-m msg] [-app-state fingerprint]   save a version
  vgit log [rev] [-n N]             history
  vgit log [version] --item <id>   see the versions that changed a clip
  vgit blame <id> [version]        see who last changed a clip
  vgit show [rev]                   one version: clips, conflicts, warnings
  vgit diff [a] [b]                 what changed between versions (default: HEAD~1 HEAD)
  vgit branch [name [from]] | -d name
  vgit switch name [-c [from]]      change branch (-c creates it)
  vgit checkout rev [cut.otio|cut.xml] [-force]   write a version out for your editing app
  vgit premiere help scratch-controls            how to list experimental native file edits (read-only)
  vgit premiere inspect cut.xml [-json]          check XML before importing or saving
  vgit premiere snapshot-project <full-rev> ...   save an opaque local Premiere project copy
  vgit premiere restore-project <full-rev> ...    restore exact saved bytes to a new local file
  vgit premiere verify-project <full-rev> ...     compare a saved project to its local snapshot
  vgit premiere preview-sequence cut.xml ...      render a bounded silent source/Overlay/matte sequence
  vgit premiere preview-overlay cut.xml ...       render a supported picture-only Overlay sample
  vgit premiere pin-render <full-commit> ...     record local review inputs before export
  vgit premiere verify-render pin.json ...       verify a completed Premiere review file
  vgit premiere attach-verified pin.json ...    attach exact audited bytes to the pinned commit
  vgit merge rev [-m msg]           merge into the current branch
  vgit merge branch -preview -json  prepare a playable merge for review
  vgit merge branch -review file    apply a reviewed merge from its preview JSON
  vgit conflicts                    list what needs a decision
  vgit preview <id> <ours|theirs|base> [-o f.mp4]   render the disputed moment with that choice, without choosing
  vgit resolve <id|all> <ours|theirs|base>
  vgit label name [rev] [-move]     name a version ("v2-client")
  vgit relink dir...                find moved footage by content
  vgit clone <folder-or-HTTPS-URL> <new-folder>  copy history and app renders
  vgit push <folder-or-HTTPS-URL> [branch]       send a branch to a shared repository
  vgit pull <folder-or-HTTPS-URL> [branch] [-into branch]   receive a branch without overwriting divergent history
  vgit media [-verify]              footage this version uses: online?, codecs, size, proxies
  vgit verify [rev] [-json]         check that a version's footage is online and readable
  vgit frame [rev] -t 12.5 -o f.jpg one exact frame as a JPEG
  vgit render [rev] -o out.mp4 [-from t -to t]   the whole version (or a range) as one video
  vgit prepare-review [rev]         render playback pieces before opening the browser review
  vgit doctor                       check ffmpeg and disk before something fails halfway
  vgit changed [rev] [-json]        what the editing app still has to render (its grades, effects)
  vgit attach [rev] app.mov [-from t]   the app's own render of a stretch: plays instead of vgit's
  vgit proxies                      build playback proxies for all footage
  vgit mcp [-repo folder]           serve editing tools over MCP stdio
  vgit policy [-agent-approval=true|false]   show or change the review policy
  vgit serve [-addr 127.0.0.1:7878] player + API for review tools and agents
  vgit fsck                         verify every version is intact
  vgit gc [-cache 10GB] [-grace 336h] free disk: cache, unused proxies, old unreachable data
  vgit apply -branch b -expect <commit> < edits.json   agent edits (JSON)

Revisions: branch, label, commit hash prefix, HEAD, and rev~N.
Add -json to log, show, diff, status, conflicts for machine-readable output.
`

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help" {
		fmt.Print(usage)
		return
	}
	debug.SetGCPercent(400) // short-lived process: trade a little memory for speed
	if p := os.Getenv("VGIT_CPUPROFILE"); p != "" {
		f, _ := os.Create(p)
		pprof.StartCPUProfile(f)
		defer pprof.StopCPUProfile()
	}
	cmd, args := words(os.Args[1], os.Args[2:])
	if err := tl.Safe(func() error { return run(cmd, args) }); err != nil {
		pprof.StopCPUProfile()
		fmt.Fprintln(os.Stderr, "vgit:", err)
		os.Exit(1)
	}
}

// words maps the commands editors say to the ones vgit runs, so nobody has to
// learn git to use it. The git names keep working for scripts and agents.
func words(cmd string, args []string) (string, []string) {
	switch cmd {
	case "save":
		return "commit", args
	case "versions", "history":
		return "log", args
	case "compare":
		return "diff", args
	case "bring":
		return "merge", args
	case "cherry-pick":
		return "take", args
	case "revert":
		return "undo", args
	case "try": // try an idea: a new branch, switched to
		if len(args) > 0 {
			return "switch", append([]string{args[0], "-c"}, args[1:]...)
		}
		return "switch", args
	}
	return cmd, args
}

type config struct {
	File string `json:"file,omitempty"`
}

func loadConfig(r *repo.Repo) config {
	var c config
	b, _ := os.ReadFile(r.S.Path("config.json"))
	json.Unmarshal(b, &c)
	return c
}

func saveConfig(r *repo.Repo, c config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(r.S.Path("config.json"), b, 0o644)
}

// fileArg returns the .otio path from args or the remembered one.
func fileArg(r *repo.Repo, args []string) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	if c := loadConfig(r); c.File != "" {
		if filepath.IsAbs(c.File) {
			return c.File, nil
		}
		return filepath.Join(r.S.Root, c.File), nil
	}
	return "", errors.New("which timeline file? pass it, or run `vgit init cut.otio` or `vgit init cut.xml` once to remember it")
}

// parse splits flags from positionals in any order (vgit commit cut.otio -m x).
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for len(args) > 0 {
		fs.Parse(args)
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	return pos
}

func out(asJSON bool, v any, human func()) {
	if asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		e.Encode(v)
		return
	}
	human()
}

func run(cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	asJSON := fs.Bool("json", false, "machine-readable output")
	if cmd == "init" {
		pos := parse(fs, args)
		if len(pos) > 0 {
			if err := repo.ValidateTimelinePath(pos[0]); err != nil {
				return err
			}
		}
		r, err := repo.Init(".")
		if err != nil {
			return err
		}
		if len(pos) > 0 {
			abs, _ := filepath.Abs(pos[0])
			rel, err := filepath.Rel(r.S.Root, abs)
			if err != nil || strings.HasPrefix(rel, "..") {
				rel = abs
			}
			saveConfig(r, config{File: rel})
		}
		fmt.Println("initialized empty vgit repository in", r.S.Path())
		return nil
	}
	if cmd == "clone" {
		return cmdClone(fs, args)
	}
	if cmd == "doctor" {
		return cmdDoctor()
	}
	if cmd == "premiere" {
		return cmdPremiere(args)
	}
	if cmd == "mcp" {
		dir := fs.String("repo", ".", "project directory")
		if len(parse(fs, args)) != 0 {
			return errors.New("usage: vgit mcp [-repo folder]")
		}
		r, err := repo.Open(*dir)
		if err != nil {
			return err
		}
		return cmdMCP(r)
	}
	r, err := repo.Open(".")
	if err != nil {
		return err
	}
	switch cmd {
	case "policy":
		return cmdPolicy(r, fs, asJSON, args)
	case "push", "pull":
		return cmdTransfer(r, fs, args, cmd == "push")
	case "frame":
		return cmdFrame(r, fs, args)
	case "render":
		return cmdRender(r, fs, args)
	case "prepare-review":
		return cmdPrepareReview(r, fs, args)
	case "media":
		return cmdMedia(r, fs, asJSON, args)
	case "verify":
		return cmdVerify(r, fs, asJSON, args)
	case "preview":
		return cmdPreview(r, fs, args)
	case "attach":
		return cmdAttach(r, fs, args)
	case "changed":
		return cmdChanged(r, fs, asJSON, args)
	case "status":
		stat := fs.Bool("stat", false, "show summary without the individual changes")
		pos := parse(fs, args)
		f, err := fileArg(r, pos)
		if err != nil {
			return err
		}
		ch, err := r.Status(f)
		if err != nil {
			return err
		}
		b, c, _, _ := r.Head()
		result := map[string]any{"branch": b, "changes": ch}
		if *stat {
			result = map[string]any{"branch": b, "stats": tl.Stats(ch)}
		}
		out(*asJSON, result, func() {
			fmt.Printf("on branch %s\n", b)
			if c != nil && len(c.Conflicts) > 0 {
				fmt.Printf("%d unresolved conflicts (vgit conflicts)\n", len(c.Conflicts))
			}
			if len(ch) == 0 {
				fmt.Println("no changes since the last commit")
				return
			}
			fmt.Printf("%s\n", tl.Summarize(ch))
			if *stat {
				return
			}
			for _, x := range ch {
				fmt.Println("  " + x.Describe())
			}
		})
	case "commit":
		msg := fs.String("m", "", "message")
		fs.String("app-state", "", "editor-provided fingerprint of native render settings")
		allowEmpty := fs.Bool("allow-empty", false, "commit even if nothing changed")
		pos := parse(fs, args)
		f, err := fileArg(r, pos)
		if err != nil {
			return err
		}
		opts := repo.SaveOptions{AllowEmpty: *allowEmpty}
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "app-state" {
				state := f.Value.String()
				opts.AppState = &state
			}
		})
		saved, err := r.SaveOTIO(f, *msg, opts)
		if err != nil {
			return err
		}
		fmt.Printf("[%s %s] %s\n", saved.Branch, saved.Commit.Hash[:10], saved.Commit.Message)
		warnOffline(r, saved.Timeline)
	case "blame":
		return cmdBlame(r, fs, asJSON, args)
	case "log":
		n := fs.Int("n", 0, "max commits")
		item := fs.String("item", "", "show changes to a clip by its item ID")
		pos := parse(fs, args)
		rev := "HEAD"
		if len(pos) > 0 {
			rev = pos[0]
		}
		if *item != "" {
			history, err := r.ItemHistory(rev, tl.ItemID(*item), *n)
			if err != nil {
				return err
			}
			out(*asJSON, history, func() {
				for _, v := range history {
					printItemVersion(v)
				}
			})
			return nil
		}
		h, err := r.S.ResolveRev(rev)
		if err != nil {
			return err
		}
		cs, err := r.S.Log(h, *n)
		if err != nil {
			return err
		}
		names := refNames(r)
		type entry struct {
			Hash store.Hash `json:"hash"`
			*store.Commit
		}
		js := []entry{}
		for _, c := range cs {
			js = append(js, entry{c.Hash, c})
		}
		out(*asJSON, js, func() {
			for _, c := range cs {
				tag := ""
				if ns := names[c.Hash]; len(ns) > 0 {
					tag = " (" + strings.Join(ns, ", ") + ")"
				}
				merge := ""
				if len(c.Parents) > 1 {
					merge = " [merge]"
				}
				conf := ""
				if len(c.Conflicts) > 0 {
					conf = fmt.Sprintf(" [%d conflicts]", len(c.Conflicts))
				}
				fmt.Printf("%s%s%s%s %s  %s  %s\n", c.Hash[:10], tag, merge, conf, c.Time.Local().Format("2006-01-02 15:04"), c.Author, c.Message)
			}
		})
	case "show":
		pos := parse(fs, args)
		rev := "HEAD"
		if len(pos) > 0 {
			rev = pos[0]
		}
		t, c, err := r.Load(rev)
		if err != nil {
			return err
		}
		out(*asJSON, map[string]any{"commit": c, "hash": c.Hash, "timeline": t}, func() {
			fmt.Printf("commit %s\nauthor %s\ndate   %s\n\n    %s\n\n", c.Hash, c.Author, c.Time.Local().Format(time.RFC1123), c.Message)
			fmt.Printf("%q  %s  %d items  rate %s\n", t.Name, fmtSecs(t.Duration()), len(t.Items), t.Rate)
			sp := t.Derive()
			kids := map[tl.ItemID][]tl.ItemID{}
			for _, id := range t.SortedIDs() {
				if a := t.Items[id].Anchor; a != nil && a.Parent != "" {
					kids[a.Parent] = append(kids[a.Parent], id)
				}
			}
			for _, id := range t.Storyline {
				it := t.Items[id]
				fmt.Printf("  %8s  %-10s %-24s %s\n", fmtSecs(sp[id].Start), it.Kind, trunc(it.Name, 24), id)
				for _, ch := range kids[id] {
					x := t.Items[ch]
					fmt.Printf("  %8s    └ lane %-3d %-20s %s (%s)\n", fmtSecs(sp[ch].Start), x.Anchor.Lane, trunc(x.Name, 20), ch, x.Anchor.How)
				}
			}
			for _, id := range t.SortedIDs() {
				if a := t.Items[id].Anchor; a != nil && a.Parent == "" {
					fmt.Printf("  %8s  floating lane %d  %s %s\n", fmtSecs(sp[id].Start), a.Lane, trunc(t.Items[id].Name, 24), id)
				}
			}
			printConflicts(r, c)
		})
	case "diff":
		stat := fs.Bool("stat", false, "show summary without the individual changes")
		pos := parse(fs, args)
		a, b := "HEAD~1", "HEAD"
		if len(pos) == 1 {
			a, b = pos[0], "HEAD"
		} else if len(pos) >= 2 {
			a, b = pos[0], pos[1]
		}
		ta, ac, err := r.Load(a)
		if err != nil {
			return err
		}
		var tb *tl.Timeline
		var bc *store.Commit
		if ext := strings.ToLower(filepath.Ext(b)); ext == ".otio" || ext == ".xml" {
			tb, err = r.ReadOTIO(b)
		} else {
			tb, bc, err = r.Load(b)
		}
		if err != nil {
			return err
		}
		ch := repo.VersionDiff(ta, tb, ac, bc)
		if *stat {
			out(*asJSON, tl.Stats(ch), func() { fmt.Println(tl.Summarize(ch)) })
			return nil
		}
		out(*asJSON, ch, func() {
			fmt.Println(tl.Summarize(ch))
			for _, x := range ch {
				fmt.Printf("  %8s  %s\n", fmtSecs(x.At), x.Describe())
			}
		})
	case "branch":
		del := fs.String("d", "", "delete branch")
		pos := parse(fs, args)
		if *del != "" {
			return r.DeleteBranch(*del)
		}
		if len(pos) > 0 {
			from := "HEAD"
			if len(pos) > 1 {
				from = pos[1]
			}
			h, err := r.Branch(pos[0], from)
			if err != nil {
				return err
			}
			fmt.Printf("branch %s at %s\n", pos[0], h[:10])
			return nil
		}
		names, m, err := r.Branches()
		if err != nil {
			return err
		}
		cur, _, _ := r.S.Head()
		for _, n := range names {
			mark := "  "
			if n == cur {
				mark = "* "
			}
			fmt.Printf("%s%-30s %s\n", mark, n, m[n][:10])
		}
	case "switch":
		create := fs.Bool("c", false, "create the branch")
		pos := parse(fs, args)
		if len(pos) == 0 {
			return errors.New("switch to which branch?")
		}
		from := "HEAD"
		if len(pos) > 1 {
			from = pos[1]
		}
		if err := r.Switch(pos[0], *create, from); err != nil {
			return err
		}
		fmt.Printf("on branch %s (vgit checkout HEAD to open it in your editing app)\n", pos[0])
	case "checkout":
		force := fs.Bool("force", false, "overwrite unsaved changes in the file")
		pos := parse(fs, args)
		rev := "HEAD"
		if len(pos) > 0 {
			rev = pos[0]
		}
		f, err := fileArg(r, pos[min(1, len(pos)):])
		if err != nil {
			return err
		}
		if err := r.Export(rev, f, *force); err != nil {
			return err
		}
		fmt.Printf("wrote %s at %s - reopen/reimport it in your editing app\n", f, rev)
	case "take", "undo":
		msg := fs.String("m", "", "message")
		pos := parse(fs, args)
		if len(pos) == 0 {
			return fmt.Errorf("%s which version? (vgit versions lists them)", cmd)
		}
		var res *repo.MergeResult
		var err error
		if cmd == "take" {
			res, err = r.Take(pos[0], "", *msg)
		} else {
			res, err = r.Undo(pos[0], "", *msg)
		}
		if err != nil {
			return err
		}
		b, _, _, _ := r.Head()
		out(*asJSON, res, func() {
			verb := map[string]string{"take": "took", "undo": "undid"}[cmd]
			fmt.Printf("%s %s on %s -> %s: %s\n", verb, pos[0], b, res.Commit[:10], tl.Summarize(res.Changes))
			for _, w := range res.Warnings {
				printWarning(w)
			}
			if len(res.Conflicts) > 0 {
				fmt.Printf("%d conflicts: a clip changed since; the cut plays with what %s has now until you decide.\n", len(res.Conflicts), b)
				mt, _, _ := r.Load(string(res.Commit))
				for _, c := range res.Conflicts {
					fmt.Println("  " + describeConflict(mt, c))
				}
				fmt.Println("watch a side: vgit preview <id> ours|theirs   decide: vgit resolve <id> ours|theirs|base")
			}
		})
	case "merge":
		msg := fs.String("m", "", "message")
		preview := fs.Bool("preview", false, "prepare a playable result without changing any branch")
		reviewPath := fs.String("review", "", "JSON file from a merge preview to apply")
		choose := fs.String("choose", "", "with -preview: decide conflicts now, id=ours|theirs|base[,id=...]")
		pos := parse(fs, args)
		if len(pos) == 0 {
			return errors.New("merge which branch?")
		}
		if *preview && *reviewPath != "" {
			return errors.New("choose either -preview or -review")
		}
		if *choose != "" && !*preview {
			return errors.New("-choose goes with -preview: the choices become part of the review you then apply")
		}
		var res *repo.MergeResult
		var err error
		if *preview {
			choices := map[string]string{}
			for _, kv := range strings.Split(*choose, ",") {
				if kv = strings.TrimSpace(kv); kv == "" {
					continue
				}
				id, side, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("-choose %q: write conflict-id=ours, theirs or base", kv)
				}
				choices[strings.TrimSpace(id)] = strings.TrimSpace(side)
			}
			var plan *repo.MergePreview
			plan, err = r.PreviewMerge(pos[0], "", choices)
			if err == nil {
				out(*asJSON, plan, func() {
					fmt.Printf("preview %s: %s\n", plan.Commit, tl.Summarize(plan.Changes))
					fmt.Printf("Open the preview with vgit render %s -o preview.mp4.\n", plan.Commit)
					if n := len(plan.Review.Choices); n > 0 {
						fmt.Printf("Decided in this preview: %d; applying it saves them with the merge.\n", n)
					}
					if n := len(plan.Conflicts); n > 0 {
						fmt.Printf("Still to decide: %d (preview again with -choose id=ours|theirs|base, or resolve after applying)\n", n)
					}
				})
				return nil
			}
		} else if *reviewPath != "" {
			b, readErr := os.ReadFile(*reviewPath)
			if readErr != nil {
				return readErr
			}
			var plan repo.MergePreview
			if err := json.Unmarshal(b, &plan); err != nil {
				return err
			}
			res, err = r.MergeReviewed(pos[0], "", *msg, plan.Review)
		} else {
			res, err = r.Merge(pos[0], "", *msg)
		}
		if errors.Is(err, repo.ErrUpToDate) {
			if *preview && *asJSON {
				out(true, map[string]bool{"up_to_date": true}, nil)
			} else {
				fmt.Println("already up to date")
			}
			return nil
		}
		if err != nil {
			return err
		}
		out(*asJSON, res, func() {
			if res.FastForward {
				fmt.Printf("fast-forward to %s: %s\n", res.Commit[:10], tl.Summarize(res.Changes))
			} else {
				fmt.Printf("merged %s -> %s: %s\n", pos[0], res.Commit[:10], tl.Summarize(res.Changes))
			}
			for _, w := range res.Warnings {
				printWarning(w)
			}
			if len(res.Conflicts) > 0 {
				fmt.Printf("%d conflicts: the merged cut plays with your side's choices until you decide.\n", len(res.Conflicts))
				mt, _, _ := r.Load(string(res.Commit))
				for _, c := range res.Conflicts {
					fmt.Println("  " + describeConflict(mt, c))
				}
				fmt.Println("watch a side: vgit preview <id> ours|theirs   decide: vgit resolve <id> ours|theirs|base")
			}
		})
	case "conflicts":
		parse(fs, args)
		_, c, _, err := r.Head()
		if err != nil || c == nil {
			return err
		}
		out(*asJSON, c.Conflicts, func() {
			if len(c.Conflicts) == 0 {
				fmt.Println("no conflicts")
			}
			printConflicts(r, c)
		})
	case "resolve":
		pos := parse(fs, args)
		if len(pos) != 2 {
			return errors.New("usage: vgit resolve <id|all> <ours|theirs|base>")
		}
		h, left, err := r.Resolve("", pos[0], pos[1])
		if err != nil {
			return err
		}
		fmt.Printf("committed %s, %d conflicts left\n", h[:10], len(left))
	case "label":
		move := fs.Bool("move", false, "move an existing label")
		pos := parse(fs, args)
		if len(pos) == 0 {
			ls, _ := r.S.Refs("labels")
			var names []string
			for n := range ls {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				fmt.Printf("%-30s %s\n", n, ls[n][:10])
			}
			return nil
		}
		rev := "HEAD"
		if len(pos) > 1 {
			rev = pos[1]
		}
		return r.Label(pos[0], rev, *move)
	case "relink":
		pos := parse(fs, args)
		if len(pos) == 0 {
			return errors.New("relink: which folders should I search?")
		}
		var offline []tl.MediaID
		for _, id := range r.Media.IDs() {
			if _, err := r.Media.Locate(id); err != nil {
				offline = append(offline, id)
			}
		}
		// footage that versions use but this machine never registered (a clone)
		_, mediaIDs, err := r.S.Live()
		if err != nil {
			return err
		}
		seen := map[tl.MediaID]bool{}
		for _, id := range offline {
			seen[id] = true
		}
		var unknown []tl.MediaID
		for id := range mediaIDs {
			if !seen[id] && r.Media.Entry(id) == nil &&
				(strings.HasPrefix(string(id), "sha256:") || strings.HasPrefix(string(id), "s1:")) {
				unknown = append(unknown, id)
			}
		}
		if len(offline)+len(unknown) == 0 {
			fmt.Println("all footage is online")
			return nil
		}
		found, err := r.Media.Relink(offline, pos...)
		if err != nil {
			return err
		}
		if len(unknown) > 0 {
			more, err := r.Media.RelinkNew(unknown, pos...)
			if err != nil {
				return err
			}
			for id, p := range more {
				found[id] = p
			}
		}
		offline = append(offline, unknown...)
		if err := r.Media.Save(); err != nil {
			return err
		}
		fmt.Printf("relinked %d of %d offline files\n", len(found), len(offline))
		for id, p := range found {
			fmt.Printf("  %s -> %s\n", string(id)[:19], p)
		}
	case "proxies":
		px := media.NewProxies(r.S.Path("proxies"), r.Media, runtime.NumCPU()/2+1)
		t, _, err := r.Load("HEAD")
		if err != nil {
			return err
		}
		// long sources: only the windows this cut uses; everything else: the whole file
		wins := map[tl.MediaID]map[int64]bool{}
		for _, pc := range play.Pieces(t) {
			for _, l := range pc.Layers {
				pr, err := px.Probe(context.Background(), l.Media)
				if err != nil || pr.StillImage || !r.Media.Entry(l.Media).Windowed() {
					continue
				}
				at := play.FileTime(l.Src, pr).Float()
				if l.Dur.Float() <= media.MaxWinClip && at >= 0 && at < pr.Duration {
					if wins[l.Media] == nil {
						wins[l.Media] = map[int64]bool{}
					}
					wins[l.Media][media.Window(at)] = true
				}
			}
		}
		ids := r.Media.IDs()
		for i, id := range ids {
			start := time.Now()
			if _, err := px.Probe(context.Background(), id); err == nil && r.Media.Entry(id).Windowed() {
				var ks []int64
				for k := range wins[id] {
					ks = append(ks, k)
				}
				sort.Slice(ks, func(a, b int) bool { return ks[a] < ks[b] })
				for _, k := range ks {
					if err := px.EnsureWindow(context.Background(), id, k); err != nil {
						fmt.Printf("[%d/%d] %s window %d: %v\n", i+1, len(ids), string(id)[:19], k, err)
					}
				}
				fmt.Printf("[%d/%d] %s long source: %d window(s) of %.0fs ready in %v\n", i+1, len(ids), string(id)[:19], len(ks), media.WinLen, time.Since(start).Round(time.Millisecond))
				continue
			}
			if _, _, err := px.Ensure(context.Background(), id); err != nil {
				fmt.Printf("[%d/%d] %s: %v\n", i+1, len(ids), string(id)[:19], err)
				continue
			}
			fmt.Printf("[%d/%d] %s ready in %v\n", i+1, len(ids), string(id)[:19], time.Since(start).Round(time.Millisecond))
		}
		return r.Media.Save()
	case "serve":
		addr := fs.String("addr", "127.0.0.1:7878", "listen address")
		parse(fs, args)
		s := server.New(r, runtime.NumCPU()/2+1)
		srv := &http.Server{Addr: *addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		go func() { // full hashes in the background: sampled ids get checked without making anyone wait
			select { // not while the first requests come in: reading every byte competes for the disk
			case <-time.After(30 * time.Second):
			case <-ctx.Done():
				return
			}
			if _, problems := r.Media.VerifyFull(ctx, nil); len(problems) > 0 {
				for _, p := range problems {
					fmt.Fprintln(os.Stderr, "vgit: media problem:", p)
				}
			}
			r.Media.Save()
		}()
		go func() { // keep the playback cache bounded while serving
			max, err := parseSize(os.Getenv("VGIT_CACHE_MAX"))
			if os.Getenv("VGIT_CACHE_MAX") == "" || err != nil {
				max = 10 << 30
			}
			for t := time.NewTicker(10 * time.Minute); ; {
				play.TrimCache(r.S.Path("cache"), max)
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
				}
			}
		}()
		go func() {
			<-ctx.Done()
			sh, c := context.WithTimeout(context.Background(), 5*time.Second)
			defer c()
			srv.Shutdown(sh)
		}()
		fmt.Printf("vgit serving on http://%s  (play: /api/play/HEAD/index.m3u8)\n", *addr)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		s.Play.Proxies.Stop() // no half-built proxy left behind
		r.Media.Save()
	case "apply":
		branch := fs.String("branch", "", "branch to commit on")
		expect := fs.String("expect", "", "commit the edits were planned against")
		msg := fs.String("m", "", "message")
		parse(fs, args)
		if *branch == "" || *expect == "" {
			return errors.New("apply needs -branch and -expect (the commit you read)")
		}
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 32<<20))
		if err != nil {
			return err
		}
		var edits []tl.Edit
		d := json.NewDecoder(strings.NewReader(string(b)))
		d.DisallowUnknownFields()
		if err := d.Decode(&edits); err != nil {
			return fmt.Errorf("edits JSON: %w", err)
		}
		exp, err := r.S.ResolveRev(*expect)
		if err != nil {
			return err
		}
		h, ch, err := r.Apply(*branch, exp, edits, *msg)
		if err != nil {
			if errors.Is(err, store.ErrStale) {
				now, _ := r.S.Ref("heads/" + *branch)
				fmt.Fprintf(os.Stderr, "vgit: stale: %s moved to %s since %s; re-read it and retry\n", *branch, short(now), short(exp))
				os.Exit(3) // distinct code: re-read and retry
			}
			return err
		}
		out(*asJSON, map[string]any{"commit": h, "changes": ch}, func() {
			fmt.Printf("[%s %s] %s\n", *branch, h[:10], tl.Summarize(ch))
		})
	case "gc":
		cacheMax := fs.String("cache", "10GB", "largest the playback cache may be")
		grace := fs.Duration("grace", 14*24*time.Hour, "keep unreachable data younger than this")
		parse(fs, args)
		max, err := parseSize(*cacheMax)
		if err != nil {
			return err
		}
		n, freedObj, err := r.S.Prune(*grace)
		if err != nil {
			return err
		}
		na, freedAssets, err := r.PruneRenderAssets(*grace)
		if err != nil {
			return err
		}
		_, live, err := r.S.Live()
		if err != nil {
			return err
		}
		if err := r.LiveRenderMedia(live); err != nil {
			return err
		}
		px := media.NewProxies(r.S.Path("proxies"), r.Media, 1)
		keep := map[string]bool{} // by key: whole-file proxies and every window of a live media id
		for id := range live {
			keep[media.ProxyKey(id)] = true
		}
		var np int
		var freedPx int64
		es, _ := os.ReadDir(px.Dir)
		for _, e := range es {
			fi, err := e.Info()
			if err != nil || e.IsDir() {
				continue
			}
			stale := strings.Contains(e.Name(), ".part") && time.Since(fi.ModTime()) > time.Hour // a build that died
			if !stale && (keep[strings.SplitN(e.Name(), ".", 2)[0]] || time.Since(fi.ModTime()) < *grace) {
				continue
			}
			if os.Remove(filepath.Join(px.Dir, e.Name())) == nil {
				np++
				freedPx += fi.Size()
			}
		}
		freedCache, err := play.TrimCache(r.S.Path("cache"), max)
		if err != nil {
			return err
		}
		fmt.Printf("freed %s: %d unreachable objects (%s), %d unused app renders (%s), %d unused proxies (%s), playback cache (%s, now at most %s)\n",
			human(freedObj+freedAssets+freedPx+freedCache), n, human(freedObj), na, human(freedAssets), np, human(freedPx), human(freedCache), *cacheMax)
	case "fsck":
		n, bad := 0, 0
		trees := map[store.Hash]bool{}
		err := r.S.Reachable(func(c *store.Commit) bool {
			n++
			if trees[c.Tree] {
				return false
			}
			trees[c.Tree] = true
			if _, err := r.S.ReadTree(c.Tree); err != nil {
				bad++
				fmt.Printf("commit %s: %v\n", c.Hash[:10], err)
			}
			return false
		})
		if err != nil {
			return err
		}
		if bad > 0 {
			return fmt.Errorf("%d of %d commits damaged", bad, n)
		}
		renders := map[tl.MediaID]bool{}
		if err := r.LiveRenderMedia(renders); err != nil {
			return err
		}
		for id := range renders {
			if media.IsRenderAsset(id) {
				if err := r.Media.VerifyRenderAsset(id); err != nil {
					return err
				}
			}
		}
		fmt.Printf("ok: %d commits, %d versions, all objects verified\n", n, len(trees))
	default:
		return fmt.Errorf("unknown command %q (vgit help)", cmd)
	}
	return nil
}

func refNames(r *repo.Repo) map[store.Hash][]string {
	m := map[store.Hash][]string{}
	hs, _ := r.S.Refs("heads")
	for n, h := range hs {
		m[h] = append(m[h], n)
	}
	ls, _ := r.S.Refs("labels")
	for n, h := range ls {
		m[h] = append(m[h], "label:"+n)
	}
	for _, v := range m {
		sort.Strings(v)
	}
	return m
}

func warnOffline(r *repo.Repo, t *tl.Timeline) {
	n := 0
	for id := range t.Media {
		if _, err := r.Media.Locate(id); err != nil {
			n++
		}
	}
	if n > 0 {
		fmt.Printf("note: %d media files are offline; they play from proxies if built, else a red slate, until `vgit relink <folder>`\n", n)
	}
}

func printConflicts(r *repo.Repo, c *store.Commit) {
	var t *tl.Timeline
	if r != nil {
		t, _ = r.S.ReadTree(c.Tree)
	}
	for _, x := range c.Conflicts {
		fmt.Println("  " + describeConflict(t, x))
	}
	if len(c.Conflicts) > 0 {
		fmt.Println("  watch a side before choosing: vgit preview <id> ours|theirs|base")
	}
	for _, w := range c.Warnings {
		printWarning(w)
	}
}

// niceVal shows a conflict value the way an editor reads it: times in seconds.
func niceVal(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if r, err := tl.ParseRat(s); err == nil {
			return fmt.Sprintf("%.3fs", r.Float())
		}
		return trunc(strconv.Quote(s), 30)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "(none)"
	}
	return trunc(string(raw), 30)
}

var fieldWords = map[string]string{"in": "in point", "out": "out point", "name": "name", "media": "footage", "anchor": "attachment", "rate": "frame rate"}

func describeConflict(t *tl.Timeline, c tl.Conflict) string {
	id := c.ID
	if len(id) > 8 {
		id = id[:8]
	}
	item := string(c.Item)
	if t != nil && t.Items[c.Item] != nil && t.Items[c.Item].Name != "" {
		item = fmt.Sprintf("%q", t.Items[c.Item].Name)
	}
	field := c.Field
	if w, ok := fieldWords[field]; ok {
		field = w
	}
	c.Item = tl.ItemID(item)
	switch c.Kind {
	case "same_cell":
		return fmt.Sprintf("%s  %s: both changed its %s (yours %s, theirs %s, before both %s)", id, item, field, niceVal(c.Ours), niceVal(c.Theirs), niceVal(c.Base))
	case "delete_vs_modify":
		return fmt.Sprintf("%s  %s: deleted on one side, changed on the other", id, c.Item)
	case "divergent_move":
		return fmt.Sprintf("%s  %s: moved to different places", id, c.Item)
	case "orphan":
		return fmt.Sprintf("%s  %s: its parent clip was deleted; it now floats where it was", id, c.Item)
	case "anchor_out_of_range":
		return fmt.Sprintf("%s  %s: the clip it is attached to was trimmed past it", id, c.Item)
	case "invalid_combination":
		return fmt.Sprintf("%s  %s: both edits together leave nothing of the clip", id, c.Item)
	case "meta":
		return fmt.Sprintf("%s  timeline %s changed on both sides", id, c.Field)
	}
	return fmt.Sprintf("%s  %s %s %s", id, c.Kind, c.Item, c.Field)
}

func printWarning(w tl.SyncWarning) {
	if w.Lost {
		fmt.Printf("  sync: %s was lined up with footage that the other branch removed (at %s)\n", w.Item, fmtSecs(w.At))
		return
	}
	fmt.Printf("  sync: %s (floating, placed on %s) is now %s off the moment it was lined up with\n", w.Item, w.Side, fmtSecs(w.Drift))
}

func fmtSecs(r tl.Rat) string {
	f := r.Float()
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	m := int(f) / 60
	return fmt.Sprintf("%s%d:%06.3f", sign, m, f-float64(m*60))
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func parseSize(s string) (int64, error) {
	units := []struct {
		suf string
		n   int64
	}{{"TB", 1 << 40}, {"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"B", 1}}
	u := strings.ToUpper(strings.TrimSpace(s))
	for _, x := range units {
		if strings.HasSuffix(u, x.suf) {
			var f float64
			if _, err := fmt.Sscan(strings.TrimSuffix(u, x.suf), &f); err != nil || f < 0 {
				break
			}
			return int64(f * float64(x.n)), nil
		}
	}
	var n int64
	if _, err := fmt.Sscan(u, &n); err != nil || n < 0 {
		return 0, fmt.Errorf("bad size %q (try 10GB)", s)
	}
	return n, nil
}

func human(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	}
	return fmt.Sprintf("%d B", b)
}

func short(h store.Hash) string {
	if len(h) > 10 {
		return string(h[:10])
	}
	return string(h)
}
