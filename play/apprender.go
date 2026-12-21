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
	Media     tl.MediaID `json:"m"`
	Src       tl.Rat     `json:"s"`
	App       string     `json:"app,omitempty"`
	VideoOnly bool       `json:"video_only,omitempty"`
	// PinnedOnly is set by validated full-sequence attachments. Never carry
	// these to another revision just because some pieces happen to match.
	PinnedOnly bool `json:"pinned_only,omitempty"`
}

// ContentHash identifies what a piece shows (its layers, not how vgit renders
// them), so it stays the same across renderer versions.
func (p *Piece) ContentHash() string {
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

// WithAppRenders replaces the picture and, when supplied, the mix.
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
		q.Layers = []Layer{{Media: ap.Media, Src: ap.Src, Dur: p.Dur, Video: true, Audio: !ap.VideoOnly}}
		if ap.VideoOnly {
			for _, layer := range p.Layers {
				if layer.Audio {
					layer.Video = false
					q.Layers = append(q.Layers, layer)
				}
			}
		}
		out[i] = &q
	}
	return out
}

// PieceFingerprint covers the playback inputs in the order a viewer sees them.
func PieceFingerprint(pieces []*Piece) string {
	hashes := make([]string, len(pieces))
	for i, piece := range pieces {
		hashes[i] = piece.Hash()
	}
	return HashPieceList(hashes)
}

// HashPieceList uses the hashes already prepared for a playback manifest.
func HashPieceList(hashes []string) string {
	hash := sha256.New()
	for _, piece := range hashes {
		hash.Write([]byte(piece))
	}
	return hex.EncodeToString(hash.Sum(nil))
}
