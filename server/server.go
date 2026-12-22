// Package server exposes a repository over HTTP for players, review UIs and
// AI agents. It listens on localhost by default, rejects foreign Host headers
// (DNS rebinding) and non-JSON writes (browser CSRF), and can require a token.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/repo"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

//go:embed ui
var uiFiles embed.FS

type Server struct {
	R           *repo.Repo
	Play        *play.Renderer
	Token       string // optional bearer token
	SyncEnabled bool
	syncSlots   chan struct{}
}

func New(r *repo.Repo, parallel int) *Server {
	px := media.NewProxies(r.S.Path("proxies"), r.Media, parallel)
	px.Nice = true // proxies build in the background here; requests come first
	return &Server{
		R: r, Play: play.NewRenderer(r.S.Path("cache"), r.Media, px), Token: os.Getenv("VGIT_TOKEN"),
		SyncEnabled: os.Getenv("VGIT_HOSTED_SYNC") == "true", syncSlots: make(chan struct{}, 4),
	}
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	ui, _ := fs.Sub(uiFiles, "ui")
	m.Handle("GET /", http.FileServerFS(ui))
	m.HandleFunc("GET /api/status", s.status)
	m.HandleFunc("GET /api/branches", s.branches)
	m.HandleFunc("GET /api/log", s.log)
	m.HandleFunc("GET /api/timeline", s.timeline)
	m.HandleFunc("GET /api/premiere-snapshot", s.nativeSnapshotStatus)
	m.HandleFunc("GET /api/diff", s.diff)
	m.HandleFunc("GET /api/review/{rev}", s.review)
	m.HandleFunc("POST /api/review/{rev}", s.recordReview)
	m.HandleFunc("GET /api/play/{rev}/{file}", s.play)
	m.HandleFunc("GET /api/frame/{rev}", s.frame)
	m.HandleFunc("GET /api/waveform/{rev}", s.waveform)
	m.HandleFunc("POST /api/apply", s.apply)
	m.HandleFunc("POST /api/merge", s.merge)
	m.HandleFunc("POST /api/merge/preview", s.merge)
	m.HandleFunc("POST /api/resolve", s.resolve)
	m.HandleFunc("POST /api/take", s.take)
	m.HandleFunc("POST /api/undo", s.take)
	m.HandleFunc("GET /api/preview", s.preview)
	m.HandleFunc("POST /api/branch", s.branch)
	m.Handle("GET /api/sync/v1/bundle", s.syncAccess(s.getBundle))
	m.Handle("POST /api/sync/v1/push", s.syncAccess(s.pushBundle))
	return s.guard(m)
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "localhost" && host != "127.0.0.1" && host != "::1" && host != "[::1]" && os.Getenv("VGIT_ALLOW_HOST") != host {
			fail(w, http.StatusForbidden, "host %q not allowed (set VGIT_ALLOW_HOST to serve it)", r.Host)
			return
		}
		if s.Token != "" && r.Header.Get("Authorization") != "Bearer "+s.Token {
			fail(w, http.StatusUnauthorized, "missing or wrong token")
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/sync/v1/push" {
			r.Body = http.MaxBytesReader(w, r.Body, repo.BundleLimit)
		} else {
			mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if r.Method == http.MethodPost && mediaType != "application/json" {
				fail(w, http.StatusUnsupportedMediaType, "send JSON (Content-Type: application/json)")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
		}
		if err := tl.Safe(func() error { next.ServeHTTP(w, r); return nil }); err != nil {
			fail(w, http.StatusInternalServerError, "%v", err)
		}
	})
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, f string, a ...any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf(f, a...)})
}

// code maps repo errors to HTTP statuses agents can act on.
func code(err error) int {
	switch {
	case errors.Is(err, store.ErrStale), errors.Is(err, store.ErrExists), errors.Is(err, repo.ErrConflicts), errors.Is(err, repo.ErrApprovalRequired):
		return http.StatusConflict
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrCorrupt):
		return http.StatusInternalServerError
	}
	return http.StatusBadRequest
}

func (s *Server) failErr(w http.ResponseWriter, err error) { fail(w, code(err), "%v", err) }

