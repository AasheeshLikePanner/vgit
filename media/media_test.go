package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func ffmpeg(t *testing.T, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	out, err := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
}

func clip(t *testing.T, p string, secs string) {
	ffmpeg(t, "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=25:duration="+secs,
		"-f", "lavfi", "-i", "sine=frequency=440:duration="+secs, "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "aac", "-shortest", p)
}

func TestHashIdentityAndCache(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a.bin"), filepath.Join(d, "b.bin")
	os.WriteFile(a, []byte("same bytes"), 0o644)
	os.WriteFile(b, []byte("same bytes"), 0o644)
	r, _ := OpenRegistry(filepath.Join(d, "media.json"))
	ia, ib := r.ID("file://"+a), r.ID(b)
	if ia != ib || !strings.HasPrefix(string(ia), "s1:") {
		t.Fatalf("same content, different ids: %s %s", ia, ib)
	}
	if len(r.Entries[ia].Paths) != 2 {
		t.Fatal("both paths should be known")
	}
	os.WriteFile(a, []byte("other bytes"), 0o644) // same size, new content
	if r.ID(a) == ia {
		t.Fatal("changed file kept its old id")
	}
	if !strings.HasPrefix(string(r.ID(filepath.Join(d, "nope.mov"))), "path:") {
		t.Fatal("missing file should get a path: id")
	}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r2, err := OpenRegistry(filepath.Join(d, "media.json"))
	if err != nil || r2.ID(b) != ib {
		t.Fatal("registry did not persist")
	}
	os.WriteFile(filepath.Join(d, "bad.json"), []byte("{"), 0o644)
	if _, err := OpenRegistry(filepath.Join(d, "bad.json")); err == nil {
		t.Fatal("corrupt registry accepted")
	}
}

func TestRelinkRejectsLookalikes(t *testing.T) {
	d := t.TempDir()
	orig := filepath.Join(d, "shoot", "A001.mov")
	os.MkdirAll(filepath.Dir(orig), 0o755)
	big := make([]byte, 3<<20)
	for i := range big {
		big[i] = byte(i * 7)
	}
	os.WriteFile(orig, big, 0o644)
	r, _ := OpenRegistry(filepath.Join(d, "m.json"))
	id := r.ID(orig)
	if p, err := r.Locate(id); err != nil || p != orig {
		t.Fatal(err)
	}
	// drive renamed
	moved := filepath.Join(d, "drive2", "Footage", "A001.mov")
	os.MkdirAll(filepath.Dir(moved), 0o755)
	os.Rename(orig, moved)
	if _, err := r.Locate(id); err == nil {
		t.Fatal("moved file still located at old path")
	}
	// decoy: same name, same size, same first and last MiB, different middle
	decoy := filepath.Join(d, "drive3", "A001.mov")
	os.MkdirAll(filepath.Dir(decoy), 0o755)
	bad := append([]byte(nil), big...)
	bad[len(bad)/2] ^= 0xff
	os.WriteFile(decoy, bad, 0o644)
	found, err := r.Relink([]tl.MediaID{id}, filepath.Join(d, "drive3"))
	if err != nil || len(found) != 0 {
		t.Fatalf("decoy accepted: %v", found)
	}
	found, _ = r.Relink([]tl.MediaID{id}, d)
	if found[id] != moved {
		t.Fatalf("relink: %v", found)
	}
	if p, err := r.Locate(id); err != nil || p != moved {
		t.Fatal("locate after relink", err)
	}
	// file edited in place (same size, new bytes): locate must refuse it
	os.WriteFile(moved, bad, 0o644)
	if _, err := r.Locate(id); err == nil {
		t.Fatal("edited file accepted as the original")
	}
}

func TestProxiesAllIntraAndShared(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "clip.mp4")
	clip(t, src, "2")
	r, _ := OpenRegistry(filepath.Join(d, "m.json"))
	id := r.ID(src)
	px := NewProxies(filepath.Join(d, "proxies"), r, 2)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := px.Ensure(context.Background(), id); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	v, a, err := px.Ensure(context.Background(), id)
	if err != nil || v == "" || a == "" {
		t.Fatal(v, a, err)
	}
	out, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=height,nb_frames",
		"-of", "csv=p=0", v).Output()
	if strings.TrimSpace(string(out)) != "540,50" {
		t.Fatalf("proxy stream: %q", out)
	}
	keys, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0", "-skip_frame", "nokey", "-count_frames",
		"-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", v).Output()
	if strings.TrimSpace(string(keys)) != "50" {
		t.Fatalf("proxy should be all keyframes, got %q of 50", keys)
	}
	left, _ := filepath.Glob(filepath.Join(d, "proxies", "*.part*"))
	if len(left) != 0 {
		t.Fatal("temp files left", left)
	}
}

