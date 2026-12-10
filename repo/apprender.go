package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/play"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// App renders are derived data, not history: one file maps piece content to
// where an app render holds it (.vgit/renders.json).

var appMu sync.Mutex

func (r *Repo) appRenders() map[string]play.AppPiece {
	m := map[string]play.AppPiece{}
	b, err := os.ReadFile(r.S.Path("renders.json"))
	if err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

// PlayPieces cuts a version into pieces, using app renders where there are some.
func (r *Repo) PlayPieces(t *tl.Timeline) []*play.Piece {
	m := r.appRenders()
	if len(m) == 0 {
		return play.Pieces(t)
	}
	return play.WithAppRenders(play.Pieces(t), func(h string) (play.AppPiece, bool) { ap, ok := m[h]; return ap, ok })
}

// Unrendered lists the stretches of a version (piece-aligned, merged) that
// have no app render yet: exactly what an app plugin needs to render.
func (r *Repo) Unrendered(t *tl.Timeline) [][2]tl.Rat {
	m := r.appRenders()
	var out [][2]tl.Rat
	for _, p := range play.Pieces(t) {
		if _, ok := m[p.ContentHash()]; ok {
			continue
		}
		end := p.Start.Add(p.Dur)
		if n := len(out); n > 0 && out[n-1][1].Eq(p.Start) {
			out[n-1][1] = end
		} else {
			out = append(out, [2]tl.Rat{p.Start, end})
		}
	}
	return out
}

// Attach records an app's render of version rev, starting at from on its
// timeline: every piece it fully covers will play from it. Returns how many.
func (r *Repo) Attach(rev, file string, from tl.Rat, app string) (int, error) {
	t, _, err := r.Load(rev)
	if err != nil {
		return 0, err
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return 0, err
	}
	pr, err := media.ProbeFile(context.Background(), abs)
	if err != nil {
		return 0, fmt.Errorf("the app render is not readable: %w", err)
	}
	if !pr.Video {
		return 0, fmt.Errorf("%s has no picture", filepath.Base(file))
	}
	id := r.Media.ID(abs)
	if err := r.Media.Save(); err != nil {
		return 0, err
	}
	end := from.Add(ratOf(pr.Duration))
	appMu.Lock()
	defer appMu.Unlock()
	unlock, err := r.S.Lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	m := r.appRenders()
	n := 0
	tol := tl.R(1, 1000) // a container's duration can round a millisecond short
	for _, p := range play.Pieces(t) {
		if p.Start.Less(from) || end.Add(tol).Less(p.Start.Add(p.Dur)) {
			continue
		}
		m[p.ContentHash()] = play.AppPiece{Media: id, Src: p.Start.Sub(from), App: app}
		n++
	}
	if n == 0 {
		return 0, fmt.Errorf("the render (%.2fs from %.2fs) covers no whole piece of this version", pr.Duration, from.Float())
	}
	b, _ := json.MarshalIndent(m, "", " ")
	tmp := r.S.Path("renders.json.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return 0, err
	}
	return n, os.Rename(tmp, r.S.Path("renders.json"))
}

func ratOf(x float64) tl.Rat { return tl.R(int64(x*1e6+0.5), 1e6) }
