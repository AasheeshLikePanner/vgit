# One real animated rectangle, two samples per video frame

The [creator’s slide-in title](https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092/%E9%96%8B%E5%A0%B4%E6%BB%91%E5%85%A5%E7%89%B9%E6%95%88) includes a self-contained 149-frame Premiere project and its published movie. VGit’s separate read-only experiment renders the **native white rectangle layer**, not the three text layers or full title. This does not enable general native project rendering, interlaced project import, text editing, or Adobe save/reopen.

The project is pinned to SHA-256 `948c4c874dba0ca4553f8d508a5fbf5b2c536ea061707c229b12aca9ffb29aa7`; the movie to `94b2da45d2df3d15686d9f239f34e5294c3d829e7abd6a040fe68c9cf19210e8`. No creator files are distributed. Premiere Pro 2020.0 (Windows) identifies itself in the movie XMP, with lower-field-first, 30000/1001 frame rate, and 10:11 pixel aspect. The container reports a slightly different pixel aspect and unknown field order; the program uses the native sequence and XMP, then verifies with actual picture content. The movie and published project basenames differ in XMP, so names alone do not establish correspondence.

The selected graphic owns a closed four-point path with straight sides, solid white fill, no stroke or shadow. Its two zero-slope cubic horizontal-scale keys are at approximately frames 28.872 and 39.699 (not integer cuts), from zero to 110%. The start/end values, anchor, fill, height, position and clock all come from the saved project. The ordinate split matters: at frame 34 an earlier field has 194 white pixels on line 207 and the later field has 222 on line 206. A single progressive rectangle cannot reproduce both.

Run with Python 3, NumPy, FFmpeg and ffprobe, and the two creator files at the pinned revision:

    python3 scripts/test-premiere-graphic-fields.py /path/to/title-folder
    python3 scripts/check-premiere-graphic-fields.py /path/to/title-folder --layer-matte /new/path/layer.nut

The optional FFV1/NUT file holds field-woven 720×480 shape coverage, white on black. It has 149 exact picture timestamps and is checked pixel by pixel after encoding; do not use it as the final composite. An existing destination is never replaced. For the Adobe comparison only raster lines 204–211 isolate this shape from the text: all 149 pictures are checked in that strip and at most **one of 720 pixels per scanline** differs at the fixed white threshold. This is not a claim of equal full-raster RGB. Wrong upper-field order increases the worst error to 29 pixels; progressive sampling to 28; linear interpolation to 40; moving the keys a frame to 58; square-pixel geometry to 38. Disabled, curved, animated-path, rotated, and unsupported-tangent shapes are refused.

**Do not use the creator’s separate shake sample as a golden for animated Motion.** Its saved track is 30 pictures, whereas the published movie has 49. Its original JPEG can be identified in the movie, but the first authored Position is about (−37,−37) pixels relative to center; the movie shows approximately (+24,+24). Matching artwork is not matching keyframes.

## Mask and position of one baked subtitle plate

The saved graphic contains two nonempty Chinese text layers; a third text component contains an empty string. The text records name Consolas-Bold for CJK glyphs and contain a fallback font map. No exact fallback face or licensed font binary comes with the project. Substituting Noto or another installed face would not prove Adobe text rendering.

A separate experiment therefore asks a narrower question: **given the known final rasterized subtitle, do the saved Motion keys and mask predict what the viewer sees as the subtitle moves?** The sole source plate is the stable subtitle region of frame 148 of the creator’s movie, not an independent font render. The earlier pictures are held out; they do not supply geometry, animation or mask parameters.

    OPENBLAS_NUM_THREADS=1 python3 -B scripts/check-premiere-title-mask-motion.py /path/to/title-folder

The program reads the first text component’s own source, vertical position keys, owned four-vertex straight-edge mask and 10-pixel feather. It predicts the native field phases on zero-based frames [36,50); positions move from y≈192.93 to y≈250.02 between frames 36 and 48.464. Pixel comparison uses the subtitle strip, not other titles or the animated rectangle. Deep inside the mask there are 9,875 informative glyph pixels on frames 44–49: mean absolute error is **3.828/255**, compared with 46.296 for progressive sampling, 78.754 for reversed fields, 112.186 for a one-picture delay, and 66.102 for incorrect ease-in/out.

The feather is independently observable where the moving source has bright glyphs. At signed distances −5, 0 and +5 pixels from the saved mask edge, median measured intensity divided by predicted unmasked intensity is 0.093, 0.503 and 0.932 respectively. A hard mask produces 37.101/255 average error near the edge. Beyond the outside margin, omitting the mask predicts 217.82/255 versus an observed 10.15. These are measured intensity proxies, not a universal alpha or feather kernel. This test does not synthesize fonts, recover text from video, or claim editable/rendered native text or complete project parity.
