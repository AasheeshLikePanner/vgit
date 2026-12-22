# Local Premiere project snapshots

Capture an already saved Premiere project alongside an exact VGit revision:

```sh
vgit premiere snapshot-project <full-revision> -project saved-copy.prproj
vgit premiere restore-project <full-revision> -out restored-copy.prproj
vgit premiere verify-project <full-revision> -project restored-copy.prproj
```

The destination must be a new path on a filesystem that supports hard links.
Restore holds the selected output directory while verifying the copy. If that
directory has moved when VGit checks before publishing, it refuses and cleans
its staging file from the original directory. Pick the current folder and retry.
This does not lock the directory against later moves.
Each revision can have one local snapshot. Repeating an identical capture
reads and validates the existing project and compares the source bytes without
writing another temporary copy, even if the snapshot directory is read-only. A different project cannot replace a snapshot already attached to
that revision. Restoring checks the stored digest and writes the exact original
project container bytes, including whatever native records were already saved.
Verify compares a saved project to the checked snapshot without writing a
file. Use it on a scratch project before and after a native render to detect
changes to its saved bytes. It does not report any unsaved editor state.

The snapshot is intentionally opaque. VGit cannot prove that the supplied
project is the one represented by the selected timeline revision, reopen it
in Premiere, or merge native effects. None of the commands edits a timeline,
restores linked media, fonts, LUTs or plug-ins, or changes the original.
Capture a saved copy after Premiere finishes writing it. Capture rechecks the
source's compressed bytes, identity, size and modification time before publishing.
If an editor save changes the file during validation, retry once saving is
finished. This is not a lock: edits after the final check, or unsaved changes in Premiere, are not detected. The development
preview accepts gzip Premiere project containers up to 128 MiB, with
256 MiB expanded size maximum, and requires one well-formed PremiereData
XML document. Capture and restore reject truncated XML and cap nesting at 512
and individual XML tokens at 8 MiB. These checks do not validate the project
objects inside or imply the project can reopen in Premiere.

Snapshots live privately in this checkout and are not included in VGit
clone, push, pull, playback, merge, or fsck. Back up the original project and
its dependencies separately. Treat restored copies as private project
files until you've reviewed the content and audience.

### Read a saved audio change between two restored snapshots

The source-checkout inspector can identify two characterized raw native fields:
[model 10 mono clip Level](premiere-native-mono-level-experiment.md) or
[Barbershop A2 track Balance](premiere-track-balance-experiment.md). The
before revision must contain the exact reviewed original named in those
experiments. The after file can have any name; no target value is required.
This is not a generic project diff, importer or merger.

Restore and verify separately; the final comparison does not write anything.

```sh
vgit premiere restore-project "$BASE_REV" -out before.prproj
vgit premiere restore-project "$EDIT_REV" -out after.prproj
vgit premiere verify-project "$BASE_REV" -project before.prproj
vgit premiere verify-project "$EDIT_REV" -project after.prproj
python3 /path/to/vgit/scripts/premiere-list-scratch-controls.py before.prproj \
  --reviewed-sha256 "$REVIEWED_ORIGINAL_SHA256" --compare-audio after.prproj
```

JSON reports the exact owner, before/after stored key and current scalar, whether
the containers match, and whether every other decoded XML byte is unchanged.
Exit 0 means that the decoded change is entirely accounted for (including no
change); a repacked gzip can match XML without matching the container. Exit 2
means the selected field or other XML is unclassified. For example, if a
recognized scalar *and* unrelated project bytes changed, the scalar is reported
but the rest is not treated as equivalent. Exit 1 indicates an invalid input,
unknown baseline or stale reviewed hash. No outcome verifies native reopening
or how the project sounds.

For the exact reviewed rolling-cut or nested-tail pairs, use the independently
saved snapshots as the inputs to the source checkout's read-only timing
comparison. For example, after restoring and verifying both projects as above:

```sh
python3 /path/to/vgit/scripts/premiere-compare-timeline-pair.py before.prproj after.prproj
```

Only the reviewed `35_razor` / `52_roll` and `44_slide` / `45_move` pairs are
classified (in either direction). It reports the scoped timing fields by
stable ClipID, track UID and sequence, and validated linked-audio or neighbor
bounds. Exit 2 means unclassified; a successful scoped classification does not
account for unrelated project changes or certify native rendering. The command
does not modify either restored file. It requires the matching source checkout.

### Review status in the web UI

The version detail shows whether this machine has a local Premiere snapshot
entry for the exact selected VGit revision. “Present (not verified)” is only
a filesystem observation, not a digest, render, editable merge or native
reopen claim. The snapshot is not a synchronized commit object: another
machine may legitimately show “No local Premiere snapshot” for the same cut.

The status request is separate from the immutable timeline and diff
requests, does not reveal the local project path or any snapshot bytes, and
does not block playback. An unavailable status is not proof that a backup
was lost. Restore and run `vgit premiere verify-project` as described above
to verify a specific local file against the revision.

### Observe stored timing in other saved project pairs

The source checkout also includes a read-only, bounded inspector for matching
placed clips in two independently saved native projects:

```sh
python3 /path/to/vgit/scripts/premiere-observe-timeline.py before.prproj after.prproj
```

The inspector follows typed sequence → track group → track → item → subclip →
clip → source relationships. It compares raw Start, End, InPoint and OutPoint
only for unique matching sequence/track/ClipID identities with the same
master and source UID. Numeric file-local object IDs are not compared between
saves. It reports signed-64-bit-safe decimal tick strings, matched clip count
and unclassified owner count. A changed source, moved track or missing matching
clip is **unclassified**, not an inferred insert/delete or ripple. Duplicate,
wrong-type, shared-owner or invalid timing graphs fail closed.

The exact reviewed pair command above is still the only one that classifies
the witnessed rolling-cut and nested-tail operations. This broader inspector
merely observes four stored timing fields: no effects, captions, links, source
media bytes, native render, or unrelated edits are certified. Even zero
observed timing differences does not mean the projects are equal. It does not
write either project or modify VGit's native snapshots.
