package media

// Footage at an http(s) URL (a cloud bucket, a CDN) is identified, probed and
// read where it is. Identity is the same sampled id a copy on disk gets
// (SampleID): the 32 sampled 1 MiB blocks are fetched with byte-range
// requests, in parallel, so a 10 GB file costs 32 MiB of download and the
// same footage has one id on a laptop and in the cloud. ffmpeg reads URLs
// itself, so probing, frames, renders and proxy windows need nothing more.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// IsURL reports footage addressed over http(s).
func IsURL(u string) bool {
	l := strings.ToLower(u)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")
}

var httpc = &http.Client{Timeout: 2 * time.Minute}

type remoteInfo struct {
	Size int64
	Tag  string // ETag, else Last-Modified: changes when the file does
}

func headURL(u string) (remoteInfo, error) {
	resp, err := httpc.Head(u)
	if err != nil {
		return remoteInfo{}, err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return remoteInfo{}, fmt.Errorf("%s: %s", u, resp.Status)
	}
	if resp.ContentLength <= 0 {
		return remoteInfo{}, fmt.Errorf("%s: the server does not say how big the file is", u)
	}
	tag := resp.Header.Get("ETag")
	if tag == "" {
		tag = resp.Header.Get("Last-Modified")
	}
	return remoteInfo{Size: resp.ContentLength, Tag: tag}, nil
}

// rangeGet reads n bytes at off, retrying a few times (clouds drop connections).
func rangeGet(u string, off, n int64) ([]byte, error) {
	end := off + n - 1
	wanted := fmt.Sprintf("%d-%d", off, end)
	var last error
	for try := 0; try < 4; try++ {
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("Range", "bytes="+wanted)
		resp, err := httpc.Do(req)
		if err != nil {
			last = err
			time.Sleep(time.Duration(try+1) * 300 * time.Millisecond)
			continue
		}
		if resp.StatusCode != http.StatusPartialContent && !(resp.StatusCode == http.StatusOK && off == 0) {
			resp.Body.Close()
			return nil, fmt.Errorf("%s: byte ranges not served (%s)", u, resp.Status)
		}
		if resp.StatusCode == http.StatusPartialContent {
			value := resp.Header.Get("Content-Range")
			unit, span, _ := strings.Cut(value, " ")
			actual, total, hasTotal := strings.Cut(span, "/")
			size, parseErr := strconv.ParseInt(total, 10, 64)
			if !strings.EqualFold(unit, "bytes") || actual != wanted || !hasTotal ||
				(total != "*" && (parseErr != nil || size <= end)) {
				resp.Body.Close()
				return nil, fmt.Errorf("%s: requested bytes %s, received Content-Range %q", u, wanted, value)
			}
		}
		b := make([]byte, n)
		_, err = io.ReadFull(resp.Body, b)
		resp.Body.Close()
		if err == nil {
			return b, nil
		}
		last = err
	}
	return nil, last
}

// SampleIDURL gives a URL's footage the id SampleID gives the same bytes on
// disk, and its quick hash (as QuickHash), from range requests alone.
func SampleIDURL(u string, size int64) (tl.MediaID, string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "vgit-s1|%d|", size)
	var first, last []byte
	if size <= sampleBlocks*sampleBlock {
		all, err := rangeGet(u, 0, size)
		if err != nil {
			return "", "", err
		}
		h.Write(all)
		first = all[:min(int64(len(all)), quickChunk)]
		if size > 2*quickChunk {
			last = all[size-quickChunk:]
		}
	} else {
		step := (size - sampleBlock) / (sampleBlocks - 1)
		blocks := make([][]byte, sampleBlocks)
		errs := make([]error, sampleBlocks)
		var wg sync.WaitGroup
		gate := make(chan struct{}, 8)
		for i := range blocks {
			wg.Add(1)
			gate <- struct{}{}
			go func() {
				defer func() { <-gate; wg.Done() }()
				blocks[i], errs[i] = rangeGet(u, int64(i)*step, sampleBlock)
			}()
		}
		wg.Wait()
		for i, b := range blocks {
			if errs[i] != nil {
				return "", "", errs[i]
			}
			h.Write(b)
		}
		first, last = blocks[0][:quickChunk], blocks[sampleBlocks-1] // the last block ends the file
	}
	q := sha256.New()
	fmt.Fprintf(q, "%d|", size)
	q.Write(first)
	if size > 2*quickChunk {
		q.Write(last)
	}
	return tl.MediaID("s1:" + hex.EncodeToString(h.Sum(nil))), hex.EncodeToString(q.Sum(nil)), nil
}

// remoteID is ID for a URL: cached by URL, size and ETag, so an unchanged file
// is never fetched again.
func (r *Registry) remoteID(u string) tl.MediaID {
	info, err := headURL(u)
	r.mu.Lock()
	s, known := r.Seen[u]
	r.mu.Unlock()
	if err != nil { // unreachable now: keep what it was known as
		if known {
			return s.ID
		}
		return tl.MediaID("path:" + u)
	}
	if known && s.Size == info.Size && s.Tag == info.Tag {
		r.markReachable(u)
		return s.ID
	}
	id, q, err := SampleIDURL(u, info.Size)
	if err != nil {
		return tl.MediaID("path:" + u)
	}
	r.mu.Lock()
	e := r.Entries[id]
	if e == nil {
		e = &Entry{ID: id, Size: info.Size, Quick: q}
		r.Entries[id] = e
	}
	e.Paths = append([]string{u}, without(e.Paths, u)...)
	r.Seen[u] = seen{Size: info.Size, ID: id, Tag: info.Tag}
	r.mark(id, u)
	r.mu.Unlock()
	r.markReachable(u)
	return id
}

// A URL that answered recently is not asked again for a minute: rendering a
// timeline locates its footage once per piece.
var reachable sync.Map // url -> time.Time

func (r *Registry) markReachable(u string) { reachable.Store(u, time.Now()) }

// locateURL says whether a URL still holds footage of this size and tag.
func (r *Registry) locateURL(u string, e *Entry) bool {
	if t, ok := reachable.Load(u); ok && time.Since(t.(time.Time)) < time.Minute {
		return true
	}
	info, err := headURL(u)
	if err != nil || info.Size != e.Size {
		return false
	}
	r.mu.Lock()
	s, ok := r.Seen[u]
	r.mu.Unlock()
	if !ok || s.Tag != info.Tag { // changed in place: same bytes?
		id, _, err := SampleIDURL(u, info.Size)
		if err != nil || id != e.ID {
			return false
		}
		r.mu.Lock()
		r.Seen[u] = seen{Size: info.Size, ID: e.ID, Tag: info.Tag}
		r.mark("", u)
		r.mu.Unlock()
	}
	r.markReachable(u)
	return true
}

// Windowed reports footage proxied in windows rather than whole: long sources,
// and anything at a URL (only the minutes a cut uses are ever read over the network).
func (e *Entry) Windowed() bool {
	if e == nil || e.Probe == nil || e.Probe.StillImage {
		return false
	}
	if e.Probe.Duration > LongSource {
		return true
	}
	for _, p := range e.Paths {
		if IsURL(p) {
			return true
		}
	}
	return false
}
