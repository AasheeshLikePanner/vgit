# Premiere audio crossfade: offline calibration, not newly supported playback

A transition name is not a curve specification. [Adobe describes Constant Gain, Constant Power and Exponential Fade](https://helpx.adobe.com/ca/premiere/desktop/add-audio-effects/apply-audio-transitions/audio-crossfade-transitions.html) but does not specify per-sample weights for all saved shape settings.

## What the real Adobe project says

Use Ashley Kennedy’s [Add transitions lesson](https://www.adobe.com/uk/learn/premiere-pro/web/premiere-pro-add-transitions-cc), archive [premiere-pro-add-transitions-cc_9-5-25.zip](https://learndownload.adobe.com/pub/learn/premiere/premiere-pro-add-transitions-cc_9-5-25.zip), member `Exercise Files/Project/Transitions.prproj`. No Adobe asset is included here.

    python3 inspect_adobe_lesson.py /path/to/Transitions.prproj

The pinned 40,855-byte native project (SHA-256 `6d774947308bab4d8e5ef8476b76a1a3d9fb94c6e418053d9e6e9032d7541469`) records one audio transition: Constant Power, 9,017,602,084,340 through 9,018,617,717,260 Premiere ticks; 5,292,000 ticks per audio sample. At 48 kHz the overlap is **25,390,823 / 132,300 samples (191.91854...)**. FadeShapeType=1, FadeShapeValue=19, CrossfadeSymmetry=0. These are observed fields, not reverse-engineered curve definitions. The archive has no standalone unmodified final mix paired to this transition. Neither the public FCP7 [Cross Fade (+3dB) export example](https://community.adobe.com/questions-729/getting-duration-out-of-pproticksin-pproticksout-1368450) nor [the FCP7 DTD](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/FinalCutPro_XML/DTD/DTD.html) proves that these native settings map to a sine/cosine or square-root curve. The runtime therefore continues refusing this effect rather than shifting the cut or guessing.

## Check a future *isolated* integer-sample reference

    python3 calibrate.py left.wav right.wav native-mix.wav --overlap-samples 48000

Supply two aligned, independently known dry stems and their isolated overlap render. Only signed-16 stereo PCM at exactly 48 kHz is accepted. Length is at most 10 s per file, overlap 480..96,000 samples/channel. Supply original output rendered directly as PCM, not AAC decoded to WAV. No gain fitting, time shifting or resampling occurs. The dry prefix and suffix must match; both source signals must be sufficiently loud and distinct in each overlap channel. The checker evaluates three curve families (linear gain, sine/cosine and square-root equal power) under four endpoint conventions, reports raw-data hashes and each maximum residual, and requires a unique family matching *all* samples within two signed-16 units. A match does not establish provenance or certify Premiere. The real lesson above is intentionally outside this assay; do not round its duration to feed it into the tool.

Run `python3 -B test_calibrate.py` for independent FFmpeg reference generation. To exercise the same controls on real material, set `VGIT_FADE_LEFT` and `VGIT_FADE_RIGHT` to the stereo music loop and Intro-Boom.wav from Adobe’s [professional audio mixing lesson](https://www.adobe.com/learn/premiere-pro/web/professional-audio-mix). Three positive curves are generated independently with single-input FFmpeg audio fades and a fixed-offset signed-integer sum; exponential, shifted, swapped, mono, wrong-duration, one corrupt sample, and indistinguishable-stem controls must not pass. The fixture generator validates every input and output duration; short references are never retried, padded or admitted. These outputs are local controls, not Adobe exports.

### Why the reference uses two single-input fades

In 42 identical FFmpeg 7.1.6 two-input `acrossfade` runs at concurrency three, all exited zero: 30 produced the expected 96,000 stereo frames, 11 produced valid header-only WAVs, and one produced just 5,248 frames. The empty files had a zero-sized data chunk; the WAV parser correctly rejected them. Separate FFmpeg `afade` runs now apply the selected curve to each 72,000-frame source. The test checks both exact stream shapes before summing the 48,000-frame overlap by position, refuses clipping, and checks a 96,000-frame result. The analytical verifier and two-LSB tolerance are unchanged. Independent rounding of each single-input envelope can account for up to two signed-16 units of residual.
