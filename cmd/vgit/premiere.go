package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AasheeshLikePanner/vgit/xmeml"
)

const premiereUsage = `usage: vgit premiere <command>
  inspect cut.xml [-json]                    inspect Final Cut Pro XML interchange
  snapshot-project | restore-project | verify-project   keep exact native .prproj bytes
  preview-sequence | preview-overlay         render bounded XML review previews
  pin-render | verify-render | attach-verified          record and check render evidence
  help scratch-controls                     list eligible offline edits to a disposable native file
`

const scratchControlsHelp = `Find a supported saved control without editing your Premiere project

From the root of the matching VGit source checkout, with Python 3.9+:
  python3 scripts/premiere-list-scratch-controls.py "/path/to/project.prproj"

This command only reads the file. The JSON lists the sequence, track, clip (if
applicable), parameter and raw saved value. No rows means no supported target
was found, not that there are no effects. This source tool is not bundled in
the standalone CLI ZIP. No Adobe app or pip packages are needed. The project does
not need to be in a VGit repository.

To prepare an edit, independently check the file's SHA-256, then pass it with
--reviewed-sha256. Choose one control and a NEW sibling VGit-scratch-*.prproj;
the report supplies separate edit and read-only verification argument templates.
Read docs/premiere-scratch-controls.md for the workflow and field meanings.
These are saved-file experiments, not editable XML interchange, an Adobe reopen
test, or evidence that the project renders correctly.
`

func cmdPremiere(args []string) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h")) {
		fmt.Print(premiereUsage)
		return nil
	}
	if args[0] == "help" && len(args) == 2 && args[1] == "scratch-controls" {
		fmt.Print(scratchControlsHelp)
		return nil
	}
	if len(args) > 0 {
		switch args[0] {
		case "snapshot-project", "restore-project", "verify-project":
			return cmdPremiereSnapshot(args[1:], args[0])
		case "preview-sequence":
			return cmdPremiereSequenceReview(args[1:])
		case "preview-overlay":
			return cmdPremiereOverlayPreview(args[1:])
		case "pin-render":
			return cmdPinRender(args[1:])
		case "verify-render":
			return cmdVerifyRender(args[1:])
		case "attach-verified":
			return cmdAttachVerifiedRender(args[1:])
		}
	}

	if args[0] != "inspect" {
		return errors.New(strings.TrimSpace(premiereUsage))
	}
	var path string
	asJSON := false
	for _, arg := range args[1:] {
		switch arg {
		case "-json", "--json", "-json=true", "--json=true":
			asJSON = true
		case "-json=false", "--json=false":
			asJSON = false
		default:
			if path != "" || strings.HasPrefix(arg, "-") {
				return errors.New(strings.TrimSpace(premiereUsage))
			}
			path = arg
		}
	}
	if path == "" {
		return errors.New(strings.TrimSpace(premiereUsage))
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".xml":
		// This inspector specifically covers Final Cut Pro XML exported by Premiere.
	case ".otio":
		return errors.New("this is OpenTimelineIO interchange (.otio); use vgit status cut.otio in your repository. Premiere inspect checks Final Cut Pro XML (.xml), not Premiere-native effects")
	case ".prproj":
		return errors.New("this is a native Premiere project (.prproj), not editable interchange; use vgit premiere snapshot-project for exact local backup, or export Final Cut Pro XML (.xml) to inspect the cut. For the source-only read-only control finder, run vgit premiere help scratch-controls")
	default:
		return errors.New("export the Premiere sequence as Final Cut Pro XML (.xml) before inspecting it")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	const limit = 64 * 1024 * 1024
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if len(b) > limit {
		return errors.New("Premiere XML exceeds 64 MiB; export a shorter sequence")
	}
	result, err := xmeml.Inspect(b)
	if err != nil {
		return err
	}
	out(asJSON, result, func() {
		fmt.Printf("%q: %s fps, %d declared frames, %d video and %d audio tracks, %d clips (%d disabled)\n",
			result.Sequence, result.FrameRate, result.DeclaredFrames, result.VideoTracks, result.AudioTracks, result.Clips, result.DisabledClips)
		if result.Compatible {
			fmt.Println("Supported XML cuts.")
		} else {
			fmt.Println("Not safe to import as a VGit cut:")
			for _, issue := range result.Blockers {
				fmt.Println("  " + issue.String())
			}
		}
		fmt.Println(result.Scope)
		counts := map[string]int{}
		for _, feature := range result.Features {
			counts[feature.Category]++
		}
		if len(counts) > 0 {
			var inventory []string
			for category, count := range counts {
				inventory = append(inventory, fmt.Sprintf("%s (%d)", category, count))
			}
			sort.Strings(inventory)
			fmt.Printf("XML inventory: %s. Use -json for locations and handling.\n", strings.Join(inventory, ", "))
		}
	})
	return nil
}
