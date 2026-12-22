package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/repo"
)

// Bind exact bytes without claiming editorial equivalence or VGit object sync.
const snapshotMagic = "VGITPremiere\x01"
const snapshotHeaderSize = len(snapshotMagic) + 64 + 64 + 8
const maxPremiereSnapshot = 128 << 20
const maxExpandedPremiereSnapshot = 256 << 20

func cmdPremiereSnapshot(args []string, verb string) error {
	key := "project"
	if verb == "restore-project" {
		key = "out"
	}
	if len(args) < 2 || !validRenderHash(args[0]) {
		return fmt.Errorf("usage: vgit premiere %s <full-vgit-revision> -%s file.prproj", verb, key)
	}
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	path := fs.String(key, "", "local Premiere project")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 || !strings.EqualFold(filepath.Ext(*path), ".prproj") {
		return fmt.Errorf("specify a local .prproj with -%s", key)
	}
	r, err := repo.Open(".")
	if err != nil {
		return err
	}
	rev := args[0]
	_, c, err := r.Load(rev)
	if err != nil {
		return err
	}
	if string(c.Hash) != rev {
		return errors.New("the snapshot needs the exact full VGit revision")
	}
	interrupt, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(interrupt, 2*time.Minute)
	defer cancel()
	dir := r.S.Path("native-premiere")
	binding := filepath.Join(dir, rev+".snapshot")
	var d renderDigest
	switch verb {
	case "restore-project":
		d, err = restorePremiereProject(ctx, binding, rev, *path)
	case "verify-project":
		d, err = verifyPremiereProject(ctx, binding, rev, *path)
	case "snapshot-project":
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		d, err = capturePremiereProject(ctx, *path, binding, rev)
	default:
		return errors.New("unknown native Premiere project operation")
	}
	if err != nil {
		return err
	}
	return printRenderJSON(struct {
		Schema  string       `json:"schema"`
		Commit  string       `json:"commit"`
		Project renderDigest `json:"project"`
		Scope   string       `json:"scope"`
	}{"vgit-premiere-local-project-1", rev, d, "opaque_local_snapshot_not_an_editable_merge"})
}

func checkPremiereSnapshotDirectory(binding string) error {
	st, err := os.Lstat(filepath.Dir(binding))
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("local Premiere snapshot directory must be a real directory")
	}
	return nil
}

