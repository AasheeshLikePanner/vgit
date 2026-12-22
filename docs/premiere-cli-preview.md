# VGit CLI development preview

This ZIP contains the command-line program, not the Premiere UXP panel or a
Premiere installer. Use it for VGit's supported Premiere XML and OpenTimelineIO
workflows. The Mac and Windows candidates are cross-compiled; neither a native
CLI run nor an Adobe round trip is implied. The binaries have no Apple Developer
ID notarization or Windows Authenticode signature. Nothing here requires a paid
signing account. If the operating system blocks an unsigned executable, use the
source build below rather than turning off its protections.

## Use a candidate

| Your machine | ZIP | Executable |
|---|---|---|
| Mac with Apple silicon | `vgit-darwin-arm64.zip` | `vgit` |
| Mac with Intel | `vgit-darwin-amd64.zip` | `vgit` |
| Windows x64 (Intel/AMD) | `vgit-windows-amd64.zip` | `vgit.exe` |
| Linux x86-64 | `vgit-linux-amd64.zip` | `vgit` |

Compare your ZIP's SHA-256 with the separately supplied `SHA256SUMS.txt`.
On macOS use `shasum -a 256 file.zip`; on Linux use `sha256sum file.zip`; on
Windows use `Get-FileHash -Algorithm SHA256 .\file.zip` in PowerShell.
The hashes detect changes in bytes; they are not signatures.

Extract the ZIP to a user-owned folder. From a terminal, run the executable with
`--help` using its full path. If your extractor dropped the executable bit on
macOS/Linux, run `chmod u+x /path/to/vgit`. In PowerShell use
`& 'C:\path\to\vgit.exe' --help`. Go to the folder containing your copied export
before running commands that use the current directory as the VGit project.

## Default alternative: build the matching source locally

Use the matching VGit source checkout and Go 1.25.4 or later. Remote branches
may not yet contain the development-preview commit in `BUILDINFO.json`.
No global installation is required; from the checkout root:

~~~sh
# macOS / Linux: one local executable
CGO_ENABLED=0 go build -mod=readonly -trimpath -o ./vgit ./cmd/vgit
./vgit --help
~~~

~~~powershell
# Windows PowerShell: one local executable
$env:CGO_ENABLED = '0'
go build -mod=readonly -trimpath -o .\vgit.exe .\cmd\vgit
.\vgit.exe --help
~~~

First build may need to download the module versions pinned in `go.mod` and
`go.sum`. Make sure `go version` reports the Go language toolchain. For VGit
rendering, media import/proxies, and the review render receipt, install trusted
`ffmpeg` and `ffprobe` executables on PATH. Neither is bundled. For native XML
export/import and Adobe Media Encoder queueing, load the separately supplied
Premiere UXP development preview and follow its desktop acceptance checklist.

For native `.prproj` files, run `vgit premiere help scratch-controls` for the
source-checkout control finder and read-only copy verification described in
`docs/premiere-scratch-controls.md` at the source commit in BUILDINFO.json.
The standalone binary displays the instructions without executing Python.

## Safe check with a copied export

From a disposable folder containing `cut.xml`, invoke your selected VGit
executable (prepend its absolute path if it is not on PATH):

~~~sh
vgit premiere inspect cut.xml -json
vgit init cut.xml
vgit save cut.xml -m "premiere xml smoke check"
vgit checkout HEAD roundtrip.xml
vgit status roundtrip.xml
vgit fsck
~~~

An incompatible or unsupported XML must stop at preflight. Do not pass a
native `.prproj` to `vgit init` or `vgit save`, and never target an original
project with `vgit checkout`. Successful VGit checkout does not prove native
Premiere playback or perfect fidelity. Inspect returned cuts in a separate
Premiere project.

## Try the two-branch merge from the ZIP

No checkout, Go, or Adobe software is needed for this example. You need
Python 3.9+ and both `ffmpeg` (with `libx264`) and `ffprobe` on PATH. Open a
fresh terminal in the extracted candidate folder. Use the setup for your OS:

~~~sh
# macOS / Linux (Bash)
vgit_cli="$PWD/vgit"
vgit() { "$vgit_cli" "$@"; }
python3 scripts/premiere-xml-demo.py two-cuts
cd two-cuts
~~~

~~~powershell
# Windows PowerShell
$vgitCli = (Resolve-Path .\vgit.exe).Path
function vgit { & $vgitCli @args }
py -3 .\scripts\premiere-xml-demo.py two-cuts
Set-Location two-cuts
~~~

