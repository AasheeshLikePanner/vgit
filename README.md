# VGit

Version control for video timelines. Editors and AI agents can work on separate branches, compare their edits, and resolve merge conflicts by watching and listening to both alternatives.

**[Try the interactive demo](https://aasheeshlikepanner.github.io/vgit/)** · [Watch the demo walkthrough](https://youtu.be/nnqCy6bmyBU)

The interactive demo uses prepared renders of four real conflicts: dialogue timing, a title, music and a grade. Choose an edit for each conflict and play the resulting cut.

VGit is an independent prototype inspired by [Cardboard's Hard Problem #10](https://www.cardboard.ai/hard-problems#version-control).

## Features

- Save versions, branch, compare, merge and undo edits.
- Show changes as editorial operations: trims, inserts, deletes, moves and media replacements.
- Merge independent changes to the same clip, preserve anchored audio and overlays through ripple edits, and surface conflicts instead of silently discarding edits.
- Preview both sides of a conflict and review the combined cut before publishing it.
- Store timeline metadata and source references rather than a new video for every version.
- Guard branch updates against stale writes; expose editing operations over HTTP and MCP.
- Import and export OpenTimelineIO (OTIO) and supported Premiere XML timelines.

## Premiere Pro development preview

Have a native `.prproj`? [List saved controls you can try on a disposable copy](docs/premiere-scratch-controls.md), or run `vgit premiere help scratch-controls`. Inspection is read-only; it does not imply the file will reopen or render in Premiere.

- Merge supported cuts from Premiere's Final Cut Pro XML exports. Narrow support now includes [static normal clip opacity](docs/premiere-xml-inventory.md#static-opacity-on-a-normal-video-clip), [static stereo clip audio levels](docs/premiere-xml-audio-level.md), and [calibrated centered video dissolves at 24, 24000/1001 and 30 fps, plus a single-track 30 fps fade to black](docs/premiere-dissolve-calibration.md). Unsupported effects and layouts are still refused; nontrivial OTIO track or stack trims cannot be silently exported as full-length cuts.
- [Snapshot and restore](docs/premiere-project-snapshot.md) saved `.prproj` files byte-for-byte. The review UI shows whether the selected revision has a local snapshot entry, not whether the backup was verified. This preserves a saved project; it does not merge native effects.
- [Render a narrow offline sequence review](docs/premiere-sequence-review.md) from supported Premiere XML: progressive, untagged picture sources with characterized compositing and no authored audio. A matching published Adobe reference was compared across all 312 pictures; this is not an Adobe export.
- The [UXP developer panel](integrations/premiere-uxp/README.md) can request an export inside Premiere Pro 26.2+ without Media Encoder and optionally check direct clip items for offline media. Neither file existence nor the host’s offline flag verifies render fidelity or source identity.

Verified on Linux: the Go suite, packaged Adobe host-mock checks, real-media layered opacity/volume controls, bounded dissolve comparisons and a canceled-preview retry regression. The [saved-project inventory](docs/premiere-corpus-inventory.md) restored 81 minimal/synthetic fixtures and seven creator lesson projects byte-for-byte. Six additional graduated audio-project fixtures (up to 1,024 placements, no video) passed exact recovery and read-only duplicate-capture checks. This measures storage fidelity, separately from native Adobe render and editable-effect validation. Native Premiere and Media Encoder execution, full effect rendering, and editable native roundtrips have not been verified. This is not a signed Premiere plug-in release. Use a disposable project copy.

## Quick start

Requires Go 1.25.4+, FFmpeg and FFprobe.

```bash
git clone https://github.com/AasheeshLikePanner/vgit.git
cd vgit
go install ./cmd/vgit
```

Export a timeline from your editing app as `cut.otio` and run these commands in its directory (with the Go binary directory on your PATH):

```bash
vgit init cut.otio
vgit save -m "Rough cut"
vgit try tighter
# Make an edit in your editor and export it to cut.otio again.
vgit save -m "Tighten dialogue"
vgit switch main
vgit compare main tighter
vgit serve
```

Open http://localhost:7878 to browse history, compare branches and preview a merge. Run `vgit help` for the full command list.

**Premiere XML:** [Try an inspection, two-branch merge, and render without Premiere](docs/premiere-xml-quickstart.md).

## How it works

| Layer | Responsibility |
| --- | --- |
| [timeline](timeline/) | Stable clip IDs, rational time, ripple-aware positioning, semantic diff and deterministic three-way merge |
| [repo](repo/) / [store](store/) | Immutable versions, branches, conflict choices, guarded updates and integrity checks |
| [otio](otio/) / [xmeml](xmeml/) | Timeline interchange with editing applications |
| [media](media/) / [play](play/) | Source references, proxies, FFmpeg rendering and playback cache |
| [server](server/) / [cmd/vgit](cmd/vgit/) | Review UI, CLI, HTTP API and MCP |

Primary clip positions are derived from their order and durations. An overlay can anchor to a source moment in another clip. This lets a trim ripple through the timeline without turning every following position into a separate edit. The merge engine compares both branches against their common ancestor and merges individual fields where possible.

## Tests and benchmarks

```bash
go test -race ./...
VGIT_FUZZ=100000 go test -count=1 ./timeline
```

Previous runs include 100,000 generated merges and a 7,000-clip timeline referencing 2.53 GB of footage. On an Apple M4, median edited save, comparison and conflicting merge took 123 ms, 44 ms and 110 ms respectively. These are repository operations, not video rendering times.

- [Architecture](docs/architecture.md)
- [Usage, agent integration and hosting](docs/usage.md)
- [Verification and reproducible benchmark results](docs/verification.md)
- [4K cloud playback measurements](docs/cloud-benchmark.md)

## Scope

VGit is a review and versioning system, not a replacement video editor. The public demo uses prepared renders; the live server renders on demand. First access to uncached 4K cloud footage can take seconds. Native effects and grades may require renders from the original editing application; arbitrary editable effects cannot yet be merged across applications.

## License

[Apache 2.0](LICENSE). Demo footage: *Tears of Steel* © Blender Foundation, CC BY 3.0. Benchmark footage: Netflix Open Content. [OTIO sample attribution](otio/testdata/otio-samples/README.md).
