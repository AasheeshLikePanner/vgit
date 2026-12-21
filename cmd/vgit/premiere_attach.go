package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/AasheeshLikePanner/vgit/repo"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func cmdAttachVerifiedRender(args []string) error {
	const usage = "usage: vgit premiere attach-verified pin.json -audit verified.json -project copy.prproj -preset review.epr -interchange cut.xml -output review.mp4"
	fs := flag.NewFlagSet("premiere attach-verified", flag.ContinueOnError)
	in := renderInputFlags(fs)
	audit := fs.String("audit", "", "successful verify-render JSON receipt")
	output := fs.String("output", "", "the same local MP4 or MOV as in the receipt")
	timeout := fs.Duration("timeout", 2*time.Hour, "verification timeout before publishing the attachment")
	pos, err := parseRenderFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *audit == "" || *output == "" || *timeout <= 0 {
		return errors.New(usage)
	}
	switch strings.ToLower(filepath.Ext(*output)) {
	case ".mov", ".mp4", ".m4v":
	default:
		return errors.New("verified attachment needs a local MP4 or MOV")
	}
	sig, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(sig, *timeout)
	defer cancel()
	var verified verifiedRender
	auditDigest, err := readRenderJSON(ctx, *audit, "render audit", &verified)
	if err != nil {
		return err
	}
	if verified.Schema != verifiedRenderSchema || verified.Attached || verified.Probed == nil ||
		!validRenderHash(verified.Render.SHA256) || verified.Render.Bytes <= 0 ||
		verified.EncoderProvenance != declaredEncoder || verified.VisualAudioFidelity != uncheckedNativeFidelity {
		return errors.New("supply the successful read-only verify-render receipt, without changes")
	}
	if verified.InterchangeStatus != matchedInterchange || verified.Pin.Interchange == nil {
		return errors.New("render-only receipts cannot be attached here; verified attachment needs a matching interchange")
	}
	pin, pinDigest, status, err := validateRenderPin(ctx, pos[0], in)
	if err != nil {
		return err
	}
	if pinDigest != verified.PinFile || !bytes.Equal(tl.Canon(pin), tl.Canon(verified.Pin)) ||
		status != matchedInterchange || verified.Probed.ReviewProfile != pin.Profile {
		return errors.New("render audit does not match the exact input pin or profile")
	}
	if pin.Profile.AudioCh <= 0 {
		return errors.New("verified attachment needs a decoded audio mix; a silent file would fall back to timeline audio")
	}
	r, err := repo.Open(".")
	if err != nil {
		return err
	}
	count, err := r.AttachVerifiedReview(ctx, pin.Commit, *output, verified.Render.SHA256, verified.Render.Bytes, *verified.Probed)
	if err != nil {
		return err
	}
	return printRenderJSON(struct {
		Schema        string       `json:"schema"`
		Commit        string       `json:"commit"`
		Audit         renderDigest `json:"render_audit"`
		Render        renderDigest `json:"render"`
		Pieces        int          `json:"attached_pieces"`
		Scope         string       `json:"attachment_scope"`
		Encoder       string       `json:"encoder_provenance"`
		NativeQuality string       `json:"visual_audio_fidelity"`
	}{
		Schema: "vgit-premiere-attached-render-1", Commit: pin.Commit, Audit: auditDigest,
		Render: verified.Render, Pieces: count, Scope: "pinned_commit_only",
		Encoder: declaredEncoder, NativeQuality: uncheckedNativeFidelity,
	})
}
