// Package media identifies footage by content, finds it again when it moves,
// probes it, and builds lightweight proxies for instant playback.
//
// Footage is never copied into the repository. A media id is the sha256 of
// the file's bytes, so the same file at two paths is one media, a re-encoded
// file is a different one, and a moved drive is fixed by "relink".
package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Entry is what the registry knows about one media file.
type Entry struct {
	ID    tl.MediaID `json:"id"`
	Size  int64      `json:"size"`
	Quick string     `json:"quick"` // hash of size + first and last MiB
	Paths []string   `json:"paths"` // last known locations, newest first
	Probe *Probe     `json:"probe,omitempty"`
}

type seen struct {
	Size  int64      `json:"size"`
	Mtime int64      `json:"mtime"`
	ID    tl.MediaID `json:"id"`
	Full  string     `json:"full,omitempty"` // SHA-256 of every byte, filled in later (VerifyFull)
	Tag   string     `json:"tag,omitempty"`  // a URL's ETag (or Last-Modified)
}

// Registry is persisted as one JSON file (normally .vgit/media.json).
type Registry struct {
	path string
	mu   sync.Mutex
	// ponytail: one JSON file rewritten on change; fine to ~100k files, move to sqlite past that
	Entries map[tl.MediaID]*Entry `json:"entries"`
	Seen    map[string]seen       `json:"seen"` // path -> size/mtime it had when hashed

	// Lock, when set, guards the file across processes (the repo's lock).
	Lock        func() (func(), error) `json:"-"`
	dirtyEntry  map[tl.MediaID]bool
	dirtySeen   map[string]bool
	lastPickup  os.FileInfo
	renderFiles map[tl.MediaID]renderFile
}

// mark records what this process changed; call with mu held.
func (r *Registry) mark(id tl.MediaID, path string) {
	if r.dirtyEntry == nil {
		r.dirtyEntry, r.dirtySeen = map[tl.MediaID]bool{}, map[string]bool{}
	}
	if id != "" {
		r.dirtyEntry[id] = true
	}
	if path != "" {
		r.dirtySeen[path] = true
	}
}

