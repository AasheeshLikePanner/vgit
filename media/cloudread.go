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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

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
	ctx     context.Context
	cancel  context.CancelFunc
	users   int // guarded by cloudReader.mu
	mu      sync.Mutex
	changed chan struct{}
	data    []byte
	err     error
	done    bool
}

func newCloudRange() *cloudRange {
	ctx, cancel := context.WithCancel(context.Background())
	return &cloudRange{ctx: ctx, cancel: cancel, users: 1, changed: make(chan struct{})}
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

func (s *cloudRange) read(cancel <-chan struct{}, at, waitFor int64, complete bool) ([]byte, error) {
	for {
		s.mu.Lock()
		if s.err != nil {
			err := s.err
			s.mu.Unlock()
			return nil, err
		}
		if int64(len(s.data)) >= waitFor && (!complete || s.done) {
			data := s.data[at:]
			s.mu.Unlock()
			return data, nil
		}
		if s.done {
			s.mu.Unlock()
			return nil, io.ErrUnexpectedEOF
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
	sent := false
	writeRangeHeaders := func() {
		sent = true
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
		c.prefetch(context.Background(), f, last)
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
		base := b * blockSize
		path := c.blockPath(f, b)
		data, flight := c.openRange(f, base, min(int64(blockSize), f.size-base), path)
		for k := b + 1; k <= min(b+int64(ahead), last); k++ {
			c.prefetch(req.Context(), f, k)
		}
		end := min(base+blockSize, to+1)
		err := writeCloudBlock(w, req.Context().Done(), data, flight, off-base, end-base, func() {
			if !sent {
				writeRangeHeaders()
			}
		})
		if flight != nil {
			c.release(path, flight)
		}
		if err != nil {
			if !sent {
				http.Error(w, "source byte range unavailable", http.StatusBadGateway)
			}
			return // a short response makes ffmpeg report the read failure
		}
		off = end
		ahead = min(max(1, ahead*2), readAhead)
	}
}

func writeCloudBlock(w http.ResponseWriter, cancel <-chan struct{}, cached []byte, flight *cloudRange, at, end int64, headers func()) error {
	if flight == nil {
		headers()
		_, err := w.Write(cached[at:end])
		return err
	}
	for pos := at; pos < end; {
		data, err := flight.read(cancel, pos, pos+1, false)
		if err != nil {
			return err
		}
		if pos == at {
			headers()
		}
		n := min(int64(len(data)), end-pos)
		if _, err := w.Write(data[:n]); err != nil {
			return err
		}
		pos += n
	}
	return nil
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

func (c *cloudReader) prefetch(ctx context.Context, f *cloudFile, i int64) {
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
		flight := newCloudRange()
		c.inflight[p] = flight
		c.mu.Unlock()
		stop := context.AfterFunc(ctx, func() { c.release(p, flight) })
		go func() {
			defer func() { <-c.ahead }()
			defer stop()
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
	b, flight := c.openRange(f, off, size, p)
	if flight == nil {
		return b, nil
	}
	defer c.release(p, flight)
	return flight.read(cancel, 0, size, true)
}

func (c *cloudReader) openRange(f *cloudFile, off, size int64, p string) ([]byte, *cloudRange) {
	if b, err := os.ReadFile(p); err == nil && int64(len(b)) == size {
		return b, nil
	}
	c.mu.Lock()
	flight := c.inflight[p]
	if flight != nil {
		flight.users++
		c.mu.Unlock()
		return nil, flight
	}
	flight = newCloudRange()
	c.inflight[p] = flight
	c.mu.Unlock()
	go func() {
		select {
		case c.demand <- struct{}{}:
		case <-flight.ctx.Done():
			flight.update(nil, true, flight.ctx.Err())
			return
		}
		defer func() { <-c.demand }()
		c.fetchRange(f, off, size, p, flight)
	}()
	return nil, flight
}

func (c *cloudReader) release(path string, flight *cloudRange) {
	c.mu.Lock()
	defer c.mu.Unlock()
	flight.users--
	if flight.users == 0 && c.inflight[path] == flight {
		delete(c.inflight, path)
		flight.cancel()
	}
}

func (c *cloudReader) fetchRange(f *cloudFile, off, size int64, p string, flight *cloudRange) {
	defer func() {
		c.mu.Lock()
		if c.inflight[p] == flight {
			delete(c.inflight, p)
		}
		c.mu.Unlock()
		flight.cancel()
	}()
	if b, err := os.ReadFile(p); err == nil && int64(len(b)) == size {
		flight.update(b, true, nil)
		return
	}
	started := time.Now()
	var first time.Time
	var received int
	b, err := rangeGetProgress(flight.ctx, f.url, off, size, remoteInfo{Size: f.size, Tag: f.tag}, func(prefix []byte) {
		if first.IsZero() {
			first = time.Now()
		}
		received = len(prefix)
		flight.update(prefix, false, nil)
	})
	if os.Getenv("VGIT_PROFILE_SCRUB") != "" {
		fmt.Fprintf(os.Stderr, "[DEBUG-r4k] %s range off=%d size=%d received=%d first=%s wall=%s canceled=%t\n",
			started.UTC().Format(time.RFC3339Nano), off, size, received, first.Sub(started), time.Since(started), flight.ctx.Err() != nil)
	}
	if err == nil {
		_ = writeFileAtomic(p, b) // valid source bytes can be served even when the cache disk is full
	}
	flight.update(b, true, err)
}

func writeFileAtomic(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".*.part")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}
