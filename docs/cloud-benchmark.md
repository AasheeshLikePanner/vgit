# Cloud test: the whole story on 4K footage in cloud storage

Cardboard's editor runs in the browser and its footage lives in the cloud, so
vgit has to work when the footage is a URL, not a file on disk. This is the
record of testing that end to end with the real `vgit` binary and real footage.
There are no mocks. The one stand-in is a throttled server for repeatable
timings, and the reason for it is explained below.

**Footage:** Netflix Open Content, *Chimera*. There are two 4K DCI HDR files,
13.4 GB in total, read from Netflix's public S3 bucket:

- `Chimera_DCI4k2398p_HDR_P3PQ.mp4`: 2.5 GB at 23.976 fps.
- `Chimera_DCI4k5994p_HDR_P3PQ.mp4`: 10.9 GB at 59.94 fps, used on a 23.976 timeline.

## The story that runs

[`scripts/realmedia/cloudlab.sh`](../scripts/realmedia/cloudlab.sh) runs this
story, exactly as an editor and an AI agent would:

1. **Save the first cut:** four shots alternating between the two files.
2. **Look at a frame,** cold and then again.
3. **The agent tries an idea on a branch:** it tightens shot 2 and swaps in a
   different take for shot 4.
4. **The editor edits at the same time:** they trim shot 2 differently and add
   a closing shot.
5. **Bring the agent's work in.** Both changed shot 2, so this is one
   conflict. Nothing is silently overwritten.
6. **Watch both choices** as real video (`vgit preview <id> ours|theirs`),
   then decide.
7. **Render the merged cut.** The hosted workflow checks the decoded frame count.
8. **Undo the merge** to restore the editor’s saved cut, then render again.

```bash
scripts/realmedia/cloudlab.sh "$(mktemp -d)"                                    # footage from Netflix's S3
scripts/realmedia/cloudlab.sh "$(mktemp -d)" http://127.0.0.1:9911              # footage from the simulated cloud
```

The benchmark checks these outcomes:

- The merge kept the editor's shot 2, the agent's new take for shot 4 and the
  editor's ending.
- Both final videos must decode to **324 frames** for the 13.5-second cut.
  Undo restores the editor’s saved cut with zero pending conflicts.

## What reading from the cloud really costs

I measured the link from this machine (a home connection in India) to
Netflix's S3 bucket in us-east-1:

| | |
|---|---|
| Latency per request | 0.8 s |
| One connection, good moment | 10 MB/s |
| One connection, bad moment | **1.2 MB/s** (same evening) |
| 8 parallel range requests, bad moment | 3.5 MB/s, **3.5× one connection** |
| What 4K playback needs | 6–7 MB/s |

**The link swung 8× within an hour.** The same `vgit save` took 19 s on one
run and 150 s on the next, with the same code. A number measured against real
S3 from a home connection is mostly a measurement of that minute's internet.
That's why the before/after comparison below uses a throttled server with fixed
conditions.

**Where the time went.** ffmpeg reads a URL over **one** connection, so every
2-second piece of the cut paid for its own slow download. It also forgets
everything when it exits, so the next piece, the conflict preview and the
render downloaded the same bytes again. On real S3 one piece took 17 s to read
24 MB. Previewing a 5.5 s conflict took 462 s on a bad moment of the link.

## The fix: a local block cache for cloud footage

vgit now hands ffmpeg a local address for cloud footage instead of the cloud
URL itself ([`media/cloudread.go`](../media/cloudread.go)). Behind that address,
vgit:

- **Downloads in 2 MiB blocks** over up to 8 parallel range requests.
- **Reads ahead only while ffmpeg keeps reading:** a probe that needs 4 KB
  fetches one block, not sixteen.
- **Keeps the blocks in the playback cache.** Blocks are keyed by URL, size
  and ETag, so a changed file never serves stale bytes. `vgit gc -cache`
  trims them like any other cache file.
