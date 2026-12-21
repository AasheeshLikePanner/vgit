package repo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/play"
	"github.com/AasheeshLikePanner/vgit/store"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Older commits can still read the original registry. All new writes use
// a manifest owned by one commit, including writes to older commits.
func (r *Repo) readRenders(c *store.Commit) (map[string]play.AppPiece, error) {
	if c == nil {
		return nil, nil
	}
	m, err := readRenderManifest(r.S.Path("renders", string(c.Hash)+".json"))
	if errors.Is(err, os.ErrNotExist) && c.AppState == nil {
		m, err = readRenderManifest(r.S.Path("renders.json"))
	}
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return m, err
}

func readRenderManifest(path string) (map[string]play.AppPiece, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := map[string]play.AppPiece{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("read app renders %s: %w", filepath.Base(path), err)
	}
	return m, nil
}

func (r *Repo) inheritRenders(c *store.Commit, t *tl.Timeline, sources ...*store.Commit) error {
	kept, err := r.inheritedRenders(c.RenderState(), t, sources...)
	if err != nil || len(kept) == 0 {
		return err
	}
	return r.S.WriteRenderManifest(c.Hash, tl.Canon(kept), true)
}

func (r *Repo) inheritedRenders(state string, t *tl.Timeline, sources ...*store.Commit) (map[string]play.AppPiece, error) {
	kept := map[string]play.AppPiece{}
	var pieces []*play.Piece
	for _, source := range sources {
		if source == nil || state != source.RenderState() {
			continue
		}
		m, err := r.readRenders(source)
		if err != nil {
			return nil, err
		}
		if len(m) == 0 {
			continue
		}
		if pieces == nil {
			pieces = play.Pieces(t)
		}
		for _, p := range pieces {
			key := p.ContentHash()
			if _, exists := kept[key]; exists {
				continue
			}
			if ap, ok := m[key]; ok && !ap.PinnedOnly {
				kept[key] = ap
			}
		}
	}
	return kept, nil
}

// PlayPieces cuts a version into pieces, using its own app renders.
func (r *Repo) PlayPieces(t *tl.Timeline, c *store.Commit) ([]*play.Piece, error) {
	m, err := r.readRenders(c)
	if err != nil {
		return nil, err
	}
	pieces := play.Pieces(t)
	if len(m) == 0 {
		return pieces, nil
	}
	return play.WithAppRenders(pieces, func(h string) (play.AppPiece, bool) { ap, ok := m[h]; return ap, ok }), nil
}

// RenderMedia returns the assets referenced by the version's playable pieces.
func (r *Repo) RenderMedia(t *tl.Timeline, c *store.Commit) (map[tl.MediaID]int, error) {
	m, err := r.readRenders(c)
	if err != nil || len(m) == 0 {
		return nil, err
	}
	used := map[tl.MediaID]int{}
	for _, piece := range play.Pieces(t) {
		if asset, ok := m[piece.ContentHash()]; ok {
			used[asset.Media]++
		}
	}
	return used, nil
}

// Unrendered lists the piece-aligned stretches without an app render.
func (r *Repo) Unrendered(t *tl.Timeline, c *store.Commit) ([][2]tl.Rat, error) {
	m, err := r.readRenders(c)
	if err != nil {
		return nil, err
	}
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
	return out, nil
}

// Attach records an app's render of version rev, starting at from on its
// timeline: every piece it fully covers will play from it. Returns how many.
func (r *Repo) Attach(rev, file string, from tl.Rat, app string) (int, error) {
	t, c, err := r.Load(rev)
	if err != nil {
		return 0, err
	}
	staged, id, err := r.stageRenderAsset(file)
	if err != nil {
		return 0, err
	}
	defer os.Remove(staged)
	pr, err := media.ProbeFile(context.Background(), staged)
	if err != nil {
		return 0, fmt.Errorf("cannot read the app render %q: %w", file, err)
	}
	if !pr.Video || pr.StillImage || pr.Duration <= 0 {
		return 0, fmt.Errorf("%s has no timed video", filepath.Base(file))
	}
	duration := pr.Duration
	if pr.VideoDuration > 0 {
		duration = pr.VideoDuration
	}
	return r.attachStagedRender(context.Background(), t, c, staged, id, from, ratOf(duration), app, !pr.Audio, false)
}

