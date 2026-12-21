package e2e

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPremiereAmbiguousSaveLeavesHistoryUntouched(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	xml := func(starts ...int) []byte {
		var text strings.Builder
		text.WriteString(`<xmeml version="4"><sequence><name>Reused take</name><duration>100</duration>
			<rate><timebase>25</timebase></rate><media><video><track>`)
		for i, start := range starts {
			fmt.Fprintf(&text, `<clipitem id="clipitem-%d"><name>Take</name><start>%d</start><end>%d</end>
				<in>0</in><out>20</out><file id="source"><pathurl>file:///take.mov</pathurl>
				<duration>200</duration></file></clipitem>`, i+1, start, start+20)
		}
		text.WriteString(`</track></video></media></sequence></xmeml>`)
		return []byte(text.String())
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("original.xml", xml(10, 50))
	s.vgit("init", "original.xml")
	s.vgit("save")
	before := s.vgit("log", "-json")
	ambiguous := xml(30)
	write("ambiguous.xml", ambiguous)
	if out, err := s.try("save", "ambiguous.xml"); err == nil || !strings.Contains(out, "ambiguous clip identity") {
		t.Fatalf("save of a moved repeated clip should refuse rather than guessing: %v\n%s", err, out)
	}
	if after := s.vgit("log", "-json"); after != before {
		t.Fatal("refused import changed branch history")
	}
	if after, err := os.ReadFile(filepath.Join(dir, "ambiguous.xml")); err != nil || !bytes.Equal(after, ambiguous) {
		t.Fatalf("refused import rewrote XML: %v", err)
	}
}
