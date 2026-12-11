# vgit: what we are building

This is the product definition. `DECISIONS.md` says *how* we chose to build things, `DESIGN.md` says how the review UI looks. This file says **what problem we solve, for whom, and what we build in what order**. When a feature idea is not on this page, it needs a reason to be.

## North star

> **Every saved version of a video project plays instantly and shows exactly what changed. Humans and AI agents work on branches and merge without breaking sync, from any editing app, safely.**

Five promises, each one testable on real footage:

| Promise | What it means in practice | How we know it is true |
| --- | --- | --- |
| **Instant** | Any version plays in under a second and any frame appears in under 100 ms, even for a 3-hour project. | Timed on real media (see the lab below). |
| **Exactly what changed** | The diff is in editing words ("trimmed start of A001, everything after rippled −4 s"), and you can play *before* then *after* of the same moment. | Diff output and play-the-change on every real cut. |
| **Merge without breaking sync** | Linked audio stays with its picture. A merge never silently loses an edit; when two people disagree it gives you a cut that plays and a list of decisions. | 100,000-case merge fuzzer plus conflict tests. |
| **Any editing app** | We read and write OTIO. What we do not understand (effects, color, markers) travels through untouched. | Round-trip equality on mangled and real files. |
| **Safe** | Kill the process at any moment and the repository is intact. We never delete or rewrite footage. | Crash torture and `fsck`. |

Not in the north star, on purpose: editing video, being a nonlinear editor, storing footage, or replacing the editor's own project file. The editor is the working copy. vgit is the history around it.

## Who has this problem

| Person | Their day | What hurts |
| --- | --- | --- |
| **Solo editor** | Saves `final_v7_REAL_final2` copies, exports a cut for a client, gets notes, goes back to "version 4". | No history inside the project. "Go back to before the intro change" means opening old files and guessing. |
| **Editing team** (editor, assistant, colorist, sound) | Hand the project file around. Only one person can safely work at a time. | Parallel work is impossible. Merging two people's changes is done by eye, and sync breaks. |
| **Producer / client** | Waits for an export, watches a whole video again to find what changed. | No way to see *only* what changed, or to comment on the right version. |
| **AI agent as editor** | Asked to "tighten the middle" or "cut for 30 seconds". | Needs a safe place to try edits, a diff a human can review, and a way to be rolled back. A mistake must cost nothing. |
| **Post supervisor** | Owns the deliverable and the audit trail. | Cannot answer "who changed this, when, and why" or reproduce the cut that was approved. |

## The problems, ranked

Each problem is something real people hit, why the usual tools fail at it, and what vgit does. Status is honest: **built**, **partly**, or **not yet**.

### 1. A project has no history people can trust
- **Today:** copies named `final_v7`, autosaves that overwrite, undo that dies when the app closes.
- **Why it stays broken:** project files are app-specific and often binary; plain Git cannot diff or merge them.
- **vgit:** deliberate commits (no auto-commit), branches, labels. Every version is a full, content-addressed snapshot.
- **Status:** built.

### 2. Nobody can see what changed between two cuts
- **Today:** watch both and spot the difference, or read a text diff of timeline JSON that nobody can follow.
- **vgit:** a semantic diff by clip and field, plus "play the change" (the same moment before and after).
- **Status:** built (CLI diff, review UI). Not yet: diff on audio levels, effects and color, because we do not model them.
- **Conflicts are watched, not read:** `vgit preview <id> ours|theirs` renders the disputed moment with either choice without deciding, and the review UI's *Compare both* plays yours then theirs, labelled, with the clip outlined. Tested on real 4K footage.

### 3. Two people cannot edit at once
- **Today:** one person at a time, or export and re-import by hand.
- **vgit:** three-way merge on the timeline structure. Anchored items (linked audio, titles on a clip) move with what they are anchored to. A merge always produces a cut that plays, with each disagreement listed as a decision.
- **Status:** built and fuzzed. Not yet: cherry-pick, rebase, revert as commands.

### 4. Merging breaks audio and video sync
- **Today:** one editor ripples, another trims, and the dialogue is now 12 frames off.
- **vgit:** sync is data, not luck: linked items carry an anchor, and a merge reports a *sync warning* (lost or drifted) with the amount.
- **Status:** built.

