package media

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

const renderPrefix = "render:"

type renderFile struct {
	info  os.FileInfo
	probe *Probe
}

func IsRenderAsset(id tl.MediaID) bool { return strings.HasPrefix(string(id), renderPrefix) }

func RenderAssetID(digest string) tl.MediaID { return tl.MediaID(renderPrefix + digest) }

func (r *Registry) RenderAssetPath(id tl.MediaID) (string, error) {
	digest, ok := strings.CutPrefix(string(id), renderPrefix)
	if !ok || len(digest) != 64 || strings.ToLower(digest) != digest {
		return "", fmt.Errorf("invalid app render ID %q", id)
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return "", fmt.Errorf("invalid app render ID %q", id)
	}
	return filepath.Join(filepath.Dir(r.path), "render-assets", digest), nil
}

// VerifyRenderAsset checks the actual bytes even if playback has seen them before.
func (r *Registry) VerifyRenderAsset(id tl.MediaID) error {
	path, err := r.RenderAssetPath(id)
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("saved app render %s: %w", id, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("saved app render %s is not a regular file", id)
	}
	digest, _, err := HashFile(path)
	if err != nil {
		return fmt.Errorf("saved app render %s: %w", id, err)
	}
	if RenderAssetID(strings.TrimPrefix(string(digest), "sha256:")) != id {
		return fmt.Errorf("saved app render %s: checksum mismatch", id)
	}
	return nil
}

func (r *Registry) locateRenderAsset(id tl.MediaID) (string, error) {
	path, err := r.RenderAssetPath(id)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("saved app render %s: %w", id, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("saved app render %s is not a regular file", id)
	}
	r.mu.Lock()
	known := r.renderFiles[id]
	r.mu.Unlock()
	if known.info != nil && os.SameFile(known.info, info) && known.info.Size() == info.Size() && known.info.ModTime().Equal(info.ModTime()) {
		return path, nil
	}
	if err := r.VerifyRenderAsset(id); err != nil {
		return "", err
	}
	r.mu.Lock()
	if r.renderFiles == nil {
		r.renderFiles = make(map[tl.MediaID]renderFile)
	}
	r.renderFiles[id] = renderFile{info: info}
	r.mu.Unlock()
	return path, nil
}

func (r *Registry) probeRenderAsset(ctx context.Context, id tl.MediaID) (*Probe, error) {
	path, err := r.locateRenderAsset(id)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	file := r.renderFiles[id]
	r.mu.Unlock()
	if file.probe != nil {
		return file.probe, nil
	}
	probe, err := ProbeFile(ctx, path)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if current := r.renderFiles[id]; current.info == file.info {
		file.probe = probe
		r.renderFiles[id] = file
	}
	r.mu.Unlock()
	return probe, nil
}
