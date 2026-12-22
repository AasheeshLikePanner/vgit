# Five joins in the Barbershop music edit

Two independently saved Adobe lessons share the Barbershop Promo sequence UID.
The [audio project](https://www.adobe.com/learn/premiere-pro/web/professional-audio-mix)
has the music in its bin and two dialogue clips on A2. In the [color project](https://www.adobe.com/learn/premiere-pro/web/color-match-and-curves)
A2 owns a RemixClip sourcing a nested sequence named Auto Reframe, not a
straight trim of the WAV named on the clip. That nest contains six stereo
music placements joined by five two-sided Constant Power transitions. The
main sequence also contains a separate tail fade, not counted in these five.

Every join links the same transition from the outgoing tail and incoming
head. Its start plus alignment equals both clip boundaries in native ticks.
At 44.1 kHz the first two cuts land on samples 133632 and 464384. The other
three are off the sample grid; comparisons retain exact ticks and fractions.

Each outgoing trim before its cut and incoming trim after the cut provides
16,500–16,522 complete source sample frames. All ten windows have signal on
both channels, with minimum measured channel peak 15,279 signed-16. Both
Adobe ZIP directories list the same WAV filename, byte count 16,947,062 and
CRC32 97950619; the test pins the actual WAV by SHA-256. It does not assume
how the mixer extends or blends these source samples.

The [py-premiere 06/31 pair](https://github.com/Pouf/py-premiere/blob/fa267d0e381dd6394f7030e5b813871afbcd2a91/tests/roundtrip/test_transition_create.py)
really adds a 2.002-second fade at zero in Seq B; its only nested tone starts
after 4.97 seconds. That separate pair cannot calibrate a fade against sound.

```sh
python3 scripts/check-premiere-remix-joins.py Social-Promo-Audio-Project.prproj Social-Promo-Color-Project.prproj music.wav
python3 scripts/test-premiere-remix-joins.py Social-Promo-Audio-Project.prproj Social-Promo-Color-Project.prproj music.wav /path/to/py-premiere/samples/models/minimal
```

These are broad lesson revisions, not a single-effect A/B; neither provides a
paired isolated mix for the five joins. No native edit, reopen, mix curve or
matching render is claimed.
