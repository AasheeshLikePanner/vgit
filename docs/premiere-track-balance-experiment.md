# Native-file experiment: one audio track's Balance

The [Professional audio mix](https://www.adobe.com/learn/premiere-pro/web/professional-audio-mix) lesson saves three track-level Balance parameters. All three have the same static sentinel and current value 0.5. Choosing by label, number or a global text replacement would therefore be unsafe.

The disposable-copy experiment accepts only the pinned original Audio lesson file and an exact track UID: Barbershop Promo > A2 > StereoToStereoPanProcessor 420 > parameter 465. A2 has two timeline placements and a stereo inlet on the master mix. Its fader and meter are separate from the panner. The selected parameter has one static sentinel, a matching current value and no key array; the processor has no opaque child. The timestamp, inverted flag and all other bytes are intentionally retained. Automation mode 1 is recorded; we make no claim about its behavioral meaning.

The [Color Match and Curves](https://www.adobe.com/learn/premiere-pro/web/color-match-and-curves) lesson independently retains the same A2 track UID, parameter label, raw current value and sentinel; the processor and parameter are renumbered 427 and 480. This second save corroborates the structural interpretation, not the amplitude law or validity after reopening. It is deliberately refused as an edit source.

These Python scripts are not in the CLI ZIP. Use the [VGit source checkout](https://github.com/AasheeshLikePanner/vgit) at the commit in your `BUILDINFO.json`.

From the repo root, with the two original lesson projects available locally:

```sh
uid=9d2edb31-b9b7-4c8f-81c0-845103ecfd36
python3 scripts/premiere-track-balance-scratch.py edit Social-Promo-Audio-Project.prproj --track-uid "$uid" --expect 0.5 --set 0.25 --scratch VGit-scratch-balance.prproj
python3 scripts/premiere-track-balance-scratch.py verify Social-Promo-Audio-Project.prproj --track-uid "$uid" --expect 0.5 --set 0.25 --scratch VGit-scratch-balance.prproj
python3 scripts/test-premiere-track-balance-scratch.py Social-Promo-Audio-Project.prproj Social-Promo-Color-Project.prproj
```

Only raw 0.25 and 0.75 are offered. Tests change both serialized scalar strings, compare the entire decoded XML independently, and confirm that the other two Balance settings are unchanged. No general mixer writer, pan law, audio rendering, native reopen or production merge is being claimed.
