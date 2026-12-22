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

func cmdPremiere(args []string) error {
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
	const usage = "usage: vgit premiere inspect cut.xml [-json] | snapshot-project <full-rev> ... | restore-project <full-rev> ... | verify-project <full-rev> ... | preview-overlay cut.xml ... | pin-render <full-commit> ... | verify-render <pin.json> ... | attach-verified <pin.json> ..."
	if len(args) == 0 || args[0] != "inspect" {
		return errors.New(usage)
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
				return errors.New(usage)
			}
			path = arg
		}
	}
	if path == "" {
		return errors.New(usage)
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".xml":
		// This inspector specifically covers Final Cut Pro XML exported by Premiere.
	case ".otio":
		return errors.New("this is OpenTimelineIO interchange (.otio); use vgit status cut.otio in your repository. Premiere inspect checks Final Cut Pro XML (.xml), not Premiere-native effects")
	case ".prproj":
		return errors.New("this is a native Premiere project (.prproj), not editable interchange; use vgit premiere snapshot-project for exact local backup, or export Final Cut Pro XML (.xml) to inspect the cut")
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