func TestProbeStillAndSilent(t *testing.T) {
	d := t.TempDir()
	png := filepath.Join(d, "logo.png")
	ffmpeg(t, "-f", "lavfi", "-i", "color=c=red:size=320x240", "-frames:v", "1", png)
	pr, err := ProbeFile(context.Background(), png)
	if err != nil || !pr.StillImage || pr.Audio {
		t.Fatalf("%+v %v", pr, err)
	}
	wav := filepath.Join(d, "vo.wav")
	ffmpeg(t, "-f", "lavfi", "-i", "sine=duration=1", wav)
	pr, err = ProbeFile(context.Background(), wav)
	if err != nil || pr.Video || !pr.Audio {
		t.Fatalf("%+v %v", pr, err)
	}
	r, _ := OpenRegistry(filepath.Join(d, "m.json"))
	px := NewProxies(filepath.Join(d, "px"), r, 1)
	v, a, err := px.Ensure(context.Background(), r.ID(png))
	if err != nil || v == "" || a != "" {
		t.Fatal("still proxy", v, a, err)
	}
	if _, err := ProbeFile(context.Background(), filepath.Join(d, "missing.mov")); err == nil {
		t.Fatal("probe of missing file")
	}
	os.WriteFile(filepath.Join(d, "junk.mov"), []byte("not video"), 0o644)
	if _, _, err := px.Ensure(context.Background(), r.ID(filepath.Join(d, "junk.mov"))); err == nil {
		t.Fatal("junk file produced a proxy")
	}
}

// Big files are identified by sampled blocks. A change inside a sampled block
// changes the id; VerifyFull catches two different files that sampling took for
// one; a repository with old full-hash ids keeps them.
func TestSampledIdentity(t *testing.T) {
	d := t.TempDir()
	big := make([]byte, 40<<20) // over the 32 MiB whole-file threshold
	for i := range big {
		big[i] = byte(i * 7 % 251)
	}
	a, b, c := filepath.Join(d, "a.mov"), filepath.Join(d, "b.mov"), filepath.Join(d, "c.mov")
	os.WriteFile(a, big, 0o644)
	big2 := append([]byte(nil), big...)
	big2[0] ^= 1 // inside the first sampled block
	os.WriteFile(b, big2, 0o644)
	ia, _, _ := SampleID(a)
	ib, _, _ := SampleID(b)
	if ia == ib || !strings.HasPrefix(string(ia), "s1:") {
		t.Fatalf("a change in a sampled block must change the id: %s %s", ia, ib)
	}
	big3 := append([]byte(nil), big...)
	big3[1<<20+1000] ^= 1 // just after the first 1 MiB block, before the second: between samples
	os.WriteFile(c, big3, 0o644)
	ic, _, _ := SampleID(c)
	if ic != ia {
		t.Fatalf("a change between samples should not change the sampled id")
	}
	r, _ := OpenRegistry(filepath.Join(d, "media.json"))
	r.ID(a)
	r.ID(c)
	n, problems := r.VerifyFull(context.Background(), nil)
	if n != 2 || len(problems) != 1 || !strings.Contains(problems[0], "share id") {
		t.Fatalf("collision not reported: checked %d, %v", n, problems)
	}

	// an old repository: the file was registered under its full sha256 id
	old, _ := OpenRegistry(filepath.Join(d, "old.json"))
	full, size, _ := HashFile(a)
	q, _, _ := QuickHash(a)
	old.Entries[full] = &Entry{ID: full, Size: size, Quick: q}
	if got := old.ID(a); got != full {
		t.Fatalf("old full-hash id not kept: %s want %s", got, full)
	}
}
