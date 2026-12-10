package otio

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// TestCorpus runs every .otio file under $VGIT_OTIO_CORPUS through import,
// export and re-import, and reports each file that fails or changes. Point it
// at timelines collected from real tools:  VGIT_OTIO_CORPUS=~/otio go test ./otio -run Corpus -v
func TestCorpus(t *testing.T) {
	dir := os.Getenv("VGIT_OTIO_CORPUS")
	if dir == "" {
		t.Skip("set VGIT_OTIO_CORPUS to a folder of .otio files")
	}
	var files []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".otio") {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	fails := map[string][]string{}
	ok := 0
	for _, f := range files {
		data, _ := os.ReadFile(f)
		name := filepath.Base(f)
		a, err := Import(data, nil, nil)
		if err != nil {
			fails["import: "+trimErr(err.Error())] = append(fails["import: "+trimErr(err.Error())], name)
			continue
		}
		out, err := Export(a)
		if err != nil {
			fails["export: "+trimErr(err.Error())] = append(fails["export: "+trimErr(err.Error())], name)
			continue
		}
		b, err := Import(out, a, nil)
		if err != nil {
			fails["re-import: "+trimErr(err.Error())] = append(fails["re-import: "+trimErr(err.Error())], name)
			continue
		}
		if ch := tl.Diff(a, b); len(ch) > 0 {
			k := "round trip changed: " + tl.Summarize(ch)
			if testing.Verbose() {
				for _, c := range ch[:min(3, len(ch))] {
					t.Logf("  %s: %s %s %s: %s -> %s", name, c.Kind, c.Item, c.Field, trunc(string(c.Old)), trunc(string(c.New)))
				}
			}
			fails[k] = append(fails[k], name)
			continue
		}
		if c0, c1 := bytes.Count(data, []byte(`"Transition.`)), bytes.Count(out, []byte(`"Transition.`)); c1 < c0 {
			fails["transitions lost"] = append(fails["transitions lost"], name)
			continue
		}
		ok++
	}
	t.Logf("%d of %d files round-trip unchanged", ok, len(files))
	var keys []string
	for k := range fails {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(fails[keys[i]]) > len(fails[keys[j]]) })
	for _, k := range keys {
		t.Errorf("%3d  %s   e.g. %s", len(fails[k]), k, fails[k][0])
	}
}

// trimErr groups similar errors: drop track/item numbers and quoted names.
func trimErr(s string) string {
	var b strings.Builder
	skip := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			if !skip {
				b.WriteByte('#')
			}
			skip = true
			continue
		}
		skip = false
		b.WriteRune(r)
	}
	if len(b.String()) > 110 {
		return b.String()[:110]
	}
	return b.String()
}

func trunc(s string) string {
	if len(s) > 90 {
		return s[:90] + "…"
	}
	return s
}
