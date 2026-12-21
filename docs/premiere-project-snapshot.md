# Local Premiere project snapshots

Capture an already saved Premiere project alongside an exact VGit revision:

```sh
vgit premiere snapshot-project <full-revision> -project saved-copy.prproj
vgit premiere restore-project <full-revision> -out restored-copy.prproj
vgit premiere verify-project <full-revision> -project restored-copy.prproj
```

The destination must be a new path on a filesystem that supports hard links.
Each revision can have one local snapshot. Repeating an identical capture is
safe. A different project cannot replace a snapshot already attached to
that revision. Restoring checks the stored digest and writes the exact original
project container bytes, including whatever native records were already saved.
Verify compares a saved project to the checked snapshot without writing a
file. Use it on a scratch project before and after a native render to detect
changes to its saved bytes. It does not report any unsaved editor state.

The snapshot is intentionally opaque. VGit cannot prove that the supplied
project is the one represented by the selected timeline revision, reopen it
in Premiere, or merge native effects. None of the commands edits a timeline,
restores linked media, fonts, LUTs or plug-ins, or changes the original.
Capture a saved copy after Premiere finishes writing it. The development
preview accepts gzip Premiere project containers up to 128 MiB, with
256 MiB expanded size maximum, and requires one well-formed PremiereData
XML document. Capture and restore reject truncated XML and cap nesting at 512
and individual XML tokens at 8 MiB. These checks do not validate the project
objects inside or imply the project can reopen in Premiere.

Snapshots live privately in this checkout and are not included in VGit
clone, push, pull, playback, merge, or fsck. Back up the original project and
its dependencies separately. Treat restored copies as private project
files until you've reviewed the content and audience.
