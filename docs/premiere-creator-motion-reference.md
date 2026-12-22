# A real compound Premiere transition: reference evidence, not a Motion implementation

The creator's [mirror transition lesson and project](https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092/%E8%BD%89%E5%A0%B4)
includes the Premiere project, two source movies, and a result movie. The latter's
embedded metadata identifies Premiere Pro 2022.0 (Macintosh) and the same project
basename. The repository carries an [MIT license](https://github.com/louis70109/Premiere_materials/blob/057aeee4907ce02216aa3682f096e7ba1f80e092/LICENSE);
the author also credits outside materials. We redistribute no project or media,
and no local project paths from embedded metadata.

Given a local checkout of that exact revision, run from VGit:

    python3 scripts/check-premiere-creator-transition.py /path/to/Premiere_materials/轉場

FFmpeg, ffprobe and the Python standard library are required. The diagnostic
pins all four file digests and sizes, follows native track-item and component
references, and decodes every picture with one decoder/filter thread. Its
64×36 luma comparisons are **timing and effect-presence diagnostics**, not a
color or full-resolution reproduction standard.

* At 12 checkpoints outside the adjustments/graphics, the published export
  follows all three source cuts (including 24 fps footage in a 30000/1001
  timeline). Maximum mean absolute luma error was 0.1684/255; a wrong source
  offset of 12 frames increased mean error to 8.9128/255.
* Timeline picture ends at exclusive frame 301; the published export has 395
  frames. The trailing 94 frames have maximum reduced luma 2/255. Same project
  name does not prove identical export range.
* Frames 138–149 contain a compound adjustment: Premiere's Transform component
  records uniform 300% scale, rotation keys 0° and 360°, shutter angle 214°.
  The project also contains four mirrors and 3× Replicate. The reference
  distinguishes the complete effect from dropping it; it **does not** isolate
  Transform's sampling kernel, shutter integration, or Basic Motion's spatial
  mapping. Do not treat it as a static rotation/scale golden.
* This test never runs VGit or Premiere. It establishes a source/output
  pair for future renderer tests, not a passed render or editable native gate.
