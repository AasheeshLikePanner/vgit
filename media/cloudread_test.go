package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestCloudReadSharesAnIncompleteRangeAndCancelsTheOrigin(t *testing.T) {
	prefix := bytes.Repeat([]byte{0x7c}, 64<<10)
	const size = 1 << 20
	var starts atomic.Int32
	canceled := make(chan struct{}, 1)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		starts.Add(1)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", size-1, size))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(prefix)
		_ = http.NewResponseController(w).Flush()
		select {
		case <-req.Context().Done():
			canceled <- struct{}{}
		case <-time.After(5 * time.Second):
		}
	}))
	defer origin.Close()
	reader := newCloudReader(t.TempDir())
	reader.files.Store("test", &cloudFile{url: origin.URL, key: "test", size: size})
	proxy := httptest.NewServer(reader)
	defer proxy.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	start := func() io.ReadCloser {
		t.Helper()
		resp, err := client.Get(proxy.URL + "/test/clip.mkv")
		if err != nil {
			t.Fatal(err)
		}
		got := make([]byte, len(prefix))
		if _, err := io.ReadFull(resp.Body, got); err != nil || !bytes.Equal(got, prefix) {
			resp.Body.Close()
			t.Fatalf("prefix should be readable before the rest of the block: %v", err)
		}
		return resp.Body
	}
	a, b := start(), start()
	defer a.Close()
	defer b.Close()
	a.Close()
	if starts.Load() != 1 {
		t.Fatalf("expected both readers to share one request, got %d", starts.Load())
	}
	select {
	case <-canceled:
		t.Fatal("one reader canceled the shared request")
	default:
	}
	b.Close()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("the fetch outlived its last reader")
	}
	if _, err := os.Stat(reader.blockPath(&cloudFile{key: "test"}, 0)); !os.IsNotExist(err) {
		t.Fatalf("partial data was cached: %v", err)
	}
}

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
	reader := newCloudReader(t.TempDir())
	file := &cloudFile{url: srv.URL, key: "media", size: 4}
	if got, err := reader.block(nil, file, 0); err == nil {
		t.Fatalf("misdirected response accepted: %q", got)
	}
	misdirect.Store(false)
	if got, err := reader.block(nil, file, 0); err != nil || string(got) != "good" {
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

func TestCloudCacheTracksReplacementAtSameURL(t *testing.T) {
	root := t.TempDir()
	originalFile := "../demo/media/credits.mp4"
	replacementFile := filepath.Join(root, "replacement.mp4")
	originalSize, err := os.Stat(originalFile)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../demo/media/base.mp4")
	if err != nil {
		t.Fatal(err)
	}
	// An MP4 free box keeps the replacement playable and the file size fixed.
	if originalSize.Size()-int64(len(want)) < 8 {
		t.Fatal("the replacement must leave room for a padding box")
	}
	padding := make([]byte, originalSize.Size()-int64(len(want)))
	binary.BigEndian.PutUint32(padding, uint32(len(padding)))
	copy(padding[4:], "free")
	if err := os.WriteFile(replacementFile, append(want, padding...), 0o644); err != nil {
		t.Fatal(err)
	}
	media := []string{originalFile, replacementFile}
	var current atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		index := current.Load()
		w.Header().Set("ETag", fmt.Sprintf("\"version-%d\"", index))
		http.ServeFile(w, req, media[index])
	}))
	defer origin.Close()
	reg, err := OpenRegistry(filepath.Join(root, "media.json"))
	if err != nil {
		t.Fatal(err)
	}
	url := origin.URL + "/video.mp4"
	original := reg.ID(url)
	open := func(id tl.MediaID) string {
		t.Helper()
		path, err := reg.Readable(id)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path, span string) (int, []byte, error) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", span)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		return resp.StatusCode, data, err
	}

	oldPath := open(original)
	if status, _, err := read(oldPath, "bytes=0-15"); status != http.StatusPartialContent || err != nil {
		t.Fatalf("initial read: HTTP %d, %v", status, err)
	}
	current.Store(1)
	if status, _, err := read(oldPath, "bytes=2097152-2097167"); status != http.StatusBadGateway || err != nil {
		t.Errorf("a cold block of the old media must fail: HTTP %d, %v", status, err)
	}
	replacement := reg.ID(url)
	if replacement == original {
		t.Fatal("replacement footage reused the original ID")
	}
	if _, err := reg.Locate(original); err == nil {
		t.Error("the old media ID still locates the replacement")
	}
	newPath := open(replacement)
	if newPath == oldPath {
		t.Error("replacement footage reused the original cache namespace")
	}
	if status, got, err := read(newPath, "bytes=0-255"); status != http.StatusPartialContent || err != nil || !bytes.Equal(got, want[:256]) {
		t.Errorf("replacement returned stale bytes: HTTP %d, %v", status, err)
	}
}
