# A video merge conflict should be something you can play

Cardboard's list of hard problems has one about version control for video: every saved version of a project should play, show what changed, and let people (and agents) work on branches and merge without breaking sync. Git doesn't get you there. A timeline isn't text, the files are hundreds of gigabytes, and half of what the viewer sees (grades, plugins, titles) belongs to the editing app, not to the timeline file.

vgit is an open-source attempt at that problem. This post covers what it does, the decisions that shaped it, what testing on real footage broke, and what it still can't do.

**[Try the prepared demo →](https://aasheeshlikepanner.github.io/vgit/)** An editor and an agent changed the same cut of *Tears of Steel*. vgit merged what they agreed on and stopped at four disagreements. You decide each one by watching and listening, and the whole cut plays with your choices.

## The one idea

When two people change the same clip, a text diff says `in: 815/6 → 3287/24`. Nobody can decide anything from that. In the demo, the editor trimmed a pause and kept the line. The agent trimmed further and starts 0.36 s into the first spoken word. Both cuts look fine. You only hear the problem.

So in vgit a conflict is never a broken file and never a list of numbers. The merge commits a cut that plays, using your side of every disagreement. Each conflict renders both sides at the same moment, and you choose by ear and eye. The demo has four conflicts of different kinds, because real ones are rarely only trims:

| Conflict | The editor (`main`) | The agent (`agent/tighten-dialogue`) |
|---|---|---|
| Trim | Shot 2 keeps the whole line | Shot 2 starts 0.36 s into the line |
| Title | "Directed by Ian Hubert" | "Dir. Ian Hubert" |
| Music | Lowered to -10 dB | Removed |
| Grade | Warm | Teal-orange |

There are 16 ways to combine those choices. All 16 were resolved by vgit and rendered by vgit, and their frame counts were checked. The page plays those files. It's a prepared demo, not a live server, so nothing on it is staged.

## Four decisions, and what each cost

**1. Time is a fraction, not a float.** 23.976 fps is `24000/1001`. Every position, trim and duration is an exact rational number, so a 3-hour cut never drifts by a frame, and two branches that trim the same edit to the same frame agree byte for byte. The cost is that every importer has to convert to this carefully. Real OTIO files store rates like `23.976` as floats, and getting them back to exact values was its own project. 158 of 158 public OTIO timelines found in the wild round-trip unchanged.

**2. Footage is identified by sampling, not hashing.** vgit never copies footage into a version. It identifies a file by its size plus 32 evenly spaced 1 MiB blocks, so a 10.9 GB 4K master costs a 32 MiB read, not a full pass. The same bytes in S3 get the same identity through byte-range requests, so a laptop and a cloud worker agree on what a version contains. The cost is that sampling can, in principle, mistake two files for one, so vgit hashes every byte later in the background and reports any collision.

**3. Conflicts are stored as data.** A merge never stops with a half-written file. Each field of each clip merges on its own: a trim of the head and a trim of the tail combine cleanly, while two different trims of the same edge become a conflict with base, ours and theirs recorded. The cut plays immediately. The cost is a stricter model of what "the same clip" means across versions (more on that below).

**4. vgit does not re-implement anyone's effects.** It draws what every editing app means the same way: cuts, layers, position and scale, speed, fades, volume, and pictures with transparency. Grades, plugins and app-native titles are drawn by the app. vgit tells the app exactly which stretches changed (`vgit changed`), and the app's render is attached to that version (`vgit attach`). In the demo, the grade is the one thing vgit can't draw, so a stand-in for the editing app graded it and the page says so. The cost is that a version with an unrendered grade shows vgit's ungraded picture until the app renders it.

## What real footage broke

Everything below was found by running the real binary on real media, not by tests written against small examples.

- **Renders dropped frames on FFmpeg 6.** The first run on GitHub Actions, reading Netflix's 4K masters straight from S3, produced 317 frames where 324 were expected. A redundant frame-rate filter dropped the last frame of every 2-second piece on that FFmpeg version, while the Mac's FFmpeg 9 didn't. The cut looked fine and was wrong. Every hosted run now decodes the output and checks the count: 324 of 324.
- **Cloud previews were slow for a fixable reason.** Watching a 5.5-second conflict from S3 took 462 seconds on a bad moment of a home connection. FFmpeg reads a URL over a single connection and forgets everything when it exits, so every piece downloaded the same bytes again. vgit now reads cloud footage through a local block cache fetched over parallel connections. On a repeatable throttled link, the agent's side of a conflict went from 14.4 s to 1.7 s, and every output frame is identical.
- **Renders could hang forever.** About 1 run in 160 under load, FFmpeg's scheduler deadlocked on the generated black and silent inputs vgit gave it. After moving those inside the filter graph, 600 of 600 runs finished with identical output.
- **Building this demo found three merge bugs.**
  - Both sides replaced the same title graphic, and vgit silently kept both titles stacked on top of each other with no conflict. A replace edit is now one clip with new media, so two different replacements are a conflict.
  - Adding a music track muted every shot's own sound. A shot now goes quiet only when its own recording is on a sound track in sync.
  - Two versions differing only in their grade shared one app render, so one version's grade played for the other. Effects now count toward the fingerprint.

Each fix has a test that fails without it.

## What it doesn't do yet

- **It doesn't live inside an editing app yet.** You export an OTIO or Premiere XML timeline and vgit versions that. A panel inside Premiere, or a hook in Cardboard's editor, is the obvious next step, and the part I'd most like to build with the people who own those editors.
- **Cloud numbers are cloud-to-cloud, not same-region.** The hosted benchmark ran on a GitHub-chosen machine reading Netflix's public S3 bucket: 1.56 s to a cold 4K frame, 11.9 s to render 13.5 s of merged 4K. A worker in the same region as the footage should be much faster. I haven't measured that.
- **There's no hosted service, no accounts and no permissions.** Collaboration today is a shared folder with locks.
- **The grade in the demo is a stand-in.** Real grades need the editing app to render them. vgit's job is knowing which stretches need it and storing the result with the version.

## Run it yourself

The cloud benchmark merges an editor's and an agent's edits on Netflix's public 4K footage, renders both sides of the conflict, and checks every frame count:

```bash
go install ./cmd/vgit
VGIT="${GOBIN:-$(go env GOPATH)/bin}/vgit" scripts/realmedia/cloudlab.sh "$(mktemp -d)"
```

The demo rebuilds from the Blender Foundation's *Tears of Steel* with `scripts/realmedia/conflictdemo.py`. The code, the tests and every number above are in the [repository](https://github.com/AasheeshLikePanner/vgit).

If you think about this problem too, I'd like to hear where this is wrong.

---

*Footage: [Tears of Steel](https://mango.blender.org/) © Blender Foundation, CC BY 3.0. Benchmark footage: [Netflix Open Content](https://opencontent.netflix.com/), Chimera.*
