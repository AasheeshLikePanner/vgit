# Usage and deployment

For the basic workflow, see the [README](../README.md).

## Kdenlive native playback

Save the current Kdenlive project, then export that same active sequence to OpenTimelineIO from the File menu. Run the companion with the `melt` executable from your Kdenlive installation. The version stores the editable timeline from OTIO. Kdenlive’s native MLT renderer supplies the missing playback ranges, including the editor’s visual effects and audio mix.

```bash
go install ./cmd/vgit ./cmd/vgit-kdenlive
vgit init cut.otio
vgit-kdenlive -melt /path/to/melt -m 'Review cut' project.kdenlive cut.otio
vgit serve
```

On macOS, use `kdenlive.app/Contents/MacOS/melt`. Keep the native project and its relative media paths accessible while rendering. The companion checks that the two files agree on frame rate and duration, so export the latest save even when an edit leaves the sequence the same length. If rendering stops after the version is saved, run the companion again with `-resume` and the full hash it printed. Resume requires the same project and export files. Keep the `.kdenlive` file for editable native effects. [Native project format](https://docs.kdenlive.org/en/project_and_asset_management/file_management/project_files.html) · [Verification](verification.md#editor-fidelity)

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

## Hardware decoding for raw 4K seeks

On Apple Silicon, vgit can use VideoToolbox for exact stills from supported progressive 8-bit H.264 MP4s. It decodes the reference frames on the media engine and sends the selected frame through the existing FFmpeg compositor. The software renderer handles other inputs and seeks between source frames.

Build the optional helper with the macOS command-line tools, `pkg-config`, and FFmpeg development libraries. Put the resulting `vgit-h264-frame` executable on the review server’s `PATH`. Set `VGIT_VIDEO_TOOLBOX=off` to compare against software decoding.

```bash
bash scripts/native/build-h264-frame.sh /path/on/PATH/vgit-h264-frame
```

## HTTP API (`vgit serve`)

The server is localhost-only by default. It rejects foreign `Host` headers and non-JSON POSTs, and accepts an optional `VGIT_TOKEN` bearer token.

### Host one review repository

Run `VGIT_HOSTED_SYNC=true vgit serve -addr 127.0.0.1:7878` from the project directory on the host. Give the process access to the source media and leave `VGIT_TOKEN` unset when Caddy handles authentication. Use Caddy 2.8 or newer with the supplied configuration. The editor account can change branches, resolve merges, and sync repositories from the CLI. The viewer account can open versions and play them.

Run `vgit prepare-review <version>` on the host before sending a link to a cut. This renders the browser playback pieces into the repository cache. The viewer can scrub those pieces without waiting for a new read from the original footage. Cache eviction or a new edit can require rendering again.

Set `VGIT_REVIEW_ADDRESS` to the project’s DNS hostname for automatic HTTPS. Set `VGIT_EDITOR_USER` and `VGIT_VIEWER_USER` to distinct usernames. Run `caddy hash-password` for each account and export the two hashes as `VGIT_EDITOR_PASSWORD_HASH` and `VGIT_VIEWER_PASSWORD_HASH`. Keep the loopback vgit port private. Each hosted project has its own vgit process and repository directory. [Caddy config](../deploy/Caddyfile) · [Caddy authentication](https://caddyserver.com/docs/caddyfile/directives/basic_auth)

```bash
caddy validate --config deploy/Caddyfile
caddy run --config deploy/Caddyfile
```

For Docker, set `VGIT_PROJECT` to the absolute path of the initialized project. Set `VGIT_UID` and `VGIT_GID` to the IDs with write access to that directory. The Compose setup exposes HTTPS through Caddy and keeps vgit on the shared loopback interface. Use a directory on persistent storage so versions survive container replacement. The project should reference cloud URLs or files reachable from its mount. [Compose configuration](../deploy/compose.yml)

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
