"use strict";

const { createOutputFolder, currentSelection, nativeJoin, stableSelectionKey } = require("./workflow.js");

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
  now = () => new Date(), binaryFormat, submissionTimeoutMs = 30_000, inspectionTimeoutMs = 5000,
} = {}) {
  return {
    unavailableReason: () => support(ppro).reason || "",
    async requestSequence(expectedKey) {
      const host = support(ppro);
      if (host.reason) throw new Error(host.reason);
      const before = await currentSelection(ppro);
      const key = stableSelectionKey(before);
      if (before.state === "selection-changed" || (expectedKey !== undefined && key !== expectedKey)) {
        throw new Error("The active sequence differs from what is shown. Refresh the panel before exporting.");
      }
      if (!key) throw new Error("Open a project with an active sequence first.");
      async function observedShape(sequence) {
        // Native UXP getters reveal selected structural changes, not clip,
        // effect, or unsaved content identity. Keep only scalar observations.
        let observed;
        try {
          observed = await Promise.all([
            sequence.getEndTime(),
            sequence.getFrameSize(),
            sequence.getVideoTrackCount(),
            sequence.getAudioTrackCount(),
            sequence.getCaptionTrackCount(),
          ]);
        } catch (_) {
          throw new Error("Premiere could not read the sequence’s duration, frame size, or track counts. No export was requested.");
        }
        const [end, frame, ...tracks] = observed;
        const ticks = end?.ticks;
        if (typeof ticks !== "string" || !/^[0-9]{1,24}$/.test(ticks)) {
          throw new Error("Premiere did not report the exact sequence end. No export was requested.");
        }
        const width = frame?.width;
        const height = frame?.height;
        if (![width, height].every((n) => Number.isSafeInteger(n) && n > 0) ||
            !tracks.every((n) => Number.isSafeInteger(n) && n >= 0)) {
          throw new Error("Premiere did not report valid frame size and track counts. No export was requested.");
        }
        return { ticks, width, height, tracks };
      }
      async function sameSelection() {
        const selection = await currentSelection(ppro);
        if (stableSelectionKey(selection) !== key) {
          throw new Error("The active sequence changed. Refresh the panel and request the export again.");
        }
        return selection.sequence;
      }
      const expected = await observedShape(before.sequence);
      await sameSelection();
      const preset = await fs.getFileForOpening({ types: ["epr"], allowMultiple: false });
      if (!preset) return { state: "cancelled" };
      const presetPath = preset.nativePath;
      if (!preset.isFile || typeof presetPath !== "string" || !presetPath || !/\.epr$/i.test(preset.name || "")) {
        throw new Error("Choose an Adobe video preset file (.epr).");
      }
      const picked = await readPreset(preset, binaryFormat);

      async function confirmInput() {
        if (!samePreset(picked, await readPreset(preset, binaryFormat))) {
          throw new Error("The selected preset changed during preparation. Re-select it.");
        }
        const observed = await observedShape(await sameSelection());
        if (observed.ticks !== expected.ticks) {
          throw new Error("The sequence duration changed. Refresh the panel and request the export again.");
        }
        if (observed.width !== expected.width || observed.height !== expected.height ||
            observed.tracks.some((count, index) => count !== expected.tracks[index])) {
          throw new Error("The sequence frame size or track counts changed. Refresh the panel and request the export again.");
        }
        const current = await sameSelection();
        if (preset.nativePath !== presetPath) {
          throw new Error("The selected preset path changed during preparation. Re-select it.");
        }
        return current;
      }

      const sequenceForPreset = await confirmInput();
      const rawExtension = await host.manager.getExportFileExtension(sequenceForPreset, presetPath);
      const extension = typeof rawExtension === "string" ? rawExtension.replace(/^\./, "").toLowerCase() : "";
      if (!VIDEO_EXTENSIONS.has(extension)) {
        throw new Error("Choose an MP4 or MOV video preset for VGit review. Use Premiere’s Export workspace for other formats.");
      }
      const parent = await fs.getFolder();
      if (!parent) return { state: "cancelled" };
      await confirmInput();
      const folder = await createOutputFolder(parent, "premiere-export", now());
      const filename = `review.${extension}`;
      const folderPath = folder.nativePath;
      const path = nativeJoin(folderPath, filename);
      function confirmFolderPath() {
        if (folder.nativePath !== folderPath) {
          throw new Error("The export folder changed during preparation. No export was requested.");
        }
      }
      if ((await folder.getEntries()).length !== 0) {
        throw new Error("The export folder is no longer empty. No export was requested.");
      }
      confirmFolderPath();
      const sequence = await confirmInput();
      confirmFolderPath();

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
