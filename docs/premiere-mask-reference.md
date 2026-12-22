# One genuine static Premiere mask

This diagnostic uses the creator's [mask project, original still and Premiere export](https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092/%E9%81%AE%E7%BD%A9%E7%B7%B4%E7%BF%92).
The producer's repository carries an MIT license and credits outside teaching materials.
No original image, project, third-party artwork, video or embedded local paths are distributed here.

With the linked revision available locally, run:

    OPENBLAS_NUM_THREADS=1 python3 scripts/check-premiere-static-mask-reference.py /path/to/vgit /path/to/Premiere_materials/遮罩練習

Requires Python with NumPy, FFmpeg and ffprobe. All three input files are pinned
by digest and byte count. The MP4 identifies Adobe Premiere Pro 2022.0
(Macintosh) and the matching project basename; its timestamps contain 421
video frames at 30000/1001. The test checks **only [235,299)**, a nested
sequence with the static mask. The action happens elsewhere for part of this
project, so counting every frame as a validated mask would be wrong.

## What the pictures distinguish

The native Opacity component owns a static mask: feather 42, opacity 100,
expansion 0. For this **one pinned** mask, its 176-byte path value contains
five normalized points with coincident control handles. A separate Mosaic
component has an animated 121-key mask; it is not used as static evidence.
A lower copy of the still uses 100% scale and an offset anchor; the stored
coordinates place it 760 original pixels to the right.

The oracle decodes the original still, calculates its translated lower image,
and rasterizes the polygon independently with a point-in-polygon test.
It compares each actual Adobe frame at 480×270 luma. It measures the transition
at high-contrast edges against the two source images; it **does not** fit or
implement an Adobe feather kernel.

Across all 64 frames:

* Deep inside the polygon, the shifted lower still matches with worst mean
  absolute error **1.981/255**. Deep outside, the original still matches within
  **2.092/255**. Inverting the mask selects the wrong source in both regions.
* In discriminating pixels, a rectangle instead of the five-sided polygon
  increases mean error by at least **66.22/255**. Moving it horizontally by
  24 original pixels increases error by at least **32.50/255**.
* A hard edge has at least **13.49/255** mean error near the boundary. The
  empirical lower-image blend is ~0.11 at −21 original pixels, ~0.56 at the
  boundary and ~0.94 at +21. These are decoded luma observations, not
  recovered physical alpha or proof of another feather value.

Separately, VGit snapshots the entire 46,096-byte saved project on a private
throwaway revision, restores it, verifies exact bytes, and refuses native
editable inspection. That verifies preservation of both static and animated
mask records, **not** Premiere reauthoring, geometry editing, native
save/reopen, arbitrary curves, other blend modes, tracking, or audio fidelity.
Do not turn this diagnostic into generalized mask support.
