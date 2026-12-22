# Find saved Premiere controls you can try on a copy

Use this when you have a **native .prproj**, want to inspect an effect's saved
value, and don't want to touch the original. This is not the XML importer or
a renderer. From the installed CLI, `vgit premiere help scratch-controls`
displays the inspection command. The experiments themselves live only in the
matching [VGit source checkout](https://github.com/AasheeshLikePanner/vgit);
check the ZIP's BUILDINFO.json for its source commit. They use Python 3.9+
and its standard library, not Adobe, a running server or a package installation.

1. **Read the inventory.** From the checkout root, run:
   ```sh
   python3 scripts/premiere-list-scratch-controls.py "/absolute/path/My Cut.prproj"
   ```
   On Windows, use `py -3` in place of `python3` if that is your Python launcher.
   No edit, file write, or command execution follows automatically.
2. **Choose a specific control.** Within `candidates`, use the sequence name,
   track index (zero-based), and exact object IDs; IDs are local to this file.
   A clip row includes `clipObjectID`; a track row deliberately does not.
   `savedValue` is a string: preserve its precision. `savedValueUnit` distinguishes
   raw XY pairs from percentages and raw mono Level from dB. `allowedTargets`,
   when present, is exhaustive for that experimental writer. No rows means none
   passed this tool's checks, not that the project has no effects.
3. **Review the exact source.** Compare `sourceSHA256` with a separate digest
   of the selected file: `shasum -a 256 "My Cut.prproj"` on macOS,
   `sha256sum "My Cut.prproj"` on Linux, or `(Get-FileHash -Algorithm SHA256
   -LiteralPath 'My Cut.prproj').Hash.ToLowerInvariant()` in PowerShell.
   Then rerun the inspection with `--reviewed-sha256 YOUR_LOWERCASE_DIGEST`.
   A changed source must be reviewed again. Only the reviewed report contains
   command templates.
4. **Edit once; verify separately.** `scratchArgvTemplate` creates one new,
   previously nonexistent sibling file. `verifyArgvTemplate` only reads the
   original and that copy; it cannot create or repair an output. Use the **same**
   chosen target and scratch filename in both templates. Each JSON array element
   is one argument, not shell syntax. Do not paste the JSON into a shell. To
   see a concrete source-edit command, see the [Motion example](../experiments/premiere-parameter-witness/README.md#reusable-offline-scratch-edit-intrinsic-motion-scale-or-rotation).
   Treat nonzero exit as failure. A verified saved-file difference does not prove
   that Premiere reopens the file or renders an equivalent picture or mix.

Only characterized static Motion, Opacity, and a few exact Exposure/mono Level/
track Balance fixtures are eligible. Animated targets, ambiguous references,
and unknown layouts are not generic edit targets. For a whole project backup,
use [snapshot/restore](premiere-project-snapshot.md). For supported timeline
interchange, see [Premiere XML](premiere-xml-quickstart.md).

### Transfer a static Tint color between two independently saved fixtures

The separate `scripts/premiere-tint-transfer-scratch.py` experiment requires both
[Pouf/py-premiere fixtures at the pinned revision](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal):
`61_tint.prproj` and `61b_tint_color.prproj`. It is not listed by the
single-input finder and does not accept arbitrary projects, colors or color-space assumptions.

In both files, Seq B, first video track, clip 94 owns chain 109 and Tint effect
137. Its three parameters are Map Black To (161), Map White To (162), and
Amount to Tint (163). Only 161 differs between the two saved effect graphs.
The native files also differ in unrelated project settings and change
counters; those differences are **not copied**. The source's decompressed XML
must stay byte-exact everywhere outside the single saved color token.

From the source checkout, with the following files in the working directory:

```sh
python3 scripts/premiere-tint-transfer-scratch.py edit 61_tint.prproj \
  --reference 61b_tint_color.prproj --scratch VGit-scratch-tint.prproj \
  --reviewed-sha256 4283904938c2cf7a6cf3389b28c8be742926a784989eac993e118eabaf4c7d73 --expect 0
```

Repeat with `verify` in place of `edit` for read-only verification. To undo on
a new disposable file using the other original, the reviewed digest is
`b7002031dc1da28be5bee434ca2c73c72f5e508599a3928bdfaca1374c613b9a`
and its saved token is `18374966857418407936`. The experiment deliberately
does not interpret that literal as an RGB value. Matching a known saved state
does not establish that Premiere reopens the new file or that its exported
pictures match.

### Transfer the observed clip time-interpolation setting

`scripts/premiere-interpolation-pair.py` accepts only the independently saved
`41_interp_blending.prproj` and `42_interp_sampling.prproj` files from the
[pinned upstream corpus](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal).
In Seq B, video track 0, clip item 94 → subclip 110 → video clip 137, sample 41
stores a 51-byte line for `TimeInterpolationType`; sample 42 omits the element.
The experiment copies only the observed presence/absence. The entire output
XML must match the donor except for the source's own sequence revision
counter. Source and donor remain unchanged. No general mode enumeration,
optical-flow transfer, rendered interpolation, or Premiere reopening is claimed.

```sh
python3 scripts/premiere-interpolation-pair.py edit 41_interp_blending.prproj \
  --reference 42_interp_sampling.prproj --scratch VGit-scratch-sampling.prproj \
  --reviewed-sha256 56c11e19c31384e5ad681ef011646186fb7a1be961882d299d2e4d20739d9c1c --expect blending
```

Replace `edit` with `verify` for read-only verification. In the other direction,
use the sampling file as source, its SHA-256
`df8e129f4da4b9a08a8f2996cbba4077b28b45d8c77aeed908d5e80dc73e077a`,
and `--expect sampling`.

### Transfer the native audio-track mute between two creator saves

The [fixture author's provenance and tests](https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/tests/roundtrip/test_track_mute.py)
identify model 06 as the unmuted source for model 17, saved after Premiere's
scripting API muted A1. Model 17's separate API dump confirms the muted
audio track. On both exact saves the sequence, stereo A1, component chain,
fader 126, sibling volume parameter and clip placement match. The selected
Mute parameter 153 explicitly holds a true start sentinel/current value in
model 17; in model 06 these two fields are absent, **not** explicit false.
Other parts of the two saved projects differ, including revision counters.

The offline fixture-pair experiment copies just the demonstrated 105-byte
record from the donor, or removes those bytes when using the unmuted donor.
It never substitutes the reference project or its revision counters. Both
transfer directions have full decoded-XML checks; neither writes in place.
Use the actual Git LFS project contents from the pinned upstream revision.

```sh
python3 scripts/premiere-fader-mute-pair.py edit 06_api.prproj --reference 17_audio_mute.prproj \
  --track-uid 883f2bfb-7059-4759-955e-86d174309a2d --expect unmuted \
  --reviewed-sha256 0fa81e713c2403620bce7e9f647604817db55bf3e9b02a751269e34370fd43f2 \
  --scratch VGit-scratch-muted.prproj
```

Repeat with `verify` to check the exact scratch file. For the opposite
direction swap source and reference, use the independently reviewed model
17 digest, expect `muted`, and choose a different unused sibling path.
This is one independently authored pair, not a generic audio mixer, and
no Adobe reopen or render of either scratch result is claimed.

### Move one saved Additive Dissolve between clip head and tail

`scripts/premiere-dissolve-edge-pair.py` takes only the pinned author-saved
`07_transitions.prproj` and `27_transition_tail.prproj` from
[Pouf/py-premiere](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal).
Both have the same Seq A video track, clip 98, source subclip 124 and Legacy
Additive Dissolve 99. Moving that transition to the opposite edge on a scratch
copy changes its attachment, span, alignment and incoming/outgoing flags as
one operation. Its duration stays 245794348800 Premiere ticks. The complete
clip and transition records must match the donor; all other original bytes in
the decoded XML must stay untouched. This does not support transitions
between two clips, arbitrary durations, other effects, or rendering in Adobe.

```sh
python3 scripts/premiere-dissolve-edge-pair.py edit 07_transitions.prproj \
  --reference 27_transition_tail.prproj --scratch VGit-scratch-tail.prproj \
  --reviewed-sha256 b52c419dfaa1d8823ef2a8c82165ea8d99c54ff544ad8edbc28e45e4777ef790 --expect head
```

Use `verify` instead of `edit` for read-only verification. The inverse starts
from the tail file's SHA-256
`a3d8a88e2514026f956059779aefcc8da6313bb7d4f56582478fc4827c150f8c`
with `--expect tail`.

### Trim or extend one nested video clip without shifting its linked audio

`scripts/premiere-nested-trim-pair.py` accepts only the
[author's pinned Premiere saves](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal)
`44_slide.prproj` and `45_move.prproj`. The file names describe the examples,
not a general-purpose slide or move command. The actual difference on Seq B V1
is a 10-frame change to the end of a nested Seq A clip: frame 70 vs. frame 60.
Timeline item 95's End and video clip 144's source OutPoint change together.
The linked audio still ends at frame 60; the following video still starts at
70. In one direction that opens a 10-frame video gap; the inverse closes it.
This is not a ripple trim, overwrite or render verification.

```sh
python3 scripts/premiere-nested-trim-pair.py edit 44_slide.prproj \
  --reference 45_move.prproj --scratch VGit-scratch-short.prproj \
  --reviewed-sha256 85fa22f44e1b9770eaee2af9c165143fe704e671b4e260d82d45f9cdeaf20e8f --expect-end-frame 70
```

Repeat with `verify` for read-only verification. To test the other direction,
use the 45 file as source with digest
`b5d28adfc75c192b68298b115ada4e5d060e7f46684cfd9dd71e3bb62b83ad0f`
and `--expect-end-frame 60`. All bytes outside the two decimal values must stay
unchanged. The target sequence, all video/audio records, link memberships and
subclip objects must match the independent donor save.

### Compare a real audio automation pair and restore the earlier static Level

The fixture author identifies model 10 as the static source for model 63's
two-key automation in [the pinned round-trip tests](https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/tests/roundtrip/test_keyframe_write.py).
Their separate API dumps identify the same Seq A / Audio 1 / tone clip /
Internal Volume Mono / Level in both. The current scalar remains about 0.35:
comparing it alone would miss the entire change. Only the second save has
the two raw keys, at 1 and 2 seconds, while the source trim ends at 0.967633 s.

```sh
python3 scripts/premiere-level-automation-pair.py compare 63_audio_keyframes.prproj \
  --reference 10_audio_volume.prproj \
  --reviewed-sha256 bea6f5656304081739cbb3becbdcb0c7dad2308558178f37dc8e37ece2ac9ea2
```

Comparison works in either direction and does not write. To roll back only
the known Level parameter, use the same files and digest, replacing
`compare` with `restore-static` and adding `--scratch VGit-scratch-static.prproj`.
Use `verify-static` with identical arguments for exact readback. It preserves
the newer project's other XML bytes, including differences from the older
save. Forward animation transfer is deliberately unsupported: the keyed
parameter has a session timestamp, and neither a new timestamp nor a curve
is inferred. No audio render, re-open, interpolation law, or general
animation editing has been validated here.

### Roll a cut between two video items, keeping the audio cut fixed

`scripts/premiere-rolling-cut-pair.py` uses only the pinned
[35_razor and 52_roll source projects](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal).
In Seq B the two adjacent nested video items meet at frame 60 or 70; both
source ranges meet at the same frame. The video still starts at 0 and ends
at 178. Each item stays linked to its own audio item; the audio cut remains
at 60. This is a rolling video edit, not an insert, overwrite or ripple.

The two native saves use different numeric object IDs for the second video
and audio items. The experiment resolves their original track UIDs, stable
ClipIDs, nested source sequence and links. It copies **four numeric timing
values only**, preserves every serialized reference in the starting file,
and compares all 16 item, source clip, subclip and effect-chain records for
the four media items using the reviewed identity mapping. The link records
are checked for the correct actual members; donor link ordering is not copied.

```sh
python3 scripts/premiere-rolling-cut-pair.py edit 35_razor.prproj \
  --reference 52_roll.prproj --scratch VGit-scratch-roll.prproj \
  --reviewed-sha256 61ebd1630caad319d498b638e272238ef645789b58c1480f4b1fd0a7408e54a3 --expect-cut-frame 60
```

Repeat with `verify` for a read-only check. For the reverse test use the 52
file as source, SHA-256
`14fe04999b79430011f39853225d8f465fe39fb13a45b94fda9c659ef26c9e67`,
and `--expect-cut-frame 70`. No Adobe playback, reopening, or export is verified.

### Read-only native timing comparison

`scripts/premiere-compare-timeline-pair.py` compares the two independently
saved rolling-cut fixtures (`35_razor.prproj` and `52_roll.prproj`) or the two
nested-tail fixtures (`44_slide.prproj` and `45_move.prproj`). Both directions
are supported. The exact compressed-file digests must match the reviewed pair;
a recompressed, edited or cross-family file is not classified. The report
validates the same ownership and link constraints as the scratch witnesses,
but never creates, edits or reopens a project.

```sh
python3 scripts/premiere-compare-timeline-pair.py 35_razor.prproj 52_roll.prproj
python3 scripts/premiere-compare-timeline-pair.py 44_slide.prproj 45_move.prproj
```

JSON reports `classified-reviewed-pair` (exit 0) only for those known pairs
after both sides' scoped records have been validated. It lists the sequence
and track UIDs, stable ClipIDs, four rolling-cut or two tail-trim timing fields,
and the specific linked-audio or neighbor bounds observed unchanged. The
timeline fields Start/End and source fields InPoint/OutPoint are distinct.
Ticks are decimal strings so they can be used without JavaScript integer
truncation. Frames refer to the reviewed source's exact frame duration. No
numeric local ObjectID is inferred as a stable cross-save identity.

For unsupported, unreadable, identical or substituted inputs, exit 2 means
`unclassified` with no timing claims. Even for a classified pair,
`otherProjectDifferences: "not-classified"` explicitly leaves every change
outside the timing witness unclassified. No effects, visual or audible parity,
Adobe save/reopen, import or editable merge is claimed. This is not a generic
timeline diff. It runs from the source checkout, not the packaged CLI.
