# vgit

A video merge conflict should be something you can play. vgit saves versions of an edit so an editor and an agent can work on separate branches, compare their cuts, and watch both sides of a conflict before choosing.

**Try it:** [the prepared demo](https://aasheeshlikepanner.github.io/vgit/) is one real merge between an editor and an agent with four conflicts (a trim that clips a spoken word, a title, the music, the grade). Decide each one by sight and sound and the whole cut plays with your choices. Every frame is a vgit render; [`scripts/realmedia/conflictdemo.py`](scripts/realmedia/conflictdemo.py) rebuilds it from Blender's *Tears of Steel*.

[Watch the 61-second walkthrough](https://aasheeshlikepanner.github.io/vgit/media/walkthrough.mp4) to see the live review app preview a merge, play both dialogue edits, and save the chosen cut.

The engineering note covers how timeline storage, merge previews, branch updates, and playback work. [Read the engineering note](BLOG.md)

From a checkout with Go, Python 3 and FFmpeg installed:

```bash
go install ./cmd/vgit
VGIT="${GOBIN:-$(go env GOPATH)/bin}/vgit" scripts/realmedia/cloudlab.sh "$(mktemp -d)"
```

The cloud benchmark uses Netflix’s public 4K footage in S3 and renders both sides of a real merge conflict. See [the benchmark and its limits](CLOUD-TEST.md).

Your editing app (Resolve, Premiere, FCP, Avid via OTIO) stays the working copy. You export the timeline as `.otio`, and vgit does the rest. Footage is never copied: it is identified by its content (its size plus 32 sampled blocks, so a 100 GB file is identified in a fraction of a second; every byte is checked later in the background).

```bash
vgit init cut.otio            # remember the file your app exports
vgit commit -m "rough cut"    # save a version (a message is written for you if you skip -m)
vgit switch -c tighter        # try an idea on a branch
vgit status                   # "trimmed end of A001, everything after rippled -0.92s"
vgit merge agent/music        # bring in an agent's branch
vgit checkout HEAD            # write the merged cut back for your app
vgit serve                    # review UI at http://localhost:7878, plus the HTTP API
vgit preview 7287 theirs      # render a conflict's moment with their choice, without choosing
vgit render -from 10 -to 20   # any version (or a range of it) as one .mp4, frame-exact
vgit frame -t 01:00:12:05     # one exact frame as a JPEG
vgit media                    # footage: online?, codecs, audio streams, proxies
vgit verify                   # check the current version's footage and attached renders
vgit doctor                   # ffmpeg, encoders and disk space, before anything fails halfway
```

For Premiere's Final Cut Pro 7 XML interchange, use `vgit init cut.xml` and `vgit checkout HEAD merged.xml`. The XML adapter supports cuts, disabled clips and tracks, and stereo split-channel routing. Unsupported constructs such as native filters and transitions raise an import error.

### Kdenlive native playback

Save the current Kdenlive project, then export that same active sequence to OpenTimelineIO from the File menu. Run the companion with the `melt` executable from your Kdenlive installation. The version stores the editable timeline from OTIO. Kdenlive’s native MLT renderer supplies the missing playback ranges, including the editor’s visual effects and audio mix.

```bash
go install ./cmd/vgit ./cmd/vgit-kdenlive
vgit init cut.otio
vgit-kdenlive -melt /path/to/melt -m 'Review cut' project.kdenlive cut.otio
vgit serve
```

On macOS, use `kdenlive.app/Contents/MacOS/melt`. Keep the native project and its relative media paths accessible while rendering. The companion checks that the two files agree on frame rate and duration, so export the latest save even when an edit leaves the sequence the same length. If rendering stops after the version is saved, run the companion again with `-resume` and the full hash it printed. Resume requires the same project and export files. Keep the `.kdenlive` file for editable native effects. [Native project format](https://docs.kdenlive.org/en/project_and_asset_management/file_management/project_files.html) · [Verification](VERIFICATION.md#editor-fidelity)

## What makes it different

- **Time is exact.** Rational time (`24000/1001`, not `23.976`), so a frame never drifts.
- **Ripple is free.** Positions come from durations, so trimming one clip moves everything after it without an edit per clip.
- **Sync survives merges.** B-roll, titles, sound effects and sync audio are *anchored* to a source frame of the clip under them. If one branch removes a pause and another adds a sound effect on a word, the merged sound effect still lands on the word. Floating items, like a music bed, get a sync warning when a merge moves the picture under them.
- **Merges are cell-level.** A trim of a clip's head and a trim of its tail merge cleanly. Two different trims of the same edge become a conflict.
- **Conflicts are data, not a broken file.** A merge with conflicts still commits a cut that plays, using your side's choices, and lists each decision for `vgit resolve <id> ours|theirs|base`.
- **The app's file always wins.** An anchor is trusted only if it reproduces where the app actually put the clip. If an app drops vgit's metadata, clips are matched back by media and source range. A clip duplicated with its metadata gets a new id. A file re-rendered under the same name counts as new media.
- **Agents can't clobber each other.** Every branch move is a compare-and-swap. An agent applies edits against the commit it read (`vgit apply -expect`, or `POST /api/apply`). If someone moved the branch first, it gets exit code 3 or HTTP 409 and retries.
- **Nothing unsaved gets overwritten.** `checkout` refuses to overwrite an `.otio` file holding work that isn't in any reachable version.
- **Renders what the editor set, not just the cut.** Speed changes, reverse and freeze frames (OTIO), and DaVinci Resolve's clip Transform (zoom, position, rotation, anchor point, flips, crop), opacity, fade handles and clip volume with keyframes and eases, placed within a pixel of Resolve's own renders. Pictures with transparency composite over the layers below; every audio stream of a file is heard.
- **Real files, not samples.** 158 of 158 OpenTimelineIO timelines found in public projects (Resolve and Premiere exports among them) import and export with no change.
- **Instant playback with no export.** Each version is cut into 2 s pieces, each rendered on demand by one ffmpeg graph from all-intra 540p proxies and cached by content. Two versions that share a stretch of edit share its pieces. Offline footage plays from its proxy, or as a red slate. Dissolves render, with an audio crossfade; when a clip runs out of handle, its last frame is held. Footage with a start timecode (01:00:00:00, drop-frame too) plays from the right frame, whether or not the app wrote an `available_range`.
- **Exact time at any frame rate.** 23.976, 29.97, 59.94, 47.952, 44.1/48/96 kHz, and odd rates like 7.3 fps all round-trip exactly. Times that aren't whole frames are kept on a 1/705,600,000 s grid, so sums can't overflow.
- **Disk stays bounded.** `vgit gc` caps the playback cache (least recently watched first), drops proxies no version uses, and prunes unreachable data older than a grace period (14 days by default, 10 minutes minimum, so it can never race a commit). `vgit serve` keeps its cache under `VGIT_CACHE_MAX` (default 10 GB).

For effects the editing app owns, save with `vgit save -app-state <fingerprint>`, use `vgit changed <commit> -json` to plan the renders, then attach them with `vgit attach <commit> render.mov -from <seconds>`. The fingerprint comes from the editing app and must change when native rendering settings change outside OTIO. Each version keeps a copy of its attachments in the repository, deduplicated by checksum. Once `attach` succeeds, you can move or delete the exported file. `vgit fsck` checks the saved bytes, and `vgit gc` can reclaim unused renders after the grace period. Attachments saved by older versions of vgit can be archived by attaching the same export again.

Use `vgit show` to find a clip ID. `vgit log --item <id>` shows when changes to that clip entered the branch. `vgit blame <id>` traces the latest change back through a merge when one of its parents already contains it. Add `--stat` to `vgit status` or `vgit diff` for a summary, and `-json` for structured output.

Open **Review version** in the browser to leave a note at the playhead, jump to a note, approve the displayed playback, or copy a link to the version and frame. A link opens that saved version even if the branch has moved. Approval becomes outdated when the playback pieces change. Notes and approval decisions travel with the version when checkouts sync. The link requires access to a vgit server with that history, and reviewer names come from the server's `VGIT_AUTHOR` setting.

## Share a project

Use a shared repository folder on a filesystem that supports exclusive locks and atomic renames. The shared repository can be a clone and needs no separate server.

```bash
vgit clone /shared/project my-project
cd my-project
vgit relink /my/media
vgit checkout HEAD cut.otio
vgit push /shared/project my-branch
vgit pull /shared/project teammate-branch -into incoming/teammate
vgit bring incoming/teammate
```

A push or pull refuses to replace divergent history. Pull into a new branch to review and merge it. Clone brings all branches and labels. Use `push <folder> <name> -label` or `pull <folder> <name> -label` to transfer a label later. Sync copies saved history and archived app renders. It leaves camera originals, media registrations, working exports, and caches in their original checkout.

## Connect an editing agent

Add a local stdio server in your MCP client's configuration. Use the absolute paths to the vgit binary and project.

```json
{
  "mcpServers": {
    "vgit": {
      "command": "/path/to/vgit",
      "args": ["mcp", "-repo", "/path/to/project"]
    }
  }
}
```

An agent can read versions, compare them, preview a frame, and propose edits on an `agent/` branch. Each edit batch takes the full hash the agent read. If the branch has moved, the tool returns `stale` and the agent must reread before trying again.

To require approval, run `vgit policy -agent-approval=true` in the repository. On an opted-in checkout, merge, take, and incoming branch transfers into editor branches check for current playback approval when agent changes would enter. The MCP server cannot approve or merge. Clone preserves the policy, while push and pull leave the destination policy in place. This is a local workflow rule for editors and agents using vgit commands. It does not isolate processes or users with write access to the repository files.

## Measured

These numbers are from real runs of the `vgit` binary on an Apple-silicon laptop (10 cores). They aren't microbenchmarks.

| | |
|---|---|
| status / show / diff, typical timeline, 1,047 commits | 5 / 5 / 8 ms per process |
| commit, typical timeline (8 items, 1080p footage) | 13–24 ms per process, fsync included |
| commit / status, 7,000 items, 66 min, 3.4 MB `.otio` | 0.12 s / 0.10 s |
| diff / show on that 7,000-item timeline | 30 ms / 20 ms |
| branch / switch | 4–7 ms |
| log, 1,047 commits / latest 20 | 8 ms / 7 ms |
| fsck, 1,047 commits, every object hash-checked | 0.20 s |
| gc on that repository | 0.14 s |
| storage per commit after the first | 3 small objects (one 4 KB block each on disk) |
| first playable piece, 1080p source, no proxy yet | 0.22–0.38 s |
| piece once proxies are built / cached piece | 0.10–0.27 s / 1 ms |
| piece with a dissolve, cold | 0.16 s |
| single frame (scrubbing), cold / cached | 0.08 s / under 1 ms |

## Tested

See [verification results](VERIFICATION.md) for the current CLI race, large-media, cloud, and editor checks.

- **Merge fuzzer:** 100,000 random three-way merges, checked for identity, idempotence, validity, determinism, no lost edits, preserved order, anchored sync, sync warnings against brute force, order-independence, and "every resolution leaves a valid timeline". (`VGIT_FUZZ=100000 go test ./timeline`)
- **Crash safety:** 200 commits started and 129 killed with SIGKILL mid-write. Afterwards `vgit fsck` is clean, the history is intact, and stale temp files get swept.
- **Races:** 20 agent processes apply from the same commit at once. Exactly 1 wins and 19 get exit 3 with "stale: main moved to … re-read it and retry". Nothing is lost. 20 processes registering new footage at once keep all 20 entries (before the fix, only 5 survived). `gc` looping during 40 commits loses nothing.
- **Hostile input:** 300 randomly mangled real cuts (wrong types, deleted fields, truncated files): 0 crashes, every bad file rejected with a message naming the item, and every accepted one round-trips exactly. 30 timelines mixing 14 odd frame rates commit, diff, merge and round-trip exactly. Junk sent to every HTTP endpoint (NaN times, path traversal, deep nesting, empty merges) gets a clean 4xx. A panic anywhere becomes an error, never a crash: CLI, server handlers, renders, proxy builds.
- **Timecode and dissolves, measured on pixels:** test footage whose brightness changes every second. Cuts referencing it at TC 01:00:00:00 and 01:00:00;00 (drop-frame), with and without `available_range`, play the right second. A 1 s dissolve across a piece boundary ramps 50 → 88 → 125 → 162 → 200 exactly.
- **Playback is frame-accurate:** every frame of the source encodes its frame number in its brightness. Rendered pieces are checked frame by frame across piece boundaries and overlays.
- **OTIO:** round trips are exact (fuzzed), unknown Resolve fields are kept, random byte corruption of input never panics, and `.otio` files from apps that drop metadata still match.
- **End to end with the real binary:** an editor commits, an agent works on a branch, a stale agent is refused, the editor ripples in the app, the merge stays in sync, a conflict is resolved, checkout refuses to clobber, a moved drive is relinked by content, and playback works over HTTP.

Set `VGIT_DEBUG=1` to see every ffmpeg command and a stack trace for any internal error. `go test ./...` runs all of it. Tests that need ffmpeg skip if it isn't installed.

### Hardware decoding for raw 4K seeks

On Apple Silicon, vgit can use VideoToolbox for exact stills from supported progressive 8-bit H.264 MP4s. It decodes the reference frames on the media engine and sends the selected frame through the existing FFmpeg compositor. The software renderer handles other inputs and seeks between source frames.

Build the optional helper with the macOS command-line tools, `pkg-config`, and FFmpeg development libraries. Put the resulting `vgit-h264-frame` executable on the review server’s `PATH`. Set `VGIT_VIDEO_TOOLBOX=off` to compare against software decoding.

```bash
bash scripts/native/build-h264-frame.sh /path/on/PATH/vgit-h264-frame
```

## Honest limits

- The preview renders cuts and dissolves (any transition plays as a dissolve). Speed changes, effects, color, and transitions on secondary tracks are kept in the file but not rendered.
- Audio plays from audio lanes. Video lanes contribute audio only when the timeline has no audio lanes.
- Windows builds, with a real cross-process lock (`LockFileEx`) and `file:///C:/` and UNC paths, but it hasn't been run on Windows yet.
- The media registry is one JSON file. That's fine to about 100k files.

## Review UI (`vgit serve`)

Built into the binary, no install step. It is a review surface, not an editor: pick a branch and a version, play it, see and play what changed ("▶ Play change" runs the same moment before, then after), merge branches, and decide conflicts. Editing stays in your editor. Design rules and how it was checked are in [DESIGN.md](DESIGN.md).

## HTTP API (`vgit serve`)

The server is localhost-only by default. It rejects foreign `Host` headers and non-JSON POSTs, and accepts an optional `VGIT_TOKEN` bearer token.

### Host one review repository

Run `VGIT_HOSTED_SYNC=true vgit serve -addr 127.0.0.1:7878` from the project directory on the host. Give the process access to the source media and leave `VGIT_TOKEN` unset when Caddy handles authentication. Use Caddy 2.8 or newer with the supplied configuration. The editor account can change branches, resolve merges, and sync repositories from the CLI. The viewer account can open versions and play them.

Run `vgit prepare-review <version>` on the host before sending a link to a cut. This renders the browser playback pieces into the repository cache. The viewer can scrub those pieces without waiting for a new read from the original footage. Cache eviction or a new edit can require rendering again.

Set `VGIT_REVIEW_ADDRESS` to the project’s DNS hostname for automatic HTTPS. Set `VGIT_EDITOR_USER` and `VGIT_VIEWER_USER` to distinct usernames. Run `caddy hash-password` for each account and export the two hashes as `VGIT_EDITOR_PASSWORD_HASH` and `VGIT_VIEWER_PASSWORD_HASH`. Keep the loopback vgit port private. Each hosted project has its own vgit process and repository directory. [Caddy config](deploy/Caddyfile) · [Caddy authentication](https://caddyserver.com/docs/caddyfile/directives/basic_auth)

```bash
caddy validate --config deploy/Caddyfile
caddy run --config deploy/Caddyfile
```

For Docker, set `VGIT_PROJECT` to the absolute path of the initialized project. Set `VGIT_UID` and `VGIT_GID` to the IDs with write access to that directory. The Compose setup exposes HTTPS through Caddy and keeps vgit on the shared loopback interface. Use a directory on persistent storage so versions survive container replacement. The project should reference cloud URLs or files reachable from its mount. [Compose configuration](deploy/compose.yml)

```bash
docker compose -f deploy/compose.yml up -d --build
```

On Railway, `railway.json` uses the same image and Caddy permissions. Attach a volume to `/project` and set the four editor and viewer variables before deploying. Railway terminates public HTTPS, and vgit listens on loopback inside the container. The service initializes an empty repository on a new volume. Push a branch from a client and link its source media on the host. New playback caches are written outside the volume. [Railway volumes](https://docs.railway.com/volumes/reference)

From the client, set `VGIT_REMOTE_USER` and `VGIT_REMOTE_PASSWORD` to the editor account. Use a branch for each proposal, then preview and apply the merge on the shared cut.

```bash
vgit clone https://review.example.com cut
cd cut
vgit push https://review.example.com proposal
vgit pull https://review.example.com main
```

HTTPS sync sends reachable timeline history, review events, and saved render attachments. Camera originals and disposable caches stay separate. Each transfer currently sends a complete reachable bundle for the requested refs, so large attachment histories take longer to transfer. If a branch has advanced independently, vgit rejects the push. Push the divergent edit to its own branch and review the merge there.

`GET /api/status`, `/api/branches`, `/api/log?rev=&n=`, `/api/timeline?rev=`, `/api/diff?a=&b=` (changes plus before/after time regions for "play the change"), `/api/play/{rev}/index.m3u8`, `/api/play/{commit}/{i}.ts`, `/api/frame/{rev}?t=seconds`
`POST /api/apply {branch, expect, edits, message}`, `/api/merge {from, into}`, `/api/resolve {branch, id, choice}`, `/api/branch {name, from}`

## Build

```bash
go build -o vgit ./cmd/vgit    # needs Go 1.25.4+, and ffmpeg/ffprobe for proxies and playback
```

`RESEARCH.md` holds the design notes and prior art.

## License

[Apache License 2.0](LICENSE). Demo footage: *Tears of Steel* © Blender Foundation, CC BY 3.0. Benchmark footage: Netflix Open Content.
