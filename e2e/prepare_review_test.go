package e2e

import (
	"bytes"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/server"
)

func TestPreparedReviewFramesWorkWithoutOriginalFootage(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.mp4")
	video, err := os.ReadFile("../demo/media/base.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, video, 0o644); err != nil {
		t.Fatal(err)
	}
	s := sh{t, root}
	cut := timeline(track("V1", "Video", clip("Tears of Steel", source, 0, 100)))
	if err := os.WriteFile(filepath.Join(root, "cut.otio"), cut, 0o644); err != nil {
		t.Fatal(err)
	}
	s.vgit("init", "cut.otio")
	s.vgit("save", "-m", "save cut")
	s.vgit("prepare-review")
	if err := os.Rename(source, filepath.Join(t.TempDir(), "source.mp4")); err != nil {
		t.Fatal(err)
	}
	repository, err := repo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	review := httptest.NewServer(server.New(repository, 1).Handler())
	defer review.Close()
	for _, at := range []string{"0.02", "1.98", "2.02", "3.98"} {
		resp, err := http.Get(review.URL + "/api/frame/HEAD?t=" + at + "&review=1")
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("X-Vgit-Frame-Source") != "playback" {
			t.Fatalf("time %s: prepared frame unavailable, status %s, %v", at, resp.Status, err)
		}
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("time %s: %v", at, err)
		}
	}
}