func capturePremiereProject(ctx context.Context, project, binding, rev string) (renderDigest, error) {
	var zero renderDigest
	if err := checkPremiereSnapshotDirectory(binding); err != nil {
		return zero, err
	}
	source, err := os.Lstat(project)
	if err != nil {
		return zero, err
	}
	if !source.Mode().IsRegular() {
		return zero, errors.New("the source project must be a regular file, not a symlink")
	}
	// Immutable existing binding: validate its contents and compare the source
	// without staging or syncing another copy of the very same project.
	if bound, err := os.Lstat(binding); err == nil {
		existing, err := consumePremiereSnapshot(ctx, binding, rev, func(r io.Reader) error {
			return verifyProjectContainer(ctx, r)
		})
		if err != nil {
			return zero, err
		}
		actual, err := copyRenderInput(ctx, project, io.Discard, maxPremiereSnapshot)
		if err != nil {
			return zero, err
		}
		still, err := os.Lstat(project)
		if err != nil || !still.Mode().IsRegular() || !sameRenderFile(source, still) {
			return zero, errors.New("saved Premiere project changed while checking the existing snapshot; retry after saving")
		}
		current, err := os.Lstat(binding)
		if err != nil || !current.Mode().IsRegular() || !sameRenderFile(bound, current) {
			return zero, errors.New("local Premiere snapshot changed while checking an existing binding; retry")
		}
		if actual != existing {
			return zero, errors.New("this revision already has a different native project snapshot")
		}
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		return existing, nil
	} else if !os.IsNotExist(err) {
		return zero, err
	}
	f, err := os.CreateTemp(filepath.Dir(binding), ".capture-*")
	if err != nil {
		return zero, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(make([]byte, snapshotHeaderSize)); err != nil {
		return zero, err
	}
	d, err := copyRenderInput(ctx, project, f, maxPremiereSnapshot)
	if err != nil {
		return zero, err
	}
	if _, err := f.Seek(int64(snapshotHeaderSize), io.SeekStart); err != nil {
		return zero, err
	}
	if err := verifyProjectContainer(ctx, f); err != nil {
		return zero, err
	}
	h := []byte(snapshotMagic + rev + d.SHA256)
	h = binary.BigEndian.AppendUint64(h, uint64(d.Bytes))
	if _, err := f.WriteAt(h, 0); err != nil {
		return zero, err
	}
	if err := f.Sync(); err != nil {
		return zero, err
	}
	if err := f.Close(); err != nil {
		return zero, err
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	// Editor saves can replace the named project while we validate and sync
	// the staged copy, well after copyRenderInput's last source check.
	checkSource := func() error {
		now, err := os.Lstat(project)
		if err != nil {
			return fmt.Errorf("saved Premiere project changed before publishing; retry after saving: %w", err)
		}
		if !now.Mode().IsRegular() || !sameRenderFile(source, now) {
			return errors.New("saved Premiere project changed before publishing; retry after saving")
		}
		return nil
	}
	if err := checkSource(); err != nil {
		return zero, err
	}
	// Rehash the bounded compressed source: an in-place save can preserve
	// its size and filesystem timestamp. Never decode the source twice.
	actual, err := copyRenderInput(ctx, project, io.Discard, maxPremiereSnapshot)
	if err != nil {
		return zero, fmt.Errorf("cannot recheck saved Premiere project before publishing; retry after saving: %w", err)
	}
	if err := checkSource(); err != nil {
		return zero, err
	}
	if actual != d {
		return zero, errors.New("saved Premiere project changed before publishing; retry after saving")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := os.Link(f.Name(), binding); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return zero, fmt.Errorf("publish local project snapshot: %w", err)
		}
		existing, readErr := readPremiereSnapshot(ctx, binding, rev, io.Discard)
		if readErr != nil {
			return zero, readErr
		}
		if existing != d {
			return zero, errors.New("this revision already has a different native project snapshot")
		}
	}
	return d, nil
}

const maxProjectXMLToken = 8 << 20
const maxProjectXMLDepth = 512

// The decoder can buffer a whole text node. Bound the bytes consumed during
// any one Token call separately from the decompressed container limit.
type projectXMLReader struct {
	*bufio.Reader
	remaining int
}

func (r *projectXMLReader) ReadByte() (byte, error) {
	if r.remaining == 0 {
		return 0, errors.New("Premiere project XML token exceeds snapshot limit")
	}
	r.remaining--
	return r.Reader.ReadByte()
}

// Verify a single bounded gzip member and XML document, without interpreting
// Premiere's project objects or changing the original serialized data.
func verifyProjectContainer(ctx context.Context, r io.Reader) error {
	b := bufio.NewReader(renderReader{ctx: ctx, r: r})
	gz, err := gzip.NewReader(b)
	if err != nil {
		return errors.New("expected a saved gzip Premiere project")
	}
	defer gz.Close()
	gz.Multistream(false)
	limited := &io.LimitedReader{R: gz, N: maxExpandedPremiereSnapshot + 1}
	expanded := bufio.NewReader(limited)
	if bom, _ := expanded.Peek(3); bytes.Equal(bom, []byte{0xef, 0xbb, 0xbf}) {
		_, _ = expanded.Discard(3)
	}
	input := &projectXMLReader{Reader: expanded}
	x := xml.NewDecoder(input)
	root, depth := false, 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		input.remaining = maxProjectXMLToken
		tok, err := x.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid Premiere project XML or gzip stream: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("unexpected directive in Premiere project XML")
		case xml.StartElement:
			if depth == 0 {
				if root || t.Name.Local != "PremiereData" || t.Name.Space != "" {
					return errors.New("expected a single PremiereData project root")
				}
				root = true
			}
			depth++
			if depth > maxProjectXMLDepth {
				return errors.New("Premiere project XML depth exceeds snapshot limit")
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.Trim(t, " \t\r\n")) != 0 {
				return errors.New("unexpected text outside the PremiereData project root")
			}
		}
	}
	if limited.N <= 0 {
		return errors.New("expanded Premiere project exceeds snapshot limit")
	}
	if !root || depth != 0 {
		return errors.New("expected complete Premiere project XML")
	}
	if _, err := b.Peek(1); err != io.EOF {
		return errors.New("unexpected data after the Premiere project")
	}
	return nil
}

func readPremiereSnapshot(ctx context.Context, binding, rev string, dest io.Writer) (renderDigest, error) {
	return consumePremiereSnapshot(ctx, binding, rev, func(r io.Reader) error {
		_, err := io.Copy(dest, r)
		return err
	})
}