func revOr(r *http.Request, k, def string) string {
	if v := r.URL.Query().Get(k); v != "" {
		return v
	}
	return def
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	b, c, _, err := s.R.Head()
	if err != nil {
		s.failErr(w, err)
		return
	}
	out := map[string]any{"branch": b}
	if c != nil {
		out["head"], out["conflicts"], out["warnings"] = c.Hash, c.Conflicts, c.Warnings
	}
	send(w, out)
}

func (s *Server) branches(w http.ResponseWriter, r *http.Request) {
	_, m, err := s.R.Branches()
	if err != nil {
		s.failErr(w, err)
		return
	}
	labels, _ := s.R.S.Refs("labels")
	send(w, map[string]any{"branches": m, "labels": labels})
}

func (s *Server) log(w http.ResponseWriter, r *http.Request) {
	h, err := s.R.S.ResolveRev(revOr(r, "rev", "HEAD"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	n, _ := strconv.Atoi(revOr(r, "n", "100"))
	cs, err := s.R.S.Log(h, n)
	if err != nil {
		s.failErr(w, err)
		return
	}
	type entry struct {
		Hash store.Hash `json:"hash"`
		*store.Commit
	}
	var out []entry
	for _, c := range cs {
		out = append(out, entry{c.Hash, c})
	}
	send(w, out)
}

type spanJSON struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

func (s *Server) timeline(w http.ResponseWriter, r *http.Request) {
	t, c, err := s.R.Load(revOr(r, "rev", "HEAD"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	sp := map[tl.ItemID]spanJSON{}
	for id, x := range t.Derive() {
		sp[id] = spanJSON{x.Start.Float(), x.End.Float()}
	}
	send(w, map[string]any{"commit": c.Hash, "timeline": t, "spans": sp, "duration": t.Duration().Float()})
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	a, ac, err := s.R.Load(revOr(r, "a", "HEAD~1"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	b, bc, err := s.R.Load(revOr(r, "b", "HEAD"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	if r.URL.Query().Get("shared") == "1" {
		base, err := s.R.S.MergeBase(ac.Hash, bc.Hash)
		if err != nil {
			s.failErr(w, err)
			return
		}
		if base == "" {
			fail(w, http.StatusUnprocessableEntity, "These versions have no saved cut in common.")
			return
		}
		if base != ac.Hash {
			a, ac, err = s.R.Load(string(base))
			if err != nil {
				s.failErr(w, err)
				return
			}
		}
	}
	ch := repo.VersionDiff(a, b, ac, bc)
	regions := play.Changes(a, b)
	if ac.RenderState() != bc.RenderState() {
		change := ch[len(ch)-1]
		region := play.Region{Kind: change.Kind, What: change.Describe()}
		if end := a.Duration().Float(); end > 0 {
			region.Before = &play.Span{End: end}
		}
		if end := b.Duration().Float(); end > 0 {
			region.After = &play.Span{End: end}
		}
		regions = append(regions, region)
	}
	send(w, map[string]any{"a": ac.Hash, "b": bc.Hash, "summary": tl.Summarize(ch), "changes": ch, "regions": regions})
}

var pieceRe = regexp.MustCompile(`^(\d{1,7})\.(ts|mp4)$`)

func (s *Server) play(w http.ResponseWriter, r *http.Request) {
	rev, file := r.PathValue("rev"), r.PathValue("file")
	h, err := s.R.S.ResolveRev(rev)
	if err != nil {
		s.failErr(w, err)
		return
	}
	if string(h) != rev && (file == "index.m3u8" || file == "pieces.json") { // address pieces by immutable commit hash
		http.Redirect(w, r, "/api/play/"+string(h)+"/"+file, http.StatusFound)
		return
	}
	t, c, err := s.R.Load(string(h))
	if err != nil {
		s.failErr(w, err)
		return
	}
	ps, err := s.R.PlayPieces(t, c)
	if err != nil {
		s.failErr(w, err)
		return
	}
	// the list of pieces can change (an app render attached later); a piece is
	// immutable only when asked for by its hash (?h=), which names its content
	w.Header().Set("Cache-Control", "no-cache")
	if file == "index.m3u8" {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		fmt.Fprint(w, play.Playlist(ps, func(i int) string { return strconv.Itoa(i) + ".ts?h=" + ps[i].Hash() }))
		return
	}
	if file == "pieces.json" { // for browser players that append pieces themselves
		type pieceJSON struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Hash  string  `json:"hash"`
		}
		out := make([]pieceJSON, len(ps))
		hashes := make([]string, len(ps))
		for i, p := range ps {
			hashes[i] = p.Hash()
			out[i] = pieceJSON{p.Start.Float(), p.Start.Add(p.Dur).Float(), hashes[i]}
		}
		send(w, map[string]any{"commit": h, "pieces": out, "fingerprint": play.HashPieceList(hashes)})
		return
	}
	m := pieceRe.FindStringSubmatch(file)
	if m == nil {
		fail(w, http.StatusNotFound, "no such file %q", file)
		return
	}
	i, _ := strconv.Atoi(m[1])
	if i >= len(ps) {
		fail(w, http.StatusNotFound, "piece %d past the end (%d pieces)", i, len(ps))
		return
	}
	if hash := r.URL.Query().Get("h"); hash != "" {
		if hash != ps[i].Hash() {
			fail(w, http.StatusConflict, "piece changed; reload the playback manifest")
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	p, err := s.Play.Render(ctx, ps[i], m[2])
	if err != nil {
		w.Header().Del("Cache-Control")
		fail(w, http.StatusInternalServerError, "%v", err)
		return
	}
	if p != s.Play.Path(ps[i], m[2]) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Vgit-Playback-Incomplete", "1")
	}
	w.Header().Set("Content-Type", map[string]string{"ts": "video/mp2t", "mp4": "video/mp4"}[m[2]])
	http.ServeFile(w, r, p)
}

func (s *Server) frame(w http.ResponseWriter, r *http.Request) {
	t, c, err := s.R.Load(r.PathValue("rev"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	sec, err := strconv.ParseFloat(revOr(r, "t", "0"), 64)
	if err != nil || !(sec >= 0 && sec <= 1e7) { // also rejects NaN
		fail(w, http.StatusBadRequest, "t must be seconds")
		return
	}
	// snap to the frame grid so equal requests share the cache
	at := tl.I(int64(sec * t.Rate.Float())).Div(t.Rate)
	pieces, err := s.R.PlayPieces(t, c)
	if err != nil {
		s.failErr(w, err)
		return
	}
	var b []byte
	complete := true
	if r.URL.Query().Get("review") == "1" {
		b = s.Play.PreparedFrame(r.Context(), pieces, at)
		if len(b) > 0 {
			w.Header().Set("X-Vgit-Frame-Source", "playback")
		}
	}
	if len(b) == 0 {
		b, complete, err = s.Play.FrameInWithStatus(r.Context(), pieces, t.Rate, at)
	}
	if err != nil {
		fail(w, http.StatusNotFound, "%v", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if !complete {
		w.Header().Set("X-Vgit-Playback-Incomplete", "1")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(b)
}

// waveform serves n loudness bytes (0..255) for one item's audio.
func (s *Server) waveform(w http.ResponseWriter, r *http.Request) {
	t, c, err := s.R.Load(r.PathValue("rev"))
	if err != nil {
		s.failErr(w, err)
		return
	}
	n, err := strconv.Atoi(revOr(r, "n", "200"))
	if err != nil {
		fail(w, http.StatusBadRequest, "n must be a number")
		return
	}
	b, err := s.Play.Peaks(r.Context(), t, tl.ItemID(r.URL.Query().Get("item")), n)
	if err != nil {
		fail(w, http.StatusNotFound, "%v", err)
		return
	}
	if string(c.Hash) == r.PathValue("rev") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(b)
}

// preview: the version as it would be with one conflict decided one way, not
// decided. Plays like any version; start/end say where the disputed item is.
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	h, cf, err := s.R.Preview(revOr(r, "rev", "HEAD"), q.Get("id"), q.Get("choice"))
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}
	load := func(rev string) *tl.Timeline {
		t, _, err := s.R.Load(rev)
		if err != nil {
			return nil
		}
		return t
	}
	chosen, current := load(string(h)), load(revOr(r, "rev", "HEAD"))
	send(w, map[string]any{"commit": h, "conflict": cf,
		"span": momentOf(chosen, current, cf.Item), "before": momentOf(current, chosen, cf.Item)})
}

// momentOf is where item plays in t. When t doesn't have it (one side
// removed or never added it), it is the moment the item would occupy: for a
// storyline clip, the cut where its predecessor in other ends now; for an
// overlay (title, sound effect), the same time it has in other, since removing
// an overlay moves nothing. So both sides of an add or a removal play the same
// moment, instead of the side without the clip playing from 0:00.
func momentOf(t, other *tl.Timeline, item tl.ItemID) *spanJSON {
	if t == nil {
		return nil
	}
	spans := t.Derive()
	if x, ok := spans[item]; ok {
		return &spanJSON{x.Start.Float(), x.End.Float()}
	}
	if other == nil {
		return nil
	}
	theirs, ok := other.Derive()[item]
	if !ok {
		return nil
	}
	at := theirs.Start
	if it := other.Items[item]; it != nil && it.Anchor == nil {
		at = tl.Rat{}
		for i, id := range other.Storyline {
			if id != item {
				continue
			}
			for j := i - 1; j >= 0; j-- { // the nearest earlier clip both sides still have
				if x, ok := spans[other.Storyline[j]]; ok {
					at = x.End
					break
				}
			}
			break
		}
	}
	return &spanJSON{at.Float(), at.Float()}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "bad JSON: %v", err)
		return false
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		fail(w, http.StatusBadRequest, "expected exactly one JSON value")
		return false
	}
	return true
}

// apply is the agent endpoint: edits against the commit the agent saw.
// 409 means someone else moved the branch; reload and try again.
func (s *Server) apply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Branch  string     `json:"branch"`
		Expect  store.Hash `json:"expect"`
		Edits   []tl.Edit  `json:"edits"`
		Message string     `json:"message"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Branch == "" || req.Expect == "" || len(req.Edits) == 0 {
		fail(w, http.StatusBadRequest, "branch, expect and edits are required")
		return
	}
	h, ch, err := s.R.Apply(req.Branch, req.Expect, req.Edits, req.Message)
	if err != nil {
		s.failErr(w, err)
		return
	}
	send(w, map[string]any{"commit": h, "changes": ch, "summary": tl.Summarize(ch)})
}

func (s *Server) merge(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From, Into, Message string
		Review              *repo.MergeReview
		Choices             map[string]string // preview only: decisions made while reviewing
	}
	if !decode(w, r, &req) {
		return
	}
	var res any
	var err error
	switch {
	case r.URL.Path == "/api/merge/preview":
		res, err = s.R.PreviewMerge(req.From, req.Into, req.Choices)
	case req.Review != nil:
		res, err = s.R.MergeReviewed(req.From, req.Into, req.Message, *req.Review)
	default:
		res, err = s.R.Merge(req.From, req.Into, req.Message)
	}
	if errors.Is(err, repo.ErrUpToDate) {
		send(w, map[string]any{"up_to_date": true})
		return
	}
	if err != nil {
		s.failErr(w, err)
		return
	}
	send(w, res)
}

// take (POST /api/take) brings one version's change onto a branch; undo
// (POST /api/undo) takes one change back. Body: {"rev", "branch", "message"}.
func (s *Server) take(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Rev, Branch, Message string
	}
	if !decode(w, r, &req) {
		return
	}
	f := s.R.Take
	if strings.HasSuffix(r.URL.Path, "/undo") {
		f = s.R.Undo
	}
	res, err := f(req.Rev, req.Branch, req.Message)
	if err != nil {
		s.failErr(w, err)
		return
	}
	send(w, res)
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Branch, ID, Choice string
		Expect             store.Hash
	}
	if !decode(w, r, &req) {
		return
	}
	h, left, err := s.R.ResolveAt(req.Branch, req.ID, req.Choice, req.Expect)
	if err != nil {
		s.failErr(w, err)
		return
	}
	send(w, map[string]any{"commit": h, "remaining": left})
}

func (s *Server) branch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name, From string
	}
	if !decode(w, r, &req) {
		return
	}
	if req.From == "" {
		req.From = "HEAD"
	}
	h, err := s.R.Branch(req.Name, req.From)
	if err != nil {
		s.failErr(w, err)
		return
	}
	send(w, map[string]any{"branch": req.Name, "commit": h})
}
