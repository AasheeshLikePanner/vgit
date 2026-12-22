"use strict";

const MAX_XML_BYTES = 64 * 1024 * 1024;
const XML_NAME = "sequence.xml";
const PROJECT_NAME = "VGit-review.prproj";

function guidString(value) {
  return value?.toString() || "";
}

async function currentSelection(ppro, read = (operation) => operation()) {
  const project = await read(() => ppro.Project.getActiveProject());
  if (!project) return { project: null, sequence: null };
  const projectGuid = guidString(project.guid);
  const projectPath = project.path;
  const sequence = await read(() => project.getActiveSequence());
  // The old wrapper can still return its sequence after a different project
  // becomes active. Query the application again; equal host identities may
  // come from distinct JS wrappers. These are observations, not a lock.
  const active = await read(() => ppro.Project.getActiveProject());
  if (!projectGuid || !active || guidString(active.guid) !== projectGuid || active.path !== projectPath ||
      guidString(project.guid) !== projectGuid || project.path !== projectPath) {
    return { state: "selection-changed" };
  }
  return { project: active, projectGuid, projectPath, sequence };
}

// Bounds read-only observations. A pending native promise cannot be cancelled, but
// its late settlement cannot start another native read or publish a stale result.
async function boundedObservation(ms, observe) {
  let timer, stopped = false;
  const end = Date.now() + ms;
  const expired = new Error("Observation deadline");
  const check = () => { if (stopped || Date.now() >= end) throw expired; };
  const read = async operation => { check(); const result = await operation(); check(); return result; };
  try {
    return await Promise.race([new Promise((_, reject) => {
      timer = setTimeout(() => { stopped = true; reject(expired); }, ms);
    }), Promise.resolve().then(() => observe(read)).then(value => { check(); return value; })]);
  } catch (e) {
    if (e === expired || Date.now() >= end) return { state: "deadline" };
    throw e;
  } finally { stopped = true; clearTimeout(timer); }
}

async function getMetadata(ppro, read) {
  const before = await currentSelection(ppro, read);
  if (before.state === "selection-changed") return before;
  const { project, projectPath, sequence } = before;
  if (!project) return { state: "no-project" };
  if (!sequence) return { state: "no-sequence", project: project.name };
  const key = stableSelectionKey(before);
  const sequenceGuid = guidString(sequence.guid);
  if (!key) return { state: "selection-changed" };
  const [video, audio, captions] = await Promise.all([
    read(() => sequence.getVideoTrackCount()),
    read(() => sequence.getAudioTrackCount()),
    read(() => sequence.getCaptionTrackCount()),
  ]);
  if (![video,audio,captions].every(n => Number.isSafeInteger(n) && n >= 0)) throw new Error("Invalid sequence track counts.");
  if (stableSelectionKey(await currentSelection(ppro, read)) !== key) {
    return { state: "selection-changed" };
  }
  return { state: "ready", project: project.name, sequence: sequence.name,
    projectPath: typeof projectPath === "string" ? projectPath : "", selectionKey: key, sequenceGuid, video, audio, captions };

}

function nativeJoin(directory, name) {
  const windows = /^[a-z]:[\\/]|^[\\]{2}/i.test(directory);
  return windows ? directory.replace(/[\\/]+$/, "") + "\\" + name : directory.replace(/\/+$/, "") + "/" + name;
}

// A new directory avoids both conversion into an existing file and filenames
// derived from user-controlled sequence/media names. Never retry unknown I/O errors.
async function createOutputFolder(parent, purpose, now, read = (operation) => operation()) {
  const stem = `VGit-${purpose}-${now.toISOString().replace(/[:.]/g, "-")}`;
  const entries = new Set((await read(() => parent.getEntries())).map((entry) => entry.name.toLowerCase()));
  let name = stem;
  for (let i = 2; entries.has(name.toLowerCase()); i++) name = `${stem}-${i}`;
  const folder = await read(() => parent.createFolder(name));
  if (!folder?.isFolder || !folder.nativePath || (await read(() => folder.getEntries())).length !== 0) {
    throw new Error("Could not verify a new, empty VGit output directory.");
  }
  return folder;
}