// Let the caller copy or parse the stored bytes without bypassing the common
// revision, size and digest checks. A callback must consume the entire payload.
func consumePremiereSnapshot(ctx context.Context, binding, rev string, consume func(io.Reader) error) (renderDigest, error) {
	var zero renderDigest
	info, err := os.Lstat(binding)
	if err != nil {
		return zero, err
	}
	if !info.Mode().IsRegular() || info.Size() < int64(snapshotHeaderSize) || info.Size() > int64(snapshotHeaderSize)+maxPremiereSnapshot {
		return zero, errors.New("invalid local Premiere snapshot size or file type")
	}
	f, err := os.Open(binding)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !sameRenderFile(info, opened) {
		return zero, errors.New("local Premiere snapshot changed before verifying")
	}
	h := make([]byte, snapshotHeaderSize)
	if _, err := io.ReadFull(f, h); err != nil {
		return zero, err
	}
	prefix := snapshotMagic + rev
	if string(h[:len(prefix)]) != prefix {
		return zero, errors.New("snapshot is not bound to this VGit revision")
	}
	digest := string(h[len(prefix) : len(prefix)+64])
	n := binary.BigEndian.Uint64(h[len(h)-8:])
	if !validRenderHash(digest) || n == 0 || n != uint64(info.Size()-int64(snapshotHeaderSize)) {
		return zero, errors.New("invalid local Premiere snapshot header")
	}
	hasher := sha256.New()
	body := &io.LimitedReader{R: renderReader{ctx: ctx, r: f}, N: int64(n) + 1}
	if err := consume(io.TeeReader(body, hasher)); err != nil {
		return zero, err
	}
	copied := int64(n) + 1 - body.N
	if copied != int64(n) || hex.EncodeToString(hasher.Sum(nil)) != digest {
		return zero, errors.New("local Premiere snapshot bytes do not match their recorded digest")
	}
	return renderDigest{SHA256: digest, Bytes: copied}, nil
}

func restorePremiereProject(ctx context.Context, binding, rev, output string) (renderDigest, error) {
	var zero renderDigest
	if err := checkPremiereSnapshotDirectory(binding); err != nil {
		return zero, err
	}
	// Keep staging, cleanup and the final non-overwriting link in the same
	// directory even if the editor reorganizes its export folders.
	dir, dest := filepath.Dir(output), filepath.Base(output)
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return zero, err
	}
	defer parent.Close()
	startDir, err := parent.Stat(".")
	if err != nil {
		return zero, err
	}
	if _, err := parent.Lstat(dest); !os.IsNotExist(err) {
		return zero, errors.New("restored Premiere destination must not exist")
	}
	tmp := ".vgit-project-" + rand.Text()
	f, err := parent.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return zero, err
	}
	defer parent.Remove(tmp)
	defer f.Close()
	d, err := readPremiereSnapshot(ctx, binding, rev, f)
	if err != nil {
		return zero, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return zero, err
	}
	if err := verifyProjectContainer(ctx, f); err != nil {
		return zero, err
	}
	if err := f.Sync(); err != nil {
		return zero, err
	}
	if err := f.Close(); err != nil {
		return zero, err
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if now, err := os.Stat(dir); err != nil || !os.SameFile(startDir, now) {
		return zero, errors.New("restore destination directory changed; choose the current folder and retry")
	}
	if err := parent.Link(tmp, dest); err != nil {
		return zero, fmt.Errorf("publish a new Premiere project copy: %w", err)
	}
	return d, nil
}

// Compare a saved file to the verified local binding without restoring or
// modifying either file. This does not inspect unsaved editor state.
func verifyPremiereProject(ctx context.Context, binding, rev, project string) (renderDigest, error) {
	var zero renderDigest
	if err := checkPremiereSnapshotDirectory(binding); err != nil {
		return zero, err
	}
	expected, err := readPremiereSnapshot(ctx, binding, rev, io.Discard)
	if err != nil {
		return zero, err
	}
	info, err := os.Lstat(project)
	if err != nil {
		return zero, err
	}
	if !info.Mode().IsRegular() {
		return zero, errors.New("the saved project must be a regular file, not a symlink")
	}
	if info.Size() != expected.Bytes {
		return zero, errors.New("saved Premiere project does not match this revision's local snapshot")
	}
	actual, err := copyRenderInput(ctx, project, io.Discard, maxPremiereSnapshot)
	if err != nil {
		return zero, err
	}
	if actual != expected {
		return zero, errors.New("saved Premiere project does not match this revision's local snapshot")
	}
	return actual, nil
}
