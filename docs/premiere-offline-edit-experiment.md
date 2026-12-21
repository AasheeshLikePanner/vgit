# Experimental native saved-project edit: one static opacity value

This separate source-checkout experiment modifies one existing intrinsic Opacity
scalar on one exact clip in a saved v45 .prproj. It leaves the original untouched
and publishes a new sibling file so relative media paths stay in the same
directory. It rejects animated values, cached value layouts, shared references,
changed source digests, and existing outputs. It does not add effects, write
arbitrary parameters or keyframes, merge projects, or replace Adobe rendering.

On an expendable same-directory copy of the py-premiere blend-mode fixture,
source revision fa267d0e381dd6394f7030e5b813871afbcd2a91 (use the source link to
resolve the precise commit, not a changing branch), the witnessed Opacity
object 170 belongs to clip 69. Inspect other saved projects before choosing IDs:
they are local to one exact saved file and are not stable IDs across revisions.

    python3 scripts/premiere-static-opacity.py source.prproj \
      --clip-id 69 --effect-id 170 --expect 100 --set 63.25 \
      --sha256 EXACT_SOURCE_DIGEST --out edited.prproj

The local test re-parsed the copied project and independently compared
uncompressed XML, confirming only the selected scalar changed. Opening or
rendering the edit in Premiere remains unverified. Do not use this prototype
on a sole copy or treat it as a supported native write until a real host
reopens it safely. Modern native files may have different layouts. See the
[public fixture source](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models)
and the [Adobe parameter API](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/componentparam)
for the separate host-side write route.

An optional dry-run planner can classify two lists of explicit edit intents
based on this same saved source. Each JSON file has a base_sha256 string
and an edits array. Each edit has string fields clip_id, effect_id, old,
and new. It writes a plan only, never a project. Exit 2 means unresolved
conflicts; independent edits still appear separately in the plan. IDs do not
imply an interchangeable identity across separately saved projects.

    python3 scripts/premiere-opacity-merge-plan.py source.prproj left.json right.json

To apply a conflict-free plan to one new sibling project, add
`--out merged.prproj`. All requested values must still match the same saved
base. The command validates every target and re-reads every edited value
before atomically publishing a copy. A conflict returns exit 2; no output
is written, including any otherwise independent edits. An existing output
is never replaced. This is limited to exact explicit intents for supported
static Opacity, not arbitrary edited branches or native-host verification.

The fixture test takes the public pinned py-premiere files
`samples/models/minimal/81_blend_modes.prproj` and, optionally,
`samples/models/minimal/09_keyframes.prproj` (actual Git LFS binary contents,
not pointer text). It verifies the fixture hashes before running:

    python3 scripts/test-premiere-opacity-apply.py /path/to/81_blend_modes.prproj \
      --animated-fixture /path/to/09_keyframes.prproj

The test checks the exact decompressed output, unchanged source, ordered
conflict data, stale-base refusal, wrong clip/effect owner refusal, and
refusal to write the keyframed Opacity whose initial value looks static.
Nothing in this test opens Premiere, tests save/reopen, or tests rendered
output.
