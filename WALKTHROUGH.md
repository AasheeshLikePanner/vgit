# Walkthrough and architecture notes

Play the recording with sound. The two trims are easy to tell apart by ear. The recording is from the running vgit review app and uses the original *Tears of Steel* dialogue. The public interactive demo uses prepared vgit renders. [61-second recording](https://aasheeshlikepanner.github.io/vgit/media/walkthrough.mp4) · [Interactive demo](https://aasheeshlikepanner.github.io/vgit/)

## What to show

Times are approximate positions in the existing recording.

| Time | What’s on screen | What the viewer should notice |
| --- | --- | --- |
| 0:00–0:05 | Open the saved shared cut. | The editor and agent start with the same sequence. |
| 0:05–0:15 | Open the editor’s save, then the agent’s save on its own branch. | Both shortened the pause before the same line. Their branch histories are independent. |
| 0:15–0:23 | Open **Merge** and choose **Preview merge**. | The combined cut opens before either branch moves. The dialogue trim needs a choice. |
| 0:23–0:35 | Play the editor’s trim, then the agent’s. | Listen to the start of the line. The editor’s trim keeps the first word and the agent’s cuts into it. |
| 0:35–0:45 | Keep the editor’s trim, then apply the merge. | The choice updates the preview. Applying it saves the reviewed result on the editor branch. |
| 0:45–1:01 | Play the saved merge and hold for the credits. | The full line is audible in the merged cut. The two source edits are still in history. |

## What the app is doing

| Moment | Behavior |
| --- | --- |
| Save | The importer maps the editor export to clips, tracks and exact source ranges. A commit points to an immutable timeline tree and its parents. SHA-256 identifies the stored objects, so unchanged parts of the cut can be reused. A branch points to a commit. Camera originals stay where they are. |
| Compare | The shared ancestor gives both sides the same starting cut. Stable clip IDs tell the merge which shot each trim changed. Both candidates retain their own timing and can be played independently. |
| Preview and decide | The merge keeps compatible edits and records competing ones with their base, editor and agent values. The preview uses a provisional choice so the cut can play. Choosing a side recalculates the cut and the playback manifest. |
| Apply | Publishing checks that both branch tips, the decided timeline and its playback still match the review. A concurrent save or replacement render can make a preview stale. The branch ref moves under lock only after the commit objects are written. A delayed push must contain the destination’s current tip. |
| Play the saved cut | A trim can change later positions on the main storyline. Anchored overlays and audio cues follow their source frames, and fixed tracks keep their timeline positions. The renderer uses the saved timeline and media to build short pieces. Native app renders can be attached for effects owned by the editor. |

The recording demonstrates a dialogue conflict through publication. The engineering note covers the separate 7,000-clip merge benchmark, interruption and concurrent-write tests, the 324-frame cloud merge and undo check, and the gap between cold raw seeks and prepared review. [Engineering note](BLOG.md) · [Verification](VERIFICATION.md)
