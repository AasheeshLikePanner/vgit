package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderRefusesIncompleteOfflinePieces(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	source := filepath.Join(dir, "clip.mp4")
	moved := filepath.Join(dir, "clip.offline.mp4")
	ff(t, "-f", "lavfi", "-i", "color=red:s=64x64:r=25:d=1", "-c:v", "libx264", source)
	if err := os.WriteFile(filepath.Join(dir, "cut.otio"), timeline(track("V1", "Video", clip("clip", "clip.mp4", 0, 25))), 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("save", "-m", "Offline export test")
	before := s.vgit("log", "-json")
	if err := os.Rename(source, moved); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "final.mp4")
	const sentinel = "existing output must not be touched"
	if err := os.WriteFile(out, []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, err := s.try("render", "-o", out); err == nil || !strings.Contains(msg, "offline footage") || !strings.Contains(msg, "ready 0/1 pieces (1 unavailable)") {
		t.Fatalf("incomplete export should refuse, got %s (%v)", msg, err)
	}
	if b, err := os.ReadFile(out); err != nil || string(b) != sentinel {
		t.Fatalf("incomplete export modified the existing destination: %v", err)
	}
	newName := filepath.Join(dir, "new.mp4")
	if msg, err := s.try("render", "-o", newName); err == nil || !strings.Contains(msg, "offline footage") || !strings.Contains(msg, "ready 0/1 pieces (1 unavailable)") {
		t.Fatalf("reused partial cache should also refuse, got %s (%v)", msg, err)
	}
	if _, err := os.Stat(newName); !os.IsNotExist(err) {
		t.Fatalf("incomplete export created a new destination: %v", err)
	}
	if err := os.Rename(moved, source); err != nil {
		t.Fatal(err)
	}
	if msg := s.vgit("render", "-o", newName); !strings.Contains(msg, "ready 1/1 pieces") || strings.Contains(msg, "unavailable") {
		t.Fatalf("complete render reported incorrect progress: %s", msg)
	}
	b, err := os.ReadFile(newName)
	if err != nil || len(b) < 64 || string(b[4:8]) != "ftyp" {
		t.Fatalf("restored source should render an MP4: %v", err)
	}
	if before != s.vgit("log", "-json") {
		t.Fatal("export modified VGit history")
	}
}
