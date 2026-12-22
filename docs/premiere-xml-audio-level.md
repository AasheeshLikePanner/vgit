# Static stereo clip level in Premiere FCP7 XML
VGit carries one static, unbypassed `audiolevels/level` filter through XML import/export and applies it to playback. It keeps the exact scalar spelling (such as `0.5306540`) instead of converting to dB and back. The clip must be an unlinked, non-exploded stereo clip on an explicit stereo track with no output remap. Rendering requires a single two-channel stream. Animated levels, effect stacks and ambiguous routes are refused.

A [Premiere CC export excerpt](https://community.adobe.com/questions-729/getting-duration-out-of-pproticksin-pproticksout-1368450) shows level 0.530654 with scalar bounds 0..3.98109. The entire original layout uses split channels and a transition, and is **not** covered. [Blender Studio's interoperability test](https://studio.blender.org/blog/opentimelineio-in-blender/) independently documents the linear volume mapping. [Apple's interchange DTD](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/FinalCutPro_XML/DTD/DTD.html) allows richer parameter and routing structures, and [Adobe warns](https://helpx.adobe.com/uk/premiere/desktop/render-and-export/export-files/export-a-project-as-a-final-cut-pro-xml-file.html) that pan, gain and levels can differ after XML conversion.

The XML test control is authored, not a native Adobe export. To exercise its canonical round trip and refusal controls, run `go test ./xmeml -run TestPremiereStaticStereoAudioLevel`. For the independent PCM comparison, set `VGIT_STEREO_LEVEL_SOURCE` to the stereo music WAV in [Adobe's audio mixing lesson](https://www.adobe.com/learn/premiere-pro/web/professional-audio-mix) and run `go test ./play -run TestPremiereStaticStereoAudioPCM -count=1 -v`. The test conforms seconds 3–4 to stereo 48 kHz PCM before comparing against direct sample multiplication and signed-16 rounding; it uses distinct channel tones if a source is not supplied. No Adobe media is redistributed. This is offline playback evidence, not native Premiere sign-off.

## Source audio processing is not clip volume

The [FCP7 XML interchange DTD](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/FinalCutPro_XML/DTD/DTD.html) admits filters in an audio container. A filter inside a referenced file's `<media><audio>` is not the one supported clip-level filter. VGit refuses source audio filters, effects and transitions rather than playing the underlying file unprocessed. Inspect identifies the source and records the effect ID and direct keyframe count. Repeated definitions of the same file ID cannot hide processing; unreferenced media bins are not grounds to reject a supported cut. Older cuts may retain unsafe filters in otherwise opaque metadata: VGit refuses to export or render those without native processing. Raw native project backups are not modified.

Regression coverage uses the project structure from the [upstream Premiere export fixtures](../xmeml/testdata/otio-fcp-adapter/README.md) and a **controlled** source-level automation insertion. The public [FCP7 Audio Levels example](https://video.stackexchange.com/questions/20059/how-should-i-understand-audio-levels-in-fcp7-xml) illustrates fractional keyframe positions, not the native sound of our fixture. With actual [Adobe lesson music](https://www.adobe.com/learn/premiere-pro/web/professional-audio-mix), the old CLI produced identical decoded audio for the plain and modified files, despite three distinct volume values. This proves the old pipeline ignored the input, not what an Adobe export should sound like.

### Two clip keys do not establish a fade

The public [producer-saved project and in-Premiere scripting dump](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal)
(`63_audio_keyframes.prproj` and its matching JSON) provide an instructive
negative control. On Seq A's first audio track, the same mono clip Level has
two authored values, 0.2 at 1 s and 0.8 at 2 s. Its separately reported current
scalar is 0.35, **not** an alternate gain for the whole clip. The source trim
ends at 0.967633 s and the timeline clip begins at 4.971633 s. Neither the
source-relative nor sequence-relative interpretation places those keys inside
the audible clip. The producer files contain no isolated rendered ramp; they
cannot establish the sound between the keys or the application's interpolation
or time convention. A meaningful audio reference needs both keys inside the
audible trim, a known dry stem, and an aligned uncompressed Premiere export
of that same isolated clip. A track/composite mix or unrelated music is not
that reference.

Run the read-only dual-source check from the repository root (download the two
actual files, not Git LFS pointers):

    python3 -B experiments/premiere-parameter-witness/check-audio-keys.py 63_audio_keyframes.prproj 63_audio_keyframes.json

The check follows the sequence, track, clip, effect and parameter ownership
links before comparing the two independent representations. It reports tick
positions and trim, not a rendered result. FCP7 clip-level automation remains
blocked even if the XML retains a static value alongside the keys.

### Two different “Barbershop Promo” lesson files

Do not use the sequence name alone as provenance. Adobe's [Mix audio like a
pro](https://www.adobe.com/learn/premiere-pro/web/professional-audio-mix)
starter (`Social-Promo-Audio-Project.prproj`, SHA-256
`0f84de1069e7d0f3d7cc73f95739c0a6094dfc58303aa4e4cba7a1965831bb4b`)
has four placed audio clips, all with default volume and no explicit clip
effect. It does not contain a populated `Keyframes` record.

The [Color Match and Curves lesson](https://www.adobe.com/learn/premiere-pro/web/color-match-and-curves)
distributes a later same-ID sequence in `Social-Promo-Color-Project.prproj`
(SHA-256 `935a0b9e9ad0c63e7dc20a9c14b8ca5571db290c6a2219e065e6d3c079d115ca`).
Following the active audio track → music clip → component chain leads to
non-intrinsic filter `f14fee7d-fe5f-4202-b790-f53209e56411`. Its seven
keys are all on **Left** (parameter slot 3): 0, 5.034, 5.834, 22.098,
22.898, 28.638 and 29.438 seconds. **Right** has its own distinct static
value. The filter has 36 parameter slots including Link Sliders and Link
Keyframes, dB-labeled controls, and 1,206 bytes of opaque state. A pair of
numbers in one channel is not an intrinsic, linked stereo clip-gain ramp.
Neither public ZIP contains the FCP7 XML for that automation. No stock assets
are redistributed.

Apple's [FCP7 interchange DTD](https://developer.apple.com/library/archive/documentation/AppleApplications/Reference/FinalCutPro_XML/DTD/DTD.html)
permits optional interpolation fields on both the parameter and individual
keys, plus Bézier handles. The existence of those fields in the format does
not identify the interpolation law of this native filter. No linear-automation
preview or editable-merge claim is based on this lesson.