function isXmeml(text) {
  // A shape check, not a validating XML parser. Adobe handles XML structure.
  // Accept the simple doctype from Premiere/VGit, never external/internal DTDs.
  if (typeof text !== "string" || /<!ENTITY\b/i.test(text)) return false;
  const preamble = /^\uFEFF?\s*(?:<\?xml\s+[^?]*\?>\s*)?(?:<!DOCTYPE\s+xmeml\s*>\s*)?/;
  const body = text.replace(preamble, "");
  return /^<xmeml(?:\s|>)/.test(body) && !/<!DOCTYPE\b/i.test(body);
}

async function checkInput(entry) {
  const path = entry?.nativePath;
  if (!entry?.isFile || !path || !/\.xml$/i.test(entry.name)) {
    throw new Error("Select a trusted Final Cut Pro 7 XML (.xml) file, not a .prproj or .fcpxml project.");
  }
  const { size } = await entry.getMetadata();
  if (!Number.isSafeInteger(size) || size <= 0 || size > MAX_XML_BYTES) {
    throw new Error("The XML must be nonempty and at most 64 MiB. Use Premiere’s manual import for larger files.");
  }
  const text = await entry.read();
  if (!isXmeml(text)) {
    throw new Error("Expected a Final Cut Pro 7 XML document (xmeml) with no external DTD.");
  }
  if (entry.nativePath !== path) throw new Error("The selected XML path changed. Re-select the file.");
  return { path, size, text };
}

function stableSelectionKey({ project, projectGuid, projectPath, sequence }) {
  if (!projectGuid || !project || guidString(project.guid) !== projectGuid || project.path !== projectPath) return null;
  const sequenceGuid = guidString(sequence?.guid);
  return sequenceGuid ? JSON.stringify([JSON.stringify([projectGuid, sequenceGuid]), projectPath]) : null;
}

function createWorkflow(ppro, fs, now = () => new Date(), {metadataTimeoutMs = 5000} = {}) {
  const limit = Number.isSafeInteger(metadataTimeoutMs) && metadataTimeoutMs > 0 ? Math.min(metadataTimeoutMs, 5000) : 5000;
  return {
    getMetadata: () => boundedObservation(limit, read => getMetadata(ppro, read)),
    async exportSequence(expectedKey) {
      const conversion = ppro.ProjectConverter;
      if (typeof conversion?.exportAsFinalCutProXML !== "function") {
        throw new Error("This Premiere build does not expose XML export to UXP. Use File > Export > Final Cut Pro XML, or update Premiere to 26.2 or later.");
      }
      const before = await currentSelection(ppro);
      const key = stableSelectionKey(before);
      if (before.state === "selection-changed" || (expectedKey !== undefined && key !== expectedKey)) {
        throw new Error("The active sequence differs from what is shown. Refresh the panel before exporting.");
      }
      if (!key) throw new Error("Open a project with an active sequence first.");
      const parent = await fs.getFolder();
      if (!parent) return { state: "cancelled" };
      // Do not export another timeline if selection changed while the picker was open.
      const latest = await currentSelection(ppro);
      if (stableSelectionKey(latest) !== key) {
        throw new Error("The active sequence changed. Refresh the panel and export again.");
      }
      const folder = await createOutputFolder(parent, "export", now());
      const path = nativeJoin(folder.nativePath, XML_NAME);
      // Folder creation awaits host I/O; revalidate immediately before conversion.
      const ready = await currentSelection(ppro);
      if (stableSelectionKey(ready) !== key) {
        throw new Error("The active sequence changed. Refresh the panel and export again.");
      }
      if (!(await conversion.exportAsFinalCutProXML(ready.sequence, path, false))) {
        throw new Error(`Premiere did not complete the export. Check its translation report and ${folder.nativePath}. The source project was not changed.`);
      }
      const written = await folder.getEntry(XML_NAME);
      const metadata = await written?.getMetadata();
      if (!written?.isFile || !(metadata?.size > 0)) {
        throw new Error(`Premiere reported an export, but no nonempty XML was found at ${path}.`);
      }
      try {
        if (written.nativePath !== path) throw new Error("Expected the exact XML output path.");
        await checkInput(written);
      } catch (error) {
        throw new Error(`Premiere reported an export but VGit could not verify ${path}: ${error?.message || error}`);
      }
      return { state: "exported", path, name: ready.sequence.name };
    },
    async importIntoNewProject() {
      const entry = await fs.getFileForOpening({ types: ["xml"], allowMultiple: false });
      if (!entry) return { state: "cancelled" };
      const selected = await checkInput(entry);
      const parent = await fs.getFolder();
      if (!parent) return { state: "cancelled" };
      const folder = await createOutputFolder(parent, "review", now());
      const projectPath = nativeJoin(folder.nativePath, PROJECT_NAME);
      try {
        const scratch = await ppro.Project.createProject(projectPath);
        if (!scratch) throw new Error("Premiere could not create a review project.");
        // Exact new path and an empty project are mandatory before making any changes.
        if (scratch.path !== projectPath || (await scratch.getSequences()).length !== 0) {
          throw new Error("Premiere did not return the expected empty review project. Import aborted.");
        }
        const target = await scratch.getRootItem();
        if (!target) throw new Error("No root bin in the review project.");
        if (scratch.path !== projectPath) throw new Error("The review project path changed. No further changes were made.");
        // Adobe imports a pathname, not the bytes already checked. Recheck
        // after the pickers and project setup; keep the original location
        // rather than moving the XML away from any relative media links.
        const ready = await checkInput(entry);
        if (ready.path !== selected.path || ready.size !== selected.size || ready.text !== selected.text) {
          throw new Error("The selected XML changed during preparation. Re-select the file.");
        }
        if (scratch.path !== projectPath) throw new Error("The review project path changed. No further changes were made.");
        if (!(await scratch.importFiles([selected.path], false, target, false))) {
          throw new Error("Premiere rejected the XML import.");
        }
        const sequences = await scratch.getSequences();
        if (sequences.length === 0) {
          throw new Error("Premiere imported no sequences. Check its translation report and media links.");
        }
        if (scratch.path !== projectPath) throw new Error("The review project path changed. No further changes were made.");
        if (!(await scratch.save())) throw new Error("Premiere imported but did not save the review project.");
        return { state: "imported", path: projectPath, names: sequences.map((sequence) => sequence.name) };
      } catch (error) {
        throw new Error(`${error.message || error} Review files, if any, are in ${folder.nativePath}.`);
      }
    },
  };
}

