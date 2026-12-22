# Render a bounded Premiere XML sequence into one review file

    vgit premiere preview-sequence cut.xml -media-dir /path/to/source-clips -o new-review.mp4

This read-only command renders **one** same-size 720p or 1080p H.264 MP4 at 24 fps with a silent 48 kHz
stereo AAC track. No checkout, repo, Adobe app, intermediate timeline export
or changes to the supplied XML. It refuses an existing destination. This is
offline **review**, not native Premiere export or an editable import.

The planner reads clip placement, source trims, Overlay interval/translation
and tail duration from the document. It does not consult a saved example,
hard-code its cut times or substitute an export for the input footage.
It accepts only this combination:

* Contiguous, unmodified, enabled bottom-track media with exact 24 fps source
  trims, followed by a single static zero-RGBA Color generator over **nothing
  beneath it**. In this reviewed shape both opacity interpretations yield a
  black background. A matte over picture content or a nonblack color is refused.
* One enabled upper Overlay (`texturize`) using the existing bounded Basic
  Motion window. Supported unmodified disabled upper clips render nothing.
  No other picture layers may contribute.
* No timeline audio edit. The command generates silence and does not mix source
  audio. Missing music, sound effects or other authored audio are not simulated.
* 1–12 ordinary source clips, a sequence of at most 60 s, an Overlay of at
  most 10 s, ≤4 lower source segments under it, progressive untagged square-pixel
  720p/24 or 1080p/24 SDR media. All sources and the sequence must agree; no resizing or frame-rate conversion. Other effect/track/source blockers are refused, **including
  those outside the Overlay interval**.

Supply the correct local media directory. The XML names do not contain content
digests. The decoded length of every used file must match the XML file duration,
not just cover the trim. A wrong same-name source with the same length and
supported format can still render a wrong picture. The command rejects ambiguous filenames, snapshots used inputs into
private staging, checks source timing, verifies all result frame timestamps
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
