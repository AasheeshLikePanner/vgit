package play

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"os"
)

// This is not a general MP4 demuxer. Recognize only the small, single-fragment
// layout emitted for most browser pieces. Unsupported layouts use ffprobe.
// Read only box metadata; seek over the media and check its physical extents.
func fragmentPictures(path string) (int64, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, false, err
	}
	var header [8]byte
	var moofSize, videoID, audioID uint32
	var runs []previewRun
	var count int64
	seenData := false
	for off, k := int64(0), 0; off < st.Size(); k++ {
		if k >= 32 {
			return 0, false, nil
		}
		if _, err := f.ReadAt(header[:], off); err != nil {
			return 0, false, err
		}
		size := mp4u(header[:])
		kind := string(header[4:])
		if size < 8 {
			return 0, false, nil
		} // extended or open-ended: use demuxer
		if int64(size) > st.Size()-off {
			return 0, false, fmt.Errorf("truncated %s box", kind)
		}
		if runs != nil && !seenData && kind != "mdat" {
			return 0, false, nil
		}
		switch kind {
		case "ftyp", "mfra", "free": // not required for counting
		case "moov", "moof":
			if size > 128<<10 {
				return 0, false, nil
			}
			b := make([]byte, size-8)
			if _, err := f.ReadAt(b, off+8); err != nil {
				return 0, false, err
			}
			if kind == "moov" {
				if videoID != 0 {
					return 0, false, nil
				}
				videoID, audioID = previewTrackIDs(b)
				if videoID == 0 || audioID == 0 {
					return 0, false, nil
				}
			} else {
				if videoID == 0 || moofSize != 0 {
					return 0, false, nil
				}
				moofSize = size
				if !walkPreviewBoxes(b, func(kind string, v []byte) bool {
					if kind != "traf" {
						return true
					}
					run, ok := readPreviewRun(v)
					if !ok || len(runs) >= 2 {
						return false
					}
					runs = append(runs, run)
					return true
				}) || len(runs) != 2 {
					return 0, false, nil
				}
			}
		case "mdat":
			if seenData || len(runs) != 2 {
				return 0, false, nil
			}
			a, b := runs[0], runs[1]
			if b.start < a.start {
				a, b = b, a
			}
			// Verify actual per-sample lengths, not just a trun count. Both
			// runs must cover exactly the physical media bytes with no overlap.
			lo, hi := uint64(moofSize)+8, uint64(moofSize)+uint64(size)
			if a.start < lo || b.start < lo || a.start+a.length > hi || b.start+b.length > hi {
				return 0, false, fmt.Errorf("fragment samples extend outside media payload")
			}
			if a.start != lo || a.start+a.length != b.start || b.start+b.length != hi {
				return 0, false, nil // padded or otherwise unfamiliar placement
			}
			switch {
			case a.track == videoID && b.track == audioID:
				count = int64(a.count)
			case b.track == videoID && a.track == audioID:
				count = int64(b.count)
			default:
				return 0, false, nil
			}
			seenData = true
		default:
			return 0, false, nil
		}
		off += int64(size)
	}
	return count, seenData, nil
}

func mp4u(b []byte) uint32 { return binary.BigEndian.Uint32(b) }
func walkPreviewBoxes(b []byte, visit func(string, []byte) bool) bool {
	for i := 0; len(b) > 0; i++ {
		if i >= 128 || len(b) < 8 {
			return false
		}
		n := mp4u(b)
		if n < 8 || uint64(n) > uint64(len(b)) || !visit(string(b[4:8]), b[8:n]) {
			return false
		}
		b = b[n:]
	}
	return true
}
func previewChild(b []byte, kind string) []byte {
	var out []byte
	if !walkPreviewBoxes(b, func(k string, v []byte) bool {
		if k == kind {
			if out != nil {
				return false
			}
			out = v
		}
		return true
	}) {
		return nil
	}
	return out
}

func previewTrackIDs(moov []byte) (video, audio uint32) {
	ok := walkPreviewBoxes(moov, func(k string, t []byte) bool {
		if k != "trak" {
			return true
		}
		tk := previewChild(t, "tkhd")
		md := previewChild(t, "mdia")
		hd := previewChild(md, "hdlr")
		if len(tk) < 16 || tk[0] != 0 || len(hd) < 12 {
			return false
		} // ffprobe handles 64-bit track headers
		id := mp4u(tk[12:])
		if id == 0 {
			return false
		}
		switch string(hd[8:12]) {
		case "vide":
			if video != 0 {
				return false
			}
			sd := previewChild(previewChild(previewChild(md, "minf"), "stbl"), "stsd")
			if len(sd) < 16 || mp4u(sd[4:]) != 1 || previewChild(sd[8:], "avc1") == nil {
				return false
			}
			video = id
		case "soun":
			if audio != 0 {
				return false
			}
			sd := previewChild(previewChild(previewChild(md, "minf"), "stbl"), "stsd")
			if len(sd) < 16 || mp4u(sd[4:]) != 1 {
				return false
			}
			entry := previewChild(sd[8:], "mp4a")
			// The owned stereo AAC writer emits a version-zero MP4 audio
			// sample entry. Ask ffprobe about any other soundtrack shape.
			if len(entry) < 28 || binary.BigEndian.Uint16(entry[8:]) != 0 || binary.BigEndian.Uint16(entry[16:]) != 2 || mp4u(entry[24:]) != 48000<<16 {
				return false
			}
			audio = id
		default:
			return false
		}
		return true
	})
	if !ok || video == audio {
		return 0, 0
	}
	return
}

type previewRun struct {
	track, count  uint32
	start, length uint64
}

func readPreviewRun(traf []byte) (r previewRun, ok bool) {
	h := previewChild(traf, "tfhd")
	t := previewChild(traf, "trun")
	// Default-base-is-moof; defaults for duration, size and sample flags.
	if len(h) != 20 || mp4u(h) != 0x020038 || len(t) < 12 {
		return r, false
	}
	flags := mp4u(t) & 0xffffff
	if t[0] > 1 || flags&1 == 0 || flags & ^uint32(0xf05) != 0 {
		return r, false
	}
	r.track = mp4u(h[4:])
	r.count = mp4u(t[4:])
	r.start = uint64(mp4u(t[8:]))
	baseSize := mp4u(h[12:])
	if r.count == 0 || r.count > 4096 {
		return r, false
	}
	pos := 12
	if flags&4 != 0 {
		pos += 4
	}
	stride := 4 * bits.OnesCount32(flags&0xf00)
	if pos+int(r.count)*stride != len(t) {
		return r, false
	}
	if flags&0x200 == 0 {
		r.length = uint64(baseSize) * uint64(r.count)
		return r, baseSize != 0
	}
	if flags&0x100 != 0 {
		pos += 4
	}
	for i := uint32(0); i < r.count; i++ {
		n := mp4u(t[pos:])
		if n == 0 {
			return r, false
		}
		r.length += uint64(n)
		pos += stride
	}
	return r, true
}
