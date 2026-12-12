# A video merge conflict should be something you can play

The first word is missing. In the walkthrough, an editor and an agent both shorten a pause in the same shot from *Tears of Steel*. The editor’s trim keeps the whole line. The agent’s starts partway through the first word. The two cuts look almost identical until you press play. I listen to both, keep the editor’s trim, and apply the merge. The saved cut plays with that choice. [Watch the 61-second walkthrough](https://aasheeshlikepanner.github.io/vgit/media/walkthrough.mp4) · [Walkthrough chapter notes](WALKTHROUGH.md)

Cardboard’s Hard Problem #10 asks, “What does a diff even look like for a timeline?” and “How do you present a conflict in a way an editor can resolve without friction?” I built vgit to test one answer. Every saved edit should be playable, and hearing or seeing the difference should be part of making the merge decision. The interactive demo runs in a browser with prepared vgit renders. [Cardboard’s problem statement](https://www.cardboard.ai/hard-problems#version-control) · [Try the demo](https://aasheeshlikepanner.github.io/vgit/)

## What a version saves

An editor exports a sequence as OpenTimelineIO or supported Premiere XML. vgit imports it into a timeline with an ordered storyline, tracks, clips, source ranges, and settings. Positions on the main storyline come from the durations of the clips before them. When you trim a shot, the clips that follow move automatically. An audio cue or title anchored to a source frame moves with that frame. A music bed can stay at a fixed timeline time. If a merge moves the picture underneath a fixed cue, vgit can warn that the sync may have changed.

Time is stored as a fraction. A frame rate such as `24000/1001` survives arithmetic, comparisons, and storage without rounding at each edit. Clip IDs track the use of a shot in the cut. Footage IDs track the source file. Two uses of one file can therefore be trimmed independently. When an export strips clip IDs, the importer tries to recover them from the previous timeline’s media, source ranges, tracks, and positions. Identical copies can be ambiguous when the editing app strips their metadata. A deleted clip disappears from the new version. Its old snapshot remains available, including notes tied to that version.

```mermaid
flowchart LR
    A[Editor export] --> B[Timeline tree]
    B --> C[Commit and parents]
    C --> D[Branch tip]
    C --> E[Compare or preview merge]
    E --> F[Playable alternatives]
    G[Original footage and native renders] --> F
    F --> H[Apply reviewed result]
    H --> D
```

A commit points to an immutable timeline tree and its parent commits. It also records the author, time, message, and any merge conflicts or sync warnings. The tree points to objects for the settings, storyline, and groups of clips bucketed by ID. SHA-256 addresses the objects, and they’re compressed on disk. Changing one cut reuses the objects for unchanged parts of the timeline. Creating a branch writes a reference to an existing commit.

Camera files remain in their existing storage. For large sources, vgit checks the size and hashes 32 one-mebibyte samples spread across the file. A matching local and S3 copy can therefore register under the same sampled ID without downloading the full camera file. A full checksum is available for verification. Editor-rendered sections that need to travel with a saved cut are archived separately from the disposable playback cache. [Storage and playback checks](VERIFICATION.md)

## What happens when both people edit

Compare starts from the shared version when you want to review a proposal. It can say that a trim moved a cut, show where it landed, and play each version on its own timing. The merge uses the same shared ancestor and compares both versions against it.

If I trim the start of a shot and you trim its end, vgit can keep both changes as long as the resulting range is valid. If both of us trim the start differently, it records the base value and both edits as a conflict. Deleting a shot while someone changes it also creates a decision. Two runs of inserted clips keep their internal order. Moving the same shot to two different positions asks for a choice. If a combination would leave an empty trim or strand a connected clip, the merge validates the resulting cut and surfaces the problem.

The browser opens a playable merge preview without moving either branch. It can use the current edit provisionally so the combined cut stays watchable. Each choice updates what plays. **Apply merge** carries the choices into the saved version. It checks the two branch tips, the result, and the playback manifest again while publishing. If a collaborator advanced a branch or changed a render you reviewed, the preview has to be refreshed. The CLI can apply the same review. It can also take one commit’s change or undo that change against the current cut using the same merge machinery. [Merge behavior and reproduction](VERIFICATION.md#hard-problem-10-workflow)

## What happens when saves arrive together

vgit writes objects through temporary files, flushes them, and renames them into place. The branch pointer moves last, under a repository lock, after checking the version that the writer originally read. If two writers start from the same tip, the first can advance it. The second receives a stale-write error and can keep the edit on a separate branch. A kill between writing the objects and moving the pointer can leave unreachable objects for garbage collection. The branch still points at the last published version. `vgit fsck` walks reachable objects and checks their hashes.

Hosted repositories use the same rule over HTTPS. The server validates a transfer in a separate directory before publishing. A push can advance a branch when its history contains the server’s current tip. A delayed push cannot move the branch backward. In a real TLS test, two separate editor checkouts pushed competing edits. One won, the other got HTTP 409, both edits survived the subsequent merge, and replaying the old push failed. A viewer could review the cut and was denied access to repository sync. The Docker smoke test recreated the server and verified the pushed branch was still there. [Hosted smoke test](https://github.com/AasheeshLikePanner/vgit/actions/runs/48816000214) · [Hosted setup](README.md#host-one-review-repository)

The scale check used a 7,000-clip timeline referencing the same 2.53 GB source. On my Mac, preparing a reviewed merge took 144 ms median and applying it took 156 ms median across seven runs. The preview and published timeline matched every time. Those are repository operations. The time to fetch or render media is a separate cost. [Scale and interruption checks](VERIFICATION.md#cli-reliability)

## What real footage broke

One cloud run produced **317 frames where the merged cut needed 324**. The video looked fine. FFmpeg 6 had dropped frames at piece boundaries, so a test that only checked whether the file played would have missed it. The rerun decodes and counts all 324 frames after both merge and undo. [Cloud frame-count run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48812164454)

The browser plays short, content-addressed pieces. Each piece takes its picture and audio inputs from the saved timeline. The renderer composites the active video layers in order and mixes the audio tracks. Versions can reuse pieces when those inputs match. The live app can also render an exact still on demand.

The slowest frame on the 56-second Netflix cut spans 79.6 MB of encoded video from the preceding keyframe. On the latest controlled cloud runner, cold visits took **2.54 seconds median**, with a **4.15-second** maximum. All eight sampled JPEGs matched byte for byte across four runs. On my Mac, one cold run took **18.63 seconds** at the slowest position. In a separate prepared run, first visits took **77 ms median** after about 93 seconds of preparation. [Raw S3 run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48980209539) · [Mac results](CLOUD-TEST.md#hardware-decoding-on-apple-silicon) · [Prepared run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48815624103)

Native effects have their own failure mode. Kdenlive dropped six editable fades when it exported its own 4K sample to OTIO. The companion tool pairs a saved Kdenlive project with its OTIO export, asks Kdenlive’s bundled MLT renderer for missing ranges, and archives the result with that version. The timeline export supports structural edits and merges. The native render preserves the visible effect and audio mix for review. Editable native effects still belong to the project file. Premiere’s native renderer and plugins remain unverified. [Kdenlive project format](https://docs.kdenlive.org/en/project_and_asset_management/file_management/project_files.html) · [Editor fidelity checks](VERIFICATION.md#editor-fidelity)

Self-hosted review supports a repository per instance and complete history bundles over HTTPS. A permanent managed service and incremental transfers remain open. The public demo is prepared, and the walkthrough is a recording of the actual review app using the film’s original audio.

## Reproduce the 4K merge

From the repo root, with Go and FFmpeg installed, run the cloud test against the public Netflix footage. It exercises edits from a common base, the merge, and the undo, then checks the decoded output.

```bash
go install ./cmd/vgit && VGIT="$(go env GOPATH)/bin/vgit" scripts/realmedia/cloudlab.sh "$(mktemp -d)"
```

The dialogue in the walkthrough and demo is from *Tears of Steel*, © Blender Foundation, licensed under CC BY 3.0. [Film and credits](https://mango.blender.org/about/)
