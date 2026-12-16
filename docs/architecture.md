# Architecture

VGit versions an edit, not the exported movie. The editing application is the working copy; OTIO or supported Premiere XML carries the timeline into the repository.

## Timeline and merge

The timeline uses rational time and stable item IDs. Its primary storyline is an ordered sequence of IDs. Durations determine positions, so a trim does not rewrite the start of every downstream clip. Secondary items can anchor to a source moment or float at an absolute timeline time. Floating items get a sync warning when merged changes move the content they were aligned with.

The diff engine matches stable IDs and identifies moves using a longest-increasing-subsequence pass. Three-way merge compares individual fields against the common ancestor. Independent edits combine; competing field changes, incompatible trim combinations, deletion versus modification and incompatible ordering become structured conflicts. The provisional result is playable where the source media is available. The editor can compare the alternatives and decide which to keep.

## Persistence and concurrency

The object store saves immutable, content-addressed timeline data and commits. Branch updates use compare-and-swap to prevent a stale agent or editor from replacing newer work. A reviewed merge records its choices, branch tips, result and playback fingerprints; applying it checks those inputs again. The local repository relies on filesystem locking and atomic writes. See [verification](verification.md) for interruption and concurrent-write checks.

Camera originals remain separate from timeline history. Local media identification samples blocks initially and supports full verification. Remote sources use HTTP ranges and available origin validators; weak or missing validators limit replacement detection.

## Playback

FFmpeg renders short timeline pieces on demand and caches them by content. Unchanged pieces can be reused across versions. Proxies are optional, and the native app can attach renders of effects that cannot be reconstructed from interchange data. The public demo uses prepared alternative renders; the server computes new previews from actual repository state.

Native app render state is fingerprinted at save time using `vgit save -app-state <fingerprint>`. Use `vgit changed <commit> -json` to find missing ranges, then attach the application's output with `vgit attach`. Independent opaque native-state changes require reconciliation in the original editor.

## Interchange and prior work

- [OpenTimelineIO](https://opentimelineio.readthedocs.io/en/latest/index.html): interchange data model and sample timelines.
- [Diff3 formal analysis](https://www.cis.upenn.edu/~sanjeev/papers/fsttcs07_diff3.pdf) and [Dolt field-level merge](https://www.dolthub.com/blog/2020-07-15-three-way-merge): three-way merge background.
- [Final Cut Pro XML reference](https://developer.apple.com/library/archive/documentation/Miscellaneous/Conceptual/LegacyDTDsFinalCutPro/FCPXMLDTDv1.7/FCPXMLDTDv1.7.html): storyline and connected clip semantics.
- [vidcut](https://github.com/oittaa/vidcut): published measurements of Resolve OTIO transform, opacity and keyframe conventions used by the renderer. The placement tests in `play/play_test.go` check the resulting pixels.

See [usage](usage.md) for native playback, agent integration and deployment. See [verification](verification.md) and [cloud benchmark](cloud-benchmark.md) for measured behavior and limitations.
