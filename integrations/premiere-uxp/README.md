# VGit Interchange for Adobe Premiere Pro

**Unverified UXP development preview.** The CLI/interchange tests and this
panel’s Linux mock tests run without Premiere. Native desktop loading and
round-trip acceptance are still required: [checklist](SMOKE.md).

An unpackaged UXP development panel for **Premiere Pro 26.2+** on macOS or
Windows. It exports the active sequence as Final Cut Pro 7 XML (`.xml`,
`xmeml`) and imports a returned XML into a new Premiere project. VGit history,
diff, branches, and merge still run in the VGit CLI; the panel does not execute
shell commands, run a server, or take access to any unchosen folder.

## Load and use

1. Unzip the separate VGit CLI preview for your OS and architecture, then
   run its enclosed executable with `--help`. Use its absolute path or put
   it on PATH. Building from the VGit source checkout is optional.
2. Open a test project in Premiere. Enable Development mode, open **UXP Developer
   Tool**, use **Add Plugin** and choose this directory's `manifest.json`, then
   **Load**. Open **Window > UXP Plugins > VGit Interchange** (Adobe menu wording
   can vary by version).
3. Select a sequence and click **Refresh**, then **Export active sequence**.
   Choose an output parent. The panel writes `sequence.xml` to a new
   `VGit-export-…` directory. Premiere can show its own translation UI.
4. Import the approved VGit checkout with **Import into new project**. Choose
   the trusted `.xml`, then an output parent. Premiere creates and saves a
   separate `VGit-review-…/VGit-review.prproj`. If it returns no sequences or
   cannot save, the panel reports failure and leaves any partial review output
   for inspection. It never edits or saves your original project.
5. Open a resulting sequence and check the cut, its media links, audio and
   Premiere's translation report. The panel does not copy any source media.

If the installed build lacks the converter, Premiere's manual **File > Export
> Final Cut Pro XML** gives the same interchange input. If the panel cannot
import the XML, create a new Premiere project and try **File > Import** there.

## Try a two-branch merge

Use a copy of a Premiere project with at least two ordinary clips. Export
`base.xml` before editing. On one Premiere project copy, trim a shot and export
`editor-a.xml`. On another copy starting from that same base, trim a **different**
shot and export `editor-b.xml`. Use Premiere's normal **Save As** for editing
the project copies; keep the originals available so both XMLs reference the same
media. Copy or rename the XMLs to these names in a newly created VGit folder.

```sh
vgit init base.xml
vgit save base.xml -m "shared rough cut"
vgit branch editor-a HEAD
vgit branch editor-b HEAD
vgit switch editor-a
vgit save editor-a.xml -m "trim opening"
vgit switch editor-b
vgit save editor-b.xml -m "trim ending"
vgit merge editor-a -m "combine independent trims"
vgit conflicts
vgit checkout HEAD merged.xml
vgit fsck
```

If there are conflicts, review/resolve them before checking out the result.
In Premiere, import `merged.xml` with the panel and verify both trims in the
new review project. Premiere's choice of which timeline to show after import
is not assumed; open the returned sequence from the Project panel if needed.

## Render a review video

1. In the original or review project, select the sequence you want to render.
2. Click **Queue in Media Encoder**, choose a trusted Adobe Media Encoder `.epr`
   preset for MP4 or MOV (for example, H.264 MP4), then choose an output parent.
3. The panel queues the full sequence using Premiere’s EncoderManager. If the
   job has not started, start it in Adobe Media Encoder. The panel never starts
   the entire AME batch; it may contain unrelated jobs.
4. The output is `review.<extension>` in a new `VGit-render-…` folder. The
   panel reports **Media Encoder reported completion** only when Adobe
   reports the matching output path and the panel finds a nonempty local
   file there. The status identifies the original project and sequence and
   says the file contents are not verified. Check the actual picture, sound
   and duration before sharing.

A compatible Adobe Media Encoder installation is required for this button.
Save a custom video preset from Adobe first if you do not have an `.epr`.
Use Premiere’s Export workspace for other formats. Cancellation and job errors are visible in AME;
Adobe’s queue response does not return a job ID, so the panel cannot safely
attribute ID-only events while other renders are running. After 30 minutes
without a matching completion, the panel explicitly marks the status
**Render not verified**. This neither cancels nor restarts the AME job.

### Request an export in Premiere (without Media Encoder)

Choose **Request in Premiere** deliberately; it is never an automatic fallback
from the AME queue. Choose a trusted MP4 or MOV `.epr` and an output parent.
Premiere gets a full-sequence request for a fresh `VGit-premiere-export-…`
folder. Before requesting export, the panel rechecks the project/sequence
selection, sequence end, frame dimensions, video/audio/caption track counts,
preset bytes and output folder path. Each selection read checks the application's
active project GUID and path again after waiting for its sequence; a still-readable
old project is not accepted just because its own path stayed the same. These are
structural observations, not a lock. Edits to clips or effects can leave them
unchanged. Save the timeline first and do not edit during submission or export.

