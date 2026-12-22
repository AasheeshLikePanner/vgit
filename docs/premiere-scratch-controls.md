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
