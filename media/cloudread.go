package media

// ffmpeg reads a URL over one connection and forgets it when it exits, so
// every 2 s piece of cloud footage paid for its own slow, serial download
// (measured: 17 s per piece from S3 on a home line, while 8 parallel range
// requests fetched the same bytes 3.5x faster). Cloud footage is therefore
// handed to ffmpeg as a local http URL served from here: 2 MiB blocks fetched
// with parallel range requests, read ahead while ffmpeg keeps reading, and
// kept in the playback cache (one file per block, trimmed by vgit gc -cache),
// so the next piece, preview or frame that needs those bytes reads them locally.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

const (
	blockSize   = 2 << 20
	mp4Header   = 64 << 10
	readAhead   = 16
	demandReads = 4 // keep capacity for seeks even when another reader is reading ahead
)

type cloudFile struct {
	url, key string
	size     int64
	tag      string
}

type cloudReader struct {
	dir      string
	once     sync.Once
	addr     string
	err      error
	files    sync.Map // token -> *cloudFile
	mu       sync.Mutex
	inflight map[string]chan struct{}
	demand   chan struct{}
	ahead    chan struct{}
}

var cloudReaders sync.Map // cache dir -> *cloudReader

func newCloudReader(dir string) *cloudReader {
	ahead := readAhead
	if limit, err := strconv.Atoi(os.Getenv("VGIT_CLOUD_READ_AHEAD")); err == nil && limit > 0 && limit <= readAhead {
		ahead = limit
	}
	return &cloudReader{
		dir: dir, inflight: map[string]chan struct{}{},
		demand: make(chan struct{}, demandReads), ahead: make(chan struct{}, ahead),
	}
}

// Readable is Locate for handing footage to ffmpeg: cloud footage comes back
// as a local URL that reads through the block cache.
func (r *Registry) Readable(id tl.MediaID) (string, error) {
	p, info, err := r.locate(id)
	if err != nil || !IsURL(p) || r.path == "" {
		return p, err
	}
	dir := filepath.Join(filepath.Dir(r.path), "cache")
	v, _ := cloudReaders.LoadOrStore(dir, newCloudReader(dir))
	return v.(*cloudReader).serve(p, id, info)
}

func (c *cloudReader) serve(u string, id tl.MediaID, info remoteInfo) (string, error) {
	c.once.Do(func() {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			c.err = err
			return
		}
		c.addr = l.Addr().String()
		go http.Serve(l, c)
	})
	if c.err != nil {
		return "", c.err
	}
	// Include the media ID to separate known versions even without a validator.
	// The new namespace also avoids blocks cached before conditional reads.
	h := sha256.Sum256([]byte(string(id) + "|" + u + "|" + strconv.FormatInt(info.Size, 10) + "|" + info.Tag))
	key := hex.EncodeToString(h[:12]) // a changed file (new ETag) gets new blocks
	c.files.Store(key, &cloudFile{url: u, key: key, size: info.Size, tag: info.Tag})
	name := u[strings.LastIndex(u, "/")+1:]
	if i := strings.IndexAny(name, "?#"); i >= 0 {
		name = name[:i]
	}
	return fmt.Sprintf("http://%s/%s/%s", c.addr, key, name), nil
}

func (c *cloudReader) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	key, _, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/"), "/")
	v, ok := c.files.Load(key)
	if !ok {
		http.NotFound(w, req)
		return
	}
	f := v.(*cloudFile)
	from, to, partial, ok := byteRange(req.Header.Get("Range"), f.size)
	if !ok {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", f.size))
		http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Accept-Ranges", "bytes")
	writeRangeHeaders := func() {
		w.Header().Set("Content-Length", strconv.FormatInt(to-from+1, 10))
		if partial {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, f.size))
			w.WriteHeader(http.StatusPartialContent)
		}
	}
	if req.Method == http.MethodHead {
		writeRangeHeaders()
		return
	}
	last := to / blockSize
	ahead := 1 // avoid an eager fetch at the head when the demuxer is only opening the file
	off := from
	if from == 0 && last > 1 && to == f.size-1 && strings.EqualFold(filepath.Ext(req.URL.Path), ".mp4") {
		// A non-faststart MP4 can need its tail index before it can seek. Start
		// that read alongside the header instead of speculating on more media.
		c.prefetch(f, last)
		ahead = 0
		if _, err := os.Stat(c.blockPath(f, 0)); err != nil {
			prefix, err := c.cachedRange(req.Context().Done(), f, 0, mp4Header, filepath.Join(c.dir, "cloud-"+f.key+"-header.blk"))
			if err == nil {
				writeRangeHeaders()
				if _, err := w.Write(prefix); err != nil {
					return
				}
				// Let FFmpeg read the atom headers and issue its seek while the
				// full leading block is still in flight.
				_ = http.NewResponseController(w).Flush()
				off = int64(len(prefix))
			}
		}
	} else if from >= blockSize && to-from >= 2*blockSize {
		ahead = cap(c.ahead) // an open-ended seek into the file can start all reads at once
	}
	for b := off / blockSize; off <= to && req.Context().Err() == nil; b++ {
		for k := b + 1; k <= min(b+int64(ahead), last); k++ {
			c.prefetch(f, k)
		}
		data, err := c.block(req.Context().Done(), f, b)
		if err != nil {
			if off == from {
				http.Error(w, "source byte range unavailable", http.StatusBadGateway)
			}
			return // the connection drops; ffmpeg reports the read error
		}
		if off == from {
			writeRangeHeaders()
		}
		lo := off - b*blockSize
		hi := min(int64(len(data)), to-b*blockSize+1)
		if _, err := w.Write(data[lo:hi]); err != nil {
			return // ffmpeg seeked away
		}
		off = b*blockSize + hi
		ahead = min(max(1, ahead*2), cap(c.ahead))
	}
}

