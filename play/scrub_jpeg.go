package play

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image/jpeg"
	"io"
	"os"
)

// Only a single 960x540 MJPEG encoder output is expected. Check the decoded
// dimensions *before* allocating pixels. DecodeConfig alone accepts a header
// followed by half a scan, even when the damaged stream ends in a real EOI.
const maxScrubJPEGBytes = 8 << 20

type jpegReceipt struct {
	digest [sha256.Size]byte
	valid  bool
}

func (r *Renderer) validateScrubJPEG(data []byte) error {
	if len(data) < 4 || len(data) > maxScrubJPEGBytes || data[0] != 0xff || data[1] != 0xd8 || data[len(data)-2] != 0xff || data[len(data)-1] != 0xd9 {
		return fmt.Errorf("scrub: incomplete JPEG (%d bytes)", len(data))
	}
	// A hot frame can be requested on every scrub gesture. Require an exact
	// content match, not a path, size or timestamp match, before bypassing
	// another pixel decode. A slot collision is just a cache miss.
	digest := sha256.Sum256(data)
	slot := int(digest[0]) % len(r.checkedJPEG)
	r.mu.Lock()
	previous := r.checkedJPEG[slot]
	r.mu.Unlock()
	if previous.valid && previous.digest == digest {
		return nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("scrub: JPEG header: %w", err)
	}
	if cfg.Width != W || cfg.Height != H {
		return fmt.Errorf("scrub: JPEG is %dx%d, expected %dx%d", cfg.Width, cfg.Height, W, H)
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		return fmt.Errorf("scrub: JPEG scan: %w", err)
	}
	r.mu.Lock()
	r.checkedJPEG[slot] = jpegReceipt{digest: digest, valid: true}
	r.mu.Unlock()
	return nil
}

// Treat a prior invalid or empty cache entry as a miss. Do not unlink it here:
// a different renderer may have just replaced this path with a healthy file.
func (r *Renderer) readScrubJPEG(path string) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 4 || info.Size() > maxScrubJPEGBytes {
		return nil
	}
	b := make([]byte, info.Size())
	if _, err := io.ReadFull(f, b); err != nil || r.validateScrubJPEG(b) != nil {
		return nil
	}
	return b
}
