package media

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestCloudCacheRejectsMisdirectedRange(t *testing.T) {
	var misdirect atomic.Bool
	misdirect.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Range") != "bytes=0-3" {
			http.Error(w, "unexpected range", http.StatusBadRequest)
			return
		}
		if misdirect.Load() {
			w.Header().Set("Content-Range", "bytes 4-7/8")
			w.WriteHeader(http.StatusPartialContent)
			io.WriteString(w, "bad!")
			return
		}
		w.Header().Set("Content-Range", "bytes 0-3/4")
		w.WriteHeader(http.StatusPartialContent)
		io.WriteString(w, "good")
	}))
	defer srv.Close()
	reader := &cloudReader{dir: t.TempDir(), inflight: map[string]chan struct{}{}, slots: make(chan struct{}, 1)}
	file := &cloudFile{url: srv.URL, key: "media", size: 4}
	if got, err := reader.block(file, 0); err == nil {
		t.Fatalf("misdirected response accepted: %q", got)
	}
	misdirect.Store(false)
	if got, err := reader.block(file, 0); err != nil || string(got) != "good" {
		t.Fatalf("corrected response after failure: %q, %v", got, err)
	}
}

// ffmpeg reads cloud footage through the local block cache: every range it
// can ask for returns exactly the source's bytes, a second reader downloads
// nothing, and ffmpeg decodes the same frame through it as from the file.
func TestCloudFootageReadThroughCache(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "shot.mp4")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=1280x720:r=25:d=8",
		"-c:v", "libx264", "-g", "50", "-b:v", "12M", src).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	whole, _ := os.ReadFile(src)
	if len(whole) < 3*blockSize {
		t.Fatalf("test footage too small (%d bytes) to cross blocks", len(whole))
	}
	var upstream atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			upstream.Add(1)
		}
		http.ServeFile(w, r, src)
	}))
	defer srv.Close()
	reg, _ := OpenRegistry(filepath.Join(d, ".vgit", "media.json"))
	id := reg.ID(srv.URL + "/shot.mp4")
	local, err := reg.Readable(id)
	if err != nil || IsURL(local) && bytes.HasPrefix([]byte(local), []byte(srv.URL)) {
		t.Fatalf("cloud footage should read through the cache, got %q, %v", local, err)
	}

	n := int64(len(whole))
	for _, rg := range []struct {
		h        string
		from, to int64
	}{
		{"", 0, n - 1},
		{"bytes=0-", 0, n - 1},
		{fmt.Sprintf("bytes=%d-%d", blockSize-5, 2*blockSize+5), blockSize - 5, 2*blockSize + 5}, // across blocks
		{fmt.Sprintf("bytes=%d-", n-1000), n - 1000, n - 1},                                      // the moov at the end
		{"bytes=-500", n - 500, n - 1},
		{fmt.Sprintf("bytes=10-%d", n+99), 10, n - 1}, // past the end: clipped
	} {
		req, _ := http.NewRequest("GET", local, nil)
		if rg.h != "" {
			req.Header.Set("Range", rg.h)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !bytes.Equal(got, whole[rg.from:rg.to+1]) {
			t.Fatalf("range %q: %d bytes, not the source's %d", rg.h, len(got), rg.to-rg.from+1)
		}
	}

	frame := func(in string) []byte {
		out, err := exec.Command("ffmpeg", "-v", "error", "-ss", "5.2", "-i", in, "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
		if err != nil || len(out) == 0 {
			t.Fatalf("ffmpeg on %s: %v", in, err)
		}
		return out
	}
	before := upstream.Load()
	if !bytes.Equal(frame(local), frame(src)) {
		t.Fatal("a frame read through the cache differs from the file's")
	}
	if got := upstream.Load() - before; got != 0 {
		t.Fatalf("every block was cached, yet ffmpeg's read went to the cloud %d times", got)
	}
}
