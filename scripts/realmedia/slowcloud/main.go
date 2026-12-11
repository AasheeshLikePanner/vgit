// slowcloud DIR ADDR: serves DIR like a cloud bucket, with a fixed delay per
// request, a per-connection rate and a shared total rate; logs bytes served.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

var (
	lat   = flag.Duration("lat", 300*time.Millisecond, "delay before each response")
	conn  = flag.Float64("conn", 2e6, "bytes/s per connection")
	total = flag.Float64("total", 12e6, "bytes/s for all connections")
	each  = flag.Bool("v", false, "log every request: method, range, bytes sent, time taken")
	sent  atomic.Int64
	reqs  atomic.Int64
	mu    sync.Mutex
	next  = time.Now() // when the shared link is free again
)

type slow struct {
	http.ResponseWriter
	start time.Time
	n     float64
}

func (s *slow) Write(b []byte) (int, error) {
	done := 0
	for len(b) > 0 {
		k := min(len(b), 32<<10)
		mu.Lock()
		if now := time.Now(); next.Before(now) {
			next = now
		}
		next = next.Add(time.Duration(float64(k) / *total * 1e9))
		wait := time.Until(next)
		mu.Unlock()
		s.n += float64(k)
		if w := time.Until(s.start.Add(time.Duration(s.n / *conn * 1e9))); w > wait {
			wait = w
		}
		time.Sleep(wait)
		n, err := s.ResponseWriter.Write(b[:k])
		done += n
		sent.Add(int64(n))
		if err != nil {
			return done, err
		}
		b = b[k:]
	}
	return done, nil
}

func main() {
	flag.Parse()
	dir, addr := flag.Arg(0), flag.Arg(1)
	go func() {
		for range time.Tick(10 * time.Second) {
			log.Printf("requests %d, sent %.1f MB", reqs.Load(), float64(sent.Load())/1e6)
		}
	}()
	log.Fatal(http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		time.Sleep(*lat)
		f, err := os.Open(filepath.Join(dir, filepath.Base(r.URL.Path)))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		fi, _ := f.Stat()
		w.Header().Set("ETag", `"`+fi.ModTime().UTC().Format(time.RFC3339Nano)+`"`)
		sw := &slow{ResponseWriter: w, start: time.Now()}
		http.ServeContent(sw, r, fi.Name(), fi.ModTime(), f)
		if *each {
			log.Printf("%s %s range=%q sent=%d in %v", r.Method, fi.Name(), r.Header.Get("Range"), int64(sw.n), time.Since(sw.start).Round(time.Millisecond))
		}
	})))
}