A request acknowledgment is not verified completion. Adobe’s
[in-app export sample](https://github.com/AdobeDocs/uxp-premiere-pro-samples/blob/main/sample-panels/premiere-api/src/export.ts)
uses `IMMEDIATELY`; its
[completion sample](https://github.com/AdobeDocs/uxp-premiere-pro-samples/blob/main/sample-panels/premiere-api/src/eventManager.ts)
uses a global operation event without a documented matching output path.
**Check Premiere output** reports file presence and size at your exact path,
never a completed or valid render. Check the export in Premiere and play or
analyze the video before relying on it. A timed-out request may still be
running. The panel keeps that request’s output available and blocks both
render buttons until you check Premiere and explicitly choose **Allow another
render**. This does not cancel or verify the previous request. The panel
never retries or queues the direct request in AME, and file presence never
unlocks another render. If an output check stalls, retry the check; the export
request stays available and unverified. These controls last for the loaded
panel session.
The new in-app path is host-mock tested, not yet accepted on a licensed Adobe host.

## Fidelity boundary

This is a native **panel** with an **interchange** workflow, not a native
`.prproj` importer, effect mapper, or project merger. Do not send the CLI a
`.prproj` or trust XML to preserve every Premiere setting. Captions, plugin
and native effects, graphics, speed changes, nests, multicam, color, media
metadata, and audio routing each require separate fidelity validation.
Premiere can report approximations or warn during export/import. The panel
preflight recognizes the basic `xmeml` document shape (up to 64 MiB); it is not
an XML validator or a sandbox for untrusted projects. Referenced assets must
still be present, and XML files may contain local media paths.

## Verification

Build an allowlisted, reproducible source ZIP from a VGit checkout with
Python 3 and Node.js (18 or newer):

~~~sh
python3 integrations/premiere-uxp/build_beta.py \
  --fixture /your/approved/real-premiere-export.xml \
  --output /tmp/vgit-premiere-uxp-preview.zip
~~~

Omit `--output` for checks only, and omit `--fixture` when none is available.
The packager verifies the packaged runtime in a clean staging folder
and prints the archive SHA-256. It never replaces an existing output.
The ZIP contains only the panel source, this README, the desktop checklist
and the VGit license. No test media, projects, external fixtures, Adobe
software, CLIs, credentials, or assets are included. This is not a `.ccx`
installer or a Marketplace release.

```sh
node --test integrations/premiere-uxp/test/*.test.js
VGIT_PREMIERE_XML_FIXTURE=/your/approved/real-premiere-export.xml \
  node --test integrations/premiere-uxp/test/*.test.js
```

Linux tests exercise the manifest, panel entrypoint, and Adobe API call contract
using mocks. The optional external XML test covers a real file's preflight, not
Adobe rendering. Native host checks still outstanding: load the plugin in Adobe
UXP Developer Tool, export and reopen a real sequence on both host platforms,
verify clip order/trims/tracks against the source, check media relink and any
translation warnings, and confirm the original `.prproj` is byte-unchanged.
Queue a two-second H.264 render with AME paused; confirm it stays queued,
then run it and verify the status, real on-disk file, and playback. Test a
cancelled job, a separate unrelated AME job, and two review renders to the
same output parent.

Adobe references: [UXP setup](https://developer.adobe.com/premiere/uxp/),
[converter API](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/projectconverter),
[project API](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/project),
[EncoderManager](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/encodermanager),
[Adobe’s encoder event sample](https://github.com/AdobeDocs/uxp-premiere-pro-samples/blob/main/sample-panels/premiere-api/src/eventManager.ts),
[Final Cut Pro XML export and limits](https://helpx.adobe.com/premiere/desktop/render-and-export/export-files/export-a-project-as-a-final-cut-pro-xml-file.html).

### Optional native clip effect inventory

Use **Save clip effect inventory** in Premiere to write a local JSON report
before and after reopening a disposable project copy. Don't edit the timeline
while collecting. Compare the ordered audio/video clip spans, component match
names, and parameter keyframe positions. Keyframe ticks are returned directly
by Adobe and are not converted to sequence time. This report does not capture
values, interpolation, transition/nested contents or track effects; matching
reports are not proof of rendering fidelity. The Linux tests exercise mocks,
not Premiere. See the [Adobe component reference](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/componentparam).

**Check for offline media** is a read-only spot check of direct video/audio clip references in the currently displayed sequence. It asks Premiere whether each clip project item is offline; examples use track and clip positions. Missing/unsupported items, nested sequences, merged clips and multicam are not counted as online. Empty scope, oversized scans (>512 total tracks or >4096 clip occurrences), stale selection and timeout produce no all-clear. It does not search files, relink, validate the identity of online media, recursively inspect dependencies or certify renderability. Nothing is scanned automatically when exporting. The panel clears old findings on refresh. The check has a 15-second total budget; metadata refresh separately has 5 seconds. Premiere may finish a pending native promise later, but it cannot resume the timed-out scan or enable stale actions. Host-mock tests are not a Premiere-host validation. See Adobe's [ClipProjectItem reference](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/clipprojectitem) and [VideoTrack reference](https://developer.adobe.com/premiere/uxp/ppro-reference/classes/videotrack).