func OpenRegistry(path string) (*Registry, error) {
	r := &Registry{path: path, Entries: map[tl.MediaID]*Entry{}, Seen: map[string]seen{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if r.Entries == nil {
		r.Entries = map[tl.MediaID]*Entry{}
	}
	if r.Seen == nil {
		r.Seen = map[string]seen{}
	}
	return r, nil
}

// Save writes what this process changed. Under the lock it re-reads the file
// and merges, so concurrent vgit processes never drop each other's entries.
func (r *Registry) Save() error {
	r.mu.Lock()
	dirty := len(r.dirtyEntry)+len(r.dirtySeen) > 0
	r.mu.Unlock()
	if !dirty {
		return nil
	}
	if r.Lock != nil {
		unlock, err := r.Lock()
		if err != nil {
			return err
		}
		defer unlock()
	}
	disk, err := OpenRegistry(r.path)
	if err != nil {
		disk = &Registry{Entries: map[tl.MediaID]*Entry{}, Seen: map[string]seen{}} // unreadable: ours replaces it
	}
	r.mu.Lock()
	for id := range r.dirtyEntry {
		mine, theirs := r.Entries[id], disk.Entries[id]
		if theirs != nil && mine != nil {
			m := *mine
			m.Paths = append(append([]string{}, mine.Paths...), theirs.Paths...)
			m.Paths = dedupe(m.Paths)
			if m.Probe == nil {
				m.Probe = theirs.Probe
			}
			mine = &m
		}
		if mine != nil {
			disk.Entries[id] = mine
		}
	}
	for p := range r.dirtySeen {
		if s, ok := r.Seen[p]; ok {
			disk.Seen[p] = s
		}
	}
	b, err := json.MarshalIndent(disk, "", " ")
	if err == nil {
		r.Entries, r.Seen = disk.Entries, disk.Seen
		r.dirtyEntry, r.dirtySeen = nil, nil
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}
	// .vgit/tmp is swept of leftovers from killed processes; same disk, so rename is atomic
	f, err := os.CreateTemp(filepath.Join(filepath.Dir(r.path), "tmp"), "media-*.tmp")
	if err != nil {
		if f, err = os.CreateTemp(filepath.Dir(r.path), "media-*.tmp"); err != nil {
			return err
		}
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), r.path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func dedupe(ps []string) []string {
	seen := map[string]bool{}
	out := ps[:0]
	for _, p := range ps {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// PathOf turns a file:// URL or plain path into a local path.
// Handles Windows forms: file:///C:/x -> C:\x, file://server/share/x -> \\server\share\x.
func PathOf(u string) string {
	if !strings.HasPrefix(strings.ToLower(u), "file:") {
		return u
	}
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	path := p.Path
	if p.Opaque != "" { // file:C:/x
		path = p.Opaque
	}
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' { // /C:/x
		path = path[1:]
	}
	if p.Host != "" && p.Host != "localhost" { // UNC share
		path = "//" + p.Host + path
	}
	return filepath.FromSlash(path)
}

// HashFile returns the content id of a file.
func HashFile(p string) (tl.MediaID, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.CopyBuffer(h, f, make([]byte, 1<<20))
	if err != nil {
		return "", 0, err
	}
	return tl.MediaID("sha256:" + hex.EncodeToString(h.Sum(nil))), n, nil
}

// Sampled identity. Reading every byte of a 100 GB camera file takes a minute on
// an SSD and a quarter of an hour on a NAS, so new footage is identified by its
// size plus 32 evenly spaced 1 MiB blocks (the whole file when it is smaller).
// That reads at most 32 MiB whatever the size. VerifyFull later hashes every
// byte and reports any two different files that sampling took for one.
const (
	sampleBlocks = 32
	sampleBlock  = 1 << 20
)

// SampleID returns the sampled content id ("s1:...") of a file.
func SampleID(p string) (tl.MediaID, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	size := fi.Size()
	h := sha256.New()
	fmt.Fprintf(h, "vgit-s1|%d|", size)
	if size <= sampleBlocks*sampleBlock {
		if _, err := io.CopyBuffer(h, f, make([]byte, 1<<20)); err != nil {
			return "", 0, err
		}
	} else {
		buf := make([]byte, sampleBlock)
		step := (size - sampleBlock) / (sampleBlocks - 1)
		for i := int64(0); i < sampleBlocks; i++ {
			if _, err := io.ReadFull(io.NewSectionReader(f, i*step, sampleBlock), buf); err != nil {
				return "", 0, err
			}
			h.Write(buf)
		}
	}
	return tl.MediaID("s1:" + hex.EncodeToString(h.Sum(nil))), size, nil
}

// idLike computes p's id in the same scheme as want (old repositories use full sha256 ids).
func idLike(p string, want tl.MediaID) (tl.MediaID, error) {
	if strings.HasPrefix(string(want), "sha256:") {
		id, _, err := HashFile(p)
		return id, err
	}
	id, _, err := SampleID(p)
	return id, err
}

const quickChunk = 1 << 20

// QuickHash reads at most 2 MiB, enough to shortlist relink candidates.
func QuickHash(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	fmt.Fprintf(h, "%d|", fi.Size())
	buf := make([]byte, quickChunk)
	n, _ := io.ReadFull(f, buf)
	h.Write(buf[:n])
	if fi.Size() > 2*quickChunk {
		if _, err := f.Seek(-quickChunk, io.SeekEnd); err == nil {
			n, _ = io.ReadFull(f, buf)
			h.Write(buf[:n])
		}
	}
	return hex.EncodeToString(h.Sum(nil)), fi.Size(), nil
}

// ID returns the media id for a URL from an OTIO file: the content hash if
// the file is reachable (cached by path+size+mtime, so unchanged files are
// never re-read), otherwise "path:<url>" until it is relinked.
func (r *Registry) ID(u string) tl.MediaID {
	if IsURL(u) {
		return r.remoteID(u)
	}
	p := PathOf(u)
	abs, err := filepath.Abs(p)
	if err != nil {
		return tl.MediaID("path:" + u)
	}
	fi, err := os.Stat(abs)
	if err != nil || fi.IsDir() {
		r.mu.Lock()
		defer r.mu.Unlock()
		// known by path from an earlier hash? keep its id
		for _, e := range r.Entries {
			for _, q := range e.Paths {
				if q == abs {
					return e.ID
				}
			}
		}
		return tl.MediaID("path:" + u)
	}
	r.mu.Lock()
	if s, ok := r.Seen[abs]; ok && s.Size == fi.Size() && s.Mtime == fi.ModTime().UnixNano() {
		r.mu.Unlock()
		return s.ID
	}
	r.mu.Unlock()
	id, err := r.Add(abs)
	if err != nil {
		return tl.MediaID("path:" + u)
	}
	return id
}

// Add hashes a file and records it.
func (r *Registry) Add(p string) (tl.MediaID, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	id, size, err := SampleID(abs)
	if err != nil {
		return "", err
	}
	q, _, err := QuickHash(abs)
	if err != nil {
		return "", err
	}
	// footage this repository already knows under an old full-hash id keeps that id
	r.mu.Lock()
	var legacy []tl.MediaID
	for lid, e := range r.Entries {
		if strings.HasPrefix(string(lid), "sha256:") && e.Size == size && e.Quick == q {
			legacy = append(legacy, lid)
		}
	}
	r.mu.Unlock()
	full := ""
	if len(legacy) > 0 {
		if fid, _, err := HashFile(abs); err == nil {
			full = strings.TrimPrefix(string(fid), "sha256:")
			for _, lid := range legacy {
				if lid == fid {
					id = fid
				}
			}
		}
	}
	return r.addAs(abs, fi, id, size, q, full), nil
}

func (r *Registry) addAs(abs string, fi os.FileInfo, id tl.MediaID, size int64, q, full string) tl.MediaID {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.Entries[id]
	if e == nil {
		e = &Entry{ID: id, Size: size, Quick: q}
		r.Entries[id] = e
	}
	e.Paths = append([]string{abs}, without(e.Paths, abs)...)
	r.Seen[abs] = seen{Size: fi.Size(), Mtime: fi.ModTime().UnixNano(), ID: id, Full: full}
	r.mark(id, abs)
	return id
}

func without(ps []string, x string) []string {
	var out []string
	for _, p := range ps {
		if p != x {
			out = append(out, p)
		}
	}
	return out
}

// Locate returns a readable path whose content still matches id.
func (r *Registry) Locate(id tl.MediaID) (string, error) {
	path, _, err := r.locate(id)
	return path, err
}

func (r *Registry) locate(id tl.MediaID) (string, remoteInfo, error) {
	if IsRenderAsset(id) {
		path, err := r.locateRenderAsset(id)
		return path, remoteInfo{}, err
	}
	if strings.HasPrefix(string(id), "path:") {
		p := PathOf(strings.TrimPrefix(string(id), "path:"))
		if IsURL(p) {
			if info, err := headURL(p); err == nil {
				return p, info, nil
			}
			return "", remoteInfo{}, fmt.Errorf("media %s is offline", id)
		}
		if _, err := os.Stat(p); err == nil {
			return p, remoteInfo{}, nil
		}
		return "", remoteInfo{}, fmt.Errorf("media %s is offline", id)
	}
	e := r.Entry(id)
	r.mu.Lock()
	var paths []string
	if e != nil {
		paths = append(paths, e.Paths...)
	}
	r.mu.Unlock()
	for _, p := range paths {
		if IsURL(p) {
			if info, ok := r.locateURL(p, e); ok {
				return p, info, nil
			}
			continue
		}
		fi, err := os.Stat(p)
		if err != nil || fi.Size() != e.Size {
			continue
		}
		r.mu.Lock()
		s, ok := r.Seen[p]
		r.mu.Unlock()
		if ok && s.ID == id && s.Mtime == fi.ModTime().UnixNano() {
			return p, remoteInfo{}, nil
		}
		if got, err := idLike(p, id); err == nil && got == id { // touched but same bytes
			r.mu.Lock()
			r.Seen[p] = seen{Size: fi.Size(), Mtime: fi.ModTime().UnixNano(), ID: id}
			r.mark("", p)
			r.mu.Unlock()
			return p, remoteInfo{}, nil
		}
	}
	return "", remoteInfo{}, fmt.Errorf("media %s is offline (run vgit relink <folder>)", short(id))
}

func short(id tl.MediaID) string {
	s := string(id)
	if len(s) > 19 {
		return s[:19]
	}
	return s
}

// Relink searches dirs for offline media. Candidates must match size, then
// quick hash, then the full hash, so a different file with the same name is
// never accepted. Returns the ids found.
func (r *Registry) Relink(want []tl.MediaID, dirs ...string) (map[tl.MediaID]string, error) {
	need := map[int64][]*Entry{}
	r.mu.Lock()
	for _, id := range want {
		if e := r.Entries[id]; e != nil {
			need[e.Size] = append(need[e.Size], e)
		}
	}
	r.mu.Unlock()
	found := map[tl.MediaID]string{}
	for _, d := range dirs {
		err := filepath.WalkDir(d, func(p string, de os.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable folder: skip, keep looking
			}
			if de.IsDir() || len(need) == 0 {
				return nil
			}
			fi, err := de.Info()
			if err != nil || len(need[fi.Size()]) == 0 {
				return nil
			}
			q, _, err := QuickHash(p)
			if err != nil {
				return nil
			}
			for _, e := range need[fi.Size()] {
				if e.Quick != q || found[e.ID] != "" {
					continue
				}
				if id, err := r.Add(p); err == nil && id == e.ID {
					found[e.ID] = p
				}
			}
			return nil
		})
		if err != nil {
			return found, err
		}
	}
	return found, nil
}

// MissingURL handles media imported while offline ("path:<url>"): when the
// file shows up at that url later it is hashed and the caller can swap ids.
func (r *Registry) Entry(id tl.MediaID) *Entry {
	r.mu.Lock()
	e := r.entrySnapshot(id)
	r.mu.Unlock()
	if e == nil && r.pickup() {
		r.mu.Lock()
		e = r.entrySnapshot(id)
		r.mu.Unlock()
	}
	return e
}

// entrySnapshot is called with r.mu held. Callers may inspect the returned
// entry while other goroutines update the registry.
func (r *Registry) entrySnapshot(id tl.MediaID) *Entry {
	e := r.Entries[id]
	if e == nil {
		return nil
	}
	copy := *e
	copy.Paths = append([]string(nil), e.Paths...)
	return &copy
}

// pickup reloads the registry after an atomic replacement by another
// process, so newly attached renders are available to a running server.
func (r *Registry) pickup() bool {
	info, err := os.Stat(r.path)
	if err != nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastPickup != nil && os.SameFile(info, r.lastPickup) && info.ModTime().Equal(r.lastPickup.ModTime()) {
		return false
	}
	disk, err := OpenRegistry(r.path)
	if err != nil {
		return false
	}
	r.lastPickup = info
	for id, e := range disk.Entries {
		if r.Entries[id] == nil {
			r.Entries[id] = e
		}
	}
	for p, x := range disk.Seen {
		if _, ok := r.Seen[p]; !ok {
			r.Seen[p] = x
		}
	}
	return true
}

// ---- probe ----

type Probe struct {
	VideoDuration float64 `json:"video_duration,omitempty"`
	Duration      float64 `json:"duration"`
	Width         int     `json:"width,omitempty"`
	Height        int     `json:"height,omitempty"`
	Rate          tl.Rat  `json:"rate,omitempty"`
	Video         bool    `json:"video"`
	Audio         bool    `json:"audio"`
	// StillImage is true for pictures (png, jpg): they last as long as a clip says.
	StillImage bool `json:"still,omitempty"`
	// TCStart is the start timecode in seconds (01:00:00:00 -> 3600).
	TCStart float64 `json:"tc,omitempty"`
	Ver     int     `json:"v,omitempty"` // re-probe entries older than probeVer

	VCodec         string  `json:"vcodec,omitempty"`
	ACodec         string  `json:"acodec,omitempty"`
	PixFmt         string  `json:"pix,omitempty"`
	Channels       int     `json:"ch,omitempty"`
	Hz             int     `json:"hz,omitempty"`
	SAR            float64 `json:"sar,omitempty"`   // pixel aspect; 0 or 1 means square
	Field          string  `json:"field,omitempty"` // "progressive", "tt", "bb", ... as ffprobe says
	Rotation       int     `json:"rot,omitempty"`   // counter-clockwise degrees the picture is turned (phone footage)
	ColorRange     string  `json:"color_range,omitempty"`
	ColorSpace     string  `json:"color_space,omitempty"`
	ColorPrimaries string  `json:"color_primaries,omitempty"`
	ColorTransfer  string  `json:"color_transfer,omitempty"`
	ChromaLocation string  `json:"chroma_location,omitempty"`
	// AStreams is how many audio streams the file has. Cameras often record each
	// microphone as its own stream; all of them are heard, mixed.
	AStreams int `json:"as,omitempty"`
}

// AudioMix is the filter that mixes every audio stream of input in into one,
// for a filter graph (input label form "[in:a]" when there is just one).
func (p *Probe) AudioMix(in int) string {
	if p == nil || p.AStreams <= 1 {
		return fmt.Sprintf("[%d:a]", in)
	}
	var b strings.Builder
	for i := 0; i < p.AStreams; i++ {
		fmt.Fprintf(&b, "[%d:a:%d]", in, i)
	}
	fmt.Fprintf(&b, "amix=inputs=%d:normalize=0:duration=longest,", p.AStreams)
	return b.String()
}

// audioArgs maps the file's sound for a proxy: every stream, mixed.
func (p *Probe) audioArgs() []string {
	if p.AStreams <= 1 {
		return []string{"-map", "0:a:0"}
	}
	return []string{"-filter_complex", strings.TrimSuffix(p.AudioMix(0), ",") + "[mix]", "-map", "[mix]"}
}

const probeVer = 4

// Interlaced reports footage that needs deinterlacing before it is scaled.
func (p *Probe) Interlaced() bool {
	switch p.Field {
	case "tt", "bb", "tb", "bt":
		return true
	}
	return false
}

// HasAlpha reports pictures with transparency (title PNGs, ProRes 4444,
// lower thirds): they must be composited, never flattened onto black.
func (p *Probe) HasAlpha() bool {
	if p == nil {
		return false
	}
	f := p.PixFmt
	for _, a := range []string{"rgba", "bgra", "argb", "abgr", "yuva", "gbrap", "ya8", "ya16", "pal8"} {
		if strings.HasPrefix(f, a) {
			return true
		}
	}
	return false
}

// Normalize is the filter that turns any picture into square pixels, deinterlaced:
// it must run before scaling or anamorphic and interlaced footage looks wrong.
func (p *Probe) Normalize() string {
	if p == nil {
		return ""
	}
	f := ""
	if p.Interlaced() {
		f += "yadif=mode=0:parity=-1:deint=0,"
	}
	if p.SAR > 0 && math.Abs(p.SAR-1) > 0.001 {
		f += "scale=trunc(iw*sar/2)*2:ih,setsar=1,"
	}
	return f
}

// tcSeconds turns "HH:MM:SS:FF" (or ";FF" drop-frame) at rate into seconds.
func tcSeconds(tc string, rate tl.Rat) (float64, bool) {
	var h, m, s, f int
	drop := strings.ContainsAny(tc, ";.")
	clean := strings.NewReplacer(";", ":", ".", ":").Replace(tc)
	if n, _ := fmt.Sscanf(clean, "%d:%d:%d:%d", &h, &m, &s, &f); n != 4 || rate.N <= 0 {
		return 0, false
	}
	fps := int(math.Round(rate.Float()))
	if fps <= 0 || m > 59 || s > 59 || f >= fps {
		return 0, false
	}
	frames := ((h*60+m)*60+s)*fps + f
	if drop && fps%30 == 0 { // 29.97 drops 2 numbers a minute, 59.94 drops 4, except every 10th
		d := fps / 15
		mins := h*60 + m
		frames -= d * (mins - mins/10)
	}
	return float64(frames) / rate.Float(), true
}

func ProbeFile(ctx context.Context, p string) (*Probe, error) {
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-print_format", "json",
		"-show_entries", "format=duration:format_tags=timecode:stream=codec_type,duration,width,height,avg_frame_rate,r_frame_rate,nb_frames,codec_name,pix_fmt,sample_aspect_ratio,field_order,channels,sample_rate,color_range,color_space,color_primaries,color_transfer,chroma_location:stream_tags=timecode,rotate:stream_side_data=rotation", p).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe %s: %w", filepath.Base(p), err)
	}
	var v struct {
		Format struct {
			Duration string            `json:"duration"`
			Tags     map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			Type           string            `json:"codec_type"`
			Duration       string            `json:"duration"`
			Name           string            `json:"codec_name"`
			W              int               `json:"width"`
			Height         int               `json:"height"`
			Avg            string            `json:"avg_frame_rate"`
			RFrameRate     string            `json:"r_frame_rate"`
			Tags           map[string]string `json:"tags"`
			PixFmt         string            `json:"pix_fmt"`
			SAR            string            `json:"sample_aspect_ratio"`
			Field          string            `json:"field_order"`
			ColorRange     string            `json:"color_range"`
			ColorSpace     string            `json:"color_space"`
			ColorPrimaries string            `json:"color_primaries"`
			ColorTransfer  string            `json:"color_transfer"`
			ChromaLocation string            `json:"chroma_location"`
			Channels       int               `json:"channels"`
			Hz             string            `json:"sample_rate"`
			Side           []struct {
				Rotation *float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, err
	}
	pr := &Probe{}
	fmt.Sscan(v.Format.Duration, &pr.Duration)
	for _, s := range v.Streams {
		switch s.Type {
		case "video":
			if pr.Video {
				continue
			}
			pr.Video, pr.Width, pr.Height = true, s.W, s.Height
			fmt.Sscan(s.Duration, &pr.VideoDuration)
			pr.VCodec, pr.PixFmt, pr.Field = s.Name, s.PixFmt, s.Field
			pr.ColorRange, pr.ColorSpace, pr.ColorPrimaries = s.ColorRange, s.ColorSpace, s.ColorPrimaries
			pr.ColorTransfer, pr.ChromaLocation = s.ColorTransfer, s.ChromaLocation
			var sn, sd float64
			if n, _ := fmt.Sscanf(s.SAR, "%f:%f", &sn, &sd); n == 2 && sn > 0 && sd > 0 {
				pr.SAR = sn / sd
			}
			rot := 0.0
			if s.Tags["rotate"] != "" { // legacy tag: clockwise degrees
				fmt.Sscan(s.Tags["rotate"], &rot)
				rot = -rot
			}
			for _, sd := range s.Side {
				if sd.Rotation != nil {
					rot = *sd.Rotation
				}
			}
			pr.Rotation = (int(math.Round(rot))%360 + 360) % 360 // counter-clockwise, as ffprobe reports it
			for _, fr := range []string{s.RFrameRate, s.Avg} {
				if r, err := tl.ParseRat(fr); err == nil && r.N > 0 {
					pr.Rate = r
					break
				}
			}
			switch s.Name {
			case "png", "mjpeg", "jpeg", "webp", "bmp", "tiff":
				if pr.Duration == 0 || pr.Duration < 0.05 {
					pr.StillImage = true
				}
			}
		case "audio":
			if !pr.Audio {
				pr.ACodec, pr.Channels = s.Name, s.Channels
				fmt.Sscan(s.Hz, &pr.Hz)
			}
			pr.Audio = true
			pr.AStreams++
		}
	}
	pr.Ver = probeVer
	tc := v.Format.Tags["timecode"]
	for _, s := range v.Streams {
		if tc == "" {
			tc = s.Tags["timecode"] // the tmcd / video stream carries it in .mov
		}
	}
	if tc != "" && !pr.Rate.IsZero() {
		pr.TCStart, _ = tcSeconds(tc, pr.Rate)
	}
	return pr, nil
}

// ---- proxies ----

// Proxies builds and caches playback proxies: 540p all-intra H.264 (every
// frame a keyframe, so any frame decodes instantly) and 48 kHz stereo WAV.
type Proxies struct {
	Dir string
	Reg *Registry

	mu             sync.Mutex
	inflight       map[string]*call
	verifiedInputs map[tl.MediaID]proxyInput // last verified local file per media ID
	running        map[string]*exec.Cmd      // temp file -> the ffmpeg writing it
	sem            chan struct{}
	// Nice runs builds at low CPU priority: in a server they happen in the
	// background, and the frame someone is waiting for must win the CPU.
	Nice bool
}

// Stop kills the proxy builds still running and deletes their half-written
// files: a server that shuts down must not leave .part files or ffmpeg behind.
func (p *Proxies) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for tmp, cmd := range p.running {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		os.Remove(tmp)
	}
}

type call struct {
	done chan struct{}
	err  error
}

func NewProxies(dir string, reg *Registry, parallel int) *Proxies {
	if parallel < 1 {
		parallel = 1
	}
	os.MkdirAll(dir, 0o755)
	return &Proxies{Dir: dir, Reg: reg, inflight: map[string]*call{}, sem: make(chan struct{}, parallel)}
}

// proxyVer is part of every proxy file name: bump it when proxies change so old ones are rebuilt.
// 2: lanczos scaling and quality 20 (frames 0.92 alike to the original on grainy 4K, from 0.83).
// 3: sound proxies mix every audio stream of the file, not just the first.
// 4: proxy windows start on a frame of the source (they were up to a frame late).
const proxyVer = "4"

func key(id tl.MediaID) string {
	h := sha256.Sum256([]byte(string(id) + "|proxy" + proxyVer))
	return hex.EncodeToString(h[:12])
}

// Long sources are not proxied whole: an all-intra proxy of a 3-hour file is
// bigger than the file, and a 10-second cut of it needs a few seconds. Sources
// longer than LongSource get windows instead, built only where a cut uses them.
// A window starts at a multiple of WinStep and is WinLen long, so any layer up
// to MaxWinClip seconds long that starts in [k*WinStep, (k+1)*WinStep) fits in
// window k.
const (
	LongSource = 600.0
	WinStep    = 60.0
	WinLen     = 180.0
	MaxWinClip = WinLen - WinStep - 1
)

// Window is the proxy window that serves a layer starting at source time t.
func Window(t float64) int64 {
	if t < 0 {
		return 0
	}
	return int64(math.Floor(t / WinStep))
}

// WindowStart is where window k of a source starts: on a frame of the source,
// so the proxy's first frame is exactly the source frame at that time (a start
// between two frames would shift every frame of the window by up to one).
func WindowStart(k int64, pr *Probe) float64 {
	t := float64(k) * WinStep
	if pr != nil && pr.Rate.N > 0 && pr.Rate.D > 0 {
		r := pr.Rate.Float()
		return math.Ceil(t*r-1e-6) / r
	}
	return t
}

// ProxyKey is the file-name prefix of everything cached for a media id.
func ProxyKey(id tl.MediaID) string { return key(id) }

func (p *Proxies) WinPath(id tl.MediaID, k int64, video bool) string {
	ext := ".wav"
	if video {
		ext = ".mp4"
	}
	return filepath.Join(p.Dir, fmt.Sprintf("%s.w%d%s", key(id), k, ext))
}

// Keep the local file identity observed before probing or encoding starts. A
// staged take can atomically replace the pathname even when size and mtime
// are preserved. Do not publish the replacement's samples under the old ID.
// Cloud reader URLs retain their own remote validation; they are not paths.
type proxyInput struct {
	id   tl.MediaID
	path string
	info os.FileInfo
}

func (p *Proxies) proxyInput(id tl.MediaID) (proxyInput, error) {
	path, err := p.Reg.Readable(id)
	if err != nil {
		return proxyInput{}, err
	}
	src := proxyInput{id: id, path: path}
	if !IsURL(path) {
		src.info, err = os.Stat(path)
	}
	return src, err
}

func (src proxyInput) unchanged() error {
	if src.info == nil {
		return nil
	}
	now, err := os.Stat(src.path)
	if err != nil || !os.SameFile(src.info, now) || src.info.Size() != now.Size() || !src.info.ModTime().Equal(now.ModTime()) {
		return fmt.Errorf("proxy source changed during decode: %s", src.path)
	}
	return nil
}

// Verify the precise input path before publishing newly built cache data:
// registry stat shortcuts alone cannot distinguish two same-size files
// with identical mtimes. Verify once per local file revision, not once per
// window. idLike uses the repository's existing registered identity scheme.
func (p *Proxies) checkInput(src proxyInput) error {
	if err := src.unchanged(); err != nil {
		return err
	}
	if src.info == nil || !(strings.HasPrefix(string(src.id), "s1:") || strings.HasPrefix(string(src.id), "sha256:")) {
		return nil
	}
	p.mu.Lock()
	last, ok := p.verifiedInputs[src.id]
	p.mu.Unlock()
	if ok && last.path == src.path && os.SameFile(last.info, src.info) && last.info.Size() == src.info.Size() && last.info.ModTime().Equal(src.info.ModTime()) {
		return nil
	}
	got, err := idLike(src.path, src.id)
	if err != nil {
		return err
	}
	if got != src.id {
		return fmt.Errorf("proxy source changed: %s no longer matches %s", src.path, short(src.id))
	}
	if err := src.unchanged(); err != nil {
		return err
	}
	p.mu.Lock()
	if p.verifiedInputs == nil {
		p.verifiedInputs = make(map[tl.MediaID]proxyInput)
	}
	p.verifiedInputs[src.id] = src
	p.mu.Unlock()
	return nil
}

// EnsureWindow builds window k of a long source (video and audio, whichever it has).
func (p *Proxies) EnsureWindow(ctx context.Context, id tl.MediaID, k int64) error {
	src, err := p.proxyInput(id)
	if err != nil {
		return err
	}
	pr, err := p.probe(ctx, id, src)
	if err != nil {
		return err
	}
	start := WindowStart(k, pr)
	vfrom := start // the picture is cut a quarter frame early so the frame at start is in it
	if pr.Rate.N > 0 && pr.Rate.D > 0 {
		vfrom -= 0.25 / pr.Rate.Float()
	}
	from, win := fmt.Sprintf("%.6f", start), fmt.Sprintf("%.3f", WinLen)
	if pr.Video && !pr.StillImage {
		if err := p.once(ctx, src, p.WinPath(id, k, true), nil, func(tmp string) []string {
			return []string{"-hide_banner", "-loglevel", "error", "-y", "-ss", fmt.Sprintf("%.6f", math.Max(0, vfrom)), "-t", win, "-i", src.path,
				"-map", "0:v:0", "-an", "-vf", pr.Normalize() + "scale=-2:540:flags=lanczos,format=yuv420p",
				"-c:v", "libx264", "-preset", "ultrafast", "-tune", "fastdecode", "-g", "1", "-crf", "20",
				"-movflags", "+faststart", "-f", "mp4", tmp}
		}); err != nil {
			return err
		}
	}
	if pr.Audio {
		if err := p.once(ctx, src, p.WinPath(id, k, false), checkPCMProxy(src, start, WinLen), func(tmp string) []string {
			return append(append([]string{"-hide_banner", "-loglevel", "error", "-y", "-ss", from, "-t", win, "-i", src.path}, pr.audioArgs()...), "-vn",
				"-ac", "2", "-ar", "48000", "-c:a", "pcm_s16le", "-f", "wav", tmp)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (p *Proxies) VideoPath(id tl.MediaID) string { return filepath.Join(p.Dir, key(id)+".mp4") }
func (p *Proxies) AudioPath(id tl.MediaID) string { return filepath.Join(p.Dir, key(id)+".wav") }

// Ensure builds whichever proxies are missing. Concurrent calls for the same
// media share one ffmpeg run; at most `parallel` run at once.
func (p *Proxies) Ensure(ctx context.Context, id tl.MediaID) (video, audio string, err error) {
	src, err := p.proxyInput(id)
	if err != nil {
		return "", "", err
	}
	pr, err := p.probe(ctx, id, src)
	if err != nil {
		return "", "", err
	}
	if pr.Video {
		if err := p.once(ctx, src, p.VideoPath(id), nil, func(tmp string) []string {
			args := []string{"-i", src.path}
			if pr.StillImage {
				args = []string{"-loop", "1", "-t", "1", "-i", src.path}
			}
			return append(append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...),
				"-map", "0:v:0", "-an", "-vf", pr.Normalize()+"scale=-2:540:flags=lanczos,format=yuv420p",
				"-c:v", "libx264", "-preset", "ultrafast", "-tune", "fastdecode", "-g", "1", "-crf", "20",
				"-movflags", "+faststart", "-f", "mp4", tmp)
		}); err != nil {
			return "", "", err
		}
		video = p.VideoPath(id)
	}
	if pr.Audio {
		if err := p.once(ctx, src, p.AudioPath(id), checkPCMProxy(src, 0, 0), func(tmp string) []string {
			return append(append([]string{"-hide_banner", "-loglevel", "error", "-y", "-i", src.path}, pr.audioArgs()...), "-vn",
				"-ac", "2", "-ar", "48000", "-c:a", "pcm_s16le", "-f", "wav", tmp)
		}); err != nil {
			return "", "", err
		}
		audio = p.AudioPath(id)
	}
	return video, audio, nil
}

// Probe returns (and caches) what streams a media file has.
func (p *Proxies) Probe(ctx context.Context, id tl.MediaID) (*Probe, error) {
	if IsRenderAsset(id) {
		return p.Reg.probeRenderAsset(ctx, id)
	}
	if e := p.Reg.Entry(id); e != nil && e.Probe != nil && e.Probe.Ver >= probeVer {
		return e.Probe, nil
	}
	src, err := p.proxyInput(id)
	if err != nil {
		return nil, err
	}
	return p.probe(ctx, id, src)
}

func (p *Proxies) probe(ctx context.Context, id tl.MediaID, src proxyInput) (*Probe, error) {
	if e := p.Reg.Entry(id); e != nil && e.Probe != nil && e.Probe.Ver >= probeVer {
		return e.Probe, nil
	}
	pr, err := ProbeFile(ctx, src.path)
	if err != nil {
		return nil, err
	}
	if err := p.checkInput(src); err != nil {
		return nil, err
	}
	p.Reg.mu.Lock()
	if e := p.Reg.Entries[id]; e != nil {
		e.Probe = pr
		p.Reg.mark(id, "")
	}
	p.Reg.mu.Unlock()
	return pr, nil
}

func (p *Proxies) once(ctx context.Context, src proxyInput, out string, validate func(string) error, args func(tmp string) []string) error {
	if _, err := os.Stat(out); err == nil {
		return nil
	}
	p.mu.Lock()
	if c := p.inflight[out]; c != nil {
		p.mu.Unlock()
		select {
		case <-c.done:
			return c.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c := &call{done: make(chan struct{})}
	p.inflight[out] = c
	p.mu.Unlock()

	c.err = func() error {
		select {
		case p.sem <- struct{}{}:
			defer func() { <-p.sem }()
		case <-ctx.Done():
			return ctx.Err()
		}
		tmp := out + ".part" + fmt.Sprint(time.Now().UnixNano())
		var stderr bytes.Buffer
		bin, argv := "ffmpeg", args(tmp)
		if p.Nice {
			if nice, err := exec.LookPath("nice"); err == nil {
				bin, argv = nice, append([]string{"-n", "15", "ffmpeg"}, argv...)
			}
		}
		cmd := exec.CommandContext(context.WithoutCancel(ctx), bin, argv...) // finish for other waiters
		cmd.Stderr = &stderr
		p.mu.Lock()
		if p.running == nil {
			p.running = map[string]*exec.Cmd{}
		}
		p.running[tmp] = cmd
		p.mu.Unlock()
		err := cmd.Run()
		p.mu.Lock()
		delete(p.running, tmp)
		p.mu.Unlock()
		if err != nil {
			os.Remove(tmp)
			return fmt.Errorf("proxy %s: %v: %s", filepath.Base(out), err, strings.TrimSpace(stderr.String()))
		}
		defer os.Remove(tmp)
		if err := p.checkInput(src); err != nil {
			return err
		}
		if validate != nil {
			if err := validate(tmp); err != nil {
				return err
			}
		}
		return os.Rename(tmp, out)
	}()
	p.mu.Lock()
	delete(p.inflight, out)
	p.mu.Unlock()
	close(c.done)
	return c.err
}

// IDs lists every registered media id, sorted.
func (r *Registry) IDs() []tl.MediaID {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []tl.MediaID
	for id := range r.Entries {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

var mediaExt = map[string]bool{".mov": true, ".mp4": true, ".m4v": true, ".mxf": true, ".avi": true, ".mkv": true,
	".webm": true, ".mp3": true, ".wav": true, ".aif": true, ".aiff": true, ".m4a": true, ".flac": true, ".r3d": true, ".braw": true}

// RelinkNew finds files for ids this machine has never seen (a repository
// cloned from elsewhere has footage no one registered here). Without a
// stored hash the only proof is the content id, so each candidate media file
// is hashed once; r.ID caches by path, size and mtime, so repeat runs are cheap.
func (r *Registry) RelinkNew(want []tl.MediaID, dirs ...string) (map[tl.MediaID]string, error) {
	need := map[tl.MediaID]bool{}
	for _, id := range want {
		if strings.HasPrefix(string(id), "sha256:") || strings.HasPrefix(string(id), "s1:") {
			need[id] = true
		}
	}
	found := map[tl.MediaID]string{}
	for _, d := range dirs {
		err := filepath.WalkDir(d, func(p string, de os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if de.IsDir() {
				if p != d && strings.HasPrefix(de.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if len(need) == 0 {
				return filepath.SkipAll
			}
			if !mediaExt[strings.ToLower(filepath.Ext(p))] {
				return nil
			}
			id := r.ID(p)
			if need[id] {
				found[id] = p
				delete(need, id)
				return nil
			}
			for w := range need { // an old repository: its ids are full hashes
				if strings.HasPrefix(string(w), "sha256:") {
					if fid, _, err := HashFile(p); err == nil && need[fid] {
						if fi, err := os.Stat(p); err == nil {
							q, _, _ := QuickHash(p)
							abs, _ := filepath.Abs(p)
							r.addAs(abs, fi, fid, fi.Size(), q, strings.TrimPrefix(string(fid), "sha256:"))
							found[fid] = p
							delete(need, fid)
						}
					}
					break
				}
			}
			return nil
		})
		if err != nil {
			return found, err
		}
	}
	return found, nil
}

// VerifyFull hashes every byte of each known file that has no full hash yet
// (slow; run it in the background or from vgit media -verify) and reports
// sampled ids that turned out to name two different files.
func (r *Registry) VerifyFull(ctx context.Context, progress func(path string, size int64)) (checked int, problems []string) {
	r.mu.Lock()
	type job struct {
		id   tl.MediaID
		path string
	}
	var jobs []job
	for id, e := range r.Entries {
		for _, p := range e.Paths {
			if IsURL(p) {
				continue // a full read would download the whole file; remote footage is checked by sampling
			}
			if s, ok := r.Seen[p]; ok && s.ID == id && s.Full == "" {
				jobs = append(jobs, job{id, p})
			}
		}
	}
	r.mu.Unlock()
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].path < jobs[j].path })
	for _, j := range jobs {
		if ctx.Err() != nil {
			break
		}
		fi, err := os.Stat(j.path)
		if err != nil {
			continue
		}
		if progress != nil {
			progress(j.path, fi.Size())
		}
		fid, _, err := HashFile(j.path)
		if err != nil {
			continue
		}
		fi2, err := os.Stat(j.path)
		if err != nil || fi2.ModTime() != fi.ModTime() || fi2.Size() != fi.Size() {
			continue // changed while we read it: try again next time
		}
		checked++
		r.mu.Lock()
		if s, ok := r.Seen[j.path]; ok && s.ID == j.id {
			s.Full = strings.TrimPrefix(string(fid), "sha256:")
			r.Seen[j.path] = s
			r.mark("", j.path)
		}
		r.mu.Unlock()
	}
	// one id, two different files?
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, e := range r.Entries {
		first, firstPath := "", ""
		for _, p := range e.Paths {
			s, ok := r.Seen[p]
			if !ok || s.ID != id || s.Full == "" {
				continue
			}
			if strings.HasPrefix(string(id), "sha256:") && "sha256:"+s.Full != string(id) {
				problems = append(problems, fmt.Sprintf("%s no longer matches %s", p, short(id)))
				continue
			}
			if first == "" {
				first, firstPath = s.Full, p
			} else if s.Full != first {
				problems = append(problems, fmt.Sprintf("%s and %s are different files but share id %s: relink one of them", firstPath, p, short(id)))
			}
		}
	}
	return checked, problems
}