class RenderPreparationTimeout extends Error {}

function createRenderPreparation(timeoutMs, failure) {
  let expiresAt;
  function restart() { expiresAt = Date.now() + timeoutMs; }
  function timeoutError() {
    return new RenderPreparationTimeout(`Export preparation timed out. ${failure} A new empty output folder may remain.`);
  }
  function assertFresh() {
    if (Date.now() >= expiresAt) throw timeoutError();
  }
  async function read(operation) {
    assertFresh();
    let timer;
    try {
      const timeout = new Promise((_, reject) => {
        timer = setTimeout(() => reject(timeoutError()), Math.max(0, expiresAt - Date.now()));
      });
      const value = await Promise.race([
        Promise.resolve().then(() => { assertFresh(); return operation(); }), timeout,
      ]);
      assertFresh();
      return value;
    } finally { clearTimeout(timer); }
  }
  restart();
  return { read, restart, assertFresh };
}

async function observedRenderShape(sequence, failure, read = (operation) => operation()) {
  let observed;
  try {
    const getters = ["getEndTime", "getFrameSize", "getVideoTrackCount",
      "getAudioTrackCount", "getCaptionTrackCount"];
    observed = await Promise.all(getters.map((name) =>
      Promise.resolve().then(() => read(() => sequence[name]()))));
  } catch (error) {
    if (error instanceof RenderPreparationTimeout) throw error;
    throw new Error(`Premiere could not read the sequence’s duration, frame size, or track counts. ${failure}`);
  }
  const [end, frame, ...tracks] = observed;
  const ticks = end?.ticks;
  if (typeof ticks !== "string" || !/^[0-9]{1,24}$/.test(ticks)) {
    throw new Error(`Premiere did not report the exact sequence end. ${failure}`);
  }
  const width = frame?.width, height = frame?.height;
  if (![width, height].every((n) => Number.isSafeInteger(n) && n > 0) ||
      !tracks.every((n) => Number.isSafeInteger(n) && n >= 0)) {
    throw new Error(`Premiere did not report valid frame size and track counts. ${failure}`);
  }
  return { ticks, width, height, tracks };
}

function sameRenderShape(a, b) {
  return a.width === b.width && a.height === b.height &&
    a.tracks.every((count, index) => count === b.tracks[index]);
}

module.exports = { boundedObservation, createOutputFolder, createWorkflow, currentSelection, isXmeml, nativeJoin, stableSelectionKey, observedRenderShape, sameRenderShape, createRenderPreparation };
