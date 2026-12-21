# Premiere desktop acceptance

**Status: unverified development preview.** Linux tests cover the panel against
host mocks and the XML workflow. They do not prove the plugin loads in Premiere,
that a native timeline can round-trip, or that AME produces a matching render.
Run this checklist on a desktop before inviting editors to use their projects.
Run separately on macOS and Windows before claiming support was verified on both.

## Load the development plugin

- [ ] Record OS, Premiere (26.2+), UXP Developer Tool (2.2+), and Adobe Media
  Encoder versions. Only **Queue in Media Encoder** requires compatible AME.
- [ ] Unzip the archive. Do not rename it to `.ccx`. Keep all files together.
  This is source, not an installable or signed package from Adobe.
- [ ] Enable Developer Mode in [UXP Developer Tool](https://developer.adobe.com/premiere/uxp/introduction/essentials/dev-tools/)
  and in Premiere’s **Settings/Preferences > Plugins**. Restart Premiere.
- [ ] With Premiere running, use [Add Plugin in UXP Developer Tool](https://developer.adobe.com/premiere/uxp/plugins/tutorials/udt-deep-dive/plugin-management),
  select the extracted `vgit-premiere-uxp/manifest.json`, and click **Load**.
  If the app is not connected or load fails, check the connected host and
  the UDT Logs before going on.
- [ ] In Premiere, open **Window > UXP Plugins > VGit Interchange**. Open a
  disposable project, select a sequence and verify the project, sequence and
  track counts after **Refresh**. Unzip the separate VGit CLI preview for your
  OS and verify its executable with `--help`. It is not bundled in this archive.

## Try the supported XML round trip

- [ ] Work on disposable copies with local media. Record a hash of the saved
  untouched base `.prproj` before testing; keep a backup. Start with two
  ordinary linked picture/audio clips, known trims, a known gap and no effects.
- [ ] Export base XML with the panel. Save copies and trim a different clip in
  each; export each copy. Use the [two-branch walkthrough](README.md#try-a-two-branch-merge)
  to merge and check out. Make a second checkout in which both people edit the
  same clip differently; confirm VGit reports a conflict before treating it
  as a clean merge.
- [ ] Return the first merged XML via **Import into new project**. Open the new
  `VGit-review.prproj`. Confirm both independent trims, the expected timeline
  position and gap, track order, linked audio, playable media, and Adobe's
  translation report. Rehash the untouched base and confirm an exact match.
- [ ] Cancel a picker, switch the active sequence during a picker where the
  host permits it, and make two exports to the same parent. An aborted request
  must not export a different sequence; repeated exports must not overwrite.
- [ ] If testing a feature outside supported XML interchange (nests, MOGRTs,
  effects, speed changes, routed audio, captions), log it separately. A native
  preview that plays an effect does not make it safe to merge or round-trip.

## Try a native review render

- [ ] Use a saved copy and a trusted H.264 MP4 `.epr`, full sequence. Pick an
  exact known constant FPS and duration for the smoke case (for example, 60
  frames at 30 fps), known output dimensions, and an audible stereo marker.
- [ ] Pause AME before queuing. The panel must say **Queued**, not **Render
  complete**. Then run the job in AME. Confirm the panel's exact path and a
  nonempty `review.mp4` in its fresh folder. A second run to the same parent
  should get a distinct path. Cancel a separate queued render and verify that
  an unrelated AME job cannot mark that render complete in the panel.
- [ ] Play the actual file: check start/end images, both trims, gap, sonic
  marker and picture/sound sync. The panel’s completion notification verifies
  only Adobe’s matching completion event and a nonempty file. It does not
  verify the codec, exact frame count, audio timing, effects, or fidelity.
- [ ] For technical checks, follow `premiere-render-receipt.md` in the
  outer local handoff (or `docs/premiere-render-receipt.md` in the source checkout) and run `vgit premiere pin-render` before queueing and
  `vgit premiere verify-render` with the matching inputs after. Run a separate
  native effects comparison when required. A passing receipt does not attest
  to effect equivalence or encoder identity. Use H.264 MP4 for this gate;
  the review queue accepts MP4 and MOV; use a compatible preset.

### In-app export, separately from AME

- [ ] On a supported Premiere host with AME not installed, use a disposable
  saved project and the same smoke preset. **Request in Premiere** should be
  available even when **Queue in Media Encoder** is unavailable. Request one
  export, examine the unique expected path, and compare the actual decoded
  picture and audio against Premiere’s manual Export workspace output.
- [ ] **Check Premiere output** must remain unverified before and after bytes
  appear, even when another in-app export completes. Repeat with a cancellation
  or denied output. During an unverified request, repeated clicks and reopening
  the loaded panel must not release either render button. Disk presence also
  must not release them. After checking Premiere, explicitly click **Allow
  another render** and repeat to the same parent. No in-app request may use AME
  or replace an existing result. Keep the first result untouched.

Record pass/fail/skipped per host, plus build hash and non-sensitive evidence.
Use UDT **Unload** and then remove the added development entry to roll back.
Leave the user’s original project and source media unchanged.

For receipt setup, Refresh shows the project path and active sequence GUID as
reported by Premiere. Verify the scratch path and save state in Premiere
itself. The panel cannot certify that the file contains every unsaved edit.
