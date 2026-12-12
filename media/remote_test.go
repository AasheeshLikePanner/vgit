package media

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestRangeResumesInterruptedVersionedResponse(t *testing.T) {
	for _, tag := range []string{`"original"`, `"replacement"`, ""} {
		t.Run(tag, func(t *testing.T) {
			var requests atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("If-Match") != `"original"` {
					t.Errorf("missing original version precondition")
				}
				if requests.Add(1) == 1 {
					w.Header().Set("ETag", `"original"`)
					w.Header().Set("Content-Range", "bytes 4-11/16")
					w.Header().Set("Content-Length", "8")
					w.WriteHeader(http.StatusPartialContent)
					io.WriteString(w, "abcd")
					return
				}
				if r.Header.Get("Range") != "bytes=8-11" {
					t.Errorf("got %s, want only the unread bytes", r.Header.Get("Range"))
					w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
					return
				}
				w.Header().Set("ETag", tag)
				w.Header().Set("Content-Range", "bytes 8-11/16")
				w.WriteHeader(http.StatusPartialContent)
				io.WriteString(w, "efgh")
			}))
			defer srv.Close()
			got, err := rangeGet(srv.URL, 4, 8, remoteInfo{Size: 16, Tag: `"original"`})
			if tag == `"original"` {
				if err != nil || string(got) != "abcdefgh" {
					t.Fatalf("reading interrupted range: %q, %v", got, err)
				}
			} else if err == nil || got != nil {
				t.Fatalf("accepted a resumed response without the same strong ETag: %q, %v", got, err)
			}
		})
	}
}

// Footage at a URL gets the id the same bytes get on disk (so a laptop and a
// cloud worker agree), from byte-range reads alone; it is located while it is
// unchanged, and a different file put at the same URL is not taken for it.
func TestURLFootageSameIdentityAsDisk(t *testing.T) {
	d := t.TempDir()
	big := make([]byte, 40<<20) // over the whole-file threshold: sampled
	for i := range big {
		big[i] = byte(i*13 + i/7)
	}
	small := []byte("a small file, read whole")
	os.WriteFile(filepath.Join(d, "big.mov"), big, 0o644)
	os.WriteFile(filepath.Join(d, "small.wav"), small, 0o644)
	var reads atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			reads.Add(1)
		}
		http.ServeFile(w, r, filepath.Join(d, filepath.Base(r.URL.Path)))
	}))
	defer srv.Close()

	reg, _ := OpenRegistry(filepath.Join(d, "m.json"))
	for _, name := range []string{"big.mov", "small.wav"} {
		disk, _, err := SampleID(filepath.Join(d, name))
		if err != nil {
			t.Fatal(err)
		}
		u := srv.URL + "/" + name
		if got := reg.ID(u); got != disk {
			t.Fatalf("%s: URL id %s, disk id %s", name, got, disk)
		}
		if p, err := reg.Locate(disk); err != nil || p != u {
			t.Fatalf("%s: locate gave %q, %v", name, p, err)
		}
	}
	before := reads.Load()
	reg.ID(srv.URL + "/big.mov") // unchanged: no new download
	if after := reads.Load(); after != before {
		t.Fatalf("an unchanged URL was read again (%d range requests)", after-before)
	}
	// a different file at the same URL is new footage, and the old id is offline there
	old := reg.ID(srv.URL + "/big.mov")
	big[0] ^= 0xff
	os.WriteFile(filepath.Join(d, "big.mov"), big, 0o644)
	os.Chtimes(filepath.Join(d, "big.mov"), fixedTime, fixedTime) // new Last-Modified
	reachable.Delete(srv.URL + "/big.mov")
	if _, err := reg.Locate(old); err == nil {
		t.Fatal("the old footage should be offline once the URL holds other bytes")
	}
	if reg.ID(srv.URL+"/big.mov") == old {
		t.Fatal("other bytes at the same URL must get a new id")
	}
}

var fixedTime = time.Unix(1_800_000_000, 0)
