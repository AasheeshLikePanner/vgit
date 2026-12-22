"use strict";

const { createOutputFolder, currentSelection, nativeJoin, stableSelectionKey, observedRenderShape, sameRenderShape, createRenderPreparation } = require("./workflow.js");

const { readPreset, samePreset } = require("./preset.js");

const VIDEO_EXTENSIONS = new Set(["mp4", "mov"]);

function nativeSupport(ppro) {
  try {
    const manager = ppro.EncoderManager;
    const type = ppro.Constants?.ExportType?.QUEUE_TO_AME;
    const events = ppro.EventManager;
    const complete = manager?.EVENT_RENDER_COMPLETE;
    if (typeof manager?.getManager !== "function" || typeof manager.getExportFileExtension !== "function" ||
        type == null || typeof complete !== "string" || !complete ||
        typeof events?.addEventListener !== "function" || typeof events.removeEventListener !== "function") {
      return { reason: "This Premiere build does not expose review rendering to the panel. Use Premiere’s Export workspace." };
    }
    const encoder = manager.getManager();
    if (typeof encoder?.exportSequence !== "function") {
      return { reason: "This Premiere build does not expose sequence rendering. Use Premiere’s Export workspace." };
    }
    if (encoder.isAMEInstalled !== true) {
      return { reason: "Review rendering needs a compatible Adobe Media Encoder installation. You can still export from Premiere’s Export workspace." };
    }
    return { manager, type, encoder, events, complete };
  } catch (_) {
    return { reason: "Premiere could not open its encoder. Use Premiere’s Export workspace." };
  }
}

function normalizeOutputPath(path) {
  // AME may report a Windows path with different separators. Do not equate
  // case or path aliases: an unrelated job must never confirm our output.
  return /^[a-z]:[\\/]|^[\\]{2}/i.test(path) ? path.replace(/\\/g, "/") : path;
}

function completionFor(host, folder, filename, path, timeoutMs, delay) {
  let finish;
  let completePathSeen = false;
  let accepted = false;
  let settled = false;
  let checking = false;
  let timer;
  const promise = new Promise((resolve) => { finish = resolve; });

  function settle(result) {
    if (settled) return;
    settled = true;
    if (timer !== undefined) clearTimeout(timer);
    try { host.events.removeEventListener(host.encoder, host.complete, onComplete, false); } catch (_) {
      // A closing host can invalidate the listener; the guard above still
      // prevents callbacks from changing the result.
    }
    finish({ ...result, path });
  }

  async function checkArtifact() {
    if (settled || checking || !accepted || !completePathSeen) return;
    checking = true;
    for (let attempt = 0; attempt < 3 && !settled; attempt += 1) {
      if (attempt) await delay(attempt * 200);
      if (settled) return;
      try {
        const file = await folder.getEntry(filename);
        if (settled) return;
        const expectedEntry = file?.isFile && typeof file.nativePath === "string" &&
          normalizeOutputPath(file.nativePath) === normalizeOutputPath(path);
        const size = expectedEntry ? (await file.getMetadata()).size : 0;
        if (settled) return;
        if (Number.isSafeInteger(size) && size > 0) {
          settle({ state: "file-observed", size });
          return;
        }
      } catch (_) {
        // AME can notify before the selected directory exposes the output.
      }
    }
    settle({ state: "unverified", reason: "Media Encoder reported completion, but VGit could not verify a nonempty output. Check the file in the output folder." });
  }

  function onComplete(event) {
    if (settled || !Array.isArray(event?.outputFiles) ||
        !event.outputFiles.some((file) => typeof file === "string" && normalizeOutputPath(file) === normalizeOutputPath(path))) return;
    completePathSeen = true;
    void checkArtifact();
  }

  // Adobe returns only a boolean on enqueue. Queue/error/cancel broadcasts
  // contain an ID but no path, so they cannot be attributed safely here.
  host.events.addEventListener(host.encoder, host.complete, onComplete, false);
  return {
    promise,
    accept() {
      accepted = true;
      timer = setTimeout(() => {
        if (completePathSeen) {
          settle({ state: "unverified", reason: "Media Encoder reported completion, but the output check timed out. File contents are unverified." });
        } else {
          settle({ state: "unverified", mayStillBeActive: true,
            reason: "VGit did not receive matching completion before tracking timed out. The job may still be queued or running." });
        }
      }, timeoutMs);
      void checkArtifact();
    },
    abandon() { settle({ state: "unverified", reason: "The queue request was not confirmed." }); },
  };
}

