package server

import (
	"errors"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/store"
)

// Sync is authorized separately from the review UI by a local TLS proxy.
// The proxy strips spoofed headers and sets this one only for authenticated
// editors accessing the sync routes.
func (s *Server) syncAccess(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !s.SyncEnabled || !net.ParseIP(host).IsLoopback() || r.Header.Get("X-Vgit-Hosted-Sync") != "1" {
			fail(w, http.StatusNotFound, "hosted sync is unavailable")
			return
		}
		select {
		case s.syncSlots <- struct{}{}:
			defer func() { <-s.syncSlots }()
		default:
			w.Header().Set("Retry-After", "5")
			fail(w, http.StatusServiceUnavailable, "too many transfers; try again in a moment")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	})
}

func (s *Server) getBundle(w http.ResponseWriter, r *http.Request) {
	b, err := repo.PrepareBundle(s.R, r.URL.Query().Get("ref"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	defer b.Close()
	w.Header().Set("Content-Type", repo.BundleType)
	if err := b.Write(r.Context(), w); err != nil && r.Context().Err() == nil {
		log.Printf("vgit: write hosted bundle: %v", err)
	}
}

func (s *Server) pushBundle(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != repo.BundleType {
		fail(w, http.StatusUnsupportedMediaType, "expected a vgit repository bundle")
		return
	}
	if r.ContentLength > repo.BundleLimit {
		fail(w, http.StatusRequestEntityTooLarge, "bundle exceeds the transfer size limit")
		return
	}
	from, into := r.URL.Query().Get("from"), r.URL.Query().Get("into")
	for _, ref := range []string{from, into} {
		if err := store.CheckRefName(ref); err != nil {
			s.failErr(w, err)
			return
		}
	}
	if strings.HasPrefix(from, "heads/") != strings.HasPrefix(into, "heads/") {
		fail(w, http.StatusBadRequest, "branches transfer to branches and labels transfer to labels")
		return
	}
	source, cleanup, err := repo.ReceiveBundle(r.Context(), r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "bundle exceeds the transfer size limit")
			return
		}
		s.failErr(w, err)
		return
	}
	defer cleanup()
	if r.Context().Err() != nil {
		return
	}
	tip, err := s.R.SyncRef(source, from, into)
	if err != nil {
		s.failErr(w, err)
		return
	}
	send(w, map[string]store.Hash{"commit": tip})
}