// AttachVerifiedReview archives the very bytes whose digest and complete
// decode were checked here. Unlike Attach, it will not attach partial ranges
// or inherit playback from this artifact into a different commit.
func (r *Repo) AttachVerifiedReview(ctx context.Context, rev, file, digest string, size int64, expected media.ReviewProbe) (int, error) {
	wantID := media.RenderAssetID(digest)
	if _, err := r.Media.RenderAssetPath(wantID); err != nil || size <= 0 {
		return 0, errors.New("verified attachment needs an exact render digest and byte length")
	}
	if len(rev) != 64 || expected.AudioCh <= 0 {
		return 0, errors.New("verified attachment needs a full commit hash and a decoded audio mix")
	}
	t, c, err := r.Load(rev)
	if err != nil {
		return 0, err
	}
	if string(c.Hash) != rev || len(c.Conflicts) != 0 {
		return 0, errors.New("exact pinned commit unavailable or contains open merge decisions")
	}
	if !t.Rate.Eq(expected.Rate) || expected.Frames < 1 {
		return 0, errors.New("expected render profile disagrees with the pinned timeline")
	}
	dir, err := os.MkdirTemp(r.S.Path("tmp"), "verified-render-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	staged, id, err := stageRenderAssetIn(ctx, file, dir, size)
	if err != nil {
		return 0, err
	}
	if id != wantID {
		return 0, errors.New("render bytes do not match the verified receipt")
	}
	probed, err := media.ProbeReviewRender(ctx, staged, expected.ReviewProfile)
	if err != nil {
		return 0, err
	}
	if *probed != expected {
		return 0, errors.New("measured render profile does not match the verified receipt")
	}
	return r.attachStagedRender(ctx, t, c, staged, id, tl.I(0), probed.VideoStreamDuration, "premiere-review", false, true)
}

// Publish a complete manifest under the same repository lock used by Attach,
// transfer and GC. A failed check publishes no manifest or archive. An I/O
// failure between archive and manifest publication can leave an unused asset,
// but cannot expose a partial attachment.
func (r *Repo) attachStagedRender(ctx context.Context, t *tl.Timeline, c *store.Commit, staged string, id tl.MediaID,
	from, duration tl.Rat, app string, videoOnly, pinnedOnly bool) (int, error) {
	end := from.Add(duration)
	unlock, err := r.S.Lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if !r.S.Has(c.Hash) {
		return 0, fmt.Errorf("version %s was pruned during attach: %w", short(c.Hash), store.ErrNotFound)
	}
	m, err := r.readRenders(c)
	if err != nil {
		return 0, err
	}
	if m == nil {
		m = map[string]play.AppPiece{}
	}
	n := 0
	same := map[tl.MediaID]bool{id: true}
	tol := tl.R(1, 1000) // legacy attach uses a decimal container duration
	pieces := play.Pieces(t)
	if pinnedOnly {
		tol = tl.I(0)
		if len(pieces) == 0 || !pieces[0].Start.Eq(from) || !pieces[len(pieces)-1].Start.Add(pieces[len(pieces)-1].Dur).Eq(end) {
			return 0, errors.New("verified render must cover the entire exact playback range")
		}
	}
	for _, p := range pieces {
		if p.Start.Less(from) || end.Add(tol).Less(p.Start.Add(p.Dur)) {
			if pinnedOnly {
				return 0, errors.New("verified render would leave an uncovered playback piece")
			}
			continue
		}
		key := p.ContentHash()
		next := play.AppPiece{Media: id, Src: p.Start.Sub(from), App: app, VideoOnly: videoOnly, PinnedOnly: pinnedOnly}
		if current, ok := m[key]; ok {
			matches, seen := same[current.Media]
			if !seen {
				matches = r.sameRenderAsset(current.Media, id)
				same[current.Media] = matches
			}
			if current.Src != next.Src || !matches {
				return 0, fmt.Errorf("piece at %.3fs already has an app render; save a version with a new -app-state before attaching different frames", p.Start.Float())
			}
			if pinnedOnly && current.VideoOnly != next.VideoOnly {
				return 0, errors.New("an existing attachment has a different playback mix")
			}
			next.VideoOnly = current.VideoOnly // matching legacy attachments keep their original mix
			next.PinnedOnly = pinnedOnly || current.PinnedOnly
		}
		m[key] = next
		n++
	}
	if n == 0 {
		return 0, fmt.Errorf("the render (%.2fs from %.2fs) covers no whole piece of this version", duration.Float(), from.Float())
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := r.publishRenderAsset(staged, id); err != nil {
		return 0, err
	}
	if err := r.S.WriteRenderManifest(c.Hash, tl.Canon(m), false); err != nil {
		return 0, err
	}
	return n, nil
}

// A legacy attachment can be upgraded in place only when the bytes match.
func (r *Repo) sameRenderAsset(existing, archived tl.MediaID) bool {
	if media.IsRenderAsset(existing) {
		return existing == archived
	}
	path, err := r.Media.Locate(existing)
	if err != nil || media.IsURL(path) {
		return false
	}
	digest, _, err := media.HashFile(path)
	return err == nil && media.RenderAssetID(strings.TrimPrefix(string(digest), "sha256:")) == archived
}

func (r *Repo) stageRenderAsset(path string) (string, tl.MediaID, error) {
	return stageRenderAssetIn(context.Background(), path, r.S.Path("tmp"), 0)
}

func stageRenderAssetIn(ctx context.Context, path, dir string, expectedSize int64) (string, tl.MediaID, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("app render %q is not a regular file", path)
	}
	if expectedSize != 0 && info.Size() != expectedSize {
		return "", "", errors.New("render byte length does not match the verified receipt")
	}
	src, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer src.Close()
	dst, err := os.CreateTemp(dir, "render-*")
	if err != nil {
		return "", "", err
	}
	name := dst.Name()
	hash := sha256.New()
	reader := contextReader{ctx: ctx, r: src}
	n, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(reader, info.Size()+1))
	if err == nil {
		after, statErr := src.Stat()
		switch {
		case statErr != nil:
			err = statErr
		case n != info.Size() || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()):
			err = fmt.Errorf("app render %q changed while it was being copied", path)
		}
	}
	if err == nil {
		err = dst.Sync()
	}
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(name)
		return "", "", err
	}
	return name, media.RenderAssetID(hex.EncodeToString(hash.Sum(nil))), nil
}