### 5. AI agents need a safe way to edit
- **Today:** an agent that edits a project file directly can destroy it; there is nothing to review.
- **vgit:** `vgit apply -branch b -expect <commit>` takes JSON edits against the version the agent *saw*. If anyone moved the branch, it refuses with a distinct exit code (3) so the agent re-reads and retries. 20 racing agents: 1 wins, 19 are told to retry.
- **Status:** built through the CLI, HTTP, and MCP stdio. Agent approval is an opt-in repository policy tied to the current playback.

### 6. Footage is huge and must never be copied per version
- **Today:** Git LFS keeps a full copy per version (100 versions of a 500 MB file is about 50 GB); DVC slows down as it checksums.
- **vgit:** footage lives outside the repo, referenced by content hash. A version costs kilobytes. Hashing is cached by path, size and modified time, so unchanged files are never re-read.
- **Status:** built. Open question: a full hash of a 100 GB file takes minutes on first sight (see "Open questions").

### 7. Media relink hell
- **Today:** open a project on another machine and everything is offline.
- **vgit:** media is identified by content, so it can be found anywhere. `vgit relink <folder>` finds moved footage by content, including footage this machine has never registered (a fresh clone). `vgit media` lists what is online, offline or unreadable, with codec, size and proxy state.
- **Status:** built.

### 8. Playing a version means exporting it
- **Today:** render, wait, watch.
- **vgit:** versions play from cached 2-second pieces, rendered on demand and cached by content. Long sources get proxy *windows* so a 10-second cut of a 3-hour file never builds a 3-hour proxy. `vgit frame` and `vgit render` do the same from the command line.
- **Status:** built. Renders cuts, layers, dissolves, OTIO speed changes, reverse and freeze frames (frame-exact: every output frame checked), and DaVinci Resolve's clip Transform, opacity and volume with keyframes and eases (placement within a pixel of Resolve's measured renders). Not yet: crop, anchor point, Dynamic Zoom, blend modes, color grades.

### 9. Review lives outside the version
- **Today:** notes arrive in email or a review tool, detached from the exact cut.
- **vgit:** versions have stable names (hash, branch, label), so a comment can be anchored to *version + time*.
- **Status:** not yet. This is the next product feature, not infrastructure.

### 10. Round trips between apps lose things
- **Today:** Premiere → Resolve → Final Cut through XML/AAF drops effects, markers and metadata.
- **vgit:** reads OTIO, keeps every field it does not understand and writes it back unchanged; times that are not on a frame grid are snapped exactly (never lossily).
- **Status:** built for OTIO, and proven on the 13 sample timelines the OpenTimelineIO project ships (a Premiere timeline, a DaVinci Resolve timeline with 170 effects, nested sequences): every one round-trips with no change, kept as a regression test. Not yet: EDL, FCPXML, AAF import/export.

### 11. Odd real-world media
- **Today:** phone video is rotated by metadata, broadcast is interlaced, NTSC DVD is anamorphic, cameras shoot variable frame rate, 5.1 and 8-channel audio, 4K ProRes, 3-hour recordings, files with non-ASCII names, truncated files from a dead card.
- **vgit:** probes all of it (`vgit media`), renders it correctly (rotation, deinterlace, pixel aspect), flags broken files as unreadable instead of crashing, and holds a last frame when handles run out.
- **Status:** mostly built; each item above is tested on a real file (see the lab).

### 12. Trust, crashes and slow disks
- **Today:** a crash mid-save corrupts the project; a full disk fails halfway.
- **vgit:** write-then-rename everywhere, a lock across processes, `fsck`, `gc` with a safety grace period that can never race a commit, and `vgit doctor` to catch a missing ffmpeg or a full disk before anything starts.
- **Status:** built. 129 commits killed mid-write, repository clean after each.

### 13. Scale
- **Today:** thousands of clips and hours of source make tools crawl.
- **vgit:** status 0.1 s on 7,000 items, 5 ms on a repository of 1,047 commits, a 1,500-clip timeline scrolls at 60 fps in the review UI.
- **Status:** built and measured. Not yet measured: a multi-GB single source on a slow network drive.

### 14. A deliverable cannot be reproduced
- **Today:** "the approved cut" is a file someone exported; the project that made it has moved on.
- **vgit:** a render is a pure function of a commit (render cache is keyed by content). `vgit render <rev>` reproduces any version.
- **Status:** built for what we render. Gap: effects we do not render are not in the output.

## What we build, by area

