# Selected-clip parameter witness (experimental)
This separate, read-only Premiere UXP developer panel compares a selected clip’s numeric/toggle values, its exact key ticks and their temporal interpolation enums. A saved effect can retain its name, parameter count and key positions while its values change. This is not a renderer or an effect writer, and does not certify either native release gate.

In Premiere 26.2+ load this folder’s manifest using UXP Developer Tool. Select exactly one saved project clip (one member of a linked A/V pair). Capture a baseline. Keeping the panel loaded, save/reopen a disposable copy in Premiere and select the matching clip; compare. For different paths, verify the displayed source and intended copy and confirm. The panel reads again; confirmation cannot override changed GUIDs, media type, source item, track, or source/timeline bounds. It checks observed identifiers, not file lineage, source media hashes, or permanent track-item identity. Closing the panel can discard the baseline.

Text, points, objects, private data and unreadable slots are not scalars. Empty or partial observations cannot return a match. Repeated component match names, duplicate key ticks, moving key positions, unknown interpolation enums, and size overruns fail closed. A double read and final selection check are not atomic. After a 30-second timeout no outstanding host reply restarts traversal. Tangents, evaluated values between keys, nested sequences, transitions, relinks, renders and whether a real save/reopen occurred remain independent questions. This experiment has only run in host mocks.

## Evidence for the Lumetri exception
The [pinned saved project](https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal/67_lumetri_exposure.prproj) has 130 referenced controls (106 ordinary and 24 arbitrary records) **and** 128 bytes of component-private data. The saved Exposure is slot 19 / ID 11 for this model only. The arbitrary/private payload semantics are not inferred. Therefore even a match of every exposed scalar remains inconclusive for the Lumetri grade. An exposed Exposure difference still reports different.

Run `node --test witness.test.js`. To reproduce the offline observation: `python3 check-lumetri-fixture.py /path/to/67_lumetri_exposure.prproj`. A Git LFS pointer or a modified payload is refused; the checker writes no files, and no original assets are bundled.