// Caller holds the repository lock. Publish the bytes before the manifest
// refers to them, so an interrupted attach leaves at most an unused asset.
func (r *Repo) publishRenderAsset(staged string, id tl.MediaID) error {
	path, err := r.Media.RenderAssetPath(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		if err := r.Media.VerifyRenderAsset(id); err == nil {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(staged, path)
}

func ratOf(x float64) tl.Rat { return tl.R(int64(x*1e6+0.5), 1e6) }

// VersionDiff includes native settings that are outside the timeline export.
func VersionDiff(a, b *tl.Timeline, ac, bc *store.Commit) []tl.Change {
	changes := tl.Diff(a, b)
	if ac != nil && bc != nil && ac.RenderState() != bc.RenderState() {
		changes = append(changes, tl.Change{Kind: "app_state", Old: tl.Canon(ac.RenderState()), New: tl.Canon(bc.RenderState())})
	}
	return changes
}

// LiveRenderMedia adds the attached media of every reachable version, so
// garbage collection retains their proxies alongside original footage.
func (r *Repo) LiveRenderMedia(live map[tl.MediaID]bool) error {
	var readErr error
	err := r.S.Reachable(func(c *store.Commit) bool {
		var m map[string]play.AppPiece
		m, readErr = r.readRenders(c)
		if readErr != nil {
			return true
		}
		for _, attached := range m {
			live[attached.Media] = true
		}
		return false
	})
	if err != nil {
		return err
	}
	return readErr
}

// PruneRenderAssets retains every asset named by a manifest whose commit
// object still exists, including recent unreachable versions and previews.
func (r *Repo) PruneRenderAssets(grace time.Duration) (int, int64, error) {
	unlock, err := r.S.Lock()
	if err != nil {
		return 0, 0, err
	}
	defer unlock()
	manifestDir := r.S.Path("renders")
	entries, err := os.ReadDir(manifestDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, 0, err
	}
	cut := time.Now().Add(-max(grace, store.MinGrace))
	keep := map[tl.MediaID]bool{}
	for _, entry := range entries {
		hash, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return 0, 0, err
		}
		path := filepath.Join(manifestDir, entry.Name())
		if !r.S.Has(store.Hash(hash)) && info.ModTime().Before(cut) {
			if err := os.Remove(path); err != nil {
				return 0, 0, err
			}
			continue
		}
		m, err := readRenderManifest(path)
		if err != nil {
			return 0, 0, err
		}
		for _, asset := range m {
			keep[asset.Media] = true
		}
	}

	assets, err := os.ReadDir(r.S.Path("render-assets"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	n, freed := 0, int64(0)
	for _, asset := range assets {
		id := media.RenderAssetID(asset.Name())
		path, err := r.Media.RenderAssetPath(id)
		if err != nil || asset.IsDir() || keep[id] {
			continue
		}
		info, err := asset.Info()
		if err != nil {
			return n, freed, err
		}
		if !info.ModTime().Before(cut) {
			continue
		}
		if err := os.Remove(path); err != nil {
			return n, freed, err
		}
		n++
		freed += info.Size()
	}
	return n, freed, nil
}
