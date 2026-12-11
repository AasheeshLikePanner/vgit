package e2e

import (
	"archive/tar"
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/server"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestHostedSyncWithSeparateEditorCheckouts(t *testing.T) {
	root := t.TempDir()
	origin := sh{t, root}
	cut := timeline(track("V1", "Video",
		clip("opening", "camera-original.mov", 0, 25),
		clip("ending", "camera-original.mov", 25, 25),
	))
	if err := os.WriteFile(filepath.Join(root, "cut.otio"), cut, 0o644); err != nil {
		t.Fatal(err)
	}
	ff(t, "-f", "lavfi", "-i", "color=c=red:s=64x64:r=25:d=2", "-c:v", "libx264", filepath.Join(root, "camera-original.mov"))
	ff(t, "-f", "lavfi", "-i", "color=c=green:s=64x64:r=25:d=2", "-c:v", "libx264", filepath.Join(root, "graded.mov"))
	origin.vgit("init", "cut.otio")
	origin.vgit("save", "-m", "shared cut")
	origin.vgit("attach", "HEAD", "graded.mov", "-from", "0")
	origin.vgit("label", "initial")

	repository, err := repo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := repository.S.Ref("heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.RecordReview(string(initial), repo.ReviewChange{Kind: "note", Frame: 7, Text: "Check this title"}); err != nil {
		t.Fatal(err)
	}
	app := server.New(repository, 2)
	app.SyncEnabled = true
	app.Token = ""
	handler := app.Handler()
	// Exercise the encrypted network and CLI. The supplied Caddy file uses
	// these same method and role rules and strips the same upstream headers.
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		editor := username == "editor" && subtle.ConstantTimeCompare([]byte(password), []byte("edit-pass")) == 1
		viewer := username == "viewer" && subtle.ConstantTimeCompare([]byte(password), []byte("view-pass")) == 1
		syncRoute := strings.HasPrefix(r.URL.Path, "/api/sync/v1/")
		if !ok || !editor && (!viewer || syncRoute || r.Method != http.MethodGet) {
			w.Header().Set("WWW-Authenticate", `Basic realm="vgit"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r.Header.Del("Authorization")
		r.Header.Del("X-Vgit-Hosted-Sync")
		if syncRoute {
			r.Header.Set("X-Vgit-Hosted-Sync", "1")
		}
		handler.ServeHTTP(w, r)
	}))
	defer proxy.Close()

	ca := filepath.Join(root, "remote-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxy.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VGIT_REMOTE_CA_CERT", ca)
	t.Setenv("VGIT_REMOTE_USER", "editor")
	t.Setenv("VGIT_REMOTE_PASSWORD", "edit-pass")

	untrusted := exec.Command(bin, "clone", proxy.URL, filepath.Join(root, "untrusted"))
	untrusted.Dir = root
	untrusted.Env = append(os.Environ(), "VGIT_REMOTE_CA_CERT=")
	if output, err := untrusted.CombinedOutput(); err == nil || !strings.Contains(string(output), "certificate") {
		t.Fatalf("untrusted TLS certificate was accepted: %s %v", output, err)
	}

	for _, account := range []struct {
		user, password, path string
		wantStatus           int
	}{
		{"", "", "/api/sync/v1/bundle", http.StatusUnauthorized},
		{"viewer", "view-pass", "/api/status", http.StatusOK},
		{"viewer", "view-pass", "/api/sync/v1/bundle", http.StatusUnauthorized},
		{"editor", "wrong-password", "/api/sync/v1/bundle", http.StatusUnauthorized},
	} {
		req, err := http.NewRequest(http.MethodGet, proxy.URL+account.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if account.user != "" {
			req.SetBasicAuth(account.user, account.password)
		}
		req.Header.Set("X-Vgit-Hosted-Sync", "1") // proxy must not trust this
		res, err := proxy.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != account.wantStatus {
			t.Fatalf("%q accessing %s got HTTP %d, want %d", account.user, account.path, res.StatusCode, account.wantStatus)
		}
	}
	direct := httptest.NewRecorder()
	handler.ServeHTTP(direct, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/sync/v1/bundle", nil))
	if direct.Code != http.StatusNotFound {
		t.Fatalf("sync accepted request without local proxy authentication: %d", direct.Code)
	}

	read := func(checkout sh, revision string) (string, *tl.Timeline) {
		t.Helper()
		var out struct {
			Hash     string
			Timeline *tl.Timeline
		}
		if err := json.Unmarshal([]byte(checkout.vgit("show", revision, "-json")), &out); err != nil || out.Hash == "" || out.Timeline == nil {
			t.Fatalf("reading %s: %v", revision, err)
		}
		return out.Hash, out.Timeline
	}
	base, original := read(origin, "HEAD")
	editors := []sh{{t, filepath.Join(root, "first")}, {t, filepath.Join(root, "second")}}
	names := []string{"new opening", "new ending"}
	for i, editor := range editors {
		origin.vgit("clone", proxy.URL, editor.dir)
		if rev, _ := read(editor, "initial"); rev != base {
			t.Fatalf("label after clone: got %s, want %s", rev, base)
		}
		if _, err := os.Stat(filepath.Join(editor.dir, "camera-original.mov")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("camera original must not transfer: %v", err)
		}
		assets, err := os.ReadDir(filepath.Join(editor.dir, ".vgit", "render-assets"))
		if err != nil || len(assets) != 1 {
			t.Fatalf("clone must archive the attached grade: %v, %v", assets, err)
		}
		clone, err := repo.Open(editor.dir)
		if err != nil {
			t.Fatal(err)
		}
		review, err := clone.Review("HEAD")
		if err != nil || len(review.Notes) != 1 || review.Notes[0].Frame != 7 || review.Notes[0].Text != "Check this title" {
			t.Fatalf("clone must transfer the frame note: %+v, %v", review.Notes, err)
		}
		editor.vgit("fsck")
		edit, err := json.Marshal([]tl.Edit{{Op: "rename", ID: original.Storyline[i], Name: names[i]}})
		if err != nil {
			t.Fatal(err)
		}
		if out, err := editor.stdin(string(edit), "apply", "-branch", "main", "-expect", base, "-m", names[i]); err != nil {
			t.Fatalf("apply editor %d: %v: %s", i, err, out)
		}
	}

	type pushResult struct {
		index int
		out   string
		err   error
	}
	start := make(chan struct{})
	results := make(chan pushResult, len(editors))
	for i, editor := range editors {
		go func() {
			<-start
			out, err := editor.try("push", proxy.URL, "main")
			results <- pushResult{i, out, err}
		}()
	}
	close(start)
	winner, loser := -1, -1
	for range editors {
		result := <-results
		switch {
		case result.err == nil && winner == -1:
			winner = result.index
		case result.err != nil && loser == -1 && strings.Contains(result.out, "409 Conflict") && strings.Contains(result.out, "cannot move forward"):
			loser = result.index
		default:
			t.Fatalf("push %d: %v: %s", result.index, result.err, result.out)
		}
	}
	if winner < 0 || loser < 0 {
		t.Fatal("wanted exactly one accepted push and one rejected divergent push")
	}
	winTip, _ := read(editors[winner], "HEAD")
	if got, _ := read(origin, "HEAD"); got != winTip {
		t.Fatalf("server main %s, wanted %s", got, winTip)
	}

	// The losing editor can fetch and replay against the winning history.
	editors[loser].vgit("pull", proxy.URL, "main", "-into", "incoming/main")
	editors[loser].vgit("merge", "incoming/main")
	editors[loser].vgit("push", proxy.URL, "main")
	merged, out := read(origin, "HEAD")
	if len(out.Storyline) != len(original.Storyline) {
		t.Fatalf("merge changed clip count: %v", out.Storyline)
	}
	for i, id := range out.Storyline {
		if id != original.Storyline[i] || out.Items[id].Name != names[i] {
			t.Fatalf("clip %d has identity %s and name %q", i, id, out.Items[id].Name)
		}
	}
	if out, err := editors[winner].try("push", proxy.URL, "main"); err == nil || !strings.Contains(out, "409 Conflict") {
		t.Fatalf("delayed push must fail: %v: %s", err, out)
	}
	if head, _ := read(origin, "HEAD"); head != merged {
		t.Fatalf("delayed push replaced merged tip with %s", head)
	}

	// A viewer cannot bypass the proxy by using the CLI or guessing the
	// internal marker, and the failed clone leaves no project directory.
	viewerClone := filepath.Join(root, "viewer-clone")
	cmd := exec.Command(bin, "clone", proxy.URL, viewerClone)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "VGIT_REMOTE_USER=viewer", "VGIT_REMOTE_PASSWORD=view-pass")
	if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "401") {
		t.Fatalf("viewer unexpectedly able to clone: %s %v", output, err)
	}
	if _, err := os.Stat(viewerClone); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected clone left a directory: %v", err)
	}
	viewerPush := exec.Command(bin, "push", proxy.URL, "main", "-into", "viewer-branch")
	viewerPush.Dir = editors[loser].dir
	viewerPush.Env = cmd.Env
	if output, err := viewerPush.CombinedOutput(); err == nil || !strings.Contains(string(output), "401") {
		t.Fatalf("viewer unexpectedly able to push: %s %v", output, err)
	}

	for name, archive := range map[string][]byte{
		"traversal": invalidHostedArchive(t, "../escape"),
		"truncated": invalidHostedArchive(t, "HEAD"),
		"checksum":  invalidHostedArchive(t, "render-assets/"+strings.Repeat("0", 64)),
	} {
		req, err := http.NewRequest(http.MethodPost, proxy.URL+"/api/sync/v1/push?from=heads/main&into=heads/main", bytes.NewReader(archive))
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth("editor", "edit-pass")
		req.Header.Set("Content-Type", repo.BundleType)
		res, err := proxy.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s bundle: status %d, want 400", name, res.StatusCode)
		}
	}
	if head, _ := read(origin, "HEAD"); head != merged {
		t.Fatalf("invalid bundle changed the branch to %s", head)
	}
	origin.vgit("fsck")
}

func invalidHostedArchive(t *testing.T, name string) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	value := "ref: heads/main\n"
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(value))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(value)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
