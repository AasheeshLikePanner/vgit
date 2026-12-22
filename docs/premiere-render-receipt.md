# Premiere review render receipt (local prototype)

Verification is a **read-only check**, separate from the explicit attachment
step and from the Premiere panel. Use it to verify a full-sequence review MP4 or MOV after exporting from
a separately saved Premiere project copy. It does not verify that Adobe Media
Encoder created the file, that it used the declared preset, or that the image
and sound match what Premiere played. It does not make native effects mergeable.

1. In Premiere, save a **copy** of the intended project and identify the exact
   sequence (its GUID in Premiere's developer API). Choose the intended
   single-file export preset. Save/export the editorial cut, if available, and
   use the **full hash** of the matching VGit commit.
2. Pin the inputs before starting the encoder queue. Set dimensions and the
   audio mix to the actual intended preset output:

   ```sh
   vgit premiere pin-render 'FULL_VGIT_COMMIT_HASH' \
     -project separate-copy.prproj -preset review.epr \
     -sequence-guid 'PREMIERE_SEQUENCE_GUID' -premiere-version 26.2 \
     -width 1920 -height 1080 -audio-channels 2 -audio-rate 48000 \
     -interchange cut.xml > pin.json
   ```

3. Export the full sequence from that copy. Wait for the encoder to finish;
   then verify the result against the same local inputs:

   ```sh
   vgit premiere verify-render pin.json \
     -project separate-copy.prproj -preset review.epr \
     -interchange cut.xml -output review.mp4 > verified.json
   ```

A successful receipt records hashes of the input pin and rendered bytes. The
probe checks the saved commit's exact rational frame rate, number of *decoded*
video frames, presentation timestamp of every frame, encoded dimensions, and
zero-based stream durations. For audio it checks the declared sample rate and
channel count, decodes the mix, checks continuous sample timing and verifies
coverage, allowing the small trailing pad needed by codecs such as AAC. Choose
`-audio-channels 0` only for an intentionally silent export. Multiple audio mixes,
cover art, VFR, non-zero starts, and anything other than MP4/MOV are out of scope.

With `-interchange`, both checks compare the export to the exact saved timeline
without opening or registering any source media. A changed cut of the same
length still fails. Omit the flag at **both** steps for a render-only case
without a supported export; the receipt reports `not_provided` instead of
claiming editorial equality. The native project and preset are pinned as bytes.
Their content, linked media, native effects, fonts, plug-ins, and actual encoder
job identity are not verified. The pin is a local record, not a signature.

Verification needs temporary disk space equal to the output size so it can hash
and decode the same private snapshot. Before emitting an audit, it rechecks the
original pin and input bytes. Do not edit or move those inputs during export or
verification. Ambiguous receipt JSON, including repeated field names, is
rejected. Verification does not write VGit history or create an attachment.

## Explicitly attach the audited render

Review the picture and mix in Premiere yourself first. If the receipt matched
an interchange export and contains a decoded audio mix, attach it with the
original pin, audit, and input files:

```sh
vgit premiere attach-verified pin.json -audit verified.json \
  -project separate-copy.prproj -preset review.epr \
  -interchange cut.xml -output review.mp4
```

VGit rechecks the inputs, SHA-256 and byte length, then decodes the exact private
staged file it will archive. It attaches only an entire playback range and
refuses a different attachment already on that version. Under the repository
lock it publishes one manifest for the pinned commit, not for `HEAD` or another
branch. Retrying the same artifact is safe. The verified attachment is not
inherited by later commits, even if their editorial cuts are identical.

Render-only receipts and silent exports stay read-only in this path. Attaching a
file without audio through VGit's ordinary attach path would play the underlying
timeline audio, which is not verification of a silent native mix. Older VGit
versions can read the archived media but do not enforce the new revision-only
attachment rule. Use a beta-aware version for committing or sharing this work.

References: [Adobe EncoderManager](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/encodermanager),
[FFprobe](https://ffmpeg.org/ffprobe.html), and [VGit's Premiere fidelity gates](premiere-fidelity.md).


The decoded review comparator refuses streams or individual decoded pictures
tagged PQ or HLG. It also checks observed per-picture geometry, pixel format,
aspect ratio, interlace and color profile, and refuses mid-stream profile
changes or nontrivial observed frame side data. Matching stream headers and
decoded picture hashes can hide a changed color profile within a file.
Ordinary unregistered encoder SEI messages are not interpreted. This remains
a conservative comparison of observed metadata, decoded pixels and audio, not
a certification of color intent or complete display presentation. Use a
separately validated HDR workflow rather than removing the tags to make this
check pass.

The same comparator checks decoded audio sample format, channel count and
observed layout on every frame before normalizing to PCM. It independently
observes the decoded sample rate with FFmpeg's audio-frame diagnostics (some
FFprobe versions omit it), requires stable profile and agreement with the
stream channel/rate header, and checks frame/sample counts. It refuses
mid-stream profile switches or unexpected observed audio frame side data.
Identical normalized PCM hashes can conceal a stereo-to-mono transition;
a real audible MP3-in-MKV control demonstrated that false-green. Different
sample rates within one file are also refused. Absence of optional layout
metadata is not proof of intended channel routing or mix semantics.

### When a review export is expected to contain audible sound

Run `python3 scripts/compare-premiere-review.py --distinct-files --require-audible original.mov reopened.mov`.
The comparator requires the same observed video/audio codec and profile, stream metadata, and matching timestamped decoded picture and PCM packets. After equality it meters the reference’s decoded PCM. A whole-track RMS level below −60 dBFS fails (including digital silence); the candidate has already had to match that same PCM. The result includes the exact first decoded audio presentation time minus first decoded picture presentation time, expressed both in seconds and samples as rational strings. Nonzero offsets are allowed when the reference contains the same offset; an unmatched offset is not.

The RMS floor is a test policy, not a hearing model. It is not evidence of correct dialogue, individual effects, both channels carrying sound, or every cue being audible. Intentionally quiet/silent sequences should instead use `--require-audio` (stream required; no level requirement). Differently packetized/timed exports may be conservatively rejected. None of these file comparisons proves the source media, Adobe host, or independent original/reopened export provenance. Local controls: `python3 -B scripts/test-premiere-audible.py`.

### Optional: pin the explicitly staged inputs

From a trusted Linux/macOS staging machine:
```sh
python3 scripts/premiere-media-lock.py --root ./stage --file media/clip.mov --file audio/mix.wav > before.json
python3 scripts/premiere-media-lock.py --root ./stage --file media/clip.mov --file audio/mix.wav --verify before.json
```

Keep the manifest outside the stage, and name the same inputs in both commands (order does not matter). Only selected relative paths, byte counts and hashes are emitted, not absolute paths or media content. A change yields exit 1 with changed paths; missing inputs, unsafe paths, symlinks, aliases, or unstable reads yield exit 2 with no verified result. Each member is opened directory-relative without following links; platforms without these semantics refuse the operation. Recheck before and after the export. This binds selected file bytes, **not** every project dependency, actual host relinks, a simultaneous filesystem snapshot, or native Adobe output. A file changed and restored between checks is not detected.