function createRenderWorkflow(ppro, fs, options = {}) {
  const {
    binaryFormat,
    now = () => new Date(),
    timeoutMs = 30 * 60 * 1000,
    submissionTimeoutMs = 30_000,
    preparationTimeoutMs = 15_000,
    delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
  } = options;
  return {
    unavailableReason: () => nativeSupport(ppro).reason || "",
    async queueSequence(expectedKey) {
      const host = nativeSupport(ppro);
      if (host.reason) throw new Error(host.reason);
      const prep = createRenderPreparation(preparationTimeoutMs, "No review was queued.");
      const before = await currentSelection(ppro, prep.read);
      const key = stableSelectionKey(before);
      if (before.state === "selection-changed" || (expectedKey !== undefined && key !== expectedKey)) {
        throw new Error("The active sequence differs from what is shown. Refresh the panel before rendering.");
      }
      if (!key) throw new Error("Open a project with an active sequence first.");

      let lastSelection;
      const expected = await observedRenderShape(before.sequence, "No review was queued.", prep.read);
      await sameSelection();
      const preset = await fs.getFileForOpening({ types: ["epr"], allowMultiple: false });
      if (!preset) return { state: "cancelled" };
      prep.restart();
      if (!preset.isFile || !preset.nativePath || !/\.epr$/i.test(preset.name)) {
        throw new Error("Choose an Adobe Media Encoder preset file (.epr).");
      }
      const presetPath = preset.nativePath;
      const inspectedPreset = await readPreset(preset, binaryFormat, prep.read);

      async function sameSelection() {
        const selection = await currentSelection(ppro, prep.read);
        if (stableSelectionKey(selection) !== key) {
          throw new Error("The active sequence changed. Refresh the panel and start the review render again.");
        }
        lastSelection = selection;
        return selection.sequence;
      }

      async function confirmRenderInput() {
        const seq = await sameSelection();
        const observed = await observedRenderShape(seq, "No review was queued.", prep.read);
        if (observed.ticks !== expected.ticks) {
          throw new Error("The sequence duration changed. Refresh the panel and start the review render again.");
        }
        if (!sameRenderShape(expected, observed)) {
          throw new Error("The sequence frame size or track counts changed. Refresh the panel and start the review render again.");
        }
        const current = await sameSelection();
        if (preset.nativePath !== presetPath) throw new Error("The preset path changed. Choose it again.");
        return current;
      }

      const pickedSequence = await confirmRenderInput();
      const rawExtension = await prep.read(() => host.manager.getExportFileExtension(pickedSequence, presetPath));
      const extension = typeof rawExtension === "string" ? rawExtension.replace(/^\./, "").toLowerCase() : "";
      if (!VIDEO_EXTENSIONS.has(extension)) {
        throw new Error("Choose an MP4 or MOV video preset for VGit review. Use Premiere’s Export workspace for other formats.");
      }
      const parent = await fs.getFolder();
      if (!parent) return { state: "cancelled" };
      prep.restart();
      await confirmRenderInput();
      const folder = await createOutputFolder(parent, "render", now(), prep.read);
      const filename = `review.${extension}`;
      const folderPath = folder.nativePath;
      const path = nativeJoin(folderPath, filename);
      function confirmDispatchIdentity() {
        if (folder.nativePath !== folderPath || preset.nativePath !== presetPath || stableSelectionKey(lastSelection) !== key) {
          throw new Error("The observed export folder, preset or sequence changed during preparation. No review was queued.");
        }
      }
      let tracking;
      let submissionAttempted = false;
      let accepted;
      try {
        // Adobe receives a filename, not immutable bytes. Compare after the
        // folder picker and revalidate the sequence after the async disk read.
        const finalPreset = await readPreset(preset, binaryFormat, prep.read);
        if (!samePreset(inspectedPreset, finalPreset)) {
          throw new Error("The selected preset changed during setup. Choose it again; no review was queued.");
        }
        const sequence = await confirmRenderInput();
        if ((await prep.read(() => folder.getEntries())).length !== 0) {
          throw new Error("The export folder is no longer empty. No review was queued.");
        }
        confirmDispatchIdentity();
        prep.assertFresh();
        tracking = completionFor(host, folder, filename, path, timeoutMs, delay);
        let submissionTimer;
        try {
          const deadline = new Promise((_, reject) => {
            submissionTimer = setTimeout(() => reject(new Error(
              "Media Encoder queue confirmation timed out; the job may still be queued."
            )), submissionTimeoutMs);
          });
          confirmDispatchIdentity();
          prep.assertFresh();
          submissionAttempted = true;
          accepted = await Promise.race([
            host.encoder.exportSequence(sequence, host.type, path, presetPath, true),
            deadline,
          ]);
        } finally {
          clearTimeout(submissionTimer);
        }
        if (accepted !== true) {
          if (accepted === false) {
            throw new Error("Premiere did not accept the Media Encoder queue request.");
          }
          throw new Error("Premiere returned an invalid queue confirmation; the job may still be queued.");
        }
        tracking.accept();
        return { state: "queued", path, name: sequence.name, completion: tracking.promise };
      } catch (error) {
        tracking?.abandon();
        if (submissionAttempted && accepted !== false) {
          return { state: "submission-unknown", path,
            reason: `Queue status is unknown. ${error?.message || error}` };
        }
        throw new Error(`${error?.message || error} Check Media Encoder and ${folder.nativePath} before retrying.`);
      }
    },
  };
}

module.exports = { createRenderWorkflow };
