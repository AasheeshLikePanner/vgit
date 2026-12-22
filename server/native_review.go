package server

import (
	"net/http"
	"os"
	"regexp"

	"github.com/AasheeshLikePanner/vgit/store"
)

var fullNativeReviewRevision = regexp.MustCompile(`^[0-9a-f]{64}$`)

// A native snapshot is an optional, machine-local sidecar; it isn't a
// synchronized commit object or editable timeline. Report only an observation
// of the entry, not its contents, path, size, digest or verified status.
func (s *Server) nativeSnapshotStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	h := r.URL.Query().Get("rev")
	if !fullNativeReviewRevision.MatchString(h) {
		fail(w, http.StatusBadRequest, "full revision required")
		return
	}
	if _, err := s.R.S.ReadCommit(store.Hash(h)); err != nil {
		fail(w, http.StatusNotFound, "version not found")
		return
	}
	send(w, map[string]string{"commit": h, "status": localNativeSnapshotStatus(s.R.S.Path("native-premiere"), h)})
}

func localNativeSnapshotStatus(dir, rev string) string {
	initial, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return "absent"
	}
	if err != nil || !initial.IsDir() {
		return "unavailable"
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "unavailable"
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(initial, opened) {
		return "unavailable"
	}
	entry, err := root.Lstat(rev + ".snapshot")
	status := "unavailable"
	switch {
	case os.IsNotExist(err):
		status = "absent"
	case err == nil && entry.Mode().IsRegular() && entry.Size() > 0:
		status = "present-unverified"
	}
	// Fail closed on a directory move detectable before this observation ends.
	// A later filesystem change is possible; the result is not a lock or a hash.
	final, err := os.Lstat(dir)
	if err != nil || !final.IsDir() || !os.SameFile(opened, final) {
		return "unavailable"
	}
	return status
}