### The engine (the product)
| Feature | Status |
| --- | --- |
| Semantic commit, diff, three-way merge on timelines | built |
| Branches, labels, `rev~N` revisions | built |
| Conflicts as decisions, `resolve ours/theirs/base` | built |
| Sync anchors and sync warnings | built |
| Crash-safe store, locks, `fsck`, `gc` | built |
| OTIO read/write, unknown fields preserved | built |
| Agent edits (`apply`, optimistic concurrency) | built |
| Revert and cherry-pick (Undo and Take) | built |
| Rebase | **not yet** |
| Blame (who last changed this clip) and per-clip history | built |
| Other formats: EDL, FCPXML, AAF | **not yet** |
| Audio levels, effects, color in the model and the diff | **not yet** |

### The CLI (what we focus on now)
Built: `init status commit log show diff branch switch checkout merge conflicts resolve label relink proxies serve fsck gc apply` and, new: **`media`**, **`frame`**, **`render`**, **`doctor`**.

`vgit verify` checks footage and archived app renders. `vgit clone`, `push`, and `pull` transfer timeline objects, refs, and archived app renders through shared folders or authenticated HTTPS. Push and pull only advance branches when the destination history is already part of the source. To merge diverged work, receive it into a separate branch. Each hosted instance serves one repository and has editor and viewer accounts. Original footage stays in its source storage and can be relinked by content.

The CLI also has `vgit blame <id>`, `vgit log --item <id>`, and `--stat` for status and diff.

Planned (small, high value):
- `vgit render --preset` (size, codec) and a progress bar on a terminal.

### Review (the second product surface)
Built: review UI in the binary (play, scrub, history, diff, play-the-change, merge, conflict decisions).
Review version adds frame notes, approval of a specific playback state, and links that open an exact version and frame. Review activity travels through shared-folder sync.

### Agents
Built: `apply` with optimistic concurrency, JSON output on every read command.
MCP supports reading versions, comparing changes, viewing frames, and editing proposal branches. The optional review policy checks approval when agent work enters an editor branch.

## The real-media lab (how we test)

Rule: **no mocks, no synthetic stand-ins for the thing under test.** Every test runs the real `vgit` binary on real encoded media made by ffmpeg. `scripts/realmedia/gen.sh` builds the set; `scripts/realmedia/mkotio.py` builds cuts from it.

| File | Why it is hard | Verified |
| --- | --- | --- |
| 3-hour H.264 (500 MB) | seek into hour 2:59, piece count, proxy size | yes: frames 0.04–0.26 s; windowed proxies; render of the end of the file |
| 4K ProRes 422 HQ (775 MB, 10-bit) | byte volume, heavy decode | yes |
| 4K HEVC 10-bit | slow decode | yes (1.5 s first frame without proxy) |
| Phone video with rotation metadata | picture must stand upright | yes |
| Interlaced 1080i (TFF) | combing without deinterlace | yes |
| Anamorphic NTSC (SAR 32:27) | squashed picture if SAR is ignored | yes |
| Variable frame rate, 120 fps, 59.94 fps | frame timing | yes |
| 5.1 AC-3 and 7.1 AAC, mono Opus, 96 kHz FLAC, 24-bit WAV (10 min) | channel layouts, sample rates, audio-only | yes (probe, render) |
| One-frame video, PNG still | zero duration | yes |
| Unicode file name with emoji | path handling | yes |
| Truncated file, random bytes named `.mov` | must report, not crash | yes (`UNREADABLE`) |
| Source with a 01:00:00:00 start timecode, drop-frame | wrong second plays | yes (earlier work) |

### What the lab has already found (and fixed)
1. **Whole-file proxies explode for long sources.** A 3-hour 360p file (500 MB) would build a 3.6 GB all-intra proxy, plus 2 GB of WAV, and a 10-second cut triggered it. Fix: proxy *windows* (3 minutes, on demand) for sources over 10 minutes.
2. **One-shot commands leaked background ffmpeg.** `vgit frame` started a proxy build and exited; the ffmpeg finished and its file was never renamed, leaving `.part` files. Fix: background builds only inside `serve`; `gc` sweeps stale `.part` files.
3. **Anamorphic and interlaced footage looked wrong** (pixel aspect ignored, no deinterlace). Fix: normalize before scaling.
4. **Exported audio drifted** by about 27 ms per 2-second piece (AAC padding stacked up): 2.5 minutes over a 3-hour cut. Fix: the join uses each piece's exact duration; 450 of 450 frames and audio within one AAC frame.
5. **Probing was too thin** to explain problems: now records codec, pixel format, pixel aspect, field order, channels, sample rate, rotation.

