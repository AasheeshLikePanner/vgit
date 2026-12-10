# A video merge conflict should be something you can play

Code has git. Video has `final_v3_actual (1).mp4`.

Cardboard put this on their list of hard problems (number 10, "Version Control"). They want people to branch a video project, work on it at the same time, merge, and fix conflicts. They're also clear about why it's hard. Git's ideas don't carry over: editors don't think in commits or diffs, and a conflict in video looks nothing like a conflict in code. So they ask three questions:

1. What does a diff look like for a timeline?
2. How do you show a conflict so an editor can fix it without friction?
3. How do you make it powerful enough for real teams, without anyone having to learn git?

I built vgit to answer those three. It's open source, and it's tested on real footage. Here's how it works, in plain words.

**[Try the demo →](https://aasheeshlikepanner.github.io/vgit/)** An editor and an AI agent edited the same cut of *Tears of Steel*. vgit merged everything they agreed on and stopped at four disagreements. You decide each one by watching and listening.

---

## Question 1: what does a diff look like for a timeline?

Not like code. A diff in code says "line 42 changed". A diff of a timeline should say what an editor would say:

```
$ vgit compare
trimmed in 1, changed 2, swapped media 1 (net -2.33s)
  0:00.000  changed the effects on Music
  0:00.250  replaced media of Lower third
  0:03.000  trimmed start of Shot 2 · dialogue, everything after rippled -2.33s
  0:06.667  changed the effects on Shot 3
```

That's what `vgit compare` prints for the editor's side of the demo, word for word. In the review screen, every clip that changed gets an outline on the timeline, and you can play the change: the same moment before, then after.

To get this right, vgit stores a version as the timeline itself, not as a video file. Every clip, every track, every trim, every effect setting is data. Two things make that work:

- **Time is exact.** 23.976 fps is really `24000/1001`, so vgit keeps every time as an exact fraction. A 3-hour cut never drifts by a frame, and two people who trim to the same frame get exactly the same number.
- **Every clip keeps its identity.** Each clip gets an id that survives exporting, re-importing, and editing apps that throw away extra data. If you swap the graphic in a slot, it's still the same clip with new media. This sounds small. It's the reason a merge knows "you both changed *this* clip" instead of seeing random deletes and adds.

## Question 2: how do you show a conflict?

You play it.

In the demo, the editor trimmed a pause and kept the line. The agent trimmed further and starts 0.36 s into the first spoken word. On paper the conflict is `in: 815/6 vs 3287/24`. On screen both cuts look fine. You only hear the problem, so that's how vgit shows it: both sides of every conflict render at the same moment, and you pick by eye and ear.

The demo has four conflicts, because real ones aren't only trims:

| Conflict | Editor (`main`) | Agent (`agent/tighten-dialogue`) |
|---|---|---|
| Trim | Keeps the whole line | Starts 0.36 s into the line |
| Title | "Directed by Ian Hubert" | "Dir. Ian Hubert" |
| Music | Lowered to -10 dB | Removed |
| Grade | Warm | Teal-orange |

You decide each one on its own: the editor's trim, the agent's title, whatever you want. The whole cut plays with your choices. All 16 combinations were really merged, resolved and rendered by vgit, with every frame counted.

One rule matters a lot here: **a merge never blocks.** In git, a conflict leaves you with a broken file. In vgit, the merge saves a cut that plays right away, using your side of every disagreement, and lists the decisions still open. You can watch the merged cut first and decide later.

## Question 3: powerful, but no git

**The words are editing words.** `save`, `versions`, `compare`, `try` an idea, `bring` it in, `take` one change from another version, `undo` one change. The git names still work for agents and scripts.

**Your editing app stays the working copy.** You keep editing in Resolve or Premiere (or anything that exports OTIO or Premiere XML). vgit reads the export. Nobody switches tools.

**Footage is never copied.** A version is the timeline, a few kilobytes. Footage is recognised by its size plus 32 small samples from across the file. A 10.9 GB 4K file costs a 32 MB read to identify, not a full pass. The same file in the cloud gets the same identity, so a laptop and a server agree on what a version uses.

---

## How it works inside

```
 Editing app ── export (.otio / .xml) ──▶  vgit save
                                              │
                ┌─────────────────────────────┴─────────────┐
                ▼                                           ▼
     version = the timeline as data              footage stays where it is
     (stored by content, never edited)           (recognised by 32 samples)
                │
     ┌──────────┼───────────────┐
     ▼          ▼               ▼
  compare     merge          play / render
  (edit-      (field by       (2 s pieces, cached and
   words)      field)          shared between versions)
```

### Saving is safe even when everyone saves at once

The scary case is two people, or ten AI agents, saving to the same branch at the same moment. In most tools, the last one wins and the others' work quietly disappears.

vgit does it in three steps:

1. **Every saved thing is written once and never changed.** It goes to a temporary file, is flushed to disk, then renamed into place. If the power dies mid-save, you get either the whole thing or nothing, never half a file.
2. **Moving a branch takes a lock** on the project, so only one save can move it at a time, across separate programs, and across machines that share a folder on a filesystem with proper locks.
3. **A save only lands if the branch is still where you last saw it.** If someone else saved first, yours is refused as "stale" instead of overwriting theirs. You reload and try again. Agents get the same answer over the API: HTTP 409, re-read, retry.

This isn't just theory. One test runs 20 writers racing to move the same branch: exactly one wins. Another runs 10 agents editing the same branch at once: all 10 edits land, none are lost, and the others simply retry.

### Merging, field by field

A merge looks at three timelines: yours, theirs, and the last version you both had (the "base"). Then it goes clip by clip, and inside each clip, setting by setting.

- **Different settings of the same clip merge cleanly.** You trim the head and they trim the tail: you get both.
- **The same setting changed two different ways is a conflict.** You both trimmed the head, differently. vgit records what the base had, what you did, and what they did.
- **The order of clips merges too.** If you both insert shots at the same spot, yours go first and theirs follow, never shuffled together. If you both move the same clip to different places, that's a conflict.
- **Sync survives.** A sound effect or B-roll can be anchored to a frame of the shot underneath. If you add a sound effect on a word while they cut a pause earlier in the film, the merged sound effect still lands on the word. Things that aren't anchored, like a music bed, get a warning if the picture under them moved.
- **Deleting is handled honestly.** If you deleted a clip they changed, or they moved something you deleted, that's a conflict with both sides saved, never a silent choice.

### Many merges, not just one

Real projects merge again and again: main into a branch, the branch back into main, two branches into each other. For every merge, vgit finds the closest version both sides share, and it picks the same one every time, even when branches have merged back and forth. Two more rules keep repeated merges sane:

- **You can't stack unresolved merges.** If a branch still has open decisions, vgit asks you to settle them before merging again. Conflicts never pile up silently.
- **You can take or undo a single change.** `take` brings one change from another branch without the rest. `undo` takes back one change and keeps everything after it. Both run through the same merge, so they can also stop and ask.

### Playing any version without exporting

Every version is cut into 2-second pieces. Each piece is rendered when someone watches it and saved by what it contains. Two versions that share a stretch of edit share those pieces, so after a merge, only the parts that actually changed need new renders.

vgit draws what every editing app means the same way: cuts, layers, position and scale, speed, fades, volume, and titles with transparency. It doesn't try to copy anyone's colour grading or plugins. For those, vgit tells the editing app exactly which stretches changed, the app renders them, and the render is saved with that version. In the demo, the grade is the one thing a stand-in for the editing app drew, and the page says so.

---

## What real footage broke

Everything here was found by running vgit on real media.

- **Frames went missing.** On a cloud machine, a 13.5-second merge came out at 317 frames instead of 324: the last frame of every 2-second piece was dropped on that FFmpeg version. The video looked fine and was wrong. Now every cloud run counts the frames: 324 of 324.
- **Cloud previews were slow.** Watching a 5.5-second conflict from 4K footage in the cloud took 462 seconds on a bad home connection, because the same bytes were downloaded again for every piece. vgit now keeps them in a local cache, fetched over parallel connections. On a repeatable slow link, the agent's side of a conflict went from 14.4 s to 1.7 s, with identical frames.
- **Renders could hang forever,** about 1 run in 160 under heavy load. After the fix, 600 of 600 runs finished, with identical output.
- **Building the demo found three merge bugs:**
  - Both sides swapped the same title graphic, and the merge kept both titles stacked on top of each other. Now that's a conflict.
  - Adding a music track muted the dialogue. Now a shot only goes quiet when its own sound sits on a sound track.
  - Two versions differing only in their grade could share one render. Now the grade counts.

Each fix has a test that fails without it.

## What it doesn't do yet

- **It doesn't live inside an editing app yet.** Today you export a timeline and vgit versions that. A panel inside Premiere, or a hook inside Cardboard's editor, is the real next step, and it's the part I'd most like to build with the people who own those editors.
- **The cloud numbers are cloud-to-cloud, not side by side.** On a cloud machine reading Netflix's public 4K footage, the first frame took 1.56 s and rendering 13.5 s of merged 4K took 11.9 s. A server sitting next to the footage should be much faster. I haven't measured that yet.
- **There's no hosted service, no accounts and no permissions.** Sharing today is a shared folder with locks.
- **The demo's grade is a stand-in.** Real grades need the editing app to render them.

## Try it yourself

The demo is at **[aasheeshlikepanner.github.io/vgit](https://aasheeshlikepanner.github.io/vgit/)**.

The cloud benchmark merges an editor's and an agent's work on Netflix's public 4K footage, renders both sides of the conflict, and checks every frame:

```bash
go install ./cmd/vgit
VGIT="${GOBIN:-$(go env GOPATH)/bin}/vgit" scripts/realmedia/cloudlab.sh "$(mktemp -d)"
```

The code, the tests and every number above are in the [repository](https://github.com/AasheeshLikePanner/vgit). If you're working on this problem too, I'd love to hear where I'm wrong.

---

*Footage: [Tears of Steel](https://mango.blender.org/) © Blender Foundation, CC BY 3.0. Benchmark footage: [Netflix Open Content](https://opencontent.netflix.com/), Chimera.*
