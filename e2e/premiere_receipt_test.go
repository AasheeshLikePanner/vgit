package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPremiereReviewReceiptValidatesBytesAndTimeline(t *testing.T) {
	s := sh{t, t.TempDir()}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// These are operator artifacts in a CLI test, not a native Adobe project
	// or actual encoder preset. The receipt expressly does not authenticate them.
	project := "placeholder for a native project copy"
	preset := "placeholder for a Premiere encoder preset"
	raw := `<xmeml version="4"><sequence><name>Receipt</name><duration>30</duration>
<rate><timebase>30</timebase><ntsc>TRUE</ntsc></rate><media><video><track>
<clipitem id="v"><name>First</name><start>0</start><end>30</end><in>0</in><out>30</out>
<file id="f"><pathurl>file:///not-opened-for-receipt.mov</pathurl><duration>100</duration></file>
</clipitem></track></video></media></sequence></xmeml>`
	write("copy.prproj", project)
	write("review.epr", preset)
	write("cut.xml", raw)
	s.vgit("init", "cut.xml")
	s.vgit("save", "-m", "pinned before render")
	var history []struct {
		Hash string `json:"hash"`
	}
	if out := s.vgit("log", "-json"); json.Unmarshal([]byte(out), &history) != nil || len(history) != 1 || len(history[0].Hash) != 64 {
		t.Fatalf("could not get exact commit: %s", out)
	}
	commit := history[0].Hash
	in := []string{"-project", "copy.prproj", "-preset", "review.epr", "-interchange", "cut.xml"}
	pinArgs := append([]string{"premiere", "pin-render", commit, "-sequence-guid", "operator-sequence-id", "-premiere-version", "26.2",
		"-width", "64", "-height", "48", "-audio-channels", "1", "-audio-rate", "48000"}, in...)
	pin := s.vgit(pinArgs...)
	write("pin.json", pin)
	baseVerify := append([]string{"premiere", "verify-render", "pin.json"}, in...)
	verify := func(output string) []string { return append(append([]string{}, baseVerify...), "-output", output) }
	negative := func(args []string, want string) {
		t.Helper()
		if out, err := s.try(args...); err == nil || !strings.Contains(out, want) {
			t.Fatalf("%v: expected %q, got %v\n%s", args, want, err, out)
		}
	}
	short := append([]string{}, pinArgs...)
	short[2] = commit[:12]
	negative(short, "complete 64-character")
	makeReview := func(name, size, fps, dur string, audio bool) {
		t.Helper()
		args := []string{"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=s=%s:r=%s", size, fps)}
		if audio {
			args = append(args, "-f", "lavfi", "-i", "sine=r=48000", "-c:a", "aac")
		}
		args = append(args, "-t", dur, "-c:v", "libx264", filepath.Join(s.dir, name))
		ff(t, args...)
	}
	makeReview("review.mp4", "64x48", "30000/1001", "1.001", true)
	makeReview("wrong-rate.mp4", "64x48", "30", "1.001", true)
	makeReview("wrong-size.mp4", "80x64", "30000/1001", "1.001", true)
	makeReview("silent.mp4", "64x48", "30000/1001", "1.001", false)
	makeReview("short.mp4", "64x48", "30000/1001", "0.8", true)
	negative(verify("wrong-rate.mp4"), "average frame rate")
	negative(verify("wrong-size.mp4"), "dimensions")
	negative(verify("silent.mp4"), "expected audio mix is missing")
	negative(verify("short.mp4"), "wrong frame count or incomplete render")
	expectBytes, err := os.ReadFile(filepath.Join(s.dir, "review.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	write("truncated.mp4", string(expectBytes[:len(expectBytes)/2]))
	negative(verify("truncated.mp4"), "ffprobe reported errors")
	write("copy.prproj", project+" changed without changing length of the edit")
	negative(verify("review.mp4"), "native project copy differs")
	write("copy.prproj", project)
	write("review.epr", preset+" changed")
	negative(verify("review.mp4"), "encoder preset differs")
	write("review.epr", preset)
	write("cut.xml", strings.ReplaceAll(raw, "<name>First</name>", "<name>Other</name>"))
	negative(verify("review.mp4"), "interchange does not match")
	s.vgit("save", "-m", "a later edit of the same length")
	write("cut.xml", raw+"\n")
	negative(verify("review.mp4"), "interchange differs from the pinned bytes")
	write("cut.xml", raw)
	before := s.vgit("log", "-json")
	var got struct {
		Pin    struct{ Commit string }
		Render struct {
			SHA256 string
			Bytes  int
		}
		Measured struct {
			Rate    string `json:"frame_rate"`
			Frames  int    `json:"frames"`
			AudioHz int    `json:"audio_sample_rate"`
		} `json:"measured_output"`
		Attached   bool   `json:"attached"`
		Provenance string `json:"encoder_provenance"`
		Fidelity   string `json:"visual_audio_fidelity"`
	}
	out := s.vgit(verify("review.mp4")...)
	sum := sha256.Sum256(expectBytes)
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Pin.Commit != commit ||
		got.Measured.Frames != 30 || got.Measured.Rate != "30000/1001" || got.Measured.AudioHz != 48000 ||
		got.Render.Bytes != len(expectBytes) || got.Render.SHA256 != hex.EncodeToString(sum[:]) ||
		got.Attached || got.Provenance != "operator_declared_not_verified" || got.Fidelity != "not_checked_against_native_sequence" {
		t.Fatalf("false or incomplete verification result: %v\n%s", err, out)
	}
	if before != s.vgit("log", "-json") {
		t.Fatal("receipt moved the saved branch")
	}
	if _, err := os.Stat(filepath.Join(s.dir, ".vgit", "renders", commit+".json")); !os.IsNotExist(err) {
		t.Fatalf("receipt wrote an attachment: %v", err)
	}
	if actual, err := os.ReadFile(filepath.Join(s.dir, "review.mp4")); err != nil || !bytes.Equal(actual, expectBytes) {
		t.Fatalf("receipt changed the render: %v", err)
	}
	withoutCut := append([]string{}, pinArgs[:len(pinArgs)-2]...)
	write("render-only-pin.json", s.vgit(withoutCut...))
	b := s.vgit("premiere", "verify-render", "render-only-pin.json", "-project", "copy.prproj",
		"-preset", "review.epr", "-output", "review.mp4")
	if !strings.Contains(b, `"interchange_status": "not_provided"`) {
		t.Fatalf("render-only verification implied editorial equivalence: %s", b)
	}
	write("render-only-audit.json", b)
	negative([]string{"premiere", "attach-verified", "render-only-pin.json", "-audit", "render-only-audit.json",
		"-project", "copy.prproj", "-preset", "review.epr", "-output", "review.mp4"}, "matching interchange")
	silentPin := append([]string{"premiere", "pin-render", commit, "-sequence-guid", "operator-sequence-id",
		"-premiere-version", "26.2", "-width", "64", "-height", "48", "-audio-channels", "0"}, in...)
	write("silent-pin.json", s.vgit(silentPin...))
	silentAudit := append([]string{"premiere", "verify-render", "silent-pin.json", "-output", "silent.mp4"}, in...)
	write("silent-audit.json", s.vgit(silentAudit...))
	negative(append([]string{"premiere", "attach-verified", "silent-pin.json", "-audit", "silent-audit.json",
		"-output", "silent.mp4"}, in...), "needs a decoded audio mix")
	// The next step is explicit and consumes the already-created audit.
	// A compatible-looking replacement with the same byte length must fail.
	write("verified.json", out)
	attachCmd := func(audit, output string) []string {
		return append([]string{"premiere", "attach-verified", "pin.json", "-audit", audit, "-output", output}, in...)
	}
	replaced := bytes.Clone(expectBytes)
	replaced[len(replaced)-1] ^= 1
	write("swapped.mp4", string(replaced))
	negative(attachCmd("verified.json", "swapped.mp4"), "render bytes do not match")
	write("forged.json", strings.Replace(out, `"video_codec": "h264"`, `"video_codec": "forged-codec"`, 1))
	negative(attachCmd("forged.json", "review.mp4"), "measured render profile does not match")
	write("pin.json", pin+"\n")
	negative(attachCmd("verified.json", "review.mp4"), "audit does not match")
	write("pin.json", pin)
	write("copy.prproj", project+" changed")
	negative(attachCmd("verified.json", "review.mp4"), "native project copy differs")
	write("copy.prproj", project)
	manifestPath := filepath.Join(s.dir, ".vgit", "renders", commit+".json")
	archivePath := filepath.Join(s.dir, ".vgit", "render-assets", hex.EncodeToString(sum[:]))
	for _, path := range []string{manifestPath, archivePath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("rejected attach left visible state at %s: %v", path, err)
		}
	}
	if tmp, err := filepath.Glob(filepath.Join(s.dir, ".vgit", "tmp", "verified-render-*")); err != nil || len(tmp) != 0 {
		t.Fatalf("rejected attach left a staging directory: %v %v", tmp, err)
	}
	// Two concurrent attaches of the same verified artifact are idempotent.
	type result struct {
		out string
		err error
	}
	done := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			out, err := s.try(attachCmd("verified.json", "review.mp4")...)
			done <- result{out, err}
		}()
	}
	for i := 0; i < 2; i++ {
		got := <-done
		if got.err != nil || !strings.Contains(got.out, `"commit": "`+commit+`"`) || !strings.Contains(got.out, `"attachment_scope": "pinned_commit_only"`) {
			t.Fatalf("concurrent attach failed or reported the wrong target: %v\n%s", got.err, got.out)
		}
	}
	if actual, err := os.ReadFile(archivePath); err != nil || !bytes.Equal(actual, expectBytes) {
		t.Fatalf("archived bytes differ from the audit: %v", err)
	}
	manifest, err := os.ReadFile(manifestPath)
	if err != nil || !bytes.Contains(manifest, []byte(`"pinned_only":true`)) {
		t.Fatalf("manifest did not scope the render to pinned commit: %v\n%s", err, manifest)
	}
	if before != s.vgit("log", "-json") {
		t.Fatal("verified attach changed branch history")
	}
	// A differently rendered but structurally valid and audited file must
	// not replace an existing immutable attachment.
	ff(t, "-i", filepath.Join(s.dir, "review.mp4"), "-vf", "negate", "-c:v", "libx264", "-c:a", "copy",
		filepath.Join(s.dir, "alternate.mp4"))
	alternate := s.vgit(verify("alternate.mp4")...)
	write("alternate-audit.json", alternate)
	negative(attachCmd("alternate-audit.json", "alternate.mp4"), "already has an app render")
	if actual, err := os.ReadFile(manifestPath); err != nil || !bytes.Equal(actual, manifest) {
		t.Fatalf("conflicting attach changed the existing manifest: %v", err)
	}
	if actual, err := os.ReadFile(filepath.Join(s.dir, "copy.prproj")); err != nil || string(actual) != project {
		t.Fatalf("verified attach changed the native project: %v", err)
	}
	// Playback now comes from the archive after moving the original output
	// away. The source path in the interchange was never available.
	if err := os.Remove(filepath.Join(s.dir, "review.mp4")); err != nil {
		t.Fatal(err)
	}
	s.vgit("render", commit, "-o", "archive-playback.mp4")
	decoded, err := exec.Command("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0",
		"-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", filepath.Join(s.dir, "archive-playback.mp4")).CombinedOutput()
	if err != nil || strings.TrimSpace(string(decoded)) != "30" {
		t.Fatalf("archived playback did not decode the complete cut: %v %s", err, decoded)
	}
	audioPCM, err := exec.Command("ffmpeg", "-v", "error", "-i", filepath.Join(s.dir, "archive-playback.mp4"),
		"-map", "0:a:0", "-ac", "1", "-ar", "48000", "-f", "s16le", "-").Output()
	var maxSample int
	for i := 0; i+1 < len(audioPCM); i += 2 {
		sample := int(int16(binary.LittleEndian.Uint16(audioPCM[i:])))
		maxSample = max(maxSample, sample)
	}
	if err != nil || len(audioPCM) < 96000 || maxSample < 1000 {
		t.Fatalf("archived playback lost its attached audio mix: %v / %d samples / peak %d", err, len(audioPCM)/2, maxSample)
	}
	// Even an identical editorial tree in a later commit must not inherit a
	// native render of the audited version.
	s.vgit("branch", "derived", commit)
	s.vgit("switch", "derived")
	s.vgit("save", "-allow-empty", "-m", "identical editorial tree, other revision")
	if b := s.vgit("log", "-json"); json.Unmarshal([]byte(b), &history) != nil || len(history) < 2 || history[0].Hash == commit {
		t.Fatalf("could not locate identical descendant commit: %s", b)
	}
	if _, err := os.Stat(filepath.Join(s.dir, ".vgit", "renders", history[0].Hash+".json")); !os.IsNotExist(err) {
		t.Fatalf("descendant inherited a pinned attachment: %v", err)
	}
	s.vgit("fsck")

}
