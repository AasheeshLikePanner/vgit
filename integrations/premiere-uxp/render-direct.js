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

async function inspectOutput(folder, filename, path) {
  try {
    const entry = await folder.getEntry(filename);
    if (entry?.isFile && typeof entry.nativePath === "string" &&
        windowsSeparators(entry.nativePath) === windowsSeparators(path)) {
      const size = (await entry.getMetadata()).size;
      if (Number.isSafeInteger(size) && size >= 0) return { state: "unverified", path, size };
    }
  } catch (_) {
    // A missing entry and a transient read error are equally inconclusive.
  }
  return { state: "unverified", path, size: null };
}

function createDirectRenderWorkflow(ppro, fs, { now = () => new Date(), binaryFormat, submissionTimeoutMs = 30_000 } = {}) {
  return {
    unavailableReason: () => support(ppro).reason || "",
    async requestSequence(expectedKey) {
      const host = support(ppro);
      if (host.reason) throw new Error(host.reason);
      const before = await currentSelection(ppro);
      const key = stableSelectionKey(before);
      if (!key) throw new Error("Open a project with an active sequence first.");
      if (expectedKey !== undefined && key !== expectedKey) {
        throw new Error("The active sequence differs from what is shown. Refresh the panel before exporting.");
      }
      async function endTicks(sequence) {
        const value = (await sequence.getEndTime())?.ticks;
        if (typeof value !== "string" || !/^[0-9]{1,24}$/.test(value)) {
          throw new Error("Premiere did not report the exact sequence end. No export was requested.");
        }
        return value;
      }
      async function sameSelection() {
        const selection = await currentSelection(ppro);
        if (stableSelectionKey(selection) !== key) {
          throw new Error("The active sequence changed. Refresh the panel and request the export again.");
        }
        return selection.sequence;
      }
      const expectedEnd = await endTicks(before.sequence);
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
        const sequence = await sameSelection();
        if (await endTicks(sequence) !== expectedEnd) {
          throw new Error("The sequence duration changed. Refresh the panel and request the export again.");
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
      const path = nativeJoin(folder.nativePath, filename);
      if ((await folder.getEntries()).length !== 0 || nativeJoin(folder.nativePath, filename) !== path) {
        throw new Error("The export folder changed during preparation. No export was requested.");
      }
      const sequence = await confirmInput();

      // Adobe's in-app EXPORT_MEDIA_COMPLETE is a global notification with no
      // documented output identity. Neither it, a boolean, nor file presence
      // can prove this exact export completed. Never subscribe or promote state.
      const result = (request, reason) => ({
        state: "unverified", request, reason, path, name: sequence.name,
        inspect: () => inspectOutput(folder, filename, path),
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