The generator refuses an existing `two-cuts` folder. It creates its own red
and blue video clips and three synthetic XML cuts. First run these in either
shell; only continue if all three say **Supported XML cuts**:

~~~text
vgit premiere inspect base.xml
vgit premiere inspect opening.xml
vgit premiere inspect ending.xml
~~~

~~~text
vgit init base.xml
vgit save -m "Base cut"
vgit branch first HEAD
vgit branch second HEAD
vgit switch first
vgit save opening.xml -m "Trim the opening"
vgit switch second
vgit save ending.xml -m "Trim the ending"
vgit merge first -m "Keep both trims"
vgit conflicts
vgit checkout HEAD merged.xml
vgit status merged.xml
vgit fsck
vgit render HEAD -o merged.mp4
ffprobe -v error -count_frames -select_streams v:0 -show_entries stream=nb_read_frames -of csv=p=0 merged.mp4
~~~

Expect no conflicts, no changes after checkout, four intact commits and **43
video frames at 25 fps**: 22 red, then 21 blue. Open `merged.mp4` to see the
result. This is a synthetic interchange demo, not a native Premiere test.
An MP4 export refuses pieces with offline media instead of writing a review
slate or silent substitute. Relink the affected source and export again; a
refusal leaves any existing destination untouched.

## Preview a whole supported sequence from the ZIP

For a supported XML and its matching source media, use:

~~~sh
vgit premiere preview-sequence cut.xml -media-dir ./media -o new-review.mp4
~~~

This is a bounded, read-only picture review with a silent stereo track. It
refuses authored timeline audio rather than dropping a mix. See the included
[whole-sequence review guide](premiere-sequence-review.md) for the exact
layer, effect and rate limits. The reference-test scripts mentioned in the
guides are available in the matching source checkout, not the CLI ZIP.

## Experimental static Overlay preview

`vgit premiere preview-overlay` can render a narrowly supported picture-only
Overlay range from a Premiere XML export. It does not import editable effects,
render the sequence's audio mix, or replace Premiere. See
[the Overlay preview guide](premiere-static-overlay.md) for the exact scope.

## Restore a local Premiere project copy

Use [local Premiere project snapshots](premiere-project-snapshot.md) to
preserve an already saved project as opaque bytes alongside a full VGit
revision. This does not edit, sync or merge the native project.

## Rebuild the four archives

Use Python 3.10+, the exact local Go toolchain and Git checkout listed in
`BUILDINFO.json`, and a new output directory outside the checkout:

~~~sh
python3 scripts/package_premiere_cli.py /tmp/vgit-cli-candidates
~~~

Use repeatable `--target darwin/arm64` (or another table target) for a subset.
The builder uses the [Go toolchain's](https://pkg.go.dev/cmd/go) pinned module
graph, `CGO_ENABLED=0`, `-trimpath` and a clean embedded Git revision. Each
archive includes the executable, actual `go version -m -json` metadata, binary
hash, and licenses/notices for Go and linked modules. ZIP order, dates, and
modes are fixed; use the same Go and Python/zlib versions for byte comparison.
Archive creation does not run cross-compiled executables or test Adobe apps.


## Compare two review exports

For a no-edit native round trip, render the same saved sequence twice with
the same Adobe version, dependencies, renderer, and preset. Then compare
the two local MP4, MOV, M4V, or MKV files with Python 3 and FFmpeg
(requires `-enc_time_base demux`):

```sh
python3 scripts/compare-premiere-review.py --require-audio --distinct-files reference.mp4 roundtrip.mp4
```

This strict local check compares stream format and timing, then each decoded
video frame and audio packet. It reports the first difference in the first
affected stream. Check exit status: 0 is exact equality, 1 is a difference,
and 2 means comparison could not run. Omit `--require-audio` for intentional picture-only comparisons. The required audio stream might still be silent: check known audible cues independently. Distinct files do not establish independent exports. Matching pixels and samples don't
establish file provenance or test effects that aren't in your sequence.
Different packet boundaries or encoder settings can cause a mismatch even
when the review looks or sounds the same. This is not a fuzzy quality test.
The comparison reads both files and doesn't edit either one.

Optionally add `--fast-reject` when diagnosing suspected bad exports. It can
report a confirmed difference in the first decoded picture frame without
checking the rest of either file. Matching, unreadable, or timed-out prefixes
fall back to the full comparison. It never reports a pass from the first frame
alone. Leave the flag off if you need full video decoding before classifying
a picture mismatch; fast rejection does not diagnose damage later in the files.
