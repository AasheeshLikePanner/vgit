# vgit verification

The current release publishes the timeline comparison UI and the original *Tears of Steel* credits. The CLI can merge the tested concurrent edits without losing either one. Repeated cloud scrubs are fast. First visits to uncached cloud frames and editable effects across editors still need work.

## CLI reliability

| Check | Evidence |
| --- | --- |
| Out-of-order delivery and concurrent writes | Ten runs of the CLI test started two pushes from the same base. One push won each time. The second edit came in on a separate branch, both edits survived the merge, and replaying the first push after that merge could not move the shared branch backward. The test checks the final tip and runs `vgit fsck`. |
| Merge behavior | 100,000 generated three-way merges passed. The tests cover ordered insertions, competing moves, deletion versus modification, ripple and sync, and validity after conflict resolution. |
| Process interruption | A separate local check attempted 80 CLI updates and sent SIGKILL to 60 processes still running. The 20 surviving updates formed a contiguous history with the base commit. `vgit fsck` verified all 21 commits. The interruption timing varies, so this check does not cover every write boundary. |
| Large local media | A six-second cut referenced three distant sections of the 2.53 GB, 4096×2160 *Chimera* source. Saving took 0.08 s, three first frame requests took 0.49–0.83 s each, and a full media hash took 1.37 s on the local Mac. `vgit fsck` passed. |
| Large timeline | A 7,000-clip stress timeline referenced the same 2.53 GB footage. On the Apple M4, the initial save took 1.18 s. Across seven runs, median branch creation was 9.5 ms, edited save 123 ms, comparison 44 ms, and conflicting merge 110 ms. The conflict preview had 36 decoded frames and took 1.02 s on the first request and 112 ms median on three repeats. The 3,500-piece playback manifest took 35 ms median over seven requests. `vgit fsck` verified all 17 commits and 10 versions. |
| Cloud merge and undo | The hosted job used both Netflix S3 source files and FFmpeg 6.1.1. The merged cut and the cut after undo each decoded to 324 frames. Undo restored the editor’s saved timeline with zero conflicts. [Release run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48805222256) |
| Incorrect cloud byte range | A test origin returned four bytes from the wrong offset in a `206 Partial Content` response. vgit rejected the response and cached the correct bytes when the origin recovered. |
| Replaced cloud footage | I swapped two playable *Tears of Steel* files behind one HTTP URL at the same byte length. The replacement acquired its own media ID and cache. The running review server kept the cached old frame byte-identical, decoded the replacement on the new version, and marked an uncached old frame unavailable. `vgit fsck` verified both versions. |

```bash
go test -race -count=1 ./...
VGIT_FUZZ=100000 go test -count=1 ./timeline
go test -count=10 -run '^TestConcurrentPushAndDelayedUpdate$' ./e2e
```

The cloud and large-file benchmark scripts require an empty scratch directory. Both refuse a nonempty directory and preserve its files.

## Cloud review

The latest public Chrome run scrubbed eight positions on a 56-second mixed-rate cut. Repeat visits took **17 ms median** and first visits took **7.81 s median** (11.41 s maximum). Drag release took **3.15 s** to show the decoded destination frame. A cached target replaced an intentionally stalled request in **100 ms**. The test checks that scrub frames came from online media and that the video player decoded the drop point. [Browser run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48805222463)