Adobe references: [component parameter](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/componentparam), [keyframe](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/keyframe), [track item selection](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/trackitemselection), [video clip track item](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/videocliptrackitem), [UXP changelog](https://developer.adobe.com/premiere/uxp/changelog/), [interpolation constants](https://developer.adobe.com/premiere/uxp/ppro-reference/constants/). The class reference depicts a value wrapper while the changelog describes raw scalar values: both representations are supported without coercion.

## Scratch edit / save and reopen exercise: static built-in Opacity

This is a **manual native edit with read-only observations**, not an automated writer. In Premiere 26.2+, use an isolated disposable project with ordinary video and exactly one English-language static Opacity control. Do not use the only copy of a project. Keep the panel loaded. Make a separate physical copy named `VGit-scratch-<name>.prproj`, not a symlink or hard link. The panel cannot verify physical-file lineage.

1. Capture a nonzero Opacity in the original. Close the source without saving changes and wait for the matching source path/GUID close event. The exercise invalidates on a matching source reopen before the scratch reread. Open the unchanged disposable copy and check the same selected clip. The reported project/sequence/source identifiers, track, bounds and component observations must match, except for the path. Changed copy GUIDs fail closed.
2. In Premiere, change **only that scratch clip’s Opacity to 0%**. Verify the change in the panel. Nonstatic, ambiguous, nonnumeric and unsupported target controls refuse. Other observable component/parameter data must remain unchanged.
3. Save, close and reopen the scratch file. The panel must receive Adobe’s matching **CLOSED then OPENED** project events for this path and GUID. Switching tabs, re-reading the active timeline, and events for the source do not qualify. Select the same reopened clip and check it. Lastly wait for the original project’s exact matching OPENED event, select the same original clip, and confirm its observed baseline is unchanged. A matching OPENED or CLOSED event delivered during any subsequent clip observation, even if the workflow stage would not otherwise change, invalidates that observation. Unrelated objects do not qualify; an overflowing or malformed event buffer fails closed. This is an event-observation guard, not host/file locking or proof that no unobserved lifecycle changes occurred. Reset clears all observations/listeners; it does **not** undo edits. If anything goes wrong, discard the disposable copy manually.
4. A completed observation covers only this selected clip and scalar. Opaque effect data, file hashes, every dependency, visual output, merge and broad native editability are not verified. This exercise has only been validated with host mocks; no native execution is asserted.

**Why no automatic write/rollback?** Adobe documents [Project.lockedAccess and executeTransaction](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/project) with synchronous callbacks. The [ComponentParam](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/componentparam) value read and selection APIs require asynchronous results. The static setter takes a new keyframe but no expected-old value. These documented interfaces alone do not establish an atomic target/value guard across the awaited reads and write. An unconditional rollback could overwrite another edit. This experiment never calls a transaction, undo, save, open, close, or filesystem API. Its own timeout limits reads, not human interaction between stages.

**Independent file check (POSIX only):** Before opening the scratch copy run
`python3 check-scratch-pair.py /abs/original.prproj /abs/VGit-scratch-copy.prproj`.
Keep the emitted source hash. After saving and closing the scratch, run the same
command with `--baseline-sha256 SOURCE_HASH`. It checks distinct regular files,
rejects symlinks/hardlinks, requires identical initial bytes, and verifies the
source bytes are unchanged and the saved scratch bytes differ at observation time.
This is not a filesystem lock, an Adobe host check, or proof *what* changed; use
the selected-clip observations above too. A different editor could still change
either file after these checks. No automatic setter or rollback is authorized.

**Reproducible transaction blocker:** With source closed, start an observed
scratch clip at 75%. Let the UXP async value read finish, then have an editor
change that same clip to 65% before the plugin enters the write lock. GUID, path,
selection and parameter identity do not have to change. The synchronous transaction
has no expected-old-value argument; setting zero would silently replace 65%.
A post-write read returning zero cannot distinguish these histories. Awaiting a
reread inside the callback is not a documented fix; Adobe's [ESLint guidance](https://blog.developer.adobe.com/en/publish/2026/08/new-eslint-plugin-catches-common-premiere-uxp-bugs)
explicitly excludes asynchronous work there. A future writer needs an atomic
expected-state operation or a separately enforced exclusive scratch editing
session; a new filename, extra mock, or a second pre-read does not provide one.

Lifecycle sources: [ProjectClosedEvent](https://developer.adobe.com/premiere/uxp/ppro-reference/events/projectclosedevent), [ProjectEvent](https://developer.adobe.com/premiere/uxp/ppro-reference/events/projectevent), [EventManager](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/eventmanager). `node --test *.test.js` exercises both panels’ observation logic and the scalar workflow refusal paths.

## Scratch Lumetri Exposure exercise

For the [pinned saved exposure project](https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal/67_lumetri_exposure.prproj), the independently inspected saved layout contains **130** parameter references: the English Light block at slots 18–24 is Light, Exposure, Contrast, Highlights, Shadows, Whites, Blacks. The fixture’s static Exposure is **+1**, saved parameter ID 11; its UI bounds are **−5 to +5**. Of all saved records, 52 have empty/whitespace names. The saved file additionally contains 24 arbitrary parameter records and separate component-private bytes. These are observations about one model, **not** universal UXP slot mappings.

Use the separate **Check Exposure step** on an isolated physical copy. The panel requires one Lumetri component, a single named static numeric Exposure within the characterized UI range, and the same length/English neighborhood actually returned by the running host. It never selects an effect by index alone. A different host or localized layout is unsupported rather than guessed. As with Opacity, capture the unchanged source baseline, wait for its exact matching close event, and then capture the scratch baseline. A matching source reopen before the scratch reread invalidates the exercise. Manually change only the scratch Exposure to zero, save/close/reopen it and verify, then wait for the matching original OPENED event and recheck the original. Unnamed native Lumetri parameters retain opaque placeholders; their contents are not read, edited or compared. Opaque grade changes **can be invisible**. Completing all steps only reports the observed editable Exposure value before and after. It does not attest saved private grade semantics, LUT contents or visual/whole-grade parity.

For the offline saved-file + mocked host acceptance control, run `VGIT_LUMETRI_FIXTURE=/path/to/67_lumetri_exposure.prproj node --test *.test.js`. Without the actual fixture the fixture-specific control is skipped. The checker rejects a Git LFS pointer or substituted model. No project/media assets are included in the patch.

## Temporal Opacity: exact keys, mode and between-key observations

A four-key [public Premiere fixture](https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal/09_keyframes.prproj) contains saved Opacity values 25, 75, 50 and 90 at ticks 127008000000, 381024000000, 635040000000 and 889056000000. Each serialized key contains eight tokens, including a mode token and five more numeric tokens whose semantics this tool does **not** assume. A change to those five tokens can go undetected by a keys-and-values comparison.

The general **Compare to baseline** button reads each exact key position, its sampled scalar value and its Adobe-reported [temporal interpolation mode](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/keyframe). For animated built-in Opacity it also compares up to three interior points per interval (quarter, half, three quarters; floor to an integer tick, excluding duplicates and endpoints). It constructs [TickTime from exact decimal tick strings](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/ticktime) and refuses an inexact returned position. Up to 128 keys per such parameter may receive interior samples; more, missing host support, or nonnumeric sample values leave those samples unobserved. Empty interior ranges generate no points. No spatial position/tangent observations are claimed.

Matching all probes does **not** prove a matching continuous curve, so an animated Opacity comparison is inconclusive for full-curve fidelity even when all observed values and modes match. A mismatched key tick, key value, reported mode or actual sampled interior value reports a difference. An unreadable sample on one side alone is not called a curve change. Saved numeric mode tokens are not equated with runtime Adobe enum IDs.

For a separate read-only saved-file diagnostic, use `python3 check-opacity-curves.py /path/to/09_keyframes.prproj --candidate /path/to/copy.prproj`. Only the pinned reference is accepted; candidate structure outside its characterized keyframe field must remain identical under the diagnostic's XML serialization. Renumbering or unrelated resave changes are inconclusive, not damage. An otherwise comparable curve reports changes to ticks, values, stored mode tokens, or opaque serialized tokens separately. This is not a semantic interpretation of the extra tokens or evidence that Premiere played or rendered the curve. Run the genuine-file regression controls via `VGIT_OPACITY_KEYFRAME_FIXTURE=/path/to/09_keyframes.prproj python3 -B test-opacity-curves.py`; source files are never modified or distributed. Native host testing remains outstanding.

## Built-in Motion: exact XY observations, not complete spatial curves

The pinned [camera-shake exercise](https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092/%E9%9C%87%E5%8B%9501) has an `AE.ADBE Motion` component with **64** saved Position knots. Each saved record has fourteen fields. The diagnostic identifies its position parameter and reads the tick and X:Y coordinate. It does not assign hidden field meanings or equate file units with UXP screen pixels.

The read-only panel recognizes the characterized seven-slot English signature: Position, Scale, Scale Width, an unnamed parameter, Rotation, Anchor Point, Anti-flicker Filter. For Position / Anchor Point it accepts only a pair of finite numbers, directly or in Adobe's `{value:[x,y]}` wrapper. Negative and off-frame values are not clamped. For animated points it compares exact tick strings, stored [PointKeyframe.value](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/pointkeyframe) at a matching key position, and independently [evaluated XY at that tick](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/componentparam). Stored and evaluated values are not assumed interchangeable. Missing/unsupported returns are unobserved, not zeros or proof of change. Scalar Scale/Rotation observations remain subject to the existing scalar limitations.

Adobe’s PointKeyframe reference does not expose spatial tangent getters or a guaranteed temporal interpolation getter for this point type. No point-mode meaning or between-key path is inferred. Even when all observed coordinates match, the whole animated Motion path is **inconclusive**. This work does not apply Motion edits, establish coordinate units, evaluate mask or effect ordering, or render pixels.

Use `python3 check-motion-position.py /path/to/震動效果.prproj` for the pinned file inspection. For fixture-assisted tests, set `VGIT_MOTION_FIXTURE` to that file and `VGIT_LUMETRI_FIXTURE` to the existing grade fixture before running `node --test *.test.js`. Tests feed the saved values into UXP-shaped mocks; they do not represent a Premiere invocation. No creator assets are redistributed.

### Saved creator title records (read-only offline diagnostic)
Run `python3 check-text-layers.py REFERENCE CANDIDATE` from this directory. Use the
unmodified [creator fade-in exercise](https://github.com/louis70109/Premiere_materials/blob/057aeee4907ce02216aa3682f096e7ba1f80e092/%E9%96%8B%E5%A0%B4%E6%BB%91%E5%85%A5%E7%89%B9%E6%95%88/fade-in.prproj)
as REFERENCE (SHA-256 `948c4c874dba0ca4553f8d508a5fbf5b2c536ea061707c229b12aca9ffb29aa7`).
It contains three static Source Text payloads: two filled titles and an empty one.
These particular payloads have an eight-byte little-endian length followed by
UTF-16LE JSON. Their saved data includes exact Unicode strings, per-run styles
(including fonts and sizes), default runs, alignment, textbox dimensions, and
shadow settings. Comparing layer names alone misses changes in all of those.
The report compares complete payload bytes, identifies categories of changed
fields, and separately flags changes elsewhere in parsed XML. It emits no text
contents. Object IDs and parameter references must still pair. Other encodings
are not guessed, including binary payloads in this same creator's mask exercise.
An ID change or unsupported data is inconclusive (exit 2); detected saved-state
drift (exit 1) is not necessarily a visual regression. Exit 0 is a saved-record
comparison, not a native gate. An exact payload cannot attest to actual installed
fonts, glyph substitution, shaping, host layout, or compositing. XML is parsed,
not a byte-exact XML comparison; gzip serialization is intentionally ignored.

[Adobe MogrtText](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/mogrttext)
(27.0+) exposes text and a limited set of style getters for a uniform run; some
styles throw on mixed runs, and setText collapses multiple runs. Not every
AE.ADBE Text record is a MogrtText host object. This diagnostic does not invoke
a setter, synthesize a native edit, or interpret unavailable run/layout metadata.
Run `VGIT_TEXT_PROJECT=/path/to/fade-in.prproj python3 test-text-layers.py -v`
to exercise the actual public source against independently changed scratch copies.

### Disposable static Exposure edit on one characterized project (offline)
From the repository root, use the [pinned +1 Exposure project by Pouf](https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal/67_lumetri_exposure.prproj)
and deliberately choose a **new** scratch filename in the same directory:
```sh
python3 scripts/premiere-exposure-scratch.py edit /path/to/67_lumetri_exposure.prproj --scratch /path/to/VGit-scratch-neutral.prproj --expect 1 --set 0
python3 scripts/premiere-exposure-scratch.py verify /path/to/67_lumetri_exposure.prproj --scratch /path/to/VGit-scratch-neutral.prproj --expect 1 --set 0
VGIT_LUMETRI_FIXTURE=/path/to/67_lumetri_exposure.prproj python3 scripts/test-premiere-exposure-scratch.py -v
```
The pinned clip (98) owns the chain (122), Lumetri effect (150) and static
Exposure (slot 19, object 190, parameter ID 11). Only +1 → 0 is supported.
The verifier independently reopens the compressed files and compares the decompressed
XML. Exactly one ASCII digit changes; the **178,113 unchanged bytes** include all 24 arbitrary parameter records and the
128-byte private grade payload. No generic parameter search, in-place write,
overwriting existing outputs, or merge/render claim. Atomic no-overwrite creation
uses the existing static Opacity helper. Native Premiere may reconcile private
state on open, and Adobe rendering and editable save/reopen remain unverified.

### Reusable offline scratch edit: intrinsic Motion Scale or Rotation
`scripts/premiere-motion-scalar-scratch.py` edits one **saved** static Scale
or Rotation record on a new disposable copy. Unlike the single-file Exposure
experiment it checks the observed schema and explicit reviewed input digest,
not a built-in list of accepted project hashes. Experimental scope: native
project versions 38/40, Motion v8, English seven-slot intrinsic Motion, known
private bytes, uniform Scale, v9 static scalar without cached values. Scale
range is 0–200%; Rotation accepts −360 through +360 degrees. Other versions,
localized labels, shared owners, caches or target animation are refused.
Neither source file changes nor automatic Adobe opens/saves are part of editing.

Example on the [pinned creator shake project](https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092/%E9%9C%87%E5%8B%9501)
with the input copied locally as `shake.prproj`:
```sh
python3 scripts/premiere-motion-scalar-scratch.py edit shake.prproj \
  --scratch VGit-scratch-shake.prproj --clip-id 62 --effect-id 85 --param-id 96 \
  --parameter Scale --expect 100 --set 75 \
  --sha256 f22582eb831505f86da70d0cb078e62e36f17477055ee3b6eb3615a162d527a2
```
Use `verify` in place of `edit` to independently read the same pair. Both
resolve ownership through the clip, component chain, video track and sequence.
Each indexed ownership list on that path must have distinct, unambiguous slot numbers;
a new source digest does not make two references occupying the same slot safe.
The candidate must match the exact expected decompressed byte string, including
all other parameters, private fields, and sibling animation. Recompressing
changes the container bytes. Tests use three distinct creator projects (shake,
mask exercise, progress bar); six actual file edits cover both controls in each.
Run `VGIT_CREATOR_MOTION_ROOT=/path/to/Premiere_materials python3 scripts/test-premiere-motion-scalar-scratch.py -v`.
No claim about Premiere's live graph, save/reopen, or rendered pixels.

**Why the pinned titles are read-only.** This saved creator clip (55, component
chain 65) has two populated titles and one empty title. In both populated titles
the same complete Unicode string occurs twice: inside the source payload and in
the component's plain XML InstanceName. Their font maps have 14 and 5 explicit
indices respectively, with additional shadow-font metadata. Entries are not proof
of 14 or 5 *distinct styles*. The third title cannot take a different string of
the same UTF-16 length because it is empty. Replacing one code unit inside a
run would not establish that the second copy and the payload's BinaryHash metadata
are consistent. The audit therefore refuses all three as offline write targets.
A native authoring/resave pair is needed to characterize which related fields
Premiere updates. A byte-identical payload with *changed* BinaryHash metadata
is now reported as XML drift rather than silently treated as preserved.

**Static Position and Anchor Point.** The same opt-in scratch command also
accepts `--parameter Position` or `--parameter 'Anchor Point'`, with
`--expect x:y --set x:y` in raw saved coordinates, not screen pixels. This
subset only accepts finite plain decimals in [0,1], up to 17 fractional
digits; it does not infer coordinates from sequence or media dimensions.
For the shake example above, choose `--param-id 100 --parameter 'Anchor Point'
--expect 0.5:0.5 --set 0.5:0.125`. That clip's Position **is animated**
and is refused. Do not use this to adjust motion paths.

Only a v3 PointComponentParam with explicit static flag, expected owner and
no cached or animated values is eligible. The entire serialized suffix must
be the fixture-observed `0,0,0,0,0,0,5,4,0,0,0,0`; its semantics are not
guessed or rewritten. After writing, only the coordinate field in decompressed
XML may differ. An unchanged axis retains its original numeric spelling. Tests
exercise five real static edits across three creator projects plus animated,
unexpected suffix/tangent, precision/range and wrong-parameter checks. The
native UI result, coordinate conversion and final pixels are still unverified.

### Discover supported offline scratch edits without guessing IDs
`python3 scripts/premiere-list-scratch-controls.py "/path/to/project.prproj"`
only reads the saved file. JSON lists the owning sequence UID/name, track UID
and index, clip/chain/component/parameter IDs, and raw saved value for controls
that pass their existing writer's checks. Coverage: bounded Motion Scale,
Rotation, Position, Anchor Point; characterized static Opacity; the *exact*
single Exposure and mono Level fixtures supported by their separate experiments.
An unlisted control is not necessarily broken; it is not offered by this scanner.
An empty list is valid. Large scans refuse rather than returning a partial list.

Inspect the file/target and confirm the compressed project SHA-256 independently.
Rerunning with `--reviewed-sha256 DIGEST` adds one **argument array template**
per candidate, not shell code. Replace the scratch filename and desired value
placeholders deliberately. For the pinned Exposure model only +1 to 0 is available.
For mono, values are raw saved scalars, not dB. A stale reviewed hash refuses.
Listing never executes the proposed command, writes a project, or uses Adobe.
The edit operation and independent verification remain separate steps. Testing:
`python3 scripts/test-premiere-list-scratch-controls.py CREATOR_ROOT MODEL_ROOT WORKSPACE_SCRATCH`.

The exact Barbershop Audio lesson also exposes **one track-owned control**:
A2 stereo panner Balance, saved raw value 0.5 (eligible targets 0.25 and 0.75).
This row has `ownerKind: track` and a track UID; there is deliberately no clip
ID or clip slot. Editing and verification use the track-specific writer.
The Color lesson's similar-looking panner, other tracks, and animated Essential
Sound Left controls are not offered. All previously supported clip controls
remain labeled `ownerKind: clip`.
