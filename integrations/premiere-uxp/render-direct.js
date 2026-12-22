"use strict";

const { createOutputFolder, currentSelection, nativeJoin, stableSelectionKey, observedRenderShape, sameRenderShape, createRenderPreparation } = require("./workflow.js");

const { readPreset, samePreset } = require("./preset.js");

const VIDEO_EXTENSIONS = new Set(["mp4", "mov"]);

function support(ppro) {
  const reason = "This Premiere build does not expose in-app export to the panel. Use Premiere’s Export workspace.";
  try {
    const manager = ppro.EncoderManager;
    const type = ppro.Constants?.ExportType?.IMMEDIATELY;
    if (type == null || typeof manager?.getManager !== "function" ||
        typeof manager?.getExportFileExtension !== "function") return { reason };
    const encoder = manager.getManager();
    if (typeof encoder?.exportSequence !== "function") return { reason };
    return { manager, encoder, type };
  } catch (_) {
    return { reason };
  }
}

function windowsSeparators(path) {
  return /^[a-z]:[\\/]|^[\\]{2}/i.test(path) ? path.replace(/\\/g, "/") : path;
}

async function inspectOutput(folder, filename, path, timeoutMs) {
  const unknown = { state: "unverified", path, size: null };
  let expired = false;
  let timer;
  const deadline = new Promise((resolve) => {
    timer = setTimeout(() => {
      expired = true;
      resolve({ ...unknown, timedOut: true });
    }, timeoutMs);
  });

  async function readOnce() {
    try {
      const entry = await folder.getEntry(filename);
      // A late lookup cannot start another read after the check timed out.
      if (!expired && entry?.isFile && typeof entry.nativePath === "string" &&
          windowsSeparators(entry.nativePath) === windowsSeparators(path)) {
        const size = (await entry.getMetadata()).size;
        if (!expired && Number.isSafeInteger(size) && size >= 0) return { ...unknown, size };
      }
    } catch (_) {
      // A missing entry and a transient read error are equally inconclusive.
    }
    return unknown;
  }

  try {
    return await Promise.race([deadline, readOnce()]);
  } finally {
    clearTimeout(timer);
  }
}

function createDirectRenderWorkflow(ppro, fs, {
  now = () => new Date(), binaryFormat, submissionTimeoutMs = 30_000, inspectionTimeoutMs = 5000, preparationTimeoutMs = 15_000,
} = {}) {
  return {
    unavailableReason: () => support(ppro).reason || "",
    async requestSequence(expectedKey) {
      const host = support(ppro);
      if (host.reason) throw new Error(host.reason);
      const prep = createRenderPreparation(preparationTimeoutMs, "No export was requested.");
      const before = await currentSelection(ppro, prep.read);
      const key = stableSelectionKey(before);
      if (before.state === "selection-changed" || (expectedKey !== undefined && key !== expectedKey)) {
        throw new Error("The active sequence differs from what is shown. Refresh the panel before exporting.");
      }
      if (!key) throw new Error("Open a project with an active sequence first.");
      let lastSelection;
      async function sameSelection() {
        const selection = await currentSelection(ppro, prep.read);
        if (stableSelectionKey(selection) !== key) {
          throw new Error("The active sequence changed. Refresh the panel and request the export again.");
        }
        lastSelection = selection;
        return selection.sequence;
      }
      const expected = await observedRenderShape(before.sequence, "No export was requested.", prep.read);
      await sameSelection();
      const preset = await fs.getFileForOpening({ types: ["epr"], allowMultiple: false });
      if (!preset) return { state: "cancelled" };
      prep.restart();
      const presetPath = preset.nativePath;
      if (!preset.isFile || typeof presetPath !== "string" || !presetPath || !/\.epr$/i.test(preset.name || "")) {
        throw new Error("Choose an Adobe video preset file (.epr).");
      }
      const picked = await readPreset(preset, binaryFormat, prep.read);

      async function confirmInput() {
        if (!samePreset(picked, await readPreset(preset, binaryFormat, prep.read))) {
          throw new Error("The selected preset changed during preparation. Re-select it.");
        }
        const observed = await observedRenderShape(await sameSelection(), "No export was requested.", prep.read);
        if (observed.ticks !== expected.ticks) {
          throw new Error("The sequence duration changed. Refresh the panel and request the export again.");
        }
        if (!sameRenderShape(expected, observed)) {
          throw new Error("The sequence frame size or track counts changed. Refresh the panel and request the export again.");
        }
        const current = await sameSelection();
        if (preset.nativePath !== presetPath) {
          throw new Error("The selected preset path changed during preparation. Re-select it.");
        }
        return current;
      }

      const sequenceForPreset = await confirmInput();
      const rawExtension = await prep.read(() => host.manager.getExportFileExtension(sequenceForPreset, presetPath));
      const extension = typeof rawExtension === "string" ? rawExtension.replace(/^\./, "").toLowerCase() : "";
      if (!VIDEO_EXTENSIONS.has(extension)) {
        throw new Error("Choose an MP4 or MOV video preset for VGit review. Use Premiere’s Export workspace for other formats.");
      }
      const parent = await fs.getFolder();
      if (!parent) return { state: "cancelled" };
      prep.restart();
      await confirmInput();
      const folder = await createOutputFolder(parent, "premiere-export", now(), prep.read);
      const filename = `review.${extension}`;
      const folderPath = folder.nativePath;
      const path = nativeJoin(folderPath, filename);
      function confirmFolderPath() {
        if (folder.nativePath !== folderPath) {
          throw new Error("The export folder changed during preparation. No export was requested.");
        }
      }
      if ((await prep.read(() => folder.getEntries())).length !== 0) {
        throw new Error("The export folder is no longer empty. No export was requested.");
      }
      confirmFolderPath();
      const sequence = await confirmInput();
      confirmFolderPath();
      if ((await prep.read(() => folder.getEntries())).length !== 0) {
        throw new Error("The export folder is no longer empty. No export was requested.");
      }
      confirmFolderPath();
      if (preset.nativePath !== presetPath || stableSelectionKey(lastSelection) !== key) {
        throw new Error("The observed preset or sequence changed during preparation. No export was requested.");
      }
      prep.assertFresh();

      // Adobe's in-app EXPORT_MEDIA_COMPLETE is a global notification with no
      // documented output identity. Neither it, a boolean, nor file presence
      // can prove this exact export completed. Never subscribe or promote state.
      const result = (request, reason) => ({
        state: "unverified", request, reason, path, name: sequence.name,
        inspect: () => inspectOutput(folder, filename, path, inspectionTimeoutMs),
      });
      let timer;
      try {
        const unknown = Symbol("timeout");
        const deadline = new Promise((resolve) => {
          timer = setTimeout(() => resolve(unknown), submissionTimeoutMs);
        });
        const acknowledgment = await Promise.race([
          host.encoder.exportSequence(sequence, host.type, path, presetPath, true),
          deadline,
        ]);
        if (acknowledgment === true) return result("acknowledged", "Premiere acknowledged the export request.");
        if (acknowledgment === false) return result("declined", "Premiere did not accept the export request.");
        return result("unknown", acknowledgment === unknown
          ? "Premiere did not answer in time. The export may still be running."
          : "Premiere returned an unexpected response. The export may still be running.");
      } catch (_) {
        return result("unknown", "Premiere did not confirm the request. The export may still be running.");
      } finally {
        clearTimeout(timer);
      }
    },
  };
}

module.exports = { createDirectRenderWorkflow };
