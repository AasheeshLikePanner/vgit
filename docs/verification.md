# vgit verification

The current release publishes the timeline comparison UI, a live-app walkthrough, and the original *Tears of Steel* credits. The CLI can merge the tested concurrent edits without losing either one. Repeated cloud scrubs are fast. First visits to uncached cloud frames and editable effects across editors still need work.

## CLI reliability

| Check | Evidence |
| --- | --- |
| Out-of-order delivery and concurrent writes | Ten runs of the CLI test started two pushes from the same base. One push won each time. The second edit came in on a separate branch, both edits survived the merge, and replaying the first push after that merge could not move the shared branch backward. The test checks the final tip and runs `vgit fsck`. |
| Merge behavior | 100,000 generated three-way merges passed. The tests cover ordered insertions, competing moves, deletion versus modification, ripple and sync, and validity after conflict resolution. |
| Process interruption | A separate local check attempted 80 CLI updates and sent SIGKILL to 60 processes still running. The 20 surviving updates formed a contiguous history with the base commit. `vgit fsck` verified all 21 commits. The interruption timing varies, so this check does not cover every write boundary. |
| Large local media | A six-second cut referenced three distant sections of the 2.53 GB, 4096×2160 *Chimera* source. Saving took 0.08 s, three first frame requests took 0.49–0.83 s each, and a full media hash took 1.37 s on the local Mac. `vgit fsck` passed. |
| Large timeline | A 7,000-clip stress timeline referenced the same 2.53 GB footage. On the Apple M4, the initial save took 1.18 s. Across seven runs, median branch creation was 9.5 ms, edited save 123 ms, comparison 44 ms, and conflicting merge 110 ms. The conflict preview had 36 decoded frames and took 1.02 s on the first request and 112 ms median on three repeats. The 3,500-piece playback manifest took 35 ms median over seven requests. `vgit fsck` verified all 17 commits and 10 versions. |
| Cloud merge and undo | The hosted job used both Netflix S3 source files and FFmpeg 6.1.1. The merged cut and the cut after undo each decoded to 324 frames. Undo restored the editor’s saved timeline with zero conflicts. [Release run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48812164454) |
| Incorrect cloud byte range | A test origin returned four bytes from the wrong offset in a `206 Partial Content` response. vgit rejected the response and cached the correct bytes when the origin recovered. |
| Replaced cloud footage | I swapped two playable *Tears of Steel* files behind one HTTP URL at the same byte length. The replacement acquired its own media ID and cache. The running review server kept the cached old frame byte-identical, decoded the replacement on the new version, and marked an uncached old frame unavailable. `vgit fsck` verified both versions. |

```bash
go test -race -count=1 ./...
VGIT_FUZZ=100000 go test -count=1 ./timeline
go test -count=10 -run '^TestConcurrentPushAndDelayedUpdate$' ./e2e
```

The cloud and large-file benchmark scripts require an empty scratch directory. Both refuse a nonempty directory and preserve its files.

## Cloud review

