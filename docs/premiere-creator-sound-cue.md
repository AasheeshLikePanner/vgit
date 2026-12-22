# An audible creator export: identifiable cue, unresolved 47 ms timing difference

The [mirror-transition lesson](https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092/%E8%BD%89%E5%A0%B4)
has a producer-saved `Untitled.prproj`, two camera clips and the producer's
Premiere-exported `result.mp4`. The project's fourth active audio clip uses
the [13 KB jump01.mp3 at the repository root](https://github.com/louis70109/Premiere_materials/blob/057aeee4907ce02216aa3682f096e7ba1f80e092/jump01.mp3).
The [picture check](premiere-creator-motion-reference.md) separately establishes
matching source, export application and project basename, but the published movie
has a longer range than the saved picture. This is an external comparison, not a
new Adobe render performed by VGit. No creator assets are redistributed.

## What the project and audio actually say

The script follows the saved sequence's audio track references, the cue's clip
owner, its source stream and its component chain. There are four placements;
both camera sources are silent, and the audible stereo cue is the **default**
volume case, with no explicit clip filter stack. Its trim is 12 frames,
timeline [138,150) at 30000/1001 fps. At 48 kHz its start is **221020.8 samples**
and its end is exactly 240240. Do not round source time to milliseconds.

We constructed an equivalent single-cue XML cut (not a conversion of the whole
project), and ran VGit init, save, and render. Each comparison used the first
18,000 samples/channel from the trimmed source at 48 kHz, no gain fitting,
normalization of the files, or adjustment to the expected start. Raw waveform
correlation measures signal identity, not amplitude equality. A separate
±4,096-sample diagnostic search does *not* replace the fixed-time result.

| Comparison | Correlation at nearest declared start, L / R | Best diagnostic lag, L / R | Correlation there, L / R |
|---|---|---|---|
| Decoded dry cue → isolated VGit render | .99914 / .99873 | 0 / 0 | .99914 / .99873 |
| Decoded dry cue → published producer mix | −.01541 / −.00302 | +2276 / +2276 | .99891 / .99838 |
| Isolated VGit render → published producer mix | −.01318 / −.00004 | +2276 / +2276 | .99809 / .99723 |

Swapping channels drops the diagnostic correlation below .15. Outside the cue
and boundary allowance, no other audible signal was detected. The producer
export places this identifiable sound approximately **47.42 ms later** than
the isolated VGit render. This is not sample-exact parity.

Both the source MP3 and published AAC report first packet PTS zero; this is
not proof either has no codec delay. The saved native audio stream records
96/175 seconds of source media, while ffprobe reports 128/245 seconds: the
difference is exactly 1,152 source samples (one MP3 frame at 44.1 kHz).
That difference alone does not explain 2,276 samples at 48 kHz or tell us
whether export padding, decoding, or a different saved edit produced the
residual. **Do not apply a global compensation.** A same-revision PCM dry stem
and same-sequence uncompressed native export are needed to isolate sample
alignment, static *non-default* gain, or pan.

## Reproduce without an Adobe installation

Use the full files at the pinned revision above. Requires FFmpeg/ffprobe
(tested 7.1.6), NumPy, Python 3, and a VGit executable.

    python3 -B scripts/check-premiere-creator-sound-cue.py /path/to/轉場 /path/to/jump01.mp3 --vgit /path/to/vgit

It pins all five input digests and sizes, requires the saved ownership and trim,
and uses a temporary directory for all VGit operations. The output explicitly
sets `producer_sample_alignment_matches` and `native_render_gate_passed` to
false. A successful process exit reproduces the discrepancy; it does not pass
an Adobe audio parity test.
