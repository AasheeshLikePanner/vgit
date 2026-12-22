package play

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/AasheeshLikePanner/vgit/media"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// A replacement recording can have the same path, duration and sample format
// as its predecessor. A saved waveform belongs to one recording, not the path.
func TestPeaksFollowsSamePathMediaReplacement(t *testing.T) {
	need(t)
	d := t.TempDir()
	reg, err := media.OpenRegistry(filepath.Join(d, "media.json"))
	if err != nil {
		t.Fatal(err)
	}
	px := media.NewProxies(filepath.Join(d, "px"), reg, 1)
	makeRenderer := func(cache string) *Renderer {
		r := NewRenderer(filepath.Join(d, cache), reg, px)
		r.Background = false
		return r
	}
	r := makeRenderer("shared-cache")
	cut := tl.New("ADR", tl.I(24))
	const name tl.ItemID = "dialogue"
	active := filepath.Join(d, "dialogue.wav")
	record := func(signal string) tl.MediaID {
		ff(t, "-f", "lavfi", "-i", signal+"*sin(2*PI*700*t):s=48000:d=0.5", "-c:a", "pcm_s16le", active)
		id, err := reg.Add(active)
		if err != nil {
			t.Fatal(err)
		}
		cut.Media[id] = &tl.Media{ID: id, Rate: cut.Rate}
		cut.Items[name] = &tl.Item{ID: name, Kind: tl.KClip, Media: id, In: tl.I(0), Out: tl.R(1, 2), Rate: cut.Rate}
		cut.Storyline = []tl.ItemID{name}
		return id
	}
	read := func(r *Renderer) []byte {
		v, err := r.Peaks(context.Background(), cut, name, 24)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	original := record("aevalsrc=0.03")
	first := read(r)
	originalBytes, err := os.ReadFile(active)
	if err != nil {
		t.Fatal(err)
	}
	replacement := record("aevalsrc=0.8")
	if original == replacement {
		t.Fatal("replacement must have a different registered media identity")
	}
	cold := read(makeRenderer("reference-cache"))
	if len(cold) != 24 || bytes.Equal(first, cold) {
		t.Fatalf("recordings do not yield distinct waveform controls: %v vs %v", first, cold)
	}
	if got := read(r); !bytes.Equal(got, cold) {
		t.Fatalf("cached waveform from previous recording: got %v, fresh decode %v", got, cold)
	}
	if err := os.WriteFile(active, originalBytes, 0644); err != nil {
		t.Fatal(err)
	}
	if id, err := reg.Add(active); err != nil || id != original {
		t.Fatal("could not restore original recording", err)
	}
	cut.Items[name].Media = original
	if got := read(r); !bytes.Equal(got, first) {
		t.Fatalf("restoring the old recording did not restore its waveform: %v vs %v", got, first)
	}
}
