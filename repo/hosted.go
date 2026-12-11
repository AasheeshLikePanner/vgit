package repo

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/AasheeshLikePanner/vgit/store"
)

const (
	BundleType             = "application/vnd.vgit.bundle.v1+tar"
	BundleLimit      int64 = 16 << 30
	maxObjectBytes   int64 = 64 << 20
	maxBundleEntries       = 200_000
	bundleEnd              = "vgit-bundle-end"
)

// Bundle is an isolated snapshot. Holding it while the network reads or writes
// never holds the project's lock.
type Bundle struct {
	root string
	dir  string
}

func PrepareBundle(source *Repo, ref string) (*Bundle, error) {
	root, err := os.MkdirTemp("", "vgit-bundle-")
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "snapshot")
	if ref == "" {
		err = Clone(source, dir)
	} else {
		err = snapshotRef(source, dir, ref)
	}
	if err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	return &Bundle{root: root, dir: filepath.Join(dir, store.Dir)}, nil
}

func snapshotRef(source *Repo, dir, ref string) error {
	if err := store.CheckRefName(ref); err != nil {
		return err
	}
	target, err := Init(dir)
	if err != nil {
		return err
	}
	unlock, err := lockRepositories(source, target)
	if err != nil {
		return err
	}
	defer unlock()
	tip, err := source.S.Ref(ref)
	if err != nil {
		return err
	}
	if err := target.importHistory(source, []store.Hash{tip}); err != nil {
		return err
	}
	return target.S.UpdateRefLocked(ref, "", tip)
}

func (b *Bundle) Close() error { return os.RemoveAll(b.root) }

// Write sends repository data only. Working files, registered media paths,
// source footage, proxy files, and playback caches stay in the source checkout.
func (b *Bundle) Write(ctx context.Context, w io.Writer) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(b.dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(b.dir, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if _, _, err := bundleEntry(rel); err != nil {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("bundle entry %s must be a regular file", rel)
		}
		if err := tw.WriteHeader(&tar.Header{Name: rel, Size: info.Size(), Mode: 0o600}); err != nil {
			return err
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: bundleEnd, Mode: 0o600}); err != nil {
		return err
	}
	return tw.Close()
}

var (
	bundleObject   = regexp.MustCompile(`^objects/([0-9a-f]{2})/([0-9a-f]{62})$`)
	bundleRender   = regexp.MustCompile(`^render-assets/([0-9a-f]{64})$`)
	bundleManifest = regexp.MustCompile(`^(renders|reviews)/[0-9a-f]{64}\.json$`)
)

// These are the only files allowed in a bundle. Only immutable payloads carry
// inline checksums. The store validates ref names, trees, and review data.
func bundleEntry(name string) (limit int64, digest string, err error) {
	if len(name) > 206 || !fs.ValidPath(name) || path.Clean(name) != name || strings.ContainsAny(name, `\:`) {
		return 0, "", fmt.Errorf("invalid bundle path %q", name)
	}
	switch {
	case name == "HEAD":
		return 256, "", nil
	case name == "policy.json":
		return 4096, "", nil
	case strings.HasPrefix(name, "refs/"):
		if err := store.CheckRefName(strings.TrimPrefix(name, "refs/")); err != nil {
			return 0, "", err
		}
		return 256, "", nil
	case bundleManifest.MatchString(name):
		return maxObjectBytes, "", nil
	}
	if match := bundleObject.FindStringSubmatch(name); match != nil {
		return maxObjectBytes, match[1] + match[2], nil
	}
	if match := bundleRender.FindStringSubmatch(name); match != nil {
		return BundleLimit, match[1], nil
	}
	return 0, "", fmt.Errorf("unexpected bundle entry %q", name)
}

// ReceiveBundle validates a bundle into an empty staging area. The caller must
// close it and use Clone or SyncRef to publish any state from it.
func ReceiveBundle(ctx context.Context, input io.Reader) (*Repo, func(), error) {
	root, err := os.MkdirTemp("", "vgit-receive-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { os.RemoveAll(root) }
	r, err := receiveBundle(ctx, root, input)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return r, cleanup, nil
}

func receiveBundle(ctx context.Context, root string, input io.Reader) (*Repo, error) {
	dir := filepath.Join(root, store.Dir)
	for _, sub := range []string{"objects", "refs/heads", "refs/labels", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	tr := tar.NewReader(&io.LimitedReader{R: input, N: BundleLimit})
	left := BundleLimit
	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("incomplete bundle")
		}
		if err != nil {
			return nil, fmt.Errorf("read bundle: %w", err)
		}
		if h.Name == bundleEnd && h.Typeflag == tar.TypeReg && h.Size == 0 {
			if _, err := tr.Next(); !errors.Is(err, io.EOF) {
				return nil, errors.New("unexpected data after bundle end")
			}
			break
		}
		count++
		limit, digest, err := bundleEntry(h.Name)
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg || h.Size > limit || h.Size > left || count > maxBundleEntries {
			return nil, fmt.Errorf("invalid type or size for bundle entry %q", h.Name)
		}
		left -= h.Size
		name := filepath.Join(dir, filepath.FromSlash(h.Name))
		if err := receiveBundleFile(ctx, tr, name, h.Size, digest, strings.HasPrefix(h.Name, "objects/")); err != nil {
			return nil, fmt.Errorf("bundle entry %q: %w", h.Name, err)
		}
	}
	r, err := OpenRemote(root)
	if err != nil {
		return nil, err
	}
	if _, _, err := r.S.Head(); err != nil {
		return nil, err
	}
	return r, nil
}

func receiveBundleFile(ctx context.Context, tr io.Reader, name string, size int64, digest string, compressed bool) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	var dst io.Writer = f
	if digest != "" && !compressed {
		dst = io.MultiWriter(f, h)
	}
	_, err = io.CopyN(dst, contextReader{ctx, tr}, size)
	closeErr := f.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return err
	}
	if digest == "" {
		return nil
	}
	if compressed {
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		z, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer z.Close()
		n, err := io.Copy(h, io.LimitReader(contextReader{ctx, z}, maxObjectBytes+1))
		if err != nil {
			return err
		}
		if n > maxObjectBytes {
			return errors.New("uncompressed object exceeds bundle limit")
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("checksum mismatch")
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
