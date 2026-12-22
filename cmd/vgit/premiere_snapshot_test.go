package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const snapshotTestRev = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func makeSnapshotProject(t *testing.T, p, content string) []byte {
	t.Helper()
	var b bytes.Buffer
	g := gzip.NewWriter(&b)
	// Do not lose metadata encoded into the original container.
	g.Name = "source-original.prproj"
	if _, err := g.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPremiereSnapshotPreservesExactBytesAndRefusesOverwrite(t *testing.T) {
	d := t.TempDir()
	project, binding, dest := filepath.Join(d, "original.prproj"), filepath.Join(d, "saved.snapshot"), filepath.Join(d, "copy.prproj")
	before := makeSnapshotProject(t, project, "\xef\xbb\xbf<?xml version=\"1.0\"?>\n<PremiereData><Example/></PremiereData>\r\n\t ")
	ctx := context.Background()
	a, err := capturePremiereProject(ctx, project, binding, snapshotTestRev)
	if err != nil || a.Bytes != int64(len(before)) {
		t.Fatalf("capture: %v (%+v)", err, a)
	}
	b, err := capturePremiereProject(ctx, project, binding, snapshotTestRev)
	if err != nil || b != a {
		t.Fatalf("retry: %v (%+v)", err, b)
	}
	makeSnapshotProject(t, project, "<PremiereData><Other/></PremiereData>")
	if _, err := capturePremiereProject(ctx, project, binding, snapshotTestRev); err == nil || !strings.Contains(err.Error(), "already has a different") {
		t.Fatalf("conflicting rebind: %v", err)
	}
	if err := os.Remove(project); err != nil {
		t.Fatal(err)
	}
	got, err := restorePremiereProject(ctx, binding, snapshotTestRev, dest)
	if err != nil || got != a {
		t.Fatalf("restore: %v (%+v)", err, got)
	}
	raw, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(raw, before) {
		t.Fatalf("restored project bytes changed: %v", err)
	}
	if _, err := restorePremiereProject(ctx, binding, snapshotTestRev, dest); err == nil {
		t.Fatal("restore should never replace a destination")
	}
	other := filepath.Join(d, "other.prproj")
	if err := os.Symlink(filepath.Join(d, "missing"), other); err == nil {
		if _, err := restorePremiereProject(ctx, binding, snapshotTestRev, other); err == nil {
			t.Fatal("restore overwrote a dangling symlink")
		}
	}
}

func TestPremiereSnapshotRejectsWrongRevisionCorruptionAndCancellation(t *testing.T) {
	d := t.TempDir()
	src, binding, out := filepath.Join(d, "source.prproj"), filepath.Join(d, "saved.snapshot"), filepath.Join(d, "out.prproj")
	ctx := context.Background()
	makeSnapshotProject(t, src, "<NotPremiere/>")
	if _, err := capturePremiereProject(ctx, src, binding, snapshotTestRev); err == nil {
		t.Fatal("captured wrong gzip member")
	}
	makeSnapshotProject(t, src, "<PremiereData/>")
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := capturePremiereProject(cancelled, src, binding, snapshotTestRev); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled capture: %v", err)
	}
	if _, err := os.Lstat(binding); !os.IsNotExist(err) {
		t.Fatalf("created a cancelled binding: %v", err)
	}
	if _, err := capturePremiereProject(ctx, src, binding, snapshotTestRev); err != nil {
		t.Fatal(err)
	}
	if _, err := restorePremiereProject(ctx, binding, strings.Repeat("a", 64), out); err == nil {
		t.Fatal("snapshot accepted under another revision")
	}
	raw, err := os.ReadFile(binding)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	if err := os.WriteFile(binding, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restorePremiereProject(ctx, binding, snapshotTestRev, out); err == nil || !strings.Contains(err.Error(), "recorded digest") {
		t.Fatalf("corruption: %v", err)
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("published corrupt destination: %v", err)
	}
}

func TestPremiereSnapshotConcurrentCaptureChoosesOneBinding(t *testing.T) {
	d := t.TempDir()
	binding := filepath.Join(d, "saved.snapshot")
	projects := []string{filepath.Join(d, "first.prproj"), filepath.Join(d, "second.prproj")}
	for i, p := range projects {
		makeSnapshotProject(t, p, "<PremiereData>"+string(rune('A'+i))+"</PremiereData>")
	}
	outcomes := make(chan error, 2)
	for _, p := range projects {
		go func() {
			_, err := capturePremiereProject(context.Background(), p, binding, snapshotTestRev)
			outcomes <- err
		}()
	}
	ok := 0
	for range projects {
		if err := <-outcomes; err == nil {
			ok++
		} else if !strings.Contains(err.Error(), "already has a different") {
			t.Fatal(err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d captures reported success", ok)
	}
}

type changeSourceWriter struct{ change func() }

func (w changeSourceWriter) Write(p []byte) (int, error) {
	w.change()
	return len(p), nil
}

func TestPremiereSnapshotCopyRefusesSourceReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows may prevent renaming a file with an open reader")
	}
	d := t.TempDir()
	src, repl := filepath.Join(d, "source.prproj"), filepath.Join(d, "replacement.prproj")
	before := makeSnapshotProject(t, src, "<PremiereData>A</PremiereData>")
	if err := os.WriteFile(repl, before, 0o600); err != nil {
		t.Fatal(err)
	}
	changed := false
	writer := changeSourceWriter{func() {
		if changed {
			return
		}
		changed = true
		if err := os.Rename(src, filepath.Join(d, "moved.prproj")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(repl, src); err != nil {
			t.Fatal(err)
		}
	}}
	if _, err := copyRenderInput(context.Background(), src, writer, maxPremiereSnapshot); err == nil || !strings.Contains(err.Error(), "changed while reading") {
		t.Fatalf("source replaced with identical bytes: %v", err)
	}
}

func TestPremiereSnapshotRefusesAliasedStorageForCaptureAndRestore(t *testing.T) {
	d := t.TempDir()
	realDir, alias := filepath.Join(d, "real"), filepath.Join(d, "alias")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, alias); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("Windows link not available: %v", err)
		}
		t.Fatal(err)
	}
	ctx := context.Background()
	project, dest := filepath.Join(d, "project.prproj"), filepath.Join(d, "restored.prproj")
	makeSnapshotProject(t, project, "<PremiereData><Example/></PremiereData>")
	if _, err := capturePremiereProject(ctx, project, filepath.Join(realDir, "saved.snapshot"), snapshotTestRev); err != nil {
		t.Fatal(err)
	}
	if _, err := restorePremiereProject(ctx, filepath.Join(alias, "saved.snapshot"), snapshotTestRev, dest); err == nil || !strings.Contains(err.Error(), "must be a real directory") {
		t.Fatalf("aliased restore: %v", err)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("restore published a destination: %v", err)
	}
	if _, err := capturePremiereProject(ctx, project, filepath.Join(alias, "new.snapshot"), snapshotTestRev); err == nil || !strings.Contains(err.Error(), "must be a real directory") {
		t.Fatalf("aliased capture: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(realDir, "new.snapshot")); !os.IsNotExist(err) {
		t.Fatalf("capture published through alias: %v", err)
	}
}