- **Fetches each block once,** however many renders want it at the same time.

The cut, the merge and the IDs don't change. Only where ffmpeg's bytes come
from does.

### Before and after, on a repeatable cloud

[`scripts/realmedia/slowcloud`](../scripts/realmedia/slowcloud/main.go) serves
the same 13.4 GB like a bucket over a slow link: 0.3 s per request, 2 MB/s per
connection and 12 MB/s in total. I ran the same story with both builds:

| Step | Before | After |
|---|---|---|
| Save first cut (identify 13.4 GB) | 9.3 s | 9.3 s |
| First frame, cold | 5.2 s | 5.1 s |
| Same frame again | 0.02 s | 0.02 s |
| Agent saves / editor saves | 1.3 s / 1.6 s | 1.3 s / 1.6 s |
| Bring the agent's work in | 0.04 s | 0.05 s |
| Watch conflict, editor's side (5.5 s of video) | 21.2 s | **12.5 s** |
| Watch conflict, agent's side (4.0 s of video) | 14.4 s | **1.7 s** |
| Render merged cut (13.5 s from 4K source) | 34.9 s | **12.7 s** |
| Undo a change | 0.04 s | 0.05 s |
| Render after undo | 13.6 s | **5.5 s** |

**Every output frame is identical between the two builds** for the merged cut,
the undone cut and both conflict previews, checked frame by frame with
`ffmpeg -f framemd5`.

The biggest wins are where an editor feels it most: the second look at a
conflict, and re-rendering after a change. Those now mostly read bytes that
are already on disk.

## Hosted run against the original S3 files

The [GitHub Actions run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48612705456)
used Ubuntu 24.04 and FFmpeg 6.1.1. It decoded **324 frames** after the merge
and **324** after undo. Undo also checked that there were zero pending conflicts
and that the restored timeline matched the editor’s commit.

| Step | Time |
|---|---:|
| First frame, cold | 1.56 s |
| Same frame again | 0.02 s |
| Watch the editor’s choice | 13.73 s |
| Watch the agent’s choice | 3.19 s |
| Render the merged cut | 11.93 s |
| Render the restored editor’s cut | 11.12 s |

An [earlier run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48610309753)
decoded 317 frames. The compositor’s background stream already set the
timeline frame rate, and a redundant FPS filter discarded the last frame of
each of the seven pieces on FFmpeg 6. The hosted workflow runs a focused
regression test before it reads from S3 and checks both decoded frame counts.

## Scrubbing in Chrome

The workflow’s `baseline` input runs an A/B comparison on one runner with the same Chrome and FFmpeg builds. It creates a new repository and Chrome profile for each trial, removes media and playback caches after import, and runs before, after, after, before. The browser rejects any sampled frame served from a prepared playback piece. The job compares SHA-256 hashes for all eight sampled JPEGs across all four trials.

```bash
gh workflow run cloud-scrub.yml -f baseline=241da4d6c5cc519a3fbb7729b938cf8f0172bd5e
```

The controlled run compared `241da4d` with `104a8d7`. Both versions read the original Netflix S3 files. First-visit and repeat medians pool the 16 measurements from two trials for each version. Drag release is measured once per trial after the hover passes. [Raw S3 A/B run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48857342084)

| Measurement | Before | After |
| --- | ---: | ---: |
| First visits, median | 2.623 s | 2.367 s |
| First visits, slowest | 6.482 s | 4.034 s |
| First position after opening the cut, both trials | 6.482 s / 5.940 s | 2.867 s / 2.817 s |
| Repeat visits, median | 17 ms | 17 ms |
| Exact still after drag release, both trials | 1.004 s / 0.947 s | 0.972 s / 0.988 s |
| Playable frame after drag release, both trials | 3.873 s / 3.851 s | 3.824 s / 3.839 s |

