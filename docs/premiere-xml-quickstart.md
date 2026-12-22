# Try the Premiere XML workflow without Premiere

This five-minute exercise generates two color clips and three Final Cut Pro 7
XML (`xmeml`) cuts. Two branches make different edits to the same base. Merge
them, check the returned XML, and render the result. Nothing is downloaded
except Go build dependencies; no Adobe software or stock footage is needed.
The generated XML is a synthetic test, not an Adobe export or a native
Premiere compatibility check.

## Set up

You need Go 1.25.4+, Python 3.9+, FFmpeg with the `libx264` encoder, and
FFprobe. From a checkout containing this guide, run in Bash:

~~~sh
work=$(mktemp -d)
go build -o "$work/vgit" ./cmd/vgit
python3 scripts/premiere-xml-demo.py "$work/two-cuts"
cd "$work/two-cuts"
vgit="$work/vgit"
~~~

## Inspect, save, merge

~~~sh
for cut in base opening ending; do
  "$vgit" premiere inspect "$cut.xml"
done
~~~

Proceed only if all three say **Supported XML cuts.** An incompatible but
readable XML produces a report and exits successfully. Scripts should check
`compatible: true` in the `-json` report, not just the shell exit status.
Inspection checks only the XML, not the source media or features Premiere may
have left out. For a real example of a refused export, inspect
[`premiere_example.xml`](../xmeml/testdata/otio-fcp-adapter/premiere_example.xml)
from the checkout. It has transitions and nested sequences.

~~~sh
"$vgit" init base.xml
"$vgit" save -m "Base cut"
"$vgit" branch first HEAD
"$vgit" branch second HEAD
"$vgit" switch first
"$vgit" save opening.xml -m "Trim three frames from the opening"
"$vgit" switch second
"$vgit" save ending.xml -m "Trim four frames from the ending"
"$vgit" merge first -m "Keep both trims"
"$vgit" conflicts
~~~

`init` creates an empty repository and remembers `base.xml`; `save` records
the first version. `switch` changes the history branch, not the XML on disk.
Pass the edited XML explicitly on each branch. The merge should report no
conflicts. If trying your own cuts and a conflict appears, resolve it before
checking out.

## Check the result

~~~sh
"$vgit" checkout HEAD merged.xml
"$vgit" status merged.xml
"$vgit" fsck
"$vgit" render HEAD -o merged.mp4
ffprobe -v error -count_frames -select_streams v:0 \
  -show_entries stream=nb_read_frames -of csv=p=0 merged.mp4
~~~

`status` should say **no changes since the last commit**, `fsck` should
verify four commits, and FFprobe should count **43 frames** at 25 fps:
22 red frames followed by 21 blue. The XML has opening source frames
`[3, 25)` followed by ending source frames `[0, 21)`. Both trims survived.

For real footage, keep the original project and use a new filename for the
checkout. The [XML feature report](premiere-xml-inventory.md) explains what
VGit may refuse. The [Premiere UXP preview](../integrations/premiere-uxp/README.md)
is a separate optional tool for exporting and importing inside Premiere.

### Source and master effects

A clip-level Opacity control is not a source- or master-clip effect. If the XML
describes processing on the referenced source file or on its referenced bin
master, inspection names that effect and saving the cut stops rather than
rendering the raw footage. Effects on unrelated bin masters are not blockers.
This checks processing actually present in the XML; Premiere may omit native
effects when exporting interchange XML.

Already saved a cut with an older importer? If source-file processing survives
in its stored descriptor, VGit refuses checkout and rendering. Older cuts did
**not** store separate bin-master definitions: nothing in such a cut can recover
or prove absence of a lost master effect. Reinspect the original project XML.
