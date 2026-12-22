# Disposable copy: static mono clip level

Among 81 Pouf saves and seven creator projects, two timeline placements explicitly own a recognized Internal Volume filter with a Level parameter. Model 63 has keys; only model 10 explicitly stores an unanimated Level. Implicit defaults, track/master levels, standard plugin filters and stereo are not covered.

[Version-pinned upstream sample and companion scripting API dump](https://github.com/Pouf/py-premiere/tree/fa267d0e381dd6394f7030e5b813871afbcd2a91/samples/models/minimal): `10_audio_volume.prproj`, `10_audio_volume.json`, and `63_audio_keyframes.prproj` (negative). Obtain real Git LFS files, not pointer text. No media, Adobe binaries or source fixtures are redistributed here.

The independent API dump describes Seq A, Audio 1, tone_440_1s.wav: Internal Volume Mono, mute false, Level 0.34999999403954, not time-varying. The saved clip 99 owns chain 124, filter 151 and Level 172; source and filter are both mono, input and output channel 0. The same stored scalar appears twice at different precision: the start sentinel contains 0.34999999404; the current value is 0.34999999403953552. A dB UI label is not a documented stored-value conversion law.

These Python scripts are not in the CLI ZIP. Use the [VGit source checkout](https://github.com/AasheeshLikePanner/vgit) at the commit in your `BUILDINFO.json`.

The experimental script permits only the digest of the characterized original and five exactly representable raw scalar targets. It changes both numeric strings, preserves every other decompressed XML byte, and never overwrites a file. It is not used by production commands.

```sh
python3 scripts/premiere-mono-level-scratch.py edit 10_audio_volume.prproj --scratch VGit-scratch-tone.prproj --set 0.5
python3 scripts/premiere-mono-level-scratch.py verify 10_audio_volume.prproj --scratch VGit-scratch-tone.prproj --set 0.5
python3 scripts/test-premiere-mono-level-scratch.py 10_audio_volume.prproj 10_audio_volume.json 63_audio_keyframes.prproj
```

Checking five edited copies validates serialization, not an observed change of loudness. The next distinct evidence is to open a disposable result in Premiere, inspect the actual Level, save/reopen, and compare native PCM renders against an unchanged original. There is no stereo, animation, merge, general native writer or native render claim.
