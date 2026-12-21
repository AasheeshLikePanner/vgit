// End-to-end: real footage made by ffmpeg, an .otio written the way an
// editing app writes it, the real vgit binary, an AI agent on a branch,
// a merge, a conflict, relinking moved footage, and playback over HTTP.
package e2e

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/server"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

var bin string

func TestMain(m *testing.M) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		fmt.Println("skipping e2e: ffmpeg not installed")
		os.Exit(0)
	}
	d, _ := os.MkdirTemp("", "vgit-bin")
	bin = filepath.Join(d, "vgit")
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/vgit").CombinedOutput(); err != nil {
		fmt.Printf("build: %v %s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(d)
	os.Exit(code)
}

type sh struct {
	t   *testing.T
	dir string
}

func (s sh) vgit(args ...string) string {
	s.t.Helper()
	out, err := s.try(args...)
	if err != nil {
		s.t.Fatalf("vgit %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (s sh) try(args ...string) (string, error) {
	return s.stdin("", args...)
}

func (s sh) stdin(in string, args ...string) (string, error) {
	c := exec.Command(bin, args...)
	c.Dir = s.dir
	c.Env = append(os.Environ(), "VGIT_AUTHOR=e2e")
	c.Stdin = strings.NewReader(in)
	out, err := c.CombinedOutput()
	return string(out), err
}

func ff(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
}

// otio helpers that write files the way Resolve does: no vgit metadata.
func rt(v float64) map[string]any {
	return map[string]any{"OTIO_SCHEMA": "RationalTime.1", "rate": 25.0, "value": v}
}
func rng(s, d float64) map[string]any {
	return map[string]any{"OTIO_SCHEMA": "TimeRange.1", "start_time": rt(s), "duration": rt(d)}
}
func clip(name, url string, in, dur float64) map[string]any {
	return map[string]any{"OTIO_SCHEMA": "Clip.2", "name": name, "source_range": rng(in, dur), "metadata": map[string]any{},
		"media_references":           map[string]any{"DEFAULT_MEDIA": map[string]any{"OTIO_SCHEMA": "ExternalReference.1", "target_url": url, "metadata": map[string]any{}}},
		"active_media_reference_key": "DEFAULT_MEDIA"}
}
func gap(d float64) map[string]any {
	return map[string]any{"OTIO_SCHEMA": "Gap.1", "name": "", "source_range": rng(0, d)}
}
func track(name, kind string, kids ...map[string]any) map[string]any {
	if kids == nil {
		kids = []map[string]any{}
	}
	return map[string]any{"OTIO_SCHEMA": "Track.1", "name": name, "kind": kind, "children": kids, "metadata": map[string]any{}}
}
func timeline(tracks ...map[string]any) []byte {
	b, _ := json.MarshalIndent(map[string]any{"OTIO_SCHEMA": "Timeline.1", "name": "Episode 12",
		"tracks": map[string]any{"OTIO_SCHEMA": "Stack.1", "name": "", "children": tracks}}, "", " ")
	return b
}

func TestPremiereInspectAndNativeProjectProtection(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	source, err := os.ReadFile("../xmeml/testdata/otio-fcp-adapter/premiere_enable_property.xml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cuts.xml"), source, 0o644); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(dir, "original.PRPROJ")
	marker := []byte("native project must stay untouched")
	if err := os.WriteFile(native, marker, 0o644); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Compatible bool `json:"compatible"`
		Clips      int  `json:"clips"`
	}
	if out := s.vgit("premiere", "inspect", "cuts.xml", "-json"); json.Unmarshal([]byte(out), &report) != nil ||
		!report.Compatible || report.Clips != 16 {
		t.Fatalf("invalid preflight: %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".vgit")); !os.IsNotExist(err) {
		t.Fatalf("preflight should not create a repository: %v", err)
	}
	if out, err := s.try("init", "original.PRPROJ"); err == nil || !strings.Contains(out, "native Premiere Pro projects") {
		t.Fatalf("init allowed a native Premiere file: %s", out)
	}
	s.vgit("init", "cuts.xml")
	s.vgit("save")
	for _, args := range [][]string{
		{"save", "original.PRPROJ"}, {"checkout", "HEAD", "original.PRPROJ", "-force"},
	} {
		if out, err := s.try(args...); err == nil || !strings.Contains(out, "native Premiere Pro projects") {
			t.Fatalf("vgit %v should reject native projects: %s", args, out)
		}
	}
	if got, err := os.ReadFile(native); err != nil || !bytes.Equal(got, marker) {
		t.Fatalf("interchange modified the native project: %v", err)
	}
	s.vgit("checkout", "HEAD", "version.xml")
	if out := s.vgit("status", "version.xml"); !strings.Contains(out, "no changes since the last commit") {
		t.Fatalf("real fixture checkout changed the timeline: %s", out)
	}
}

func TestPremiereXMLBranchRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	footage := filepath.Join(dir, "source.mov")
	ff(t, "-f", "lavfi", "-i", "color=c=red:s=64x64:r=25:d=2",
		"-f", "lavfi", "-i", "aevalsrc=0|0.4*sin(2*PI*440*t):s=48000:d=2",
		"-c:v", "libx264", "-c:a", "pcm_s16le", footage)
	xml := fmt.Sprintf(`<xmeml version="4"><sequence>
	<name>Sequence</name><duration>50</duration><rate><timebase>25</timebase><ntsc>FALSE</ntsc></rate>
	<media><video><track>
	<clipitem id="first"><name>First</name><start>0</start><end>25</end><in>0</in><out>25</out>
	<file id="camera"><name>source.mov</name><duration>50</duration><pathurl>file://%s</pathurl></file></clipitem>
	<clipitem id="second"><name>Second</name><start>25</start><end>50</end><in>25</in><out>50</out>
	<enabled>FALSE</enabled><file id="camera"/></clipitem>
	</track></video><audio><track totalExplodedTrackCount="2">
	<clipitem id="sound"><name>Right to left</name><start>0</start><end>50</end><in>0</in><out>50</out>
	<file id="camera"/><sourcetrack><mediatype>audio</mediatype><trackindex>2</trackindex></sourcetrack></clipitem>
	<outputchannelindex>1</outputchannelindex></track></audio></media></sequence></xmeml>`, footage)
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "cut.xml"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.vgit("init", "cut.xml")
	write(xml)
	s.vgit("save")
	s.vgit("switch", "-c", "alternate")
	write(strings.Replace(xml, "<name>First</name>", "<name>Alternate</name>", 1))
	s.vgit("save")
	s.vgit("switch", "main")
	s.vgit("merge", "alternate")
	s.vgit("checkout", "HEAD", "roundtrip.xml")
	var changes []json.RawMessage
	if out := s.vgit("diff", "HEAD", "roundtrip.xml", "-json"); json.Unmarshal([]byte(out), &changes) != nil || len(changes) != 0 {
		t.Fatalf("Premiere XML round trip changed the timeline: %s", out)
	}
	for _, check := range []struct {
		time, file string
		visible    bool
	}{
		{"0.5", "visible.jpg", true}, {"1.5", "disabled.jpg", false},
	} {
		s.vgit("frame", "-t", check.time, "-o", check.file)
		f, err := os.Open(filepath.Join(dir, check.file))
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		r, _, _, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
		if (r > 20000) != check.visible {
			t.Fatalf("unexpected frame at %s (red value %d)", check.time, r)
		}
	}
	s.vgit("render", "-o", "cut.mp4")
	pcm, err := exec.Command("ffmpeg", "-v", "error", "-i", filepath.Join(dir, "cut.mp4"),
		"-map", "0:a", "-f", "s16le", "-ac", "2", "-").Output()
	if err != nil {
		t.Fatal(err)
	}
	var left, right int64
	for i := 0; i+3 < len(pcm); i += 4 {
		l := int64(int16(binary.LittleEndian.Uint16(pcm[i:])))
		r := int64(int16(binary.LittleEndian.Uint16(pcm[i+2:])))
		left += l * l
		right += r * r
	}
	if left < 1000000 || right > left/100 {
		t.Fatalf("source channel 2 should play on output 1 only, energy L=%d R=%d", left, right)
	}
}