The controlled fresh-cache A/B run on the Netflix S3 originals measured **2.62 s → 2.37 s** median for first visits and **6.48 s → 4.03 s** at the slowest position. All eight JPEGs matched byte for byte in four trials. This run discarded S3 bytes cached during import and rejected frames served from prepared playback pieces. [Controlled raw measurements](cloud-benchmark.md#scrubbing-in-chrome) · [Public run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48857342084)

A public Chrome run scrubbed eight positions on a 56-second mixed-rate cut. With a fresh cache and no explicit preparation, first visits took **2.62 s median** (4.49 s maximum). Repeat visits took **18.5 ms median**. Releasing a drag on a ninth position showed the exact still in **1.00 s**, and the playable piece decoded in **3.72 s**. The comparison for the new seek path used 14 actual 4K frames. Each JPEG was byte-identical to the output with FFmpeg packet probing enabled. [Unprepared run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48851640383)

Preparing 28 playback pieces from public Netflix S3 footage took **92.92 s**. In a fresh Chrome session, first visits took **77 ms median** (88 ms maximum), and drag release showed the exact picture and decoded the playable piece in **69 ms**. Every measured first visit retrieved a frame from a prepared playback piece. A local end-to-end check also decoded prepared frames across a piece boundary after the original footage was removed from its registered path. [Prepared run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48815624103)

Before the proxy change, the previous hosted run measured an 8.26 s cold median and a 4.58 s drag release. The first hosted run after disabling automatic cloud proxies measured 5.49 s cold and 2.60 s on release. These runs used the same footage and browser journey. The runner and connection can vary between runs. [Before disabling automatic proxies](https://github.com/AasheeshLikePanner/vgit/actions/runs/48743831696) · [After disabling automatic proxies](https://github.com/AasheeshLikePanner/vgit/actions/runs/48745046069)

An earlier browser run stopped when an image changed during decode. The workflow reported success because its logging pipeline masked the failure. It now propagates browser test failures, and the benchmark verifies the decoded image still matches the requested frame. [Earlier run log](https://github.com/AasheeshLikePanner/vgit/actions/runs/48743237656)

A single cloud scrub could start multiple 180-second proxy conversions as the timeline drew its thumbnails. On the local Mac the baseline timed out at the third target after the playback cache reached 878 MiB. With automatic cloud proxy creation disabled, all eight targets completed at a **3.74 s cold median** and **4.5 ms repeat median**. The first target still took **19.48 s**. All eight frame requests against local copies of the same footage completed in 0.42–1.45 s. Local network timings vary. Cloud proxies can be prepared with `vgit proxies` and are still used when present.

The interactive demo uses prepared renders. The live review server reads source footage and renders new positions on demand. The public numbers describe a GitHub runner reading public S3 footage. [Demo](https://aasheeshlikepanner.github.io/vgit/) · [Reproduction instructions](cloud-benchmark.md)

Eight concurrent HTTP clients reproduced four cold JPEG encodes for two distinct source scrub positions, and four for the same prepared-piece positions. Identical in-flight requests now share two encoders in both cases; warm requests launched none. Every JPEG and decoded picture/audio block matched an independent serial renderer. Wall times overlapped between baseline and candidate, so this is a reduction in duplicate work, not a latency or capacity claim.

Scrub output is checked as one bounded 960×540 JPEG before serving or caching. Empty, truncated scan data and wrong geometry are rejected, including existing bad disk entries; valid offline slates still remain incomplete and uncached. A fixed-size SHA-256 receipt cache avoids re-decoding byte-identical validated JPEGs. In an eight-reader same-key cache-lookup microbenchmark on a detailed 156 KB image, median per-run p50 was 0.084 ms before checking, 0.222 ms with exact digest checking, and 39.238 ms with forced full decoding. These are shared-host cache lookup timings, not HTTP/video decoding benchmarks. A first read or receipt collision still requires full JPEG validation.

A frame-aligned browser preview containing picture is also checked before its newly encoded MP4 enters the cache. Controlled FFmpeg early stops with zero or five pictures where six were required are rejected, while a legitimate single-frame NTSC tail passes. The narrow fragmented-MP4 check compares H.264 sample counts and physical payload extents; unrecognized layouts use ffprobe packet counting. On warm files the check took 37–77 µs per call in a shared-host microbenchmark; ffprobe took 149–233 ms. A separate mixed-timeline control verifies 56 pictures and distinct stereo tones. Successful short encodes and missing AAC soundtracks are refused before caching or replacing the destination. For an untrimmed, integral-frame, same-rate export, one ffprobe metadata audit checks the finalized picture sample count and nonempty 48 kHz stereo AAC stream. This does not establish exact decoded AAC samples, PTS alignment, corruption within a payload, or ranged-export parity. Existing cached pieces are not rechecked. This is a packet-count guard for VGit's own constant-rate encoder, not a measure of decoded-frame equivalence for arbitrary remuxed files, edit lists, audio mixes or hidden effect data.

Local proxy and probe cache writes now reject an observed atomic replacement of a registered source, including replacements with equal byte length and modification time. The regression uses actual PCM decoding for the full proxy, window proxy and probe paths. New local revisions are checked using the repository’s registered ID scheme (sampled identity for large sources, full SHA-256 for legacy full-hash IDs). This is not retroactive validation of existing caches, a full-file proof for sampled IDs, or protection against arbitrary undetectable concurrent writes.

Cloud byte reads use the version checked during media lookup. Strong ETags let the origin reject requests after replacement. Servers that only provide a modification date or no validator offer weaker guarantees. Existing repositories will refill the byte cache under the new keys on demand.

In Chrome, I clicked the dialogue edit from *Tears of Steel*, played both alternatives one at a time, checked that the playhead followed each active video, and changed the selection after keeping it. Only the clicked edit expanded into two choices. After selecting the other three edits, the resolved sequence decoded and played.

## Editor fidelity

I downloaded KDE’s published 4K project and its five media files. I opened the native project in Kdenlive, exported OTIO, saved and checked it out through vgit, reopened it in Kdenlive, and rendered the same 10-second range. The native and reopened renders both decoded to 300 frames. Six fades disappeared in Kdenlive’s OTIO export. The Shotcut render engine also decoded 300 frames from the same native project. Kdenlive and Shotcut share MLT, so this comparison covers those two builds of the same rendering framework. [KDE project archive](https://origin.files.kde.org/kdenlive/media-samples/performance-1.zip)

Attaching Kdenlive’s reference render kept its appearance much closer in the vgit preview. On the selected range, at the same 960×540 comparison resolution, structural similarity to the reference was 0.936 after the interchange round trip and 0.981 using the attached render. Editable fades still require the original native project. The KDE sample has silent audio. The Premiere XML tests cover interchange, clip enable flags, links and audio routing. Native Premiere fidelity still requires a licensed Premiere run.

I rendered a separate four-second *Tears of Steel* dialogue cut with a second stereo track and native volume filters using Kdenlive’s bundled MLT renderer. The original vgit export reported a timestamp collision at a piece boundary. vgit now joins PCM audio before encoding AAC once, and avoids a zero-time seek that bypasses AAC priming metadata. After attaching the native mix, vgit exported all 96 video frames and 4.000 s of stereo audio. The decoded audio matched the native render at 0.99985 waveform correlation, with a 0.02 dB gain difference and no measured sample offset. This covers the native-render attachment path through CLI export.

I also ran the new `vgit-kdenlive` companion on a copy of a Kdenlive 26.08.3 project with the same film dialogue and a native audio gain effect. The tool saved the OTIO timeline, rendered frames 0–95 using the bundled MLT executable, and attached both playback pieces. The final MP4 decoded 96 frames and four seconds of stereo. Across 192,000 decoded samples, its waveform correlation to a separate native render was **0.999459**, with a **0.027 dB** gain difference. Resuming the same version found no missing ranges, and `vgit fsck` passed. [Companion setup](usage.md#kdenlive-native-playback)

## What vgit contributes

OpenTimelineIO supplies the interchange model. Kdenlive and Shotcut supply editing and rendering. vgit’s Go packages implement timeline-aware merging and recorded conflict choices, immutable history, guarded branch updates, and playable versions. The [repository’s first four commits](https://github.com/AasheeshLikePanner/vgit/commits/main/) trace that implementation through the timeline, store, adapter, repository and renderer. [OpenTimelineIO documentation](https://opentimelineio.readthedocs.io/en/latest/index.html)

The repository documents prior work in [architecture notes](architecture.md). OpenTimelineIO-derived test samples have [their own attribution](../otio/testdata/otio-samples/README.md). The code is released under the [Apache License 2.0](../LICENSE). The demo footage keeps its own terms: *Tears of Steel* is © Blender Foundation under CC BY 3.0, credited on the demo page.

## Hard Problem #10 workflow

In `vgit serve`, open a proposal branch and use **What changed → Compare with → Shared cut with …**. The comparison starts from the versions’ common ancestor. It shows changes across all the proposal’s saves and excludes independent edits on the other branch. **Play change** plays each side with its own timeline and duration. Comparing leaves the branches unchanged.

I verified this in Chrome on *Tears of Steel*. A proposal trimmed the dialogue and shortened the outgoing shot in separate saves. The editor independently renamed the opening. The previous-save view showed one trim, and the shared-cut view showed both trims and no rename. Chrome decoded both the 12-second original cut and the 7.54-second proposal. Branch tips matched before and after review. [Cardboard Hard Problem #10](https://www.cardboard.ai/hard-problems#version-control)

Diff, merge, and conflict resolution now use the same timeline and track settings. A real OTIO save that changed only the sequence and picture track names previously produced an empty diff. The CLI now reports both changes, records the competing track rename as one conflict, and exports the chosen track name and incoming sequence name. The resulting repository passed `vgit fsck`. OTIO round trips preserve blank track names and keep unchanged tracks generated for interchange from becoming saved edits.

**Merge → Preview merge** opens the combined cut without moving either branch. It shows the edits that still need a choice and lets you play their alternatives. **Apply merge** checks both branch tips, the result and the playback manifest. Chrome rejected the preview after another CLI process changed either branch. A fresh preview applied both edits. The CLI also rejected a fast-forward preview after an attached render changed with both branch tips unchanged. A four-second *Tears of Steel* excerpt decoded to the same video and audio hashes before and after publishing.

On the 7,000-clip 4K timeline, seven CLI runs took **144 ms median** to prepare the merge preview and **156 ms median** to apply the reviewed merge. The preview and applied timelines matched in every run, and the resulting repository passed `vgit fsck`.

The CLI can save and apply the same review:

```bash
vgit merge proposal -preview -json > merge-preview.json
vgit render "$(jq -r '.Commit' merge-preview.json)" -o preview.mp4
vgit merge proposal -review merge-preview.json
```

Conflict choices can be made inside the preview. Each choice re-runs the preview with it applied, and the choices become part of the review: its result and playback fingerprints describe the decided cut, and applying it replays the same choices and must reproduce both exactly. In Chrome, on a branch pair that trimmed the same clip differently, **Take merged-in** in the preview changed the cut from 11:08 to 10:12, and **Apply merge** committed it with zero conflicts and the agent's 2.5 s trim. `vgit fsck` passed. The CLI does the same with `-choose`:

```bash
vgit merge proposal -preview -json -choose 7f3a91c2=theirs > merge-preview.json
vgit merge proposal -review merge-preview.json   # lands with that conflict decided
```

A choice for a conflict the merge doesn't have is refused. Comparing a conflict where one side added or removed a clip now plays the same moment on both sides: the side without the clip plays the cut where its neighbours meet, and an overlay keeps its own time.

## Walkthrough

The 61-second screen recording shows the live review app opening a shared cut, previewing a merge, playing both dialogue trims, choosing the editor’s trim before publication, and playing the saved cut. It uses the original scene audio and includes the Blender Foundation credit. The recorded repository passed `vgit fsck` and had zero unresolved conflicts. [Walkthrough](https://aasheeshlikepanner.github.io/vgit/media/walkthrough.mp4)

## Remaining release work

- **Unprepared cloud playback.** On-demand 4K seeks still take seconds on first access. The slow frame at timeline time 48.236 s required 79.6 MB from its preceding keyframe. Hardware decoding and exact byte-range recovery help with compute and interrupted downloads respectively. [Raw cloud measurements](cloud-benchmark.md#hardware-decoding-on-apple-silicon)
- **Native effects.** Kdenlive’s OTIO exporter drops six editable fades from the KDE project before vgit reads the file. The companion preserves native rendered output for review. Editors continue to edit those fades in Kdenlive. Premiere fidelity still needs a licensed Premiere instance.
- **Hosting.** The packaged server ran in GitHub Actions with a real 4K S3 project, separate editor and viewer accounts, a private Go upstream, and HTTPS through Caddy. The editor cloned and pushed from a separate checkout. An authenticated viewer decoded a 4K-source review frame, and viewer writes and CLI sync were denied. The branch and its verified history survived replacing both containers. A separate end-to-end HTTPS race preserved both edits, rejected stale replay, and transferred review notes and archived renders. The Railway image also passed a local container check with an original Netflix S3 frame and a branch that persisted across container replacement. A public deployment and incremental history transfers remain open. [Hosted smoke test](https://github.com/AasheeshLikePanner/vgit/actions/runs/48816000214) · [Deployment instructions](usage.md#host-one-review-repository)
