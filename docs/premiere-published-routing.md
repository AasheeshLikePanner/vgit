# Published native audio controls: silence, and first-clip Balance

[Independent producer report and fixtures at the reviewed commit](https://github.com/Chiritsumo-Tsumugi/Premiere-Audio-Routing-Integrity-Doctor/tree/0984c2ee023c816fb6f9d1ea4a096e03a71d1877/reports/panel-layout-20261027).
From that folder assemble the two named project files, three WAVs and
extended-validation-summary.json; run `python3 scripts/check-premiere-published-routing.py DIR`.
Files are digest-pinned before decompression. No media lookup or rendering occurs.

The saved baseline matches the producer's reported digest. Its A1 track fader
is muted for the first 3.003 s; the A2 clip is muted for the next 3.003 s. The
baseline export contains 288,288 stereo sample frames at 48 kHz, all exactly zero.
This corroborates the **combination** of those two controls, not each control in isolation.

The producer then unmuted the track, enabled the second clip and corrected source
mapping. They exported once with first-clip Balance at 100, then centered at 0.
Comparing the two published WAVs directly: only first-clip left changes (143,760
sample values). All first-clip right and all second-clip samples are identical.
The first export's first-clip left channel was entirely zero.

**Positive save provenance fails.** The producer records final save SHA-256
`6403c375…`; the published positive project hashes to `7bfc2f70…`. No exact
hard-right project or isolated input stereo-l440-r880.wav was found in this
snapshot. The two WAVs qualify as a bounded channel-change reference, not proof
of an offline Balance implementation, audible law, native reopen or VGit render.
