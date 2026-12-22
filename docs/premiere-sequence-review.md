# Render a bounded Premiere XML sequence into one review file

    vgit premiere preview-sequence cut.xml -media-dir /path/to/source-clips -o new-review.mp4

This read-only command renders **one** same-size 720p or 1080p H.264 MP4 at exact 24, 25, 30, 50, 60, 24000/1001, 30000/1001, or 60000/1001 fps with a silent 48 kHz
stereo AAC track. No checkout, repo, Adobe app, intermediate timeline export
or changes to the supplied XML. It refuses an existing destination. This is
offline **review**, not native Premiere export or an editable import.

The planner reads clip placement, source trims, Overlay interval/translation
and tail duration from the document. It does not consult a saved example,
hard-code its cut times or substitute an export for the input footage.
It accepts only this combination:

* Contiguous, unmodified, enabled bottom-track media with exact same-clock source
  trims, followed by a single static zero-RGBA Color generator over **nothing
  beneath it**. In this reviewed shape both opacity interpretations yield a
  black background. A matte over picture content or a nonblack color is refused.
* One enabled upper Overlay (`texturize`) using the existing bounded Basic
  Motion window. Supported unmodified disabled upper clips render nothing.
  No other picture layers may contribute.
* No timeline audio edit. The command generates silence and does not mix source
  audio. Missing music, sound effects or other authored audio are not simulated.
* 1–12 ordinary source clips, a sequence of at most 60 s and 1,800 frames, an Overlay of at
  most 10 s and 300 frames, ≤4 lower source segments under it, progressive untagged square-pixel
  720p or 1080p SDR media on any of the eight supported clocks. All sources and the sequence must agree; no resizing or frame-rate conversion. Other effect/track/source blockers are refused, **including
  those outside the Overlay interval**.

Supply the correct local media directory. The XML names do not contain content
digests. Each used source is capped at two minutes and 3,600 frames, whichever is smaller. An XML declaration over that limit is refused before opening media; a declaration within the limit is still checked against the actual file. The decoded length of every used file must match the XML file duration,
not just cover the trim. A wrong same-name source with the same length and
supported format can still render a wrong picture. The command rejects ambiguous filenames, snapshots used inputs into
private staging, checks timing and the raster, pixel format, aspect ratio, interlace flag and color tags of every decoded source picture (a matching stream header alone is insufficient), verifies all result frame timestamps
and stereo audio coverage/silence, then publishes a new file without overwriting.
Cross Dissolves and other separately supported VGit shapes are not covered by
this particular whole-sequence command.

## Published Adobe comparison (720p/24 only)

    python3 scripts/test-premiere-sequence-review.py ./vgit --fetch

