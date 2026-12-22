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