func TestPremiereSnapshotVerifyRequiresExactBytesAndSoundBinding(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	src, binding := filepath.Join(d, "saved.prproj"), filepath.Join(d, "project.snapshot")
	data := makeSnapshotProject(t, src, "<PremiereData><Example/></PremiereData>")
	want, err := capturePremiereProject(ctx, src, binding, snapshotTestRev)
	if err != nil {
		t.Fatal(err)
	}
	got, err := verifyPremiereProject(ctx, binding, snapshotTestRev, src)
	if err != nil || got != want {
		t.Fatalf("exact saved project: %+v, %v", got, err)
	}
	changed := bytes.Clone(data)
	changed[12] ^= 1
	if err := os.WriteFile(src, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPremiereProject(ctx, binding, snapshotTestRev, src); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("same-size byte divergence: %v", err)
	}
	gotBytes, err := os.ReadFile(src)
	if err != nil || !bytes.Equal(gotBytes, changed) {
		t.Fatal("verification altered input")
	}
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := os.ReadFile(binding)
	if err != nil {
		t.Fatal(err)
	}
	corrupt[len(corrupt)-1] ^= 1
	if err := os.WriteFile(binding, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPremiereProject(ctx, binding, snapshotTestRev, src); err == nil || !strings.Contains(err.Error(), "recorded digest") {
		t.Fatalf("corrupt stored binding: %v", err)
	}
}

func TestPremiereSnapshotRequiresOneCompleteXMLDocument(t *testing.T) {
	for name, doc := range map[string]string{
		"truncated XML after valid header": "<PremiereData>" + strings.Repeat("<Clip/>", 1100),
		"extra root":                       "<PremiereData/><Another/>",
		"oversized text token":             "<PremiereData>" + strings.Repeat("x", maxProjectXMLToken) + "more</PremiereData>",
		"mismatched closing tag":           "<PremiereData><Clip/></Other>",
		"unattached text":                  "<PremiereData/>trn",
		"directive inside root":            "<PremiereData><!DOCTYPE Clip></PremiereData>",
		"overly nested":                    "<PremiereData>" + strings.Repeat("<X>", 512) + strings.Repeat("</X>", 512) + "</PremiereData>",
	} {
		t.Run(name, func(t *testing.T) {
			d := t.TempDir()
			src, binding := filepath.Join(d, "saved.prproj"), filepath.Join(d, "saved.snapshot")
			makeSnapshotProject(t, src, doc)
			if _, err := capturePremiereProject(context.Background(), src, binding, snapshotTestRev); err == nil {
				t.Fatal("captured malformed project")
			}
			if _, err := os.Lstat(binding); !os.IsNotExist(err) {
				t.Fatalf("published malformed snapshot: %v", err)
			}
		})
	}
}

func TestPremiereSnapshotRefusesLegacyInvalidProjectOnRestore(t *testing.T) {
	d := t.TempDir()
	src, binding, out := filepath.Join(d, "saved.prproj"), filepath.Join(d, "saved.snapshot"), filepath.Join(d, "copy.prproj")
	raw := makeSnapshotProject(t, src, "<PremiereData><Clip>")
	h := sha256.Sum256(raw)
	header := fmt.Appendf(nil, "%s%s%x", snapshotMagic, snapshotTestRev, h)
	header = binary.BigEndian.AppendUint64(header, uint64(len(raw)))
	if err := os.WriteFile(binding, append(header, raw...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restorePremiereProject(context.Background(), binding, snapshotTestRev, out); err == nil {
		t.Fatal("restored malformed legacy project")
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("published malformed restore: %v", err)
	}
}

// Use the existing context checkpoint after the staged header has been
// written, validated and closed. This places an ordinary editor save between
// reading the source and publishing the binding without relying on sleeps.
type snapshotCheckpoint struct {
	context.Context
	atCheckpoint func()
}

func (c snapshotCheckpoint) Err() error {
	c.atCheckpoint()
	return c.Context.Err()
}

func TestPremiereCaptureRefusesResaveAfterReadingBeforePublishing(t *testing.T) {
	for _, action := range []string{"replace", "in-place", "preserved-mtime", "unavailable"} {
		t.Run(action, func(t *testing.T) {
			d := t.TempDir()
			src, binding, repl := filepath.Join(d, "source.prproj"), filepath.Join(d, "saved.snapshot"), filepath.Join(d, "ready.prproj")
			original := makeSnapshotProject(t, src, "<PremiereData><A/></PremiereData>")
			updated := makeSnapshotProject(t, repl, "<PremiereData><B/></PremiereData>")
			if bytes.Equal(original, updated) || len(original) != len(updated) {
				t.Fatal("need distinct same-sized saves")
			}
			origInfo, err := os.Stat(src)
			if err != nil {
				t.Fatal(err)
			}
			done := false
			ctx := snapshotCheckpoint{context.Background(), func() {
				if done {
					return
				}
				matches, err := filepath.Glob(filepath.Join(d, ".capture-*"))
				if err != nil {
					t.Fatal(err)
				}
				if len(matches) != 1 {
					return
				}
				buf, err := os.ReadFile(matches[0])
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.HasPrefix(buf, []byte(snapshotMagic)) {
					return
				}
				done = true
				if action == "unavailable" {
					// Simulate Save As moving the source out of view.
					if err := os.Rename(src, filepath.Join(d, "moved.prproj")); err != nil {
						t.Fatal(err)
					}
					return
				}
				if action == "replace" {
					// Same size, content and timestamp: identity alone must detect
					// the replacement. After refusal, the next saved bytes can bind.
					if err := os.WriteFile(repl, original, 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(repl, origInfo.ModTime(), origInfo.ModTime()); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(repl, src); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.WriteFile(src, updated, 0600); err != nil {
						t.Fatal(err)
					}
					// Avoid depending on host filesystem timestamp granularity.
					ts := origInfo.ModTime()
					if action != "preserved-mtime" {
						ts = ts.Add(2 * time.Second)
					}
					if err := os.Chtimes(src, ts, ts); err != nil {
						t.Fatal(err)
					}
				}
			}}
			if _, err := capturePremiereProject(ctx, src, binding, snapshotTestRev); !done || err == nil || !strings.Contains(err.Error(), "before publishing; retry after saving") {
				t.Fatalf("resave=%v, capture=%v", done, err)
			}
			if _, err := os.Lstat(binding); !os.IsNotExist(err) {
				t.Fatalf("stale binding exists: %v", err)
			}
			if m, err := filepath.Glob(filepath.Join(d, ".capture-*")); err != nil || len(m) != 0 {
				t.Fatalf("left staging %v, %v", m, err)
			}
			if action == "replace" || action == "unavailable" {
				if err := os.WriteFile(src, updated, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := capturePremiereProject(context.Background(), src, binding, snapshotTestRev); err != nil {
				t.Fatal(err)
			}
			restore := filepath.Join(d, "out.prproj")
			if _, err := restorePremiereProject(context.Background(), binding, snapshotTestRev, restore); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{src, restore} {
				got, err := os.ReadFile(p)
				if err != nil || !bytes.Equal(got, updated) {
					t.Fatalf("wrong saved bytes: %s, %v", p, err)
				}
			}
		})
	}
}

func TestPremiereRestoreMovedParentCleansOriginalDirectory(t *testing.T) {
	d := t.TempDir()
	dest, moved := filepath.Join(d, "exports"), filepath.Join(d, "archived")
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	src, binding := filepath.Join(d, "source.prproj"), filepath.Join(d, "saved.snapshot")
	expected := makeSnapshotProject(t, src, "<PremiereData><Bin/></PremiereData>")
	if _, err := capturePremiereProject(context.Background(), src, binding, snapshotTestRev); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dest, "copy.prproj")
	const claimed = "a separately claimed output"
	renamed := false
	var renameErr error
	ctx := snapshotCheckpoint{context.Background(), func() {
		if renamed || renameErr != nil {
			return
		}
		stages, err := filepath.Glob(filepath.Join(dest, ".vgit-project-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(stages) != 1 {
			return
		}
		if renameErr = os.Rename(dest, moved); renameErr != nil {
			return
		}
		renamed = true
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, []byte(claimed), 0600); err != nil {
			t.Fatal(err)
		}
	}}
	_, err := restorePremiereProject(ctx, binding, snapshotTestRev, out)
	if renameErr != nil && runtime.GOOS == "windows" {
		t.Skipf("volume prevents renaming open output directory: %v", renameErr)
	}
	if !renamed || err == nil || !strings.Contains(err.Error(), "destination directory changed") {
		t.Fatalf("rename=%v, restore=%v", renameErr, err)
	}
	entries, e := os.ReadDir(moved)
	if e != nil || len(entries) != 0 {
		t.Fatalf("unexpected file in moved folder: %v, %v", entries, e)
	}
	if b, e := os.ReadFile(out); e != nil || string(b) != claimed {
		t.Fatalf("overwrote unrelated output: %v", e)
	}
	retry := filepath.Join(dest, "retry.prproj")
	if _, e := restorePremiereProject(context.Background(), binding, snapshotTestRev, retry); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(retry); e != nil || !bytes.Equal(b, expected) {
		t.Fatalf("restored wrong bytes: %v", e)
	}
}

func TestPremiereDuplicateCaptureDoesNotStageOrTrustMalformedLegacy(t *testing.T) {
	d := t.TempDir()
	dir := filepath.Join(d, "native-premiere")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	src, binding := filepath.Join(d, "source.prproj"), filepath.Join(dir, "saved.snapshot")
	makeSnapshotProject(t, src, "<PremiereData><A/></PremiereData>")
	ctx := context.Background()
	expected, err := capturePremiereProject(ctx, src, binding, snapshotTestRev)
	if err != nil {
		t.Fatal(err)
	}
	staged := false
	probe := snapshotCheckpoint{ctx, func() {
		paths, e := filepath.Glob(filepath.Join(dir, ".capture-*"))
		if e != nil {
			t.Fatal(e)
		}
		if len(paths) != 0 {
			staged = true
		}
	}}
	got, e := capturePremiereProject(probe, src, binding, snapshotTestRev)
	if e != nil || got != expected || staged {
		t.Fatalf("idempotent retry: staged=%v, got=%v, err=%v", staged, got, e)
	}
	// Legacy binding with a self-consistent digest but truncated project XML.
	invalid := makeSnapshotProject(t, src, "<PremiereData><Clip>")
	hash := sha256.Sum256(invalid)
	header := fmt.Appendf(nil, "%s%s%x", snapshotMagic, snapshotTestRev, hash)
	header = binary.BigEndian.AppendUint64(header, uint64(len(invalid)))
	if e := os.WriteFile(binding, append(header, invalid...), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := capturePremiereProject(probe, src, binding, snapshotTestRev); e == nil || !strings.Contains(e.Error(), "invalid Premiere project XML") {
		t.Fatalf("malformed legacy retry: %v", e)
	}
	if staged {
		t.Fatal("tried to rewrite or replace existing binding")
	}
}