Offline alternative: replace `--fetch` with `--fixture-dir /path/to/premiere-export-kit`.
The [MIT-licensed fixture and Adobe export notes](https://github.com/ch5p/workflow-showcase/blob/b273c0df763c91b02d4b53d20601ae4504af0fed/fixtures/premiere-export-kit/public-fixture/SOURCE_NOTES.md)
come from ch5p/workflow-showcase. Its published source clips are the inputs;
its published Premiere Pro 26.2.2 movie is an **independent reference**, never
fed to VGit. Performance/quality results here concern this 13-second sequence:

* All 312 full-size decoded pictures and presentation times compared; worst
  per-frame SSIM 0.996840. The 72 Overlay/Motion frames are in that **same**
  file. The 24 bottom-matte frames score 1.0. This is high visual agreement,
  not bit-for-bit H.264 equivalence.
* Both tracks decode to effectively silent stereo at 48 kHz; AAC padding is
  included in decoder sample counts, not in the 13 seconds of picture.
* The regression must distinguish a 2-pixel Overlay error and a wrong source
  with the right technical format. Authored audio and destination replacement
  must fail without mutating the input or output.

Unlike the ordinary importer's edits, this command does not turn Motion or the
matte into editable native objects. Use the original project / verified snapshot
when native authoring is required.

## 1080p offline control (not an Adobe export)

    python3 scripts/test-premiere-sequence-1080.py ./vgit

This test uses a 15-frame synthetic timeline, four colored input charts and an
independent pixel calculation on the decoded source frames (Python/NumPy).
It checks the output's frame times, cut order, source offsets, exact black tail
and stereo silence. A normalized vertical displacement of −0.105556 is −114
pixels at 1080p; shifting it two pixels gives a substantially different result.
The first lower segment beneath the Overlay is just one frame. The check
catches a held upper picture at that cut, even if duration and PTS all pass.
No 1080p Adobe-produced reference or native save/reopen was used.

## 24000/1001 offline control (not an Adobe export)

    python3 scripts/test-premiere-sequence-1080.py ./vgit --ntsc
    python3 scripts/test-premiere-sequence-1080.py ./vgit --ntsc --720p

The fractional clock is not rounded to 24. Every frame is exactly 10,594,584,000
Premiere ticks and spans 2,002 samples at 48 kHz. Picture, sequence, source file,
timecode and declared clip rates must all agree. The fractional-rate path
requires zero-origin non-drop timecode when present, both source tick offsets,
and refuses a one-tick disagreement. The
MP4 movie timescale is chosen so neither picture nor audio presentation ends
need rounding: in the 15-frame control the last presented sample is #30,029
(zero-based); 30,720 samples decode because AAC pads its final coded block.
The test checks all 15 picture times, independently computes moving Overlay
pixels across a one-frame lower edit, and requires no audible signal.

Optional independent input set: the two MIT-licensed synthetic inputs in
[KyleTryon's fixture](https://github.com/KyleTryon/adobe-project-skills/tree/032f88de7fdf0372475e963fb9fd8cbd89b11587/fixtures/premiere-pro/media)
are 479-frame clip-a.mp4 and clip-b.mp4 files with burned-in frame counters and
audible stereo beeps. Use the unmodified files:

    python3 scripts/test-premiere-sequence-1080.py ./vgit --ntsc --public-ntsc-media /your/local/media

This control builds its **own** NTSC XML test edit using those inputs, validates
the source file digests, and compares against independently decoded source
pixels. It does not render that author's native Premiere project, validate
authored audio, or introduce a second Adobe reference.

## Exact 30 and 30000/1001 offline review

    python3 scripts/test-premiere-sequence-1080.py ./vgit --base 30
    python3 scripts/test-premiere-sequence-1080.py ./vgit --base 30 --ntsc

Add --720p for the 1280×720 controls. Integer 30 uses 8,467,200,000 Adobe ticks
and 1,600 stereo samples per picture. At 30000/1001 each picture lasts exactly
8,475,667,200 ticks. Five pictures span exactly 8,008 stereo samples at 48 kHz.
A cut may change source on **any frame**; the full silent review must finish on
a multiple of five frames. A 14-frame cut needs 22,422.4 samples: the command
refuses it rather than silently rounding. A 15-frame cut has exactly 24,024
presented samples. Standalone picture-only previews do not require an audio boundary.

Both clocks require exact source-clock agreement, zero-origin non-drop timecode
when present, both declared source tick offsets, and the same restricted layer,
effect and media profile as the earlier controls. Drop-frame metadata, audio
edits and mixed media rates remain unsupported. These tests check the decoded
moving frame and exact timestamps, not just the nominal stream rate.

An optional test uses the SHA-256-pinned clip-c-720p2997.mp4 from the
[KyleTryon test media](https://github.com/KyleTryon/adobe-project-skills/tree/032f88de7fdf0372475e963fb9fd8cbd89b11587/fixtures/premiere-pro/media).
Its original picture has a burned-in counter and 300 frames. The test generates
a new XML control with several different source trims and a moving Overlay:

    python3 scripts/test-premiere-sequence-1080.py ./vgit --720p --base 30 --ntsc --public-2997-file /path/to/clip-c-720p2997.mp4

The generator starts on an independent H.264 picture. With a high-detail
published input, predicting from the preceding image left tiny colored residuals
in the black tail; the independent picture boundary eliminated them without
loosening the pixel test.

Neither test uses an Adobe-exported 30/29.97 result. The single 720p/24
published Adobe comparison remains a separate test.

## 25, 50, 60 and 60000/1001 offline controls

The same no-authored-audio review can use all four additional clocks, at
either 720p or 1080p. All existing source, layer, clock and size restrictions
still apply. There is no interlaced, drop-frame timecode or rate-conversion path.
The 1,800-frame sequence and 300-frame Overlay ceilings remain fixed:
at 60 fps, those limits are 30 seconds and 5 seconds respectively.

| Clock | Adobe ticks per frame | 48 kHz sample frames in 15 video frames |
|---|---:|---:|
| 25 | 10,160,640,000 | 28,800 |
| 50 | 5,080,320,000 | 14,400 |
| 60 | 4,233,600,000 | 12,000 |
| 60000/1001 | 4,237,833,600 | 12,012 |

At 60000/1001 fps, five pictures span exactly 4,004 stereo sample frames.
Intervening cuts may still occur on any picture, but a full review with a
nonintegral sample endpoint is refused rather than rounded.

    python3 scripts/test-premiere-sequence-1080.py ./vgit --base 25
    python3 scripts/test-premiere-sequence-1080.py ./vgit --base 50
    python3 scripts/test-premiere-sequence-1080.py ./vgit --base 60
    python3 scripts/test-premiere-sequence-1080.py ./vgit --base 60 --ntsc

Add --720p for the other raster. All new rows are independent source-pixel and
sample-clock controls, not published Adobe-reference comparisons.