func TestPremiereFidelityCLIRejectsLossBeforeSave(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	copyFixture := func(name, target string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "xmeml", "testdata", "otio-fcp-adapter", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, target), b, 0o644); err != nil {
			t.Fatal(err)
		}
		return b
	}
	copyFixture("premiere_enable_property.xml", "clean.xml")
	complex := copyFixture("premiere_generators.xml", "complex.xml")
	s.vgit("init", "clean.xml")
	s.vgit("save")
	before := s.vgit("log", "-json")
	out := s.vgit("premiere", "inspect", "--json", "complex.xml")
	var r struct {
		Compatible bool   `json:"compatible"`
		Scope      string `json:"scope"`
		Features   []struct {
			Category string `json:"category"`
			Handling string `json:"handling"`
		} `json:"features"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Compatible || !strings.Contains(r.Scope, "XML cuts only") {
		t.Fatalf("incorrect compatibility report: %v\n%s", err, out)
	}
	var title, generator bool
	for _, f := range r.Features {
		title = title || f.Category == "title/graphics" && f.Handling == "blocked"
		generator = generator || f.Category == "generator" && f.Handling == "blocked"
	}
	if !title || !generator {
		t.Fatalf("missing generated-edit blockers in JSON output: %s", out)
	}
	if out := s.vgit("premiere", "inspect", "complex.xml"); !strings.Contains(out, "XML inventory") || !strings.Contains(out, "Not safe to import") {
		t.Fatalf("plain output hides compatibility or feature inventory: %s", out)
	}
	if out, err := s.try("save", "complex.xml"); err == nil || !strings.Contains(out, "premiere inspect") {
		t.Fatalf("expected a save refusal pointing to preflight, got %v\n%s", err, out)
	}
	if before != s.vgit("log", "-json") {
		t.Fatal("failed save changed the repository history")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "complex.xml")); err != nil || !bytes.Equal(b, complex) {
		t.Fatalf("failed save modified the original XML: %v", err)
	}
}

func TestVerifyMedia(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	file := filepath.Join(dir, "clip.mp4")
	ff(t, "-f", "lavfi", "-i", "color=c=red:s=64x64:r=25:d=1", "-c:v", "libx264", file)
	if err := os.WriteFile(filepath.Join(dir, "cut.otio"), timeline(track("V1", "Video", clip("clip", "clip.mp4", 0, 25))), 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("commit")
	var rows []struct {
		Online  bool   `json:"online"`
		Problem string `json:"problem"`
	}
	if err := json.Unmarshal([]byte(s.vgit("verify", "HEAD", "-json")), &rows); err != nil || len(rows) != 1 || !rows[0].Online || rows[0].Problem != "" {
		t.Fatalf("valid footage: %+v, %v", rows, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if out, err := s.try("verify"); err == nil || !strings.Contains(out, "PROBLEM") {
		t.Fatalf("missing footage must fail: %s (%v)", out, err)
	}
}

func TestAppRenderVersionHistory(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	ff(t, "-f", "lavfi", "-i", "color=c=red:s=64x64:r=25:d=2",
		"-f", "lavfi", "-i", "sine=frequency=529:duration=2", "-c:v", "libx264", "-c:a", "aac", filepath.Join(dir, "red.mp4"))
	for _, color := range []string{"blue", "green"} {
		ff(t, "-f", "lavfi", "-i", "color=c="+color+":s=64x64:r=25:d=2", "-c:v", "libx264", filepath.Join(dir, color+".mp4"))
	}
	if err := os.WriteFile(filepath.Join(dir, "cut.otio"), timeline(track("V1", "Video", clip("clip", "red.mp4", 0, 50))), 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("save", "-app-state", "first-grade")
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := r.S.ResolveRev("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.New(r, 2).Handler())
	defer srv.Close()
	get := func(path string, status int) []byte {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "localhost"
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("GET %s: got %d, want %d: %s (%v)", path, res.StatusCode, status, body, err)
		}
		return body
	}
	pieceURL := "/api/play/" + string(first)
	var manifest struct{ Pieces []struct{ Hash string } }
	if err := json.Unmarshal(get(pieceURL+"/pieces.json", 200), &manifest); err != nil || len(manifest.Pieces) != 1 {
		t.Fatalf("manifest: %+v (%v)", manifest, err)
	}
	pending, err := r.Review(string(first))
	if err != nil || pending.CanApprove {
		t.Fatalf("review must wait for the native render: %+v (%v)", pending, err)
	}
	if _, err := r.RecordReview(string(first), repo.ReviewChange{Kind: "approve", Expect: pending.Fingerprint}); err == nil {
		t.Fatal("the fallback render was accepted as the final native render")
	}
	s.vgit("attach", "blue.mp4")
	ready, err := r.Review(string(first))
	if err != nil || !ready.CanApprove {
		t.Fatalf("attached render should make the version eligible for review: %+v (%v)", ready, err)
	}
	if _, err := r.RecordReview(string(first), repo.ReviewChange{Kind: "approve", Expect: ready.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	get(pieceURL+"/0.mp4?h="+manifest.Pieces[0].Hash, http.StatusConflict)
	mixed := filepath.Join(dir, "graded-with-mix.mp4")
	s.vgit("render", "-o", mixed)
	levels, err := exec.Command("ffmpeg", "-hide_banner", "-i", mixed, "-vn", "-af", "volumedetect", "-f", "null", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("read delivered audio: %v %s", err, levels)
	}
	match := regexp.MustCompile(`max_volume: (-?[0-9.]+) dB`).FindSubmatch(levels)
	if len(match) != 2 {
		t.Fatalf("missing peak level: %s", levels)
	}
	if peak, err := strconv.ParseFloat(string(match[1]), 64); err != nil || peak < -35 {
		t.Fatalf("a picture-only grade silenced the timeline mix: %s dB (%v)", match[1], err)
	}

	s.vgit("save", "-app-state", "second-grade")
	second, err := r.S.ResolveRev("HEAD")
	if err != nil || second == first {
		t.Fatalf("grade-only save: %s (%v)", second, err)
	}
	if out := s.vgit("changed", "-json"); !strings.Contains(out, `"to": 2`) {
		t.Fatal(out)
	}
	if out := s.vgit("diff", "-json"); !strings.Contains(out, `"kind": "app_state"`) {
		t.Fatal(out)
	}
	if body := get("/api/diff?a="+string(first)+"&b="+string(second), 200); !bytes.Contains(body, []byte(`"before"`)) {
		t.Fatalf("missing review range: %s", body)
	}
	s.vgit("attach", "green.mp4")
	if out, err := s.try("attach", "red.mp4"); err == nil || !strings.Contains(out, "already has an app render") {
		t.Fatalf("replacement: %s (%v)", out, err)
	}
	for _, name := range []string{"blue.mp4", "green.mp4"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	s.vgit("gc", "-cache", "0B")
	s.vgit("fsck")
	for _, want := range []struct{ rev, color string }{{string(first), "blue"}, {string(second), "green"}} {
		img, err := jpeg.Decode(bytes.NewReader(get("/api/frame/"+want.rev+"?t=1", 200)))
		if err != nil {
			t.Fatal(err)
		}
		red, green, blue, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
		if want.color == "blue" && (blue <= red || blue <= green) || want.color == "green" && (green <= blue || green <= red) {
			t.Fatalf("%s should be %s: %d/%d/%d", want.rev, want.color, red, green, blue)
		}
	}
}

func TestEditorAndAgentEndToEnd(t *testing.T) {
	dir := t.TempDir()
	s := sh{t, dir}
	foot := filepath.Join(dir, "footage")
	os.MkdirAll(foot, 0o755)
	inter := filepath.Join(foot, "interview.mov")
	broll := filepath.Join(foot, "broll.mov")
	music := filepath.Join(foot, "music.wav")
	ff(t, "-f", "lavfi", "-i", "nullsrc=s=1280x720:r=25:d=12,geq=lum='mod(N,8)*24+20':cb=128:cr=128",
		"-f", "lavfi", "-i", "sine=frequency=300:duration=12", "-c:v", "libx264", "-preset", "ultrafast", "-qp", "0", "-c:a", "aac", "-shortest", inter)
	ff(t, "-f", "lavfi", "-i", "testsrc2=s=1280x720:r=25:d=6", "-c:v", "libx264", "-preset", "ultrafast", broll)
	ff(t, "-f", "lavfi", "-i", "sine=frequency=880:duration=10", music)

	// 1. the editor's first export: interview with a pause, b-roll on V2,
	// sync audio on A1 (relative paths, like many apps write)
	cut := filepath.Join(dir, "cut.otio")
	os.WriteFile(cut, timeline(
		track("V1", "Video", clip("interview", "footage/interview.mov", 0, 100), clip("interview", "footage/interview.mov", 150, 100)),
		track("V2", "Video", gap(40), clip("broll", "footage/broll.mov", 0, 30)),
		track("A1", "Audio", clip("interview", "footage/interview.mov", 0, 100), clip("interview", "footage/interview.mov", 150, 100)),
	), 0o644)
	s.vgit("init", "cut.otio")
	out := s.vgit("commit", "-m", "rough cut")
	if !strings.Contains(out, "rough cut") {
		t.Fatal(out)
	}
	if out, _ := s.try("commit"); !strings.Contains(out, "nothing to commit") {
		t.Fatal("empty commit:", out)
	}
	show := s.vgit("show", "-json")
	var shown struct {
		Hash     string
		Timeline *tl.Timeline
	}
	json.Unmarshal([]byte(show), &shown)
	x := shown.Timeline
	if len(x.Storyline) != 2 || len(x.Items) != 5 {
		t.Fatalf("imported %d story / %d items\n%s", len(x.Storyline), len(x.Items), show)
	}
	for id, it := range x.Items {
		if it.Anchor != nil && it.Anchor.Lane == -1 && it.Anchor.How != "linked" {
			t.Fatalf("sync audio %s not linked: %+v", id, it.Anchor)
		}
		if !strings.HasPrefix(string(it.Media), "s1:") {
			t.Fatalf("media not content-addressed: %s", it.Media)
		}
	}
	main1 := shown.Hash

	// 2. an AI agent works on its own branch through the JSON apply API:
	// a music bed floating under everything
	s.vgit("branch", "agent/music")
	var musicID tl.MediaID
	{
		r, _ := repo.Open(dir)
		musicID = r.Media.ID(music)
		r.Media.Save()
	}
	edits, _ := json.Marshal([]tl.Edit{
		{Op: "media", Media: &tl.Media{ID: musicID, URL: "file://" + music, Rate: tl.I(48000)}},
		{Op: "insert", Item: &tl.Item{ID: "music", Kind: tl.KClip, Name: "music", Media: musicID, In: tl.I(0), Out: tl.I(8), Rate: tl.I(48000),
			Anchor: &tl.Anchor{Offset: tl.I(0), Lane: -2, How: "floating"}}},
	})
	if out, err := s.stdin(string(edits), "apply", "-branch", "agent/music", "-expect", main1, "-m", "agent: add music bed"); err != nil {
		t.Fatal(out, err)
	}
	// a second agent planned against the same old commit: must be refused
	edits2, _ := json.Marshal([]tl.Edit{{Op: "rename", ID: x.Storyline[0], Name: "stale"}})
	if out, err := s.stdin(string(edits2), "apply", "-branch", "agent/music", "-expect", main1); err == nil {
		t.Fatal("stale agent edit accepted:", out)
	} else if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 {
		t.Fatal("stale edit should exit 3:", err, out)
	}

	// 3. meanwhile the editor tightens the pause in the app and re-exports;
	// the app keeps vgit's metadata only sometimes - here it drops it
	s.vgit("checkout", "HEAD")
	b, _ := os.ReadFile(cut)
	var doc map[string]any
	json.Unmarshal(b, &doc)
	stripVgit(doc)
	v1 := doc["tracks"].(map[string]any)["children"].([]any)[0].(map[string]any)
	first := v1["children"].([]any)[0].(map[string]any)
	first["source_range"].(map[string]any)["duration"].(map[string]any)["value"] = 75.0 // -1s
	a1 := doc["tracks"].(map[string]any)["children"].([]any)
	for _, tr := range a1 {
		if tr.(map[string]any)["kind"] == "Audio" {
			c0 := tr.(map[string]any)["children"].([]any)[0].(map[string]any)
			c0["source_range"].(map[string]any)["duration"].(map[string]any)["value"] = 75.0
		}
	}
	// sync lock: the app ripples V2 too (its leading gap shrinks 40 -> 15)
	for _, tr := range a1 {
		if tr.(map[string]any)["name"] == "V2" {
			g := tr.(map[string]any)["children"].([]any)[0].(map[string]any)
			g["source_range"].(map[string]any)["duration"].(map[string]any)["value"] = 15.0
		}
	}
	b, _ = json.MarshalIndent(doc, "", " ")
	os.WriteFile(cut, b, 0o644)
	st := s.vgit("status")
	if !strings.Contains(st, "trim") {
		t.Fatal("status should show the trim:", st)
	}
	s.vgit("commit", "-m", "tighten the pause")

	// 4. merge the agent's work: clean, music stays where it was placed,
	// b-roll stays on its moment of the interview
	out = s.vgit("merge", "agent/music")
	if strings.Contains(out, "conflict") {
		t.Fatal(out)
	}
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, _, _ := r.Load("HEAD")
	if m.Items["music"] == nil {
		t.Fatal("agent's music lost in merge")
	}
	sp := m.Derive()
	for id, it := range m.Items {
		if it.Name == "broll" {
			if p := it.Anchor.Parent; !sp[id].Start.Eq(sp[p].Start.Add(it.Anchor.Offset.Sub(m.Items[p].In))) {
				t.Fatal("b-roll lost sync")
			}
			if !sp[id].Start.Eq(tl.R(15, 25)) { // was 40f, pause cut by 25f
				t.Fatalf("b-roll at %s, want 15 frames", sp[id].Start)
			}
		}
	}

	// 5. two branches change the same edit point: a conflict, a playable
	// provisional cut, and a resolution
	s.vgit("branch", "alt")
	b1 := m.Clone()
	sid := m.Storyline[1]
	b1.Items[sid].Out = b1.Items[sid].Out.Sub(tl.I(1))
	r.Commit(b1, "end earlier", repo.CommitOpts{})
	b2 := m.Clone()
	b2.Items[sid].Out = b2.Items[sid].Out.Sub(tl.R(1, 2))
	r.Commit(b2, "end a bit earlier", repo.CommitOpts{Branch: "alt"})
	out = s.vgit("merge", "alt")
	if !strings.Contains(out, "1 conflicts") {
		t.Fatal(out)
	}
	if out, _ := s.try("merge", "agent/music"); !strings.Contains(out, "up to date") && !strings.Contains(out, "conflicts") {
		t.Fatal(out)
	}
	cj := s.vgit("conflicts", "-json")
	var cs []tl.Conflict
	json.Unmarshal([]byte(cj), &cs)
	if len(cs) != 1 {
		t.Fatal(cj)
	}
	s.vgit("resolve", cs[0].ID[:8], "theirs")
	if out := s.vgit("conflicts"); !strings.Contains(out, "no conflicts") {
		t.Fatal(out)
	}
	s.vgit("label", "v1-client")
	lg := s.vgit("log")
	if !strings.Contains(lg, "label:v1-client") || !strings.Contains(lg, "[merge]") {
		t.Fatal(lg)
	}

	// 6. checkout writes the version for the app, and refuses to clobber
	// unsaved work
	s.vgit("checkout", "HEAD")
	exported, err := os.ReadFile(cut)
	if err != nil {
		t.Fatal(err)
	}
	var unsaved map[string]json.RawMessage
	if err := json.Unmarshal(exported, &unsaved); err != nil {
		t.Fatal(err)
	}
	unsaved["name"] = json.RawMessage(`"Unsaved editorial title"`)
	updated, err := json.Marshal(unsaved)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cut, updated, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := s.try("checkout", "HEAD~3"); err == nil {
		t.Fatal("clobbered unsaved work:", out)
	}
	s.vgit("checkout", "HEAD", "-force")
	if out := s.vgit("status"); !strings.Contains(out, "no changes") {
		t.Fatal("round trip through checkout changed the cut:", out)
	}

	// 7. the footage drive is renamed: relink by content
	moved := filepath.Join(dir, "Drive2")
	os.Rename(foot, moved)
	out = s.vgit("relink", moved)
	if !strings.Contains(out, "relinked 3 of 3") {
		t.Fatal(out)
	}

	// 8. play it: playlist, every piece, a frame, before/after regions
	r, _ = repo.Open(dir)
	srv := httptest.NewServer(server.New(r, 4).Handler())
	defer srv.Close()
	get := func(path string) ([]byte, http.Header, time.Duration) {
		start := time.Now()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Host = "localhost"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, b)
		}
		return b, resp.Header, time.Since(start)
	}
	pl, _, _ := get("/api/play/HEAD/index.m3u8")
	n := strings.Count(string(pl), ".ts")
	if n < 4 {
		t.Fatal(string(pl))
	}
	head, _ := r.S.ResolveRev("HEAD")
	var firstPiece, total time.Duration
	for i := 0; i < n; i++ {
		ts, hdr, d := get(fmt.Sprintf("/api/play/%s/%d.ts", head, i))
		if i == 0 {
			firstPiece = d
		}
		total += d
		if hdr.Get("Content-Type") != "video/mp2t" || len(ts) < 1000 || ts[0] != 0x47 {
			t.Fatalf("piece %d is not MPEG-TS", i)
		}
	}
	jp, _, fd := get("/api/frame/HEAD?t=1.0")
	if _, err := jpeg.Decode(bytes.NewReader(jp)); err != nil {
		t.Fatal(err)
	}
	_, _, again := get(fmt.Sprintf("/api/play/%s/0.ts", head))
	dj, _, _ := get("/api/diff?a=v1-client~1&b=v1-client")
	if !bytes.Contains(dj, []byte(`"regions"`)) {
		t.Fatal(string(dj))
	}
	t.Logf("playback: first piece %v, all %d pieces %v, cached piece %v, single frame %v", firstPiece, n, total, again, fd)

	// 9. the API refuses foreign hosts and non-JSON writes
	req, _ := http.NewRequest("GET", srv.URL+"/api/status", nil)
	req.Host = "evil.example"
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 403 {
		t.Fatal("foreign host allowed")
	}
	req, _ = http.NewRequest("POST", srv.URL+"/api/branch", strings.NewReader(`{"name":"x"}`))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "text/plain")
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 415 {
		t.Fatal("text/plain POST allowed")
	}
	// agent over HTTP, stale -> 409
	body := fmt.Sprintf(`{"branch":"main","expect":%q,"edits":[{"op":"rename","id":%q,"name":"x"}]}`, main1, x.Storyline[0])
	req, _ = http.NewRequest("POST", srv.URL+"/api/apply", strings.NewReader(body))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	if resp, _ := http.DefaultClient.Do(req); resp.StatusCode != 409 {
		t.Fatal("stale HTTP apply should be 409, got", resp.StatusCode)
	}
}

func stripVgit(v any) {
	switch x := v.(type) {
	case map[string]any:
		delete(x, "vgit")
		for _, c := range x {
			stripVgit(c)
		}
	case []any:
		for _, c := range x {
			stripVgit(c)
		}
	}
}

// vgit render of a whole cut and of a range: the exact number of frames, the
// sound exactly as long, and the right picture at both ends (each frame of the
// source shows its own number as 8 black/white bars, decoded from the output).
func TestRenderExact(t *testing.T) {
	d := t.TempDir()
	s := sh{t, d}
	src := filepath.Join(d, "bits.mp4")
	ff(t, "-f", "lavfi", "-i", `color=c=black:s=320x180:r=25:d=8,format=gray,geq=lum='255*mod(floor(N/pow(2\,floor(X/40)))\,2)'`,
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:d=8", "-c:v", "libx264", "-qp", "0", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", src)
	os.WriteFile(filepath.Join(d, "cut.otio"), timeline(track("V1", "Video", clip("a", "bits.mp4", 0, 100), clip("b", "bits.mp4", 150, 50))), 0o644)
	s.vgit("init", "cut.otio")
	s.vgit("commit", "-m", "cut")
	frames := func(f string) []int {
		var got []int
		for bit := 0; bit < 8; bit++ {
			out, err := exec.Command("ffprobe", "-v", "error", "-f", "lavfi", "-i",
				fmt.Sprintf("movie=%s,crop=60:100:%d:100,signalstats", f, bit*120+30),
				"-show_entries", "frame_tags=lavfi.signalstats.YAVG", "-of", "csv=p=0").Output()
			if err != nil {
				t.Fatal(err)
			}
			vals := regexp.MustCompile(`(?m)^[\d.]+`).FindAllString(string(out), -1)
			if got == nil {
				got = make([]int, len(vals))
			}
			for i, v := range vals {
				if x, _ := strconv.ParseFloat(v, 64); x > 128 && i < len(got) {
					got[i] |= 1 << bit
				}
			}
		}
		return got
	}
	audio := func(f string) float64 {
		out, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "a", "-show_entries", "stream=duration", "-of", "csv=p=0", f).Output()
		v, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		return v
	}
	for _, c := range []struct {
		args        []string
		n           int
		first, last int     // source frames shown first and last
		sound       float64 // seconds asked for
	}{
		{[]string{"-o", "all.mp4"}, 150, 0, 199, 6},
		{[]string{"-from", "1", "-to", "3", "-o", "r1.mp4"}, 50, 25, 74, 2},
		// across the cut: a's 87..99, then b's 150..174; 3.5 s falls between two frames
		{[]string{"-from", "3.5", "-to", "5", "-o", "r2.mp4"}, 38, 87, 174, 1.5},
		{[]string{"-from", "5.96", "-to", "6", "-o", "last.mp4"}, 1, 199, 199, 0.04},
	} {
		s.vgit(append([]string{"render"}, c.args...)...)
		f := filepath.Join(d, c.args[len(c.args)-1])
		got := frames(f)
		if len(got) != c.n || got[0] != c.first || got[len(got)-1] != c.last {
			t.Errorf("render %v: %d frames %v..%v, want %d frames %d..%d", c.args, len(got), first(got), last(got), c.n, c.first, c.last)
		}
		if a := audio(f); a < c.sound-0.001 || a > c.sound+0.03 { // AAC ends on a 21 ms block
			t.Errorf("render %v: sound %.3fs, want %.3fs", c.args, a, c.sound)
		}
	}
}

func first(x []int) any {
	if len(x) == 0 {
		return "-"
	}
	return x[0]
}

func last(x []int) any {
	if len(x) == 0 {
		return "-"
	}
	return x[len(x)-1]
}