### Known issues (not fixed yet)
- Resolve settings not yet drawn: Dynamic Zoom (enabled in 2 of 154 real uses), composite blend modes, pitch/yaw, lens correction; color grades need the editing app.
- A stopped server leaves its half-built proxy until `vgit gc` sweeps it (after an hour).

### Fixed since the first lab run
- Ranged `vgit render -from -to` was one frame short: now frame-exact, sound exactly as long (end-to-end test decodes every frame).
- Only the first audio stream of a file was heard: every stream (one per camera microphone) is now mixed in renders and proxies.
- Pictures with transparency (title PNGs, ProRes 4444) were flattened onto black: they now composite.
- Layers fully hidden under an opaque one were still decoded: skipped now (a real Resolve timeline rendered 27x faster, identical output).
- Replace edits stacked up in merges: both sides swapping the same title graphic kept both titles, with no conflict. A clip with new media in the same slot is now the same clip, so two different swaps become a conflict.
- Adding a music track muted every shot's own sound. A shot now goes quiet only when its own recording is on a sound track in sync (linked sound, J and L cuts).
- Two versions differing only in a grade shared one app render. A clip's effects now count toward the piece fingerprint.
- Renders could hang forever (about 1 run in 160 under load, an FFmpeg scheduler deadlock on generated inputs). Black, silence and offline slates are made inside the filter graph now: 600 of 600 runs, identical output.
- Renders on FFmpeg 6 dropped the last frame of every piece (317 of 324 frames on the hosted benchmark). Fixed and checked on every hosted run.

## Decisions made
1. **Hashing huge files: sampled id plus a background full check.** New footage is identified by its size plus 32 evenly spaced 1 MiB blocks (`s1:` ids), so a 100 GB file costs a 32 MiB read, not a full pass (a full pass is about 1 minute on an SSD, 15 minutes on a NAS, hours over the internet). `vgit media -verify` and `vgit serve` later hash every byte once and report any two different files that sampling took for one. Old `sha256:` ids keep working.
2. **Target apps:** DaVinci Resolve, Premiere Pro, Cardboard, After Effects. Order of work: Resolve (native OTIO), Premiere (FCP XML), Cardboard (needs their integration surface), After Effects last (compositions are a different data model, close to Cardboard's hard problem #7).
3. **Render everything people see.** vgit renders everything the timeline data carries (layers, audio tracks, opacity, transforms, speed, audio levels, transitions, LUT files, basic titles). What only the editing app can draw (its color grades, third-party effects) the app renders itself, for just the ranges the diff says changed, and vgit stores those renders with the version.
4. **Local first, cloud next, same engine.** Footage in the cloud cannot play instantly from the original: a real 10.9 GB 4K file read over a 7 Mbit/s line took 6 s to probe and 7–9 s per frame. So proxies and 2-second pieces are made next to the footage (your machine locally, a worker next to the bucket in the cloud) and only those small pieces travel. Cloudflare R2 (10 GB free, no download fees) is the first cloud target.
5. **Conflicts are shown, not listed.** An editor sees both versions of the disputed moment play, with the clip in question highlighted, and picks one with a click.

## Open questions
1. **Hosted transport.** Shared folders support the clone, push, and pull workflow. A hosted service and access controls are still open.
2. **Cardboard integration.** Their timeline format and plugin surface are not public; we need their docs or a contact.

## Non-goals
- A video editor, a transcoder, or a DAM. vgit does not store footage.
- A replacement for the editor's project file. We version the OTIO export; the app stays the source of truth for effects it owns.
- Auto-commit. A version is a deliberate act.
- Our own cloud, until the remote model above is decided.

## Order of work

1. **Now: harden the CLI on real media** (this document's lab). Finish: multi-audio-track support, ranged-render accuracy, a Go end-to-end test that runs the lab and checks pixels, durations and frame counts, `vgit verify`.
2. **History commands.** Undo, Take, clip history, and blame are implemented.
3. **Then: formats and fidelity** (EDL/FCPXML, audio levels in the model and diff).
4. **Review and agents.** Frame notes, approval, and version links are implemented. MCP and the opt-in agent merge policy are implemented.
5. **Remote collaboration.** Shared-folder sync is implemented. A hosted transport is still open.

## How to judge a change against this file
Ask: *does it make a version play faster, show more exactly what changed, merge more safely, work with more apps, or lose less when something goes wrong?* If not, it is not on the path to the north star.
