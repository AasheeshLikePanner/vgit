# vgit: what we are building, and every decision behind it

## What we are building

Git for video edits. This answers Cardboard's Hard Problem #10, "Version Control".

**North star:** every version you save can be played instantly and shows exactly what changed. People and AI agents try ideas on separate branches and merge the good ones without breaking sync, from any editing app, safely.

**Who uses it**
- **Editors.** They keep working in Resolve, Premiere, FCP or Avid. vgit sits beside the app and never replaces it.
- **AI agents.** They edit through a JSON API on their own branches, and they can never overwrite a person's work.
- **Reviewers and clients.** They play any version or branch in a browser and see what changed (the frontend comes after the backend).

**What it is not:** a cloud drive for footage, an editor, or an auto-save.

## Product decisions

| Decision | Why | Rejected |
|---|---|---|
| **The editing app is the working copy.** vgit reads and writes `.otio` (OpenTimelineIO). | Editors won't switch apps. OTIO is the one interchange format Resolve, Premiere (adapter), FCP (otio-fcpx) and Avid can all reach. | A vgit editor (nobody switches); per-app plugins first (five integrations before one works). |
| **Commits are deliberate.** Nothing saves automatically. | You asked for this: a version is a decision, and auto-commits bury the real versions in noise. | Auto-save or checkpoints. "Checkpoint" was dropped as confusing. |
| **Three concepts only: commit, branch, label.** | Editors already understand "save a version", "try an idea", "name the one the client saw". | Tags vs releases vs stashes vs checkpoints. |
| **Commit messages are written for you if you skip them.** Example: "trimmed out 1 (net -0.92s)". | Editors don't write commit messages, but history still has to be readable. | Requiring a message. |
| **Conflicts are data, not a broken file.** A merge always commits a cut that plays, using your side's choices, plus a list of decisions. | A video can't contain `<<<<<<<` markers. You still need to play the merged cut to decide. | Refusing to merge until resolved; markers. |
| **The app's file always wins over vgit's memory.** | If the editor moved a clip, the file is the truth. Trusting stale metadata would silently undo their work. | Trusting the stored anchors and ids. |
| **Agents edit against the commit they read, with compare-and-swap.** | Many agents plus people on one branch must never lose an edit. A loser gets "stale" (exit 3 / HTTP 409) and retries. | Locks (deadlocks, stale locks); last write wins (lost work). |
| **Footage is never copied.** It's identified by the SHA-256 of its bytes. | Footage is terabytes. Content IDs make a moved drive fixable (`relink`) and make a re-rendered file count as a different file. | Copying media into the repo; identifying media by path (breaks on every drive rename). |
| **Instant playback without exporting.** | "Played instantly" is the north star. Rendering a whole cut per version takes minutes. | Full render per commit; requiring the editing app to play versions. |

## Timeline model decisions

| Decision | Why | Rejected |
|---|---|---|
| **Exact rational time** (`Rat{N,D}`, e.g. `24000/1001`). Overflow becomes an error, never a wrap. | Floats drift: 23.976 × 100,000 frames is off by frames. vedit uses f64 and drifts. | float64 seconds; integer frames (breaks with mixed frame rates). |
| **A storyline of IDs; positions are derived from durations.** | Ripple is automatic: trim one clip and everything after moves, with one cell changed. That makes merges small and correct. | Absolute start times per clip (vit does this, so one trim becomes N changes and conflicts). |
| **Anchors** (FCP-style connected clips): an item sits at a source frame of a storyline clip, on a lane. | B-roll, titles, sound effects and sync audio stay on their word or moment through any ripple, including across merges. | Track-based placement (sync breaks on every ripple). |
| **Floating items** have no parent and an absolute time, e.g. a music bed. | Music spans many clips and must not jump when one clip is trimmed. | Forcing everything to anchor. |
| **Import anchor rules:** same media and same source moment as the clip under it means *linked*; fits inside one clip means *inferred*; spans clips or sits past the end means *floating*. | This matches what editors mean without asking them. A music bed floats and sync audio stays linked. | Asking the user; anchoring everything to the clip under its start. |
| **Unknown OTIO fields go into `props.otio.*` and are written back.** | Lossless round trips. Resolve markers, colors and effects survive even though vgit doesn't model them. | Dropping what we don't understand. |
| **IDs travel in `metadata.vgit.id`.** If an app drops metadata, clips are matched back by media + exact range, then by overlap. A duplicated clip gets a new ID. | Some apps strip custom metadata, and copy-paste duplicates it. Identity must survive both. | Name matching (names repeat); trusting duplicated IDs. |
| **Edits are all-or-nothing.** `Apply` works on a clone and validates at the end. | An agent's batch either lands whole or not at all. Half-applied edits corrupt cuts. | Applying edits one by one in place. |

## Merge decisions