Before the proxy change, the previous hosted run measured an 8.26 s cold median and a 4.58 s drag release. The first hosted run after disabling automatic cloud proxies measured 5.49 s cold and 2.60 s on release. These runs used the same footage and browser journey. The runner and connection can vary between runs. [Before disabling automatic proxies](https://github.com/AasheeshLikePanner/vgit/actions/runs/48743831696) · [After disabling automatic proxies](https://github.com/AasheeshLikePanner/vgit/actions/runs/48745046069)

An earlier browser run stopped when an image changed during decode. The workflow reported success because its logging pipeline masked the failure. It now propagates browser test failures, and the benchmark verifies the decoded image still matches the requested frame. [Earlier run log](https://github.com/AasheeshLikePanner/vgit/actions/runs/48743237656)

A single cloud scrub could start multiple 180-second proxy conversions as the timeline drew its thumbnails. On the local Mac the baseline timed out at the third target after the playback cache reached 878 MiB. With automatic cloud proxy creation disabled, all eight targets completed at a **3.74 s cold median** and **4.5 ms repeat median**. The first target still took **19.48 s**. All eight frame requests against local copies of the same footage completed in 0.42–1.45 s. Local network timings vary. Cloud proxies can be prepared with `vgit proxies` and are still used when present.

The interactive demo uses prepared renders. The live review server reads source footage and renders new positions on demand. The public numbers describe a GitHub runner reading public S3 footage. [Demo](https://aasheeshlikepanner.github.io/vgit/) · [Reproduction instructions](CLOUD-TEST.md)

Cloud byte reads use the version checked during media lookup. Strong ETags let the origin reject requests after replacement. Servers that only provide a modification date or no validator offer weaker guarantees. Existing repositories will refill the byte cache under the new keys on demand.

In Chrome, I clicked the dialogue edit from *Tears of Steel*, played both alternatives one at a time, checked that the playhead followed each active video, and changed the selection after keeping it. Only the clicked edit expanded into two choices. After selecting the other three edits, the resolved sequence decoded and played.

## Editor fidelity

I downloaded KDE’s published 4K project and its five media files. I opened the native project in Kdenlive, exported OTIO, saved and checked it out through vgit, reopened it in Kdenlive, and rendered the same 10-second range. The native and reopened renders both decoded to 300 frames. Six fades disappeared in Kdenlive’s OTIO export. The Shotcut render engine also decoded 300 frames from the same native project. Kdenlive and Shotcut share MLT, so this comparison covers those two builds of the same rendering framework. [KDE project archive](https://origin.files.kde.org/kdenlive/media-samples/performance-1.zip)

Attaching Kdenlive’s reference render kept its appearance much closer in the vgit preview. On the selected range, at the same 960×540 comparison resolution, structural similarity to the reference was 0.936 after the interchange round trip and 0.981 using the attached render. Editable fades still require the original native project. The KDE sample has silent audio. The Premiere XML tests cover interchange, clip enable flags, links and audio routing. Native Premiere fidelity still requires a licensed Premiere run.

I rendered a separate four-second *Tears of Steel* dialogue cut with a second stereo track and native volume filters using Kdenlive’s bundled MLT renderer. The original vgit export reported a timestamp collision at a piece boundary. vgit now joins PCM audio before encoding AAC once, and avoids a zero-time seek that bypasses AAC priming metadata. After attaching the native mix, vgit exported all 96 video frames and 4.000 s of stereo audio. The decoded audio matched the native render at 0.99985 waveform correlation, with a 0.02 dB gain difference and no measured sample offset. This covers the native-render attachment path through CLI export.

## What vgit contributes

OpenTimelineIO supplies the interchange model. Kdenlive and Shotcut supply editing and rendering. vgit’s Go packages implement timeline-aware merging and recorded conflict choices, immutable history, guarded branch updates, and playable versions. The [repository’s first four commits](https://github.com/AasheeshLikePanner/vgit/commits/main/) trace that implementation through the timeline, store, adapter, repository and renderer. [OpenTimelineIO documentation](https://opentimelineio.readthedocs.io/en/latest/index.html)

The repository documents prior work in [RESEARCH.md](RESEARCH.md). OpenTimelineIO-derived test samples have [their own attribution](otio/testdata/otio-samples/README.md). The code is released under the [Apache License 2.0](LICENSE). The demo footage keeps its own terms: *Tears of Steel* is © Blender Foundation under CC BY 3.0, credited on the demo page.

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

## Remaining release work

- **Cloud first frames.** Profiled on the throttled test server (`scripts/realmedia/slowcloud -v`: 0.3 s per request, 2 MB/s per connection, 12 MB/s in total) with both 4K *Chimera* files. A cold frame took 5.0 s, about 3 s of it reading the file's start and its MP4 index before any picture data. Saving now probes new cloud footage through the block cache, so those blocks are ready. The same frame then took **2.21 s**, and saving went from 9.0 s to 11.7 s. Frames from the 23.976 fps master still took 5.0–5.2 s: its keyframes are far apart, so one frame means reading about 26 MB from the previous keyframe. On a 12 MB/s link that is over 2 s of transfer however the requests are arranged. Long-GOP masters need proxies built next to the footage (a cloud worker) for fast first frames. On commit `416bfa4` both hosted runs passed: merge and undo each decoded **324 frames** (cold frame 1.61 s, merged render 9.79 s), and Chrome measured a **9.23 s cold median**, **17 ms repeats** and a **4.05 s drag release**, slower than the previous run's 5.49 s and 2.60 s on the same journey, so hosted numbers vary with the runner. [Chrome run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48747158272) · [Merge run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48747158219)
- **Native effects.** Kdenlive’s OTIO exporter drops six editable fades from the KDE project before vgit reads the file. Native Premiere fidelity needs a licensed Premiere. The separate audible mix check covers rendering through a native attachment.
- **Walkthrough.** The live demo and original film credit scroll have shipped. Capture the standalone walkthrough before treating the public delivery as complete.
- **Integration and collaboration.** Editors currently use file interchange and browser review. A Caddy configuration supports one review repository per vgit instance with separate editor and viewer credentials. In a local test, an anonymous request returned 401, a viewer played the dialogue cut in Chrome and could not create a branch, and an editor created a branch that the viewer could then see. A public deployment, hosted CLI transfer, and in-editor integration remain open. [Deployment instructions](README.md#host-one-review-repository) · [Product status](PRODUCT.md)
