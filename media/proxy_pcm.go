package media

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
)

// pcm48 reads just chunk headers and the PCM format, never the payload. Only
// ordinary RIFF, packed signed 16-bit 48kHz PCM has an exact input contract
// here. Compressed, RF64, extensible and streaming inputs are not guessed.
func pcm48(path string) (frames int64, channels int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	size := st.Size()
	var head [16]byte
	if _, e := f.ReadAt(head[:12], 0); e != nil {
		return 0, 0, e
	}
	if string(head[:4]) != "RIFF" || string(head[8:12]) != "WAVE" {
		return 0, 0, fmt.Errorf("not a RIFF WAVE")
	}
	le := binary.LittleEndian
	// Ignore metadata outside the RIFF envelope. Reject a physically short
	// envelope rather than trusting a declared data length.
	end := int64(le.Uint32(head[4:8])) + 8
	if end > size {
		return 0, 0, io.ErrUnexpectedEOF
	}
	size = end
	align := 0
	seenData := false
	// Unknown metadata chunks can be large; seek over them. A bound also
	// keeps unusual or damaged files from forcing unbounded tiny reads.
	for off, i := int64(12), 0; off <= size-8 && i < 128; i++ {
		if _, err = f.ReadAt(head[:8], off); err != nil {
			return 0, 0, err
		}
		tag := string(head[:4])
		n := int64(le.Uint32(head[4:8]))
		off += 8
		if n > size-off {
			return 0, 0, io.ErrUnexpectedEOF
		}
		switch tag {
		case "fmt ":
			if align != 0 {
				return 0, 0, fmt.Errorf("multiple PCM format chunks")
			}
			if n < 16 {
				return 0, 0, io.ErrUnexpectedEOF
			}
			if _, err = f.ReadAt(head[:], off); err != nil {
				return 0, 0, err
			}
			channels = int(le.Uint16(head[2:4]))
			align = int(le.Uint16(head[12:14]))
			if le.Uint16(head[:2]) != 1 || le.Uint32(head[4:8]) != 48000 || le.Uint16(head[14:16]) != 16 || channels < 1 || align != 2*channels {
				return 0, 0, fmt.Errorf("not packed 48kHz signed PCM")
			}
		case "data":
			if seenData || align == 0 || n%int64(align) != 0 {
				return 0, 0, fmt.Errorf("invalid PCM data alignment")
			}
			frames = n / int64(align)
			seenData = true
		}
		off += n + n%2
		if off == size && seenData {
			return frames, channels, nil
		}
	}
	return 0, 0, fmt.Errorf("PCM data chunk not found")
}

// Only claim an exact count where it follows from the input sample grid.
// A final window may be much shorter than the standard window length.
func checkPCMProxy(input proxyInput, from, limit float64) func(string) error {
	return func(output string) error {
		if input.info == nil { // cloud input: no local WAVE header
			return nil
		}
		samples, _, err := pcm48(input.path)
		if err != nil {
			return nil
		}
		start := int64(math.Round(from * 48000))
		want := max(int64(0), samples-start)
		if limit > 0 {
			want = min(want, int64(math.Round(limit*48000)))
		}
		// FFmpeg writes a sentinel instead of a 32-bit RIFF size for very
		// large outputs. Those require RF64-aware accounting, not this check.
		if want > (1<<32-1024)/4 {
			return nil
		}
		got, ch, err := pcm48(output)
		if err != nil {
			return fmt.Errorf("invalid PCM proxy: %w", err)
		}
		if ch != 2 || got != want {
			return fmt.Errorf("invalid PCM proxy: %d sample frames, %d channels; want %d stereo sample frames", got, ch, want)
		}
		return nil
	}
}