vgit defers speculative playback and filmstrip work while the user scrubs, starts distinct byte-range reads concurrently, and overlaps reads of an MP4’s header and tail index. The eight JPEGs matched byte for byte in both versions and both trials. Fresh seeks on long-GOP originals still take seconds. The source for the first position contains about 27 MiB of encoded video packets between the preceding keyframe and the target.

### Long-GOP follow-up

Three follow-up A/B runs used the same raw S3 footage, fresh caches, and baseline `61f3f21`. Each comparison ran on one worker and compared eight JPEGs byte for byte across both trials of each build.

| Experiment | First visits, median before → after | Slowest seek before → after |
| --- | ---: | ---: |
| [Stream partial blocks into FFmpeg](https://github.com/AasheeshLikePanner/vgit/actions/runs/48859340213) | 2.366 s → 2.362 s | 4.184 s → 4.167 s |
| [Also cancel abandoned reads](https://github.com/AasheeshLikePanner/vgit/actions/runs/48860034250) | 2.634 s → 2.601 s | 4.317 s → 4.284 s |
| [Also try eight H.264 decoder threads](https://github.com/AasheeshLikePanner/vgit/actions/runs/48861101896) | 2.034 s → 2.076 s | 3.767 s → 3.917 s |

At the 48.2-second position, the profiled FFmpeg process spent **3.92 s wall time** and **14.07 s of user CPU time**. It occupied most of the four-core worker while decoding from the preceding keyframe. The changes above stayed on their experiment branches. The exact seek still needs a faster way to decode the reference frames in that GOP. [Profiled raw S3 run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48861616743)

### Hardware decoding on Apple Silicon

The optional VideoToolbox helper reads the original MP4, decodes the required H.264 reference frames on the media engine, and transfers only the requested frame to the existing FFmpeg compositor. For seven source-frame-aligned positions on local copies of the same originals, the median time through JPEG encoding fell from **0.730 s to 0.538 s** on an Apple M4. The source frame at 186.186 s corresponds to the slow 48.2-second timeline position. It fell from **1.332 s to 0.625 s**. All seven JPEGs matched byte for byte. [Build the helper](usage.md#hardware-decoding-for-raw-4k-seeks)

Chrome on the same Mac tested the original Netflix S3 files with FFmpeg 9.0.2. Each arm started with empty vgit caches and a fresh browser profile. Both arms used four read-ahead slots and the same S3 endpoint. The browser checked that all eight samples came from raw footage. Their JPEG SHA-256 hashes matched across both arms. VideoToolbox served seven first visits and the software renderer served the seek between source frames.

| Measurement | Software | VideoToolbox |
| --- | ---: | ---: |
| First visits, median of eight | 8.659 s | 4.417 s |
| First visits, slowest | 20.899 s | 19.417 s |
| First visit at 48.236 s | 19.350 s | 19.417 s |
| Repeat visits, median | 16 ms | 17 ms |
| Exact still after drag release | 1.203 s | 0.268 s |

This was one pair, with VideoToolbox run first. Browser timings include the S3 connection on the Mac’s network. The 48.236 s cold seek stayed around 19 seconds in both arms despite cutting local decode and JPEG time in half. CPU-only Linux continues to use software decoding.

The slow seek loads source time 186.186 s. The previous keyframe is at 178.345 s, and FFprobe's packet offsets show **79.6 MB** from the start of that keyframe through the end of the target packet. In a later fresh-cache pair with VideoToolbox enabled in both runs, interrupted range reads were changed to resume at the first unread byte when S3 returned the same strong ETag. All eight JPEGs still matched. The median across those positions was **4.04 s → 5.03 s**, and the slowest seek was **20.05 s → 18.63 s**. This pair measures the effect of connection variation alongside the code change. Resuming a stalled read reduces bytes retried. The first successful read still needs the preceding GOP.

A separate four-trial Linux comparison of the range-resume change verified all eight JPEG hashes. Cold median time was **2.584 s → 2.542 s** and the slowest seek was **4.200 s → 4.150 s**. This runner used software decoding in both arms and started each trial with empty caches. [Public raw S3 run](https://github.com/AasheeshLikePanner/vgit/actions/runs/48980209539)

With the helper, vgit and FFmpeg on `PATH` and `PLAYWRIGHT_MODULE` set, rerun the pair in Bash:

```bash
set -o pipefail
export VGIT_CLOUD_SCRUB_ORIGIN=https://s3.us-east-1.amazonaws.com/download.opencontent.netflix.com/Chimera
export VGIT_CLOUD_READ_AHEAD=4 VGIT_REQUIRE_RAW=1 VGIT_PREPARE_REVIEW=0
export VGIT_DEBUG=1 VGIT_SCRUB_TIMEOUT_MS=200000
for mode in on off; do
  VGIT_VIDEO_TOOLBOX=$mode scripts/realmedia/cloudscrub.sh | tee "scrub-$mode.log" || exit 1
done
test "$(grep -c '^frame-sha256 ' scrub-on.log)" -eq 8 &&
  grep -q 'VideoToolbox decoded source frame at 186\.186000' scrub-on.log &&
  diff -u <(grep '^frame-sha256 ' scrub-off.log) <(grep '^frame-sha256 ' scrub-on.log)
```

### Earlier browser measurements

Chrome scrubbed eight positions on a 56-second mixed-rate cut from the original S3 files. It timed pointer movement to a decoded 960 px preview. It also released a drag at a new position and timed the first exact picture and the decoded playback frame separately.

| Setup | First frame visit, median | Exact picture after release | Playable frame after release |
| --- | ---: | ---: | ---: |
| [Fresh cache](https://github.com/AasheeshlikePanner/vgit/actions/runs/48851640383) | 2.62 s | 1.00 s | 3.72 s |
| [Fresh cache rerun on main](https://github.com/AasheeshlikePanner/vgit/actions/runs/48853835643) | 3.11 s | 1.01 s | 4.10 s |
| [Prepared playback](https://github.com/AasheeshlikePanner/vgit/actions/runs/48815624103) | 77 ms | 69 ms | 69 ms |

Preparing all 28 playback pieces took 92.92 s on the runner. The raw-source run measured 18.5 ms median on repeat visits. Long-GOP originals still require reading and decoding the frames on which the target depends.

Run the same browser test from the repository with Chrome, Playwright, FFmpeg
and a built vgit on your path:

```bash
PLAYWRIGHT_MODULE=/path/to/node_modules/playwright scripts/realmedia/cloudscrub.sh
VGIT_PREPARE_REVIEW=1 PLAYWRIGHT_MODULE=/path/to/node_modules/playwright scripts/realmedia/cloudscrub.sh
```

## What this proves, and what it doesn't

**Proven:**

- **Branching, merging, conflicts, decisions, undo and exact-frame rendering**
  all work on 4K footage that lives in cloud storage. Mixed frame rates are
  included.
- **One ID everywhere:** cloud footage gets the same ID as a local copy of the
  same file. Identifying 13.4 GB costs a 32 MB read.
- **Branching and merging use saved timeline data.** Saving a cut may read
  source bytes to identify its footage.
- **Reading cloud footage is up to 8× faster** without changing a single
  output frame.

**Not yet proven:**

- **Same-region latency.** GitHub controls placement of the standard runner.
  The hosted benchmark measures its connection to Netflix’s public S3 bucket.
- **Cold start is still latency-bound.** The first frame costs about four
  round trips: open the file, read its index at the end, then seek. Fetching
  the index in parallel with the first block would save one or two of them.
- **There's no audio here:** the Chimera masters are picture-only. Audio
  across merges is covered by the test suite on generated footage.
- **Effects, grades and titles are not rendered by vgit.** The editing app
  renders those and attaches the result (`vgit changed` / `vgit attach`), and
  that loop is tested separately.
