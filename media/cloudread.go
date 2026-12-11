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
	inflight map[string]*cloudRange
	demand   chan struct{}
	ahead    chan struct{}
}

// cloudRange publishes an append-only prefix of one origin response. FFmpeg
// can decode those bytes while the rest of the block is still arriving.
type cloudRange struct {
	mu      sync.Mutex
	changed chan struct{}
	data    []byte
	err     error
	done    bool
}

func (s *cloudRange) update(data []byte, done bool, err error) {
	s.mu.Lock()
	if data != nil {
		s.data = data
	}
	s.done, s.err = done, err
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

func (s *cloudRange) read(cancel <-chan struct{}, at, waitFor int64) ([]byte, error) {
	for {
		s.mu.Lock()
		if s.err != nil {
			err := s.err
			s.mu.Unlock()
			return nil, err
		}
		if int64(len(s.data)) >= waitFor || s.done {
			data := s.data[at:]
			s.mu.Unlock()
			return data, nil
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-cancel:
			return nil, fmt.Errorf("source read canceled")
		}
	}
}

var cloudReaders sync.Map // cache dir -> *cloudReader

func newCloudReader(dir string) *cloudReader {
	return &cloudReader{
		dir: dir, inflight: map[string]*cloudRange{},
		demand: make(chan struct{}, demandReads), ahead: make(chan struct{}, readAhead),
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
		ahead = readAhead // an open-ended seek into the file can start all reads at once
	}
	for b := off / blockSize; off <= to && req.Context().Err() == nil; b++ {
		for k := b + 1; k <= min(b+int64(ahead), last); k++ {
			c.prefetch(f, k)
		}
		base := b * blockSize
		end := min(base+blockSize, to+1)
		for off < end {
			lo := off - base
			data, err := c.readRange(req.Context().Done(), f, base, min(int64(blockSize), f.size-base), c.blockPath(f, b), lo, lo+1)
			if err != nil {
				if off == from {
					http.Error(w, "source byte range unavailable", http.StatusBadGateway)
				}
				return // a short response makes ffmpeg report the read failure
			}
			if off == from {
				writeRangeHeaders()
			}
			n := min(int64(len(data)), end-off)
			if n == 0 {
				return
			}
			if _, err := w.Write(data[:n]); err != nil {
				return // ffmpeg seeked away
			}
			off += n
		}
		ahead = min(max(1, ahead*2), readAhead)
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
		flight := &cloudRange{changed: make(chan struct{})}
		c.inflight[p] = flight
		c.mu.Unlock()
		go func() {
			defer func() { <-c.ahead }()
			c.fetchRange(f, i*blockSize, min(int64(blockSize), f.size-i*blockSize), p, flight)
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
	return c.readRange(cancel, f, off, size, p, 0, size)
}

func (c *cloudReader) readRange(cancel <-chan struct{}, f *cloudFile, off, size int64, p string, at, waitFor int64) ([]byte, error) {
	if b, err := os.ReadFile(p); err == nil && int64(len(b)) == size {
		return b[at:], nil
	}
	c.mu.Lock()
	flight := c.inflight[p]
	if flight != nil {
		c.mu.Unlock()
		return flight.read(cancel, at, waitFor)
	}
	flight = &cloudRange{changed: make(chan struct{})}
	c.inflight[p] = flight
	c.mu.Unlock()
	go func() {
		c.demand <- struct{}{}
		defer func() { <-c.demand }()
		c.fetchRange(f, off, size, p, flight)
	}()
	return flight.read(cancel, at, waitFor)
}

func (c *cloudReader) fetchRange(f *cloudFile, off, size int64, p string, flight *cloudRange) {
	defer func() {
		c.mu.Lock()
		delete(c.inflight, p)
		c.mu.Unlock()
	}()
	if b, err := os.ReadFile(p); err == nil && int64(len(b)) == size {
		flight.update(b, true, nil)
		return
	}
	b, err := rangeGetProgress(f.url, off, size, remoteInfo{Size: f.size, Tag: f.tag}, func(prefix []byte) {
		flight.update(prefix, false, nil)
	})
	if err == nil {
		_ = writeFileAtomic(p, b) // valid source bytes can be served even when the cache disk is full
	}
	flight.update(b, true, err)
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
