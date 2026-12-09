# vgit

Version control for video edits. Every version you save can be played instantly and shows exactly what changed. People and AI agents try ideas on separate branches and merge the good ones without breaking sync, from any editing app.

Your editing app (Resolve, Premiere, FCP, Avid via OTIO) stays the working copy. You export the timeline as `.otio`, and vgit does the rest. Footage is never copied: it is identified by the SHA-256 of its bytes.

```bash
vgit init cut.otio            # remember the file your app exports
vgit commit -m "rough cut"    # save a version (a message is written for you if you skip -m)
vgit switch -c tighter        # try an idea on a branch
vgit status                   # "trimmed end of A001, everything after rippled -0.92s"
vgit merge agent/music        # bring in an agent's branch
vgit checkout HEAD            # write the merged cut back for your app
vgit serve                    # play any version: /api/play/<rev>/index.m3u8
```

## What makes it different

- **Time is exact.** Rational time (`24000/1001`, not `23.976`), so a frame never drifts.
- **Ripple is free.** Positions come from durations, so trimming one clip moves everything after it without an edit per clip.
- **Sync survives merges.** B-roll, titles, sound effects and sync audio are *anchored* to a source frame of the clip under them. If one branch removes a pause and another adds a sound effect on a word, the merged sound effect still lands on the word. Floating items, like a music bed, get a sync warning when a merge moves the picture under them.
- **Merges are cell-level.** A trim of a clip's head and a trim of its tail merge cleanly. Two different trims of the same edge become a conflict.
- **Conflicts are data, not a broken file.** A merge with conflicts still commits a cut that plays, using your side's choices, and lists each decision for `vgit resolve <id> ours|theirs|base`.
- **The app's file always wins.** An anchor is trusted only if it reproduces where the app actually put the clip. If an app drops vgit's metadata, clips are matched back by media and source range. A clip duplicated with its metadata gets a new id. A file re-rendered under the same name counts as new media.
- **Agents can't clobber each other.** Every branch move is a compare-and-swap. An agent applies edits against the commit it read (`vgit apply -expect`, or `POST /api/apply`). If someone moved the branch first, it gets exit code 3 or HTTP 409 and retries.
- **Nothing unsaved gets overwritten.** `checkout` refuses to overwrite an `.otio` file holding work that isn't in any reachable version.
- **Instant playback with no export.** Each version is cut into 2 s pieces, each rendered on demand by one ffmpeg graph from all-intra 540p proxies and cached by content. Two versions that share a stretch of edit share its pieces. Offline footage plays from its proxy, or as a red slate.

## Measured

These numbers are from real runs of the `vgit` binary on an Apple-silicon laptop (10 cores). They aren't microbenchmarks.

| | |
|---|---|
| commit, typical timeline (8 items, 1080p footage) | 13–24 ms per process, fsync included |
| commit / status, 7,000 items, 66 min, 3.4 MB `.otio` | 0.28 s (mostly parsing the app's JSON) |
| diff on that 7,000-item timeline | 67 ms |
| branch / switch | 8–10 ms |
| log, 1,005 commits / latest 20 | 31 ms / 6 ms |
| fsck, 1,005 commits, every object hash-checked | 0.29 s |
| storage per commit after the first | 3 small objects (one 4 KB block each on disk) |
| first playable piece, 1080p source, no proxy yet | 0.22–0.38 s |
| piece once proxies are built / cached piece | ~0.10 s / 2 ms |
| single frame (scrubbing) | 0.03 s with proxies, 0.17 s cold |

## Tested

- **Merge fuzzer:** 100,000 random three-way merges, checked for identity, idempotence, validity, determinism, no lost edits, preserved order, anchored sync, sync warnings against brute force, order-independence, and "every resolution leaves a valid timeline". (`VGIT_FUZZ=100000 go test ./timeline`)
- **Crash safety:** 200 commits killed with SIGKILL at random points. Afterwards `vgit fsck` is clean, the history is intact, and stale temp files get swept.
- **Races:** 20 agent processes apply from the same commit at once. Exactly 1 wins and 19 get "stale". Nothing is lost.
- **Playback is frame-accurate:** every frame of the source encodes its frame number in its brightness. Rendered pieces are checked frame by frame across piece boundaries and overlays.
- **OTIO:** round trips are exact (fuzzed), unknown Resolve fields are kept, random byte corruption of input never panics, and `.otio` files from apps that drop metadata still match.
- **End to end with the real binary:** an editor commits, an agent works on a branch, a stale agent is refused, the editor ripples in the app, the merge stays in sync, a conflict is resolved, checkout refuses to clobber, a moved drive is relinked by content, and playback works over HTTP.

`go test ./...` runs all of it. Tests that need ffmpeg skip if it isn't installed.

## Honest limits

- The preview renders cuts only: transitions, speed changes, effects and color are kept in the file but not rendered.
- Audio plays from audio lanes. Video lanes contribute audio only when the timeline has no audio lanes.
- A 7,000-item timeline takes about 0.3 s to commit because Go's stdlib JSON parses the app's export. A faster parser is the fix if that matters.
- Windows uses an in-process lock, not a cross-process one.
- The media registry is one JSON file. That's fine to about 100k files.

## HTTP API (`vgit serve`)

The server is localhost-only by default. It rejects foreign `Host` headers and non-JSON POSTs, and accepts an optional `VGIT_TOKEN` bearer token.

`GET /api/status`, `/api/branches`, `/api/log?rev=&n=`, `/api/timeline?rev=`, `/api/diff?a=&b=` (changes plus before/after time regions for "play the change"), `/api/play/{rev}/index.m3u8`, `/api/play/{commit}/{i}.ts`, `/api/frame/{rev}?t=seconds`
`POST /api/apply {branch, expect, edits, message}`, `/api/merge {from, into}`, `/api/resolve {branch, id, choice}`, `/api/branch {name, from}`

## Build

```bash
go build -o vgit ./cmd/vgit    # needs Go 1.22+, and ffmpeg/ffprobe for proxies and playback
```

`RESEARCH.md` holds the design notes and prior art.