// byteRange parses "bytes=a-b", "bytes=a-" and "bytes=-n" (one range).
func byteRange(h string, size int64) (from, to int64, partial, ok bool) {
	if h == "" {
		return 0, size - 1, false, size > 0
	}
	spec, found := strings.CutPrefix(h, "bytes=")
	a, b, dash := strings.Cut(spec, "-")
	if !found || !dash || strings.Contains(spec, ",") {
		return 0, 0, false, false
	}
	var err error
	switch {
	case a == "":
		n, e := strconv.ParseInt(b, 10, 64)
		from, to, err = max(0, size-n), size-1, e
	case b == "":
		from, err = strconv.ParseInt(a, 10, 64)
		to = size - 1
	default:
		from, err = strconv.ParseInt(a, 10, 64)
		if err == nil {
			to, err = strconv.ParseInt(b, 10, 64)
		}
		to = min(to, size-1)
	}
	return from, to, true, err == nil && from >= 0 && from <= to && from < size
}

func (c *cloudReader) prefetch(f *cloudFile, i int64) {
	p := c.blockPath(f, i)
	if _, err := os.Stat(p); err == nil {
		return
	}
	c.mu.Lock()
	if c.inflight[p] != nil {
		c.mu.Unlock()
		return
	}
	select {
	case c.ahead <- struct{}{}:
		done := make(chan struct{})
		c.inflight[p] = done
		c.mu.Unlock()
		go func() {
			defer func() { <-c.ahead }()
			_, _ = c.fetchRange(f, i*blockSize, min(int64(blockSize), f.size-i*blockSize), p, done)
		}()
	default:
		c.mu.Unlock()
		// Skip speculative reads under load. A later iteration can try again.
	}
}

func (c *cloudReader) blockPath(f *cloudFile, i int64) string {
	return filepath.Join(c.dir, fmt.Sprintf("cloud-%s-%d.blk", f.key, i))
}

// block returns block i of the file from the cache, fetching it once however
// many readers want it.
func (c *cloudReader) block(cancel <-chan struct{}, f *cloudFile, i int64) ([]byte, error) {
	off := i * blockSize
	return c.cachedRange(cancel, f, off, min(int64(blockSize), f.size-off), c.blockPath(f, i))
}

func (c *cloudReader) cachedRange(cancel <-chan struct{}, f *cloudFile, off, size int64, p string) ([]byte, error) {
	for {
		if b, err := os.ReadFile(p); err == nil {
			return b, nil
		}
		c.mu.Lock()
		if wait, busy := c.inflight[p]; busy {
			c.mu.Unlock()
			select {
			case <-wait:
			case <-cancel:
				return nil, fmt.Errorf("source read canceled")
			}
			if _, err := os.Stat(p); err != nil {
				return nil, fmt.Errorf("fetching %s at byte %d failed", f.url, off)
			}
			continue
		}
		done := make(chan struct{})
		c.inflight[p] = done
		c.mu.Unlock()
		// The owner finishes the fetch for other waiters once admitted.
		c.demand <- struct{}{}
		defer func() { <-c.demand }()
		return c.fetchRange(f, off, size, p, done)
	}
}

func (c *cloudReader) fetchRange(f *cloudFile, off, size int64, p string, done chan struct{}) ([]byte, error) {
	defer func() {
		c.mu.Lock()
		delete(c.inflight, p)
		close(done)
		c.mu.Unlock()
	}()
	if b, err := os.ReadFile(p); err == nil {
		return b, nil
	}
	// A single stalled block can hold up a whole GOP while the rest is ready.
	// Retry the small block promptly, then allow the usual timeout on slow links.
	b, err := rangeGetWithFirstAttempt(f.url, off, size, remoteInfo{Size: f.size, Tag: f.tag}, rangeFirstAttempt)
	if err == nil {
		err = writeFileAtomic(p, b)
	}
	return b, err
}

func writeFileAtomic(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.part", p, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