| Decision | Why | Rejected |
|---|---|---|
| **Cell-level three-way merge** (Dolt-style). Each field (in, out, name, media, anchor, each prop) is its own cell. | A head trim and a tail trim of one clip merge cleanly. vedit conflicts on whole tracks. | Track-level or clip-level conflicts; asking an LLM to merge (vit uses Gemini, which isn't deterministic). |
| **Storyline order merged with LIS move detection.** Concurrent inserts at the same point go ours-then-theirs, never interleaved (Fugue-style). | Two people inserting runs of shots at one spot get two intact sequences, not a shuffle. | Naive list merge. |
| **Conflict kinds:** same_cell, delete_vs_modify, divergent_move, orphan, anchor_out_of_range, invalid_combination, meta. | Each is a real editorial decision with a clear ours/theirs/base choice. invalid_combination catches "both trims together leave nothing". | One generic "conflict". |
| **Sync warnings for floating items** when a merge moves the picture under them. | A music hit lined up with a cut can drift without being a conflict, and the editor has to know. | Silently allowing drift; making it a conflict. |
| **No new merge on top of unresolved conflicts.** | Stacked provisional choices become impossible to reason about. | Allowing it. |
| **Resolve is atomic and self-repairing.** It works on a clone, reconciles storyline and anchors, then validates. | Any resolution choice must leave a valid, playable timeline. | Mutating in place. |

## Storage decisions

| Decision | Why | Rejected |
|---|---|---|
| **Content-addressed objects** (SHA-256, gzip), verified on every read. | Dedup is free. Corruption is detected, never served. | A database (one more thing to break); unverified files. |
| **Tree = meta + storyline + 256 buckets keyed by hash(item id).** | A one-clip edit writes 2 small objects, not the whole timeline: KB per commit. | One JSON blob per commit (MBs per commit on a feature). |
| **Atomic writes** (temp file, fsync, rename), **flock**, **compare-and-swap refs.** | Survives kill -9 at any point (tested 200 times). Two processes can never both move a branch from the same commit. | Plain writes; trusting single-process use. |
| **commits.idx**: an append-only cache of commits, checked by hash, rebuildable. | Log over 1,000+ commits in ~30 ms without opening thousands of files. A torn line after a crash is ignored. | Walking objects for every log. |
| **Refs are files under `refs/heads` and `refs/labels`, with strict name rules.** | Simple, inspectable, no path traversal (`../` rejected). | Packed refs (not needed yet). |
| **`checkout` refuses to overwrite a file holding work that isn't in any reachable version.** | Never destroy an editor's unsaved work. `-force` is explicit. | Always overwrite; refusing whenever vgit didn't write the file (too strict, so we fixed it). |

## Playback decisions

| Decision | Why | Rejected |
|---|---|---|
| **Proxies:** 540p H.264 with every frame a keyframe, plus a WAV. | Any frame decodes instantly and seeking is exact. 540p is enough to judge an edit. | Playing camera originals (long-GOP seeks are slow); ProRes proxies (huge). |
| **2-second pieces rendered on demand** by one ffmpeg filter graph (black base, overlaid lanes, mixed audio), **cached by a hash of their contents.** | First piece in about 0.1–0.4 s. Versions that share a stretch share its pieces. | Rendering the whole cut; a custom compositor (months of work). |
| **Pieces are MPEG-TS in an HLS playlist.** | Any player or browser (via hls.js) streams it with no custom player. | A custom streaming protocol. |
| **Until a proxy exists, play from the original file while the proxy builds in the background.** | First play never waits minutes for proxies. | Blocking on proxies. |
| **Offline footage plays from its proxy, else as a red slate.** | Never crash and never go silently black: the editor sees what's missing. | Failing the render. |
| **One render per piece no matter how many viewers wait; ffmpeg is killed when the last viewer leaves.** | No duplicate work, no orphaned processes (tested). | One ffmpeg per request. |

## Safety decisions (server)

- Localhost only by default. Foreign `Host` headers are rejected (DNS rebinding) and non-JSON POSTs are rejected (browser CSRF). An optional `VGIT_TOKEN` bearer token is supported.
- Stale agent edits get HTTP 409 so agents know to re-read and retry.

## Tech decisions

| Decision | Why |
|---|---|
| **Go**, a single static binary | Fast, easy to ship to editors on macOS, Windows and Linux, strong concurrency for rendering. |
| **ffmpeg** for every media operation | It's already on most editors' machines. It does proxies, probing and compositing. |
| **Use the official Go SDK for MCP** | The SDK handles protocol negotiation, transport, and tool discovery. Timeline, storage, and playback continue to use the standard library. |
| **Testing by running the real product** | Real footage, the real binary, real kill -9, real races, real timings. |

## Status

**Backend done and verified with the real binary:** timeline engine, merge (100k fuzzed merges), storage, OTIO import/export, media hashing and relinking, proxies, instant playback with dissolves and timecode, the HTTP API, and every CLI command (init, commit, status, log, show, diff, branch, switch, checkout, merge, conflicts, resolve, label, relink, proxies, serve, apply, fsck, gc).

**Hardening pass, all checked with the real binary:**
- **Speed:** the OTIO import parses once, and trees are cached. A 7,000-item commit dropped from 0.29 s to 0.12 s, and `show` from 0.26 s to 0.02 s.
- **Never crash:** a panic becomes an error everywhere. 300 mangled cuts gave 0 crashes and exact round trips. Junk HTTP requests get a clean 4xx.
- **Exact time at any frame rate:** 128-bit comparison, a flick grid for non-frame times, and the clip's own rate carried in metadata.
- **Commit index bug:** entries had no newlines, so short hashes from `log` couldn't be used and `log` took the slow path. Fixed, existing indexes still load, and a lost index heals itself.
- **Media registry race:** merged on save under the repo lock. 20 racing processes keep all 20 entries (5 before).
- **Windows:** `file:///C:/` and UNC paths, and a `LockFileEx` lock. Builds, not yet run on Windows.
- **Timecode:** fixed a sign bug that made Resolve cuts of TC-stamped footage start in the wrong place. Start timecode is probed, including drop-frame.
- **Dissolves:** rendered across piece boundaries with an audio crossfade. Clamped to the handles that exist; when a clip runs out of handle, its last frame is held.
- **`vgit gc`:** LRU playback cache, unused proxies, and unreachable objects after a grace period (10 minutes minimum, so it can't race a commit). `serve` trims its cache on its own.
- **Render cache is versioned,** so a renderer change can never serve stale pieces.

**Measured:** status, show and diff in 5–8 ms. Commit 13–24 ms. 7,000 items: commit 0.12 s, diff 30 ms. Log over 1,047 commits 8 ms. First playable piece 0.1–0.4 s, cached 1 ms, frame 0.08 s.

**Next:** the frontend (player, version and branch view, "play the change" before/after, conflict decisions).

## Rendering the editor's clip settings (Resolve Transform, Composite, Volume)

**Decision:** vgit renders DaVinci Resolve's clip Transform (zoom X/Y, pan, tilt, rotation), Composite opacity and clip volume from its OTIO export, with keyframes and Bezier eases, so a version plays as the editor saw it, not as a bare cut.

**Where the numbers come from:** Resolve does not document what these values mean. We use the measurements published by the open-source vidcut project (MIT, github.com/oittaa/vidcut, `docs/gotchas.md`, "Resolve's OTIO files"), taken from Resolve Studio 21.1/21.2 stills and Deliver renders: zoom 1 = the picture fitted to the frame; pan in picture widths to the right; tilt in picture heights up; rotation in degrees counter-clockwise about the middle; opacity 0..100; volume in dB; a keyframe's number counts timeline frames from the clip's first frame; an ease is a Bezier handle `[frames, value]`.

**How we know we match:** a white 1920x1080 picture is rendered with each setting and its box is measured in the output (TestResolveLookPlacement): zoom 0.5, pan/tilt, a 90-degree turn, linear and eased zoom keyframes land within a pixel of the measured Resolve positions; opacity 50 gives half brightness; -6 dB gives -6.00 dB.

**Not yet:** a non-default anchor point, flips, crop, Dynamic Zoom, composite modes other than Normal, pitch/yaw, and color grades (Resolve does not export grades in OTIO; the editing app must render those itself, see PRODUCT.md).

**Rejected:** guessing the units from one sample file. A wrong guess renders confidently wrong pictures, which is worse than rendering none.

## The editing app renders what only it can draw (app renders)

**Decision:** vgit does not imitate app effects. It draws what every app means the same way and that is stored as plain numbers (cuts, layers, placement, speed, fades, volume). For everything else (color grades, plugins, motion graphics, which differ per app and often never leave the app at all; Resolve does not even export its grades in OTIO) the editing app renders, and attaches its render to the version: `vgit attach [version] app.mov -from t`. Playback, `vgit render` and the review UI then play the app's frames for every piece the render covers, and vgit's own render only where there is none yet.

**Reuse and history:** Each version owns its render manifest. A new version can inherit attached pieces from its first parent when the piece content and native render state are unchanged. Attaching different frames to an already attached piece requires a new version. Repeating the same attachment is safe.

**Plugin contract:** Pass `vgit save -app-state <fingerprint>` with a stable fingerprint of native settings and dependencies that can affect rendering outside OTIO. A new fingerprint makes a save possible without a timeline change and conservatively requires new renders for all pieces. Then use `vgit changed <commit> -json`, render the returned ranges, and attach them using the same commit hash. A merge can carry a one-sided state change. Independent opaque state changes require reconciliation in the editor.

**Measured:** a black-and-white "grade" standing in for the app, on real 4K footage. After attaching, all 408 frames play from the app's render. After the last shot starts a second later, `vgit changed` lists 12.0-16.0 s only, and playback is the app's frames for 0-12 s and vgit's for 12-16 s. Attaching the app's render of those 4 s makes all 384 frames the app's.

**Caching:** a piece's URL carries its hash (`/api/play/<commit>/<i>.mp4?h=...`), and a stale requested hash returns HTTP 409 so the client can reload the manifest.
