package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/media"
	"github.com/AasheeshLikePanner/vgit/otio"
	"github.com/AasheeshLikePanner/vgit/repo"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
	"github.com/AasheeshLikePanner/vgit/xmeml"
)

const receiptSchema = "vgit-premiere-render-pin-1"
const verifiedRenderSchema = "vgit-premiere-verified-render-1"
const matchedInterchange = "bytes_and_export_match_saved_timeline"
const declaredEncoder = "operator_declared_not_verified"
const uncheckedNativeFidelity = "not_checked_against_native_sequence"
const receiptLimit = 64 << 10
const interchangeLimit = 64 << 20

type renderDigest struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type renderPin struct {
	Schema        string              `json:"schema"`
	Commit        string              `json:"commit"`
	DeclaredGUID  string              `json:"declared_sequence_guid"`
	EditorVersion string              `json:"declared_premiere_version"`
	Project       renderDigest        `json:"native_project"`
	Preset        renderDigest        `json:"encoder_preset"`
	Interchange   *renderDigest       `json:"interchange,omitempty"`
	Profile       media.ReviewProfile `json:"expected_output"`
}

type verifiedRender struct {
	Schema              string             `json:"schema"`
	Pin                 renderPin          `json:"pin"`
	PinFile             renderDigest       `json:"pin_file"`
	Render              renderDigest       `json:"render"`
	Probed              *media.ReviewProbe `json:"measured_output"`
	InterchangeStatus   string             `json:"interchange_status"`
	EncoderProvenance   string             `json:"encoder_provenance"`
	VisualAudioFidelity string             `json:"visual_audio_fidelity"`
	Attached            bool               `json:"attached"`
}

type renderInputs struct{ project, preset, interchange string }

func renderInputFlags(fs *flag.FlagSet) *renderInputs {
	res := &renderInputs{}
	fs.StringVar(&res.project, "project", "", "separately saved native .prproj copy")
	fs.StringVar(&res.preset, "preset", "", "the .epr selected in Premiere/Media Encoder")
	fs.StringVar(&res.interchange, "interchange", "", "optional .xml/.otio export of the pinned timeline")
	return res
}

func cmdPinRender(args []string) error {
	fs := flag.NewFlagSet("premiere pin-render", flag.ContinueOnError)
	in := renderInputFlags(fs)
	this := renderPin{Schema: receiptSchema}
	fs.StringVar(&this.DeclaredGUID, "sequence-guid", "", "Premiere sequence GUID reported by the operator")
	fs.StringVar(&this.EditorVersion, "premiere-version", "", "Premiere version reported by the operator")
	fs.IntVar(&this.Profile.Width, "width", 0, "preset output width in pixels")
	fs.IntVar(&this.Profile.Height, "height", 0, "preset output height in pixels")
	fs.IntVar(&this.Profile.AudioCh, "audio-channels", -1, "expected 0 (silent), 1 (mono), or 2 (stereo) channels")
	fs.IntVar(&this.Profile.AudioHz, "audio-rate", 0, "expected audio sample rate in Hz; omit for silent video")
	pos, err := parseRenderFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: vgit premiere pin-render <full-commit> -project copy.prproj -preset review.epr -sequence-guid ID -premiere-version VERSION -width W -height H -audio-channels 0|1|2 [-audio-rate HZ] [-interchange cut.xml]")
	}
	this.Commit = pos[0]
	if err := this.checkDeclarations(); err != nil {
		return err
	}
	ctx := context.Background()
	t, err := loadRenderPinTimeline(this.Commit)
	if err != nil {
		return err
	}
	this.Profile.Frames, err = renderPinFrames(t)
	if err != nil {
		return err
	}
	this.Profile.Rate = t.Rate
	this.Project, this.Preset, this.Interchange, err = in.fingerprints(ctx, t)
	if err != nil {
		return err
	}
	return printRenderJSON(this)
}

