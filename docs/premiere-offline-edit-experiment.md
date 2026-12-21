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
