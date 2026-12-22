# What the saved Premiere project corpus tests

VGit restored **81/81** pinned py-premiere files and **7/7** pinned creator projects byte for byte. These are two different collections. **No native Premiere render or save/reopen was run on any of these 88 projects.** Counts here describe saved objects, not working effects or a percentage of Premiere support.

| Collection | What was tested |
|---|---|
| [Pouf/py-premiere](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models) | 80 minimal fixtures and one synthetic roundtrip, 81 distinct LFS SHA-256s, 1,169,389 compressed bytes. The first fixture is an empty project. Some later files exercise different edits of the same material. |
| [louis70109/Premiere_materials](https://github.com/louis70109/Premiere_materials/tree/057aeee4907ce02216aa3682f096e7ba1f80e092) | All seven saved project files from one creator's lessons, 377,858 compressed bytes. These are a useful contrast with the minimal files, not a production-market survey. |

Each test uses VGit’s real snapshot, restore and verify commands, then compares the original and restored bytes. A neutral XML cut supplies a private temporary revision solely to bind the snapshot. The XML does **not** represent the saved project. No attempt is made to resolve source file paths in a native project.

## What is actually present

One project counts once per row. Rows overlap. We read saved object records anywhere in a project, including masters or unused clips; this is not a walk of the active sequence. A keyframed project is one with at least one nonempty `Keyframes` payload, not a project with only a static `StartKeyframe`.

| Evidence | Minimal/synthetic (81) | Creator lessons (7) |
|---|---:|---:|
| Nonempty keyframe records | 5 | 7 |
| Text effect match name | 1 | 5 |
| Motion effect match name | 1 | 4 |
| Mask effect match name | 2 | 3 |
| Opacity effect match name | 4 | 3 |
| Picture transition track items | 10 | 2 |
| Caption track items | 4 | 0 |
| Audio filter match names | 2 | 0 |
| Audio transition track items | 1 | 0 |
| Explicit static audio track fader Mute, traced to a sequence | 1 | 1 |
| Time remap or non-unit playback speed | 2 | 1 |
| Adjustment layer flagged true | 1 | 1 |
| Lumetri effect match name | 1 | 1 |

**What to test next:** First, collect matching source clips and a reference export that isolates **animated motion**, especially interpolation between keyframes. All seven creator files contain keyframe payloads, and four contain Motion; this does not establish that all four animate Motion. Next, get reference fixtures for **text/graphics and animated masks**, which occur in five and three creator files respectively. For transitions, do not count ten minimal projects as ten different transitions: six record the same `AE.AE_Impact_Dissolve` plug-in, three record Additive Dissolve, one records Band Wipe. The two creator transition projects record Cross Dissolve. A calibrated Cross Dissolve does not implement the others. Do not infer low real-world audio usage from this picture-heavy collection.

## Editing, picture and sound have separate evidence

- **Offline native-file copy edit:** On the exact blend-modes fixture, the separate [Opacity experiment](premiere-offline-edit-experiment.md) changed exactly two selected scalar values in a copied file. The animated fixture, whose starting value also looks static, was refused. This is not an Adobe reopen/editability test.
- **Editable XML:** A separate real 3-video/6-audio-track, 16-clip XML fixture (`premiere_enable_property.xml`) passed import/export/reimport. A separate nested/transition example and generator example were refused; a standalone filter snippet is not a sequence document. These XMLs are **not** editable representations of the 81 or seven native projects.
- **Picture:** The [Basic Motion reference](premiere-static-overlay.md) covers a specific 72-frame Overlay shot compared against a published Adobe picture export, not all Motion or 72 native project renders. For one of the seven lessons there is also [source/cut timing and effect-presence evidence](premiere-creator-motion-reference.md): the saved picture ends at frame 301, the published movie contains 395 frames, and the last 94 are near black. That diagnostic compares the creator's sources/output, not a VGit reproduction of the compound effect stack.
- **Audio:** Neither collection was rendered and compared against a matching full-project Adobe mix here. Separate [audio comparison controls](../scripts/test-premiere-audible.py) exercise decoded PCM, stereo swaps and one-sample shifts; those do not establish routing or mix parity for these files.

## Repeat on fresh checkouts

Use the two source revisions linked above, with **actual Git LFS contents** for py-premiere, not the small text pointers obtained from a source-only ZIP. No projects or media are shipped with this inventory. From the VGit checkout:

~~~sh
go build -o /tmp/vgit-corpus-bin ./cmd/vgit
python3 scripts/inventory-premiere-corpus.py --vgit /tmp/vgit-corpus-bin \
  --fixtures /path/to/py-premiere --creator /path/to/Premiere_materials \
  --out corpus-report.json
~~~

The script is offline: it checks each saved file against its pinned size and SHA-256 **before** parsing, records object tags and effect names, and refuses an existing report path. It includes no embedded source-media paths or private project contents in the report. GNU/Linux with a temp directory that supports hard links was used for the recorded run; no Adobe install or encoder is used by this inventory.

### Which track is actually muted?

A track-level audio mute need not appear as an `IsMuted` field. The inventory
now resolves sequence → audio track group → track → component chain → audio
fader → Mute parameter, requiring a matching true start sentinel and current
value. It reports only the two characterized static shapes; no row does not
mean that a track is audible. A clip filter or a video-track toggle is not
an audio-track fader.

In fixture 17, Seq A / Audio 1 contains one placement and fader 126 owns mute
parameter 153. The producer’s separate Premiere scripting API dump says that
this audio track alone is muted. Fixture 13 is a useful opposite control:
its API dump identifies the first *video* track as muted, but no audio tracks.

The creator’s mask lesson has a different saved parameter version, but the
same mixer ownership: A1 fader 156 → mute 332, with one camera placement at
frames [299,387) at 30000/1001. The corresponding source trim has 125,994
nonzero samples among 129,489 complete 44.1 kHz mono PCM samples; its peak
is 476 in signed-16 units. In the interior of the same window in the
published Premiere export, all 281,880 stereo float samples are exactly
zero. This confirms a recorded mute and a matching silent interval against
an actually non-silent input. It does not establish what an otherwise
identical unmuted Adobe render would sound like, or verify a general mixer,
native edit, or full-project render.

Reproduce using real files from the two pinned repositories above:

```sh
python3 scripts/test-premiere-track-fader-mute.py \
  /path/to/py-premiere/samples/models/minimal /path/to/py-premiere/samples/models/minimal \
  "/path/to/遮罩練習/遮罩練習01.prproj" "/path/to/遮罩練習/IMG_8445.MOV" "/path/to/遮罩練習/遮罩.mp4"
```

## Graduated audio timeline stress fixture

A separate [MIT-licensed producer corpus](https://github.com/Chiritsumo-Tsumugi/Premiere-Audio-Routing-Integrity-Doctor/tree/0984c2ee023c816fb6f9d1ea4a096e03a71d1877/reports/lifecycle-qualification-20261029/run-20261031-0828-linear-fixture) contains 1, 16, 128, 256, 512 and 1,024 placements of reused audio in six independently saved projects. All six have one populated audio track out of three, no video placements, and contiguous one-second audio items. The largest is 17:04 long with 59,797 decoded XML elements (125,095 compressed bytes, 3,395,020 decoded). This is useful recovery stress evidence, not an example of 1,024 independent video layers.

A separate opt-in test checks the publisher's exact file hashes and placement counts, makes a native snapshot against a neutral private XML revision, and retries it with read-only binding permissions as an ordinary non-root user. It then restores, verifies the bytes, rejects a deliberately corrupted disposable restore, and checks that neither the original nor any binding changed.

~~~sh
go build -o /tmp/vgit-corpus-bin ./cmd/vgit
python3 scripts/test-premiere-linear-snapshots.py /tmp/vgit-corpus-bin /path/to/linear-fixture --runs 1
~~~

This requires actual pinned files, not any synthetic approximations. It uses temporary local repositories and emits measurements to stdout. The optional `--runs 5` repeats each project five times. The permission test is for non-root POSIX; it is not a Windows/macOS runtime certification. Timings depend on hardware, filesystem, and concurrent load. No project, source media, or Adobe render is bundled.

The earlier independent five-run check restored 30/30 exact files; a later duplicate-capture regression passed nine read-only retries and restores, covering all six projects including three trials at 1,024 placements. These are opaque backup/recovery tests. They do not establish editable effects, a complete native timeline importer, or Adobe rendering.
