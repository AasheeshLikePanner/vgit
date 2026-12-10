package play

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// App renders. vgit draws what every app means the same way (cuts, layers,
// placement, speed, fades, volume). What only the editing app can draw (its
// color grades, plugins, motion graphics) the app renders itself, and attaches
// to vgit (vgit attach). An app render is keyed by the content of each piece
// it covers, so any later version with the same piece reuses it, and vgit
// changed lists exactly the pieces still without one.

// AppPiece is where an app render holds one piece: in file Media, from Src.
type AppPiece struct {
	Media tl.MediaID `json:"m"`
	Src   tl.Rat     `json:"s"`
	App   string     `json:"app,omitempty"`
}

// ContentHash identifies what a piece shows (its layers, not how vgit renders
// them), so it stays the same across renderer versions.
func (p *Piece) ContentHash() string {
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

// WithAppRenders gives each piece that has an app render one layer reading it.
func WithAppRenders(ps []*Piece, find func(contentHash string) (AppPiece, bool)) []*Piece {
	if find == nil {
		return ps
	}
	out := make([]*Piece, len(ps))
	for i, p := range ps {
		ap, ok := find(p.ContentHash())
		if !ok {
			out[i] = p
			continue
		}
		q := *p
		q.Layers = []Layer{{Media: ap.Media, Src: ap.Src, Dur: p.Dur, Video: true, Audio: true}}
		out[i] = &q
	}
	return out
}
