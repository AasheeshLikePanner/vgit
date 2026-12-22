# Experimental Premiere Overlay picture preview

This is a narrow local preview, separate from editable XML import and Adobe
export. It does not write a Premiere project, a VGit commit, or an audio mix.

Use a Premiere FCP7 XML export containing one enabled static Overlay clip
over a fully covered lower picture track. The selected half-open frame range
must lie entirely inside one upper clip. It may be one frame, a trim spanning multiple covered lower clips, or the full upper clip. For example, frames 70 through 74:

```sh
vgit premiere preview-overlay cut.xml -media-dir ./media \
  -start-frame 70 -end-frame 75 -o overlay-picture.mp4
```

The file must not already exist. Provide every used source by its exported
MP4 basename inside the specified directory. Original XML paths are not
opened. Sources are copied to bounded private staging. This preview requires
matching full XML source frame counts and one common raster (1280×720 or 1920×1080), matched progressive clocks (24/25/30/50/60 or 24000/1001, 30000/1001, 60000/1001 fps), untagged, progressive, square-pixel,
SDR video inputs. Every decoded source picture must keep that profile; a clip that switches to a different color matrix or transfer curve partway through is refused before output. Embedded source audio is ignored; a timeline with an
authored audio edit is still unsupported and the output never contains audio. Only a static even-pixel vertical translation with
unit scale, no crop or rotation, and 100% opacity is accepted. A grade,
animation, additional active layer, transition, unsupported stream, missing
media, or unexpected field stops the preview rather than approximating it.

Premiere's full XML remains subject to the normal import checks. For exact
native rendering, editable effects, or the original audio mix, use the
licensed Adobe host. A local MP4 preview is not a native render receipt.

The [1080p synthetic control](premiere-sequence-review.md#1080p-offline-control-not-an-adobe-export) and [fractional-rate controls](premiere-sequence-review.md#240001001-offline-control-not-an-adobe-export) are not additional Adobe references.

## Published Adobe reference

The pinned [workflow-showcase reference notes](https://github.com/ch5p/workflow-showcase/blob/b273c0df763c91b02d4b53d20601ae4504af0fed/fixtures/premiere-export-kit/public-fixture/SOURCE_NOTES.md) identify the XML and the same-sequence final as an Adobe Premiere Pro 26.2.2 Build 3 export. It has a 1280×720 24fps upper Overlay clip using Basic Motion center (0, −0.105556), or 76 pixels up, with scale 100%, rotation 0, and static 100% opacity. The test renders from the three original source clips, not from the reference final.

    python3 scripts/test-premiere-basic-motion-reference.py /path/to/vgit --fetch

Alternatively pass `--fixture-dir /path/to/premiere-export-kit` for an offline run. The script verifies pinned hashes, media dimensions, all frame timestamps and per-frame SSIM against the published reference. It covers the entire 72-frame effect, first and last frames, an interior range and the lower-track cut. Negative controls remove the motion, perturb it by two pixels, and shift the reference timeline by one frame across the cut. The SSIM check measures similarity of lossy picture exports, not exact pixels or audio. It verifies this producer's effect instance, not every Basic Motion parameter or a fresh run of Premiere.

### Reading the Color Matte without guessing its compositing behavior

`vgit premiere inspect cut.xml -json` reports `effect.matte_controls` for the
observed static Premiere Color generator shape: timeline start/end and literal
red, green, blue and alpha integers. It does not render or edit the generator.
Ambiguous controls do not produce these fields; the generator remains blocked.

The published [Adobe source/export notes](https://github.com/ch5p/workflow-showcase/blob/b273c0df763c91b02d4b53d20601ae4504af0fed/fixtures/premiere-export-kit/public-fixture/SOURCE_NOTES.md)
identify a 24-frame black matte at the end of the timeline. Check the exported
pixels, not just metadata, using the pinned movie from that fixture:

    python3 scripts/check-premiere-color-matte.py /path/to/premiere-synthetic-final.mp4

At 1280×720, all 24 decoded YUV420 frames at [288,312) are exactly Y=16 and
U=V=128, and frame 287 differs. The raw XML fill is RGBA (0,0,0,0). Black on
the lowest track cannot distinguish transparency over a black background from
opaque black. A second Premiere XML fixture contains (0,0,255,0), but has no
matching export. Neither fixture establishes general alpha or color rendering.

### What the entire 312-frame reference does and doesn't prove

Run from the repository with a built VGit executable and FFmpeg:

    python3 scripts/check-premiere-sequence-coverage.py ./vgit --fetch

Or use `--fixture-dir /path/to/premiere-export-kit` for offline checks. This
checks the picture across three different paths; it does **not** produce a
full editable import or a single supported full render. The original ordinary
import is explicitly tested to refuse Color generator, Overlay compositing
mode, Basic Motion and Opacity in this combination.

| Sequence frames (end exclusive) | Verified evidence |
| --- | --- |
| [0,48), [120,288) | 216 ordinary VGit lower-track review frames match Adobe (minimum per-frame SSIM 0.9970 after rescaling Adobe to the CLI's 960×540 proxy). Includes disabled yellow clip at [168,192). |
| [48,120) | 72 specialized 1280×720 Overlay/Basic Motion preview frames match (minimum 0.9969). Dropping the upper track fails every one (maximum 0.9256). |
| [288,312) | Original Adobe matte is exactly black. An ordinary trailing gap also renders black (SSIM 1.0), but the returned XML has **no generator item**. |

The normal-track control is a temporary, explicit projection of the source
XML; the original file is not changed. Gap spacing has no editable producer
object in exported XML. Attaching generator parameters to a surviving OTIO
gap and saving it is not a solution: XML checkout now refuses that lossy
conversion rather than dropping the annotations. Bare spacing still exports.
There is no evidence for alpha over visible content or general generator
support here; the source fixture also does not establish audio fidelity.

For a single read-only render of the bounded source/Overlay/black-tail sequence, see [whole-sequence review](premiere-sequence-review.md).
