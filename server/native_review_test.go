package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AasheeshLikePanner/vgit/repo"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestNativeSnapshotStatusIsLocalAndUnverified(t *testing.T) {
	r, err := repo.Init(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := r.Commit(tl.New("test", tl.I(24)), "first", repo.CommitOpts{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.Commit(tl.New("test", tl.I(24)), "second", repo.CommitOpts{AllowEmpty: true})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(r, 1).Handler()
	read := func(h string, wantCode int, status string) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/premiere-snapshot?rev="+h, nil))
		if w.Code != wantCode || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d cache %q body %s", w.Code, w.Header().Get("Cache-Control"), w.Body)
		}
		if strings.Contains(w.Body.String(), r.S.Path("native-premiere")) {
			t.Fatal("private filesystem path exposed")
		}
		if wantCode == http.StatusOK {
			var got map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || got["commit"] != h || got["status"] != status {
				t.Fatalf("got %+v, want %s %s", got, h, status)
			}
		}
	}
	read("HEAD", 400, "")
	read(string(a)[:12], 400, "")
	read(strings.Repeat("0", 64), 404, "")
	read(string(a), 200, "absent")
	dir := r.S.Path("native-premiere")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, string(a)+".snapshot")
	// Even arbitrary/corrupted bytes are only an entry. This endpoint does
	// not certify the envelope; the CLI verification is the integrity gate.
	if err := os.WriteFile(entry, []byte("unverified data"), 0600); err != nil {
		t.Fatal(err)
	}
	read(string(a), 200, "present-unverified")
	read(string(b), 200, "absent")
	if err := os.WriteFile(entry, nil, 0600); err != nil {
		t.Fatal(err)
	}
	read(string(a), 200, "unavailable")
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(entry, 0700); err != nil {
		t.Fatal(err)
	}
	read(string(a), 200, "unavailable")
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	read(string(a), 200, "absent")
	target := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(target, []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, entry); err == nil {
		read(string(a), 200, "unavailable")
		if err := os.Remove(entry); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(target), dir); err == nil {
		read(string(a), 200, "unavailable")
	}
}
