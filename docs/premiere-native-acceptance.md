# Native acceptance: not run on current Linux environment

The release evidence has three independent levels: editable XML merge, saved
opaque Premiere project preservation, and actual native rendering. Do not
use a successful XML import, successful AME enqueue, or local FFmpeg decode
as evidence that Adobe rendered a saved timeline with the intended effects.

## Test the exact candidate

1. Record the clean VGit commit, Premiere version, AME version, OS, renderer,
   display color management, sequence GUID, sequence geometry/rate, and EPR hash.
   Start with a licensed host and the original exact layered project.
   Before moving it, enumerate and locate its media, LUTs, title fonts,
   plug-ins, third-party effects and linked After Effects projects. Document
   unresolved references and do not call the handoff self-contained.
2. Render a reference from the original saved sequence. Copy the saved native
   project without touching the original, verify raw project bytes, then reopen
   the distinct scratch path. Verify project path and sequence identity on
   reopen (a GUID alone does not distinguish a Save As copy). Repeat the same
   full-sequence export using identical host dependencies and preset. Record
   SHA-256 of original before and after the roundtrip.
3. Queue in an isolated Adobe session and inspect unrelated-job refusal and
   stalled submission handling separately. Queue acceptance is not completion:
   require the completion for the unique new output path. Keep the original
   and both exports, verify exact output size/hash and run `pin-render`
   and `verify-render` on the VGit commit. The receipt alone does not say
   that pixels or sound are equivalent.
4. Compare complete decoded timelines: exact frame count, timestamps and
   audio channel count; local picture checks around Lumetri, overlays/masks,
   title keyframes, transitions, nests, retimed clips, and every modified
   segment; per-channel lag and cue/bed levels. A global image score is not
   enough. Repeat the reference export to estimate host variance. Inject
   wrong local color and a removed or shifted original sound cue; both must
   be rejected. Run an independent second project and record any unsupported
   native dependencies separately.
5. Verify editable cuts on a separate clean control: merge two independent
   editorial changes, import into scratch, rerender and compare frames at both
   edit boundaries. Native preservation does not itself perform editable
   three-way merging of opaque effects. Do not silently flatten or substitute
   the Linux renderer for unsupported native edits.

## Primary references

- Adobe FCP XML limits: https://helpx.adobe.com/premiere/desktop/render-and-export/export-files/export-a-project-as-a-final-cut-pro-xml-file.html
- EncoderManager UXP: https://developer.adobe.com/premiere/uxp/ppro-reference/classes/encodermanager
- Native sequence import: https://helpx.adobe.com/premiere/desktop/organize-media/import-files/import-selected-premiere-sequences.html
- Adobe release notes: https://helpx.adobe.com/premiere/desktop/whats-new/release-notes.html