func cmdVerifyRender(args []string) error {
	fs := flag.NewFlagSet("premiere verify-render", flag.ContinueOnError)
	in := renderInputFlags(fs)
	output := fs.String("output", "", "completed local MP4 or MOV review render")
	timeout := fs.Duration("timeout", 2*time.Hour, "validation timeout, including copying and full decoding")
	pos, err := parseRenderFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *output == "" || *timeout <= 0 {
		return errors.New("usage: vgit premiere verify-render pin.json -project copy.prproj -preset review.epr -output review.mp4 [-interchange cut.xml] [-timeout 2h]")
	}
	ext := strings.ToLower(filepath.Ext(*output))
	if ext != ".mov" && ext != ".mp4" && ext != ".m4v" {
		return errors.New("review render must be a local MP4 or MOV file for this prototype")
	}
	sig, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(sig, *timeout)
	defer cancel()
	pin, pinDigest, status, err := validateRenderPin(ctx, pos[0], in)
	if err != nil {
		return err
	}
	// FFprobe reads the exact private file that was hashed. It never reopens
	// the application's possibly changing output path.
	temp, err := os.MkdirTemp("", "vgit-review-receipt-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	snapshotPath := filepath.Join(temp, "review"+ext)
	f, err := os.OpenFile(snapshotPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	rendered, err := copyRenderInput(ctx, *output, f, 0)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	probe, err := media.ProbeReviewRender(ctx, snapshotPath, pin.Profile)
	if err != nil {
		return err
	}
	// A long decode can outlive the pinned edit, preset, or receipt. Recheck
	// them before publishing a successful audit; this is not host attestation.
	if _, afterDigest, _, err := validateRenderPin(ctx, pos[0], in); err != nil {
		return fmt.Errorf("render inputs changed or became unavailable during verification: %w", err)
	} else if afterDigest != pinDigest {
		return errors.New("render pin changed during verification")
	}
	return printRenderJSON(verifiedRender{
		Schema: verifiedRenderSchema, Pin: pin, PinFile: pinDigest, Render: rendered, Probed: probe,
		InterchangeStatus: status, EncoderProvenance: declaredEncoder,
		VisualAudioFidelity: uncheckedNativeFidelity, Attached: false,
	})
}

// validateRenderPin checks the same contract for the dry run and the attach.
// Neither path can skip source fingerprints or the optional cut comparison.
func validateRenderPin(ctx context.Context, path string, in *renderInputs) (pin renderPin, digest renderDigest, status string, err error) {
	digest, err = readRenderJSON(ctx, path, "render pin", &pin)
	if err != nil {
		return
	}
	if pin.Schema != receiptSchema {
		err = fmt.Errorf("unsupported render pin schema %q", pin.Schema)
		return
	}
	if err = pin.checkDeclarations(); err != nil {
		return
	}
	t, err := loadRenderPinTimeline(pin.Commit)
	if err != nil {
		return
	}
	frames, err := renderPinFrames(t)
	if err != nil {
		return
	}
	switch {
	case frames != pin.Profile.Frames || !t.Rate.Eq(pin.Profile.Rate):
		err = errors.New("pinned frame rate/count disagree with the saved commit")
	case (pin.Interchange != nil) != (in.interchange != ""):
		err = errors.New("supply the same optional interchange used to create the render pin")
	}
	if err != nil {
		return
	}
	project, preset, cut, err := in.fingerprints(ctx, t)
	if err != nil {
		return
	}
	status = "not_provided"
	switch {
	case project != pin.Project:
		err = errors.New("native project copy differs from the pinned bytes")
	case preset != pin.Preset:
		err = errors.New("encoder preset differs from the pinned bytes")
	case cut != nil && *cut != *pin.Interchange:
		err = errors.New("interchange differs from the pinned bytes")
	case cut != nil:
		status = matchedInterchange
	}
	return
}

func readRenderJSON(ctx context.Context, path, label string, dst any) (renderDigest, error) {
	raw, digest, err := readRenderInput(ctx, path, receiptLimit)
	if err != nil {
		return renderDigest{}, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := checkReceiptKeys(d, 0); err != nil {
		return renderDigest{}, fmt.Errorf("invalid %s: %w", label, err)
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return renderDigest{}, fmt.Errorf("invalid %s: %w", label, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return renderDigest{}, fmt.Errorf("invalid %s: unexpected trailing content", label)
	}
	return digest, nil
}

// Reject ambiguous receipts instead of letting the default decoder silently
// replace earlier values or resolve case-insensitive aliases of schema keys.
func checkReceiptKeys(d *json.Decoder, depth int) error {
	if depth > 32 {
		return errors.New("receipt JSON nesting exceeds 32")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]struct{}{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := k.(string)
			if !ok || key == "" || strings.ContainsFunc(key, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_')
			}) {
				return fmt.Errorf("noncanonical field %q", k)
			}
			if _, found := seen[key]; found {
				return fmt.Errorf("duplicate field %q", key)
			}
			seen[key] = struct{}{}
			if err := checkReceiptKeys(d, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
	case json.Delim('['):
		for d.More() {
			if err := checkReceiptKeys(d, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
	}
	return err
}

func (p renderPin) checkDeclarations() error {
	if !validRenderHash(p.Commit) {
		return errors.New("use the complete 64-character lowercase commit hash, not a branch, label, or abbreviated hash")
	}
	for _, v := range []struct{ label, input string }{
		{"sequence-guid", p.DeclaredGUID}, {"premiere-version", p.EditorVersion},
	} {
		if strings.TrimSpace(v.input) == "" || len(v.input) > 200 || strings.ContainsAny(v.input, "\r\n\t") {
			return fmt.Errorf("supply a valid operator-declared -%s", v.label)
		}
	}
	if p.Profile.Width < 1 || p.Profile.Height < 1 || p.Profile.Width > 16384 || p.Profile.Height > 16384 {
		return errors.New("supply the positive pixel width and height of the expected render (maximum 16384)")
	}
	if p.Profile.AudioCh < 0 || p.Profile.AudioCh > 2 || p.Profile.AudioCh == 0 && p.Profile.AudioHz != 0 ||
		p.Profile.AudioCh > 0 && (p.Profile.AudioHz < 8000 || p.Profile.AudioHz > 192000) {
		return errors.New("declare the expected mono/stereo audio channels and sample rate, or explicitly use -audio-channels 0")
	}
	return nil
}

func validRenderHash(s string) bool {
	if len(s) != sha256.Size*2 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func loadRenderPinTimeline(hash string) (*tl.Timeline, error) {
	r, err := repo.Open(".")
	if err != nil {
		return nil, err
	}
	t, c, err := r.Load(hash)
	if err != nil {
		return nil, err
	}
	if string(c.Hash) != hash {
		return nil, errors.New("the exact pinned commit is not available")
	}
	if len(c.Conflicts) != 0 {
		return nil, errors.New("resolve the pinned commit's open merge decisions before reviewing a render")
	}
	return t, t.Err()
}

func renderPinFrames(t *tl.Timeline) (int64, error) {
	end := t.Duration()
	for _, s := range t.Derive() {
		if end.Less(s.End) {
			end = s.End
		}
	}
	d := end.Mul(t.Rate)
	if d.N < 1 || d.D != 1 || t.Rate.N <= 0 {
		return 0, errors.New("this prototype needs a nonempty saved timeline ending on its frame grid")
	}
	return d.N, nil
}

func (in renderInputs) fingerprints(ctx context.Context, t *tl.Timeline) (project, preset renderDigest, cut *renderDigest, err error) {
	if !strings.EqualFold(filepath.Ext(in.project), ".prproj") || !strings.EqualFold(filepath.Ext(in.preset), ".epr") {
		return project, preset, nil, errors.New("supply the separately saved .prproj copy and the .epr preset")
	}
	project, err = copyRenderInput(ctx, in.project, io.Discard, 0)
	if err != nil {
		return project, preset, nil, err
	}
	preset, err = copyRenderInput(ctx, in.preset, io.Discard, 0)
	if err != nil || in.interchange == "" {
		return project, preset, nil, err
	}
	data, digest, err := readRenderInput(ctx, in.interchange, interchangeLimit)
	if err != nil {
		return project, preset, nil, err
	}
	if err := checkRenderCut(in.interchange, data, t); err != nil {
		return project, preset, nil, err
	}
	return project, preset, &digest, nil
}

// Check the cut against the pinned tree, not HEAD. Resolve only saved media
// URLs. Do not register, probe, download, or otherwise open referenced media.
func checkRenderCut(path string, b []byte, saved *tl.Timeline) error {
	normalize := func(u string) string {
		if media.IsURL(u) {
			return u
		}
		p := media.PathOf(u)
		if !filepath.IsAbs(p) && !strings.Contains(u, "://") {
			if abs, err := filepath.Abs(filepath.Join(filepath.Dir(path), p)); err == nil {
				p = abs
			}
		}
		return p
	}
	ids := map[string]tl.MediaID{}
	var ambiguous bool
	for k, m := range saved.Media {
		u := normalize(m.URL)
		if other := ids[u]; other != "" && other != k {
			ambiguous = true
		}
		ids[u] = k
	}
	if ambiguous {
		return errors.New("pinned timeline has ambiguous media paths; cannot match interchange conservatively")
	}
	identify := func(u string) tl.MediaID {
		if id := ids[normalize(u)]; id != "" {
			return id
		}
		return tl.MediaID("receipt:unknown:" + u)
	}
	var current *tl.Timeline
	var err error
	switch strings.ToLower(filepath.Ext(path)) {
	case ".xml":
		current, err = xmeml.Import(b, saved, identify)
	case ".otio":
		current, err = otio.Import(b, saved, identify)
	default:
		err = errors.New("interchange must be a supported .xml or .otio cut")
	}
	if err != nil {
		return err
	}
	if !tl.Equal(saved, current) {
		return errors.New("supplied interchange does not match the pinned commit's editorial timeline")
	}
	return nil
}

func readRenderInput(ctx context.Context, path string, limit int64) ([]byte, renderDigest, error) {
	var b bytes.Buffer
	d, err := copyRenderInput(ctx, path, &b, limit)
	return b.Bytes(), d, err
}

// Digest exactly what was read into the output, and reject files changed while
// reading. The result is a local byte pin; it is not an attested signature.
func copyRenderInput(ctx context.Context, path string, out io.Writer, limit int64) (renderDigest, error) {
	var result renderDigest
	checked, err := os.Stat(path)
	if err != nil {
		return result, err
	}
	if !checked.Mode().IsRegular() || checked.Size() <= 0 || limit > 0 && checked.Size() > limit {
		return result, fmt.Errorf("%s is not a nonempty regular file of the allowed size", filepath.Base(path))
	}
	f, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return result, err
	}
	if !sameRenderFile(checked, before) {
		return result, fmt.Errorf("%s changed before reading", filepath.Base(path))
	}
	h := sha256.New()
	src := renderReader{ctx: ctx, r: io.LimitReader(f, before.Size()+1)}
	n, err := io.CopyBuffer(io.MultiWriter(h, out), src, make([]byte, 1<<20))
	if err != nil {
		return result, err
	}
	still, err := os.Stat(path)
	if err != nil {
		return result, err
	}
	after, err := f.Stat()
	if err != nil {
		return result, err
	}
	if n != before.Size() || !sameRenderFile(before, after) || !sameRenderFile(before, still) {
		return result, fmt.Errorf("%s changed while reading; wait until the editor finishes", filepath.Base(path))
	}
	return renderDigest{SHA256: hex.EncodeToString(h.Sum(nil)), Bytes: n}, nil
}

func sameRenderFile(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

type renderReader struct {
	ctx context.Context
	r   io.Reader
}

func (r renderReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func parseRenderFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) > 0 {
			pos, args = append(pos, args[0]), args[1:]
		}
	}
	return pos, nil
}

func printRenderJSON(data any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(data)
}
