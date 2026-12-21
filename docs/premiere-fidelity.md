# Premiere Pro fidelity

VGit can merge a checked subset of editorial cuts exported from Premiere. A native
project is not an XML or OTIO file, and a successful import does not prove that
Premiere will show the same picture or play the same mix.

## Which path to use

- **To merge edits across tools:** use OpenTimelineIO when both tools support the needed features, or inspect a Premiere Final Cut Pro XML export first. Verify the translation report as well; an effect dropped by Premiere cannot be detected from the XML alone.
- **To keep all saved Premiere layers and effects:** snapshot the original Premiere project. This preserves the bytes, not missing plug-ins, fonts, external media, or proof that the effects are editable through VGit.
- **To review the actual Premiere picture and mix:** attach a verified Adobe render. VGit's local preview is useful for supported cuts and comparisons, not a substitute for the native renderer. Neither an attached render nor a thumbnail can show that hidden layers survived or effects remain editable.

| Feature | Editable interchange | Native playback gate |
| --- | --- | --- |
| Cuts, trims, gaps, multiple tracks, linked A/V | Supported subset; verify source offsets, frame boundaries, links and media paths after reopening in Premiere. | Merge independent trims, check both boundaries and A/V sync, verify source is unchanged. |
| Reused clips, splits, mixed rates | Keep VGit IDs when present. Without them, use a unique source-range match or an unchanged lane and start to reconcile repeated clips. Refuse unresolved competing exact matches or tied source overlaps; this does not identify arbitrary movements of indistinguishable clips. Use rational frames or exact ticks. | Verify repeated occurrences, a split-versus-trim conflict, and fractional frame rates. |
| Lumetri, motion graphics, captions, transitions, time remapping, audio automation and nests | Not promised. XML can omit effects before VGit sees them; things it detects as unsafe must be reported rather than flattened. OTIO can carry editorial structure but does not specify how to render native effects. | Keep editable state in the native file. Render with Premiere and compare picture and audio. A render does not make effects mergeable. |
| Source media, fonts, plug-ins and linked compositions | Interchange references are not a self-contained media archive. | Check relinking and prerequisites on reopen. Mark missing dependencies as unverified rather than a pass. |

Sources: [Adobe XML translation limits](https://helpx.adobe.com/premiere/desktop/render-and-export/export-files/export-a-project-as-a-final-cut-pro-xml-file.html),
[OpenTimelineIO timeline semantics](https://opentimelineio.readthedocs.io/en/latest/tutorials/otio-timeline-structure.html),
[Adobe sequence locking](https://helpx.adobe.com/premiere/desktop/collaborate-with-others/collaborate-using-team-projects/sequence-locking-for-offline-editing.html).

## Three different artifacts, one revision

1. **Editorial cut.** Import a validated projection, with explicit effect and
   format limits. Distinguish mergeable, render-only, and unverified instead of
   stripping effects to make a merge pass. Adobe's [ProjectConverter](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/projectconverter)
   supports XML and OTIO in Premiere 26.2+.
2. **Native snapshot.** Let Premiere save a separate copy. Track project and
   sequence identity and source dependencies. Verify the original remains
   unchanged. [Project.saveAs](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/project)
   retargets the project handle, so reacquire the intended sequence before use.
3. **Rendered review copy.** Start with a full-sequence Premiere
   [EncoderManager](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/encodermanager)
   export and explicit preset. A proposed receipt must bind the exact commit,
   source snapshot, sequence, preset and output. Verify duration, frame rate,
   dimensions and audio before attaching. Reuse VGit's existing
   [attach and resume path](usage.md#kdenlive-native-playback), not a second
   playback engine. Merely finding a file or receiving a queue event is not
   proof it is complete or came from the right revision.

## Host acceptance project

**Proposed, not yet authored or rendered in Premiere.** Use original numbered
frames and independently identifiable 48 kHz audio pulses. Create a 1,350-frame
sequence at 30000/1001 fps, with a linked opening cut, b-roll above it, a second
use of the same source, a Lumetri adjustment layer, a nested sequence, a
dissolve, automated music and an independent sound-effects track. Retain a
clean cut-only variant for merge and a missing-media variant for failure tests.

- From one base in the clean variant, have two branches edit different cuts.
  Reopen the merge as a separate project and verify both frame boundaries and
  linked audio, with the original file unchanged. Check that an overlapping
  split-versus-trim is reported, not resolved by a guess.
- For the advanced variant, render via Premiere with a fixed preset. Verify the
  1,350 frame count, inspect frames around transitions and color changes and
  check audio pulse timing. Compare the host output to attached VGit playback.
  Record app version, platform, format, timing and translation warnings.
- For failures, reject interrupted or truncated renders, stale revisions and
  offline media. Report which stage failed without saving the original.

The private 46-track template is a **layout** stress case; it has no populated
edit. Separate native fixtures cover transitions, Lumetri and audio automation.
Neither is the all-in-one project above. The checked-in Premiere XML exports
are interchange regression fixtures, not Premiere host execution or proof of
native effects surviving a round trip.

See the [native host acceptance gate](premiere-native-acceptance.md) for
required dependencies, independent renders, and wrong-output controls.
