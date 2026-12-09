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
| **No external Go dependencies** | Nothing to break, nothing to audit. |
| **Testing by running the real product** | Real footage, the real binary, real kill -9, real races, real timings. |

## Status

**Done and verified with the real binary:** timeline engine, merge (100k fuzzed merges), storage, OTIO import/export, media hashing and relinking, proxies, instant playback, HTTP API, the CLI (init, commit, status, log, show, diff, branch, switch, checkout, merge, conflicts, resolve, label, relink, proxies, serve, apply, fsck), and crash, race and wrong-order testing.

**Measured:** commit 13–24 ms; branch and switch ~10 ms; log over 1,005 commits 31 ms; diff of 7,000 items 67 ms; first playable piece 0.22–0.38 s cold, ~0.1 s with proxies, 2 ms cached.

**Backend work left before the frontend, in order:**
1. **Import speed.** 7,000 items take 0.3 s because the JSON is parsed several times. Parse once.
2. **Never crash.** Recover any panic into an error. Guard against rational overflow from odd frame rates.
3. **Media registry races.** Two processes saving at once can lose entries. Merge on save, under a lock.
4. **Windows.** `file:///C:/...` paths, and a real cross-process lock.
5. **Timecode-start media** (e.g. footage starting at 01:00:00:00 without available_range) must play from the right frame.
6. **Transitions** (dissolves) rendered in playback.
7. **`vgit gc`** to cap the render cache and clear old proxies, so disks don't fill.
8. Re-run the torture runs (kill -9, races, wrong order, big timelines) and update the numbers.

**Then:** the frontend (player, version and branch view, "play the change" before/after, conflict decisions).
