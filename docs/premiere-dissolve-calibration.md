# Centered Cross Dissolve: one reproducible calibration case

**Bounded XML interchange support, not native Premiere certification.** The [public Premiere-authored fixture](../xmeml/testdata/otio-fcp-adapter/README.md) contains a 25-frame centered Cross Dissolve at [1152,1177), with the cut 12 frames after the start. That XML does not include paired source files or a clean Premiere export. The generated fixture reuses the transition element and moves its interval to [24,49). Its footage and sequence are synthetic, not a native reference.

Generate it on the machine that will open the media:

    python3 scripts/premiere-dissolve-fixture.py create /tmp/center-calibration
    vgit premiere inspect /tmp/center-calibration/center.xml -json

The directory must not already exist. Each PNG-codec RGB source has 90 unique frames. Relink A.mov and B.mov if moving the fixture to another machine. The default sequence has 72 frames at 30 fps. Apple documents [transition sentinels and handles](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/FinalCutPro_XML/Basics/Basics.html): A is [0,-1), source [4,53); B is [-1,72), source [6,54). During the dissolve A supplies frame t+4 and B supplies t-18. Two anchor strips show blend weight and seven strips per source encode the frame number. Inspect reports this calibrated dissolve as a timeline transition. Unsupported layouts remain blocked; the importer must never silently turn them into hard cuts.

**Adobe calibration:** In Premiere confirm linked movie names, centered transition and 25-frame span. Record the build, sequence color/compositing settings, exact lossless neutral RGB export preset and original/reopened output provenance. Export 320×180, 30 fps without resizing, audio, overlays or color transforms, then run:

    python3 scripts/premiere-dissolve-fixture.py check reopened.mov --reference original.mov

The checker requires exactly 72 presentation timestamps and compares all decoded RGB pixels with the reference. Marker checks can catch missing transitions and incorrect source handles even if both outputs have the same problem. The markers presume ordinary code-value mixing; a linear-light or color-managed render may correctly fail that assumption. Investigate before changing the tolerance. Neither an identical file nor a successful offline run establishes Adobe provenance. This does not validate layered end-black fades, other transition effects, audio, all projects, or native save/reopen.

**Independent offline FFmpeg controls:**

    python3 -B scripts/test-premiere-dissolve-fixture.py -v

Encoded source movies are composited by FFmpeg framesync rather than by the candidate. The positive pair must match; hard cut, one-frame wrong handle, early ramp and reversed ramp must fail marker checks. An altered monotone curve should pass marker checks and fail the complete RGB picture comparison.

**Actual VGit review render, equivalent OTIO cut:**

    python3 -B scripts/test-vgit-dissolve-preview.py /path/to/vgit

The second test independently authors two clips and the 12/13-frame transition handles in OTIO, then runs VGit init, save and render. It checks 72 timestamps, the existing linear 25-frame review fade and all 1,152 grayscale strip probes, allowing for lossy preview levels/scaling. This exercises the VGit renderer, not the XML importer or Premiere.


**XML-to-XML edit and review:** VGit recognizes one ordered, centered Cross Dissolve on a single silent video track with two linked-on-disk opaque clips. Both clips must point to distinct, fully defined progressive, square-pixel sources, all at exactly 24, 24000/1001 or 30 fps; source and sequence sizes must match (320×180, 1280×720 or 1920×1080). The supported producer shape has no extra effects or source interpretations. The source handle, reference, tick and sentinel checks are mandatory. Only the 25-frame duration and 12/13 cut alignment are supported. Frame-accurate source trims/slips can be versioned, merged and written back; competing edits to the same trim are conflicts. Native editing after opening the result in Adobe is unverified.

    python3 -B scripts/test-premiere-xml-dissolve-render.py /path/to/vgit

For each source geometry, this runs three independent project imports: the original XML, the checked-out XML in a fresh repository, and an independently authored OTIO cut. It compares every decoded VGit **preview** frame and presentation timestamp among those outputs, plus their 16 source/blend barcode strips per frame against a separately composited lossless FFmpeg reference. Preview resolution is not the equivalent of a native full-resolution Adobe export.


**Rate calibration.** To test 24 fps or 24000/1001, add the same `--fps 24` or `--fps 24000/1001` to the fixture create/check and XML render test commands. In FCP7 XML the latter is `timebase=24, ntsc=TRUE`, **not** a decimal timebase. The 12-frame cut offset is 127008000000 Adobe ticks at 24 fps or 127135008000 ticks at 24000/1001 fps, from [254016000000 ticks per second](https://community.adobe.com/questions-729/parsing-pproticksin-pproticksout-1368616). Sequence, transition, both clips, file definitions and sample characteristics must agree. Missing, mixed, or otherwise unsupported clocks are not normalized into a supported case. The two new-rate tests are constructed from the 30 fps public transition's shape; they are not Adobe-produced golden exports.

## Fade to black with a genuine black gap

A second independently tested shape uses the same Apache-2.0 Premiere export: the video Cross Dissolve with `alignment=end-black`, original interval [538,557), and 160876800000 cut-point ticks (19 frames at 30 fps). Here the outgoing clip ends at the **end** of the transition; its source out is not extended as if another clip were overlapping. The following video clip starts after a nonempty gap. VGit preserves the transition and the gap as separate timeline items. Trimming/slipping either source can be merged without shifting the transition into the gap.

This release recognizes this shape only for two opaque clips on one silent progressive 30 fps video track, with the same tested dimensions as above. It does not claim support for an end-black event over another video layer (which may reveal that layer), a dip-to-black two-source transition, empty/missing gaps, fades at other rates, or arbitrary native transitions. The full producer project remains blocked if other parts exceed supported scope.

    python3 -B scripts/test-premiere-end-black.py /path/to/vgit

The fixture copies the real transition element, relocates it onto a single track, and uses generated frame-ID sources. It checks all 90 frames, with a fade crossing the two-second piece boundary, a six-frame black hold, and a subsequent hard cut. FFmpeg independently computes the decaying source brightness; source identity and fade shape are measured on 16 strips per frame, including all black-hold frames. A zero difference across decoded VGit outputs proves XML/OTIO interchange here; it cannot certify Premiere's render.
