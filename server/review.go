package server

import (
	"net/http"

	"github.com/AasheeshLikePanner/vgit/repo"
)

func (s *Server) review(w http.ResponseWriter, r *http.Request) {
	view, err := s.R.Review(r.PathValue("rev"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	send(w, view)
}

func (s *Server) recordReview(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var change repo.ReviewChange
	if !decode(w, r, &change) {
		return
	}
	view, err := s.R.RecordReview(r.PathValue("rev"), change)
	if err != nil {
		s.failErr(w, err)
		return
	}
	send(w, view)
}
