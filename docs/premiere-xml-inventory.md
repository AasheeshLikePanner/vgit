# Premiere XML fidelity

Export one Premiere sequence as Final Cut Pro XML. Before saving it with VGit:

```sh
vgit premiere inspect cut.xml
vgit premiere inspect cut.xml -json
```

Inspection never reads linked media or writes your repository. Use the JSON
`features` list for the location, category, and handling of each reported
feature. An effect also lists the interchange ID, name, media/type, and counts
of parameter elements and their immediate keyframes, when encoded in XML.

| Handling | What it means |
| --- | --- |
| `cut_model` | VGit models the relevant cut information, such as a disabled clip, recognized mixed rates, clip links, or split stereo channel routing. |
| `xml_only` | Kept as exported data, not interpreted as a Premiere editing or rendering feature. Examples include sequence/source timecodes, markers, and format declarations. |
| `blocked` | The import refuses the sequence rather than flattening a feature or silently ignoring unknown sequence/track/clip fields. |
| `not_carried` | Explicitly not round-tripped, such as Premiere's old clip source ticks and master-clip indexes. |

The report covers what this XML contains, not the original `.prproj`. A
compatible report means **the exported cuts can be imported**, not that all
Premiere features transferred, that media are available, or that native playback
matches. Keep the original project and use a fresh XML filename for checkout.

Known blockers include nests, multicam, titles, generators, transitions outside the [calibrated centered dissolve](premiere-dissolve-calibration.md), captions,
filters, active LUT/color metadata, non-neutral audio pan/balance, and audio
routing outside mono/stereo. A nested definition stays blocked; its contents are
inventoried for up to four nested levels. This is not a way to merge native
Premiere effects. The normal workflow must stop on a blocker, or work with a
separate baked copy that deliberately turns those effects into source media.

The regression gallery uses [published Premiere XML fixtures](../xmeml/testdata/otio-fcp-adapter/README.md),
including a graphic filter, a color generator, a Time Remap filter with keyframes,
cross-dissolves, nests, disabled clips, and split stereo. The fixtures do not
include the associated media or validate reopening inside Premiere.

### Static Opacity on a normal video clip

One Premiere-authored FCP7 video `opacity` filter with a constant percentage
(0–100) can be imported, merged, checked out, and drawn in the review renderer.
An independent trim can merge with opacity; competing opacity edits conflict.
This applies to normal compositing on a regular clip with no other filter.
Animated opacity, masks, alternate blend modes, bypassed filters, and unknown
parameters still block import. XML interchange is not a native Premiere test.
