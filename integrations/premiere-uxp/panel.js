"use strict";

const ppro = require("premierepro");
const { entrypoints, storage } = require("uxp");
const { createWorkflow } = require("./workflow.js");
const { preflightOfflineMedia } = require("./offline-media-preflight.js");
const { createEffectInspector } = require("./effects.js");
const { createRenderWorkflow } = require("./render.js");
const { createDirectRenderWorkflow } = require("./render-direct.js");

const workflow = createWorkflow(ppro, storage.localFileSystem);
const inspectEffects = createEffectInspector(ppro, storage.localFileSystem);
const rendererOptions = { binaryFormat: storage.formats?.binary };
const renderer = createRenderWorkflow(ppro, storage.localFileSystem, rendererOptions);
const directRenderer = createDirectRenderWorkflow(ppro, storage.localFileSystem, rendererOptions);
let busy = false;
let canExport = false;
let displayedSelectionKey = null;
let mounted = false;

function wire() {
  const refresh = document.getElementById("refresh");
  const exportButton = document.getElementById("export");
  const importButton = document.getElementById("import");
  const mediaButton = document.getElementById("check-offline-media");
  const mediaStatus = document.getElementById("offline-media-status");
  const effectsButton = document.getElementById("effects");
  const renderButton = document.getElementById("render");
  const renderSupportNote = document.getElementById("render-support");
  const directButton = document.getElementById("render-direct");
  const inspectButton = document.getElementById("inspect-direct");
  const releaseButton = document.getElementById("release-direct");
  const directSupportNote = document.getElementById("render-direct-support");
  const directStatus = document.getElementById("render-direct-status");
  const selection = document.getElementById("selection");
  const tracks = document.getElementById("tracks");
  const identity = document.getElementById("selection-identity");
  const status = document.getElementById("status");
  const renderStatus = document.getElementById("render-status");
  if (!refresh || mounted) return null;
  mounted = true;
  let renderPending = false;
  let refreshPending = false;
  let renderUnavailable = "";
  let directUnavailable = "";
  let directRequest;
  let ameHold;
  let displayedRenderOrigin = "";
  const writeText = (node, text) => {
    if (node.textContent !== text) node.textContent = text;
  };
  const renderNote = (message, origin, path) => `${message}\n\n${origin}\n\n${path}`;


  function directBlocksRender() {
    return !!directRequest && !directRequest.released;
  }

  function setBusy(value) {
    busy = value;
    refresh.disabled = importButton.disabled = value;
    effectsButton.disabled = exportButton.disabled = value || !canExport;
    const renderBlocked = value || !canExport || renderPending || directBlocksRender() || !!ameHold;
    mediaButton.disabled = renderBlocked;
    renderButton.disabled = renderBlocked || !!renderUnavailable;
    directButton.disabled = renderBlocked || !!directUnavailable;
    inspectButton.disabled = value || !directRequest;
    releaseButton.disabled = value || (!directBlocksRender() && !ameHold);
  }

  function setStatus(message, isError, target = status, phase = "") {
    target.setAttribute("data-error", isError ? "true" : "false");
    target.setAttribute("data-phase", phase);
    writeText(target, message);
  }

  async function refreshSelection() {
    mediaStatus.textContent = ""; // Even the same sequence may have been relinked.
    canExport = false;
    displayedSelectionKey = null;
    renderUnavailable = renderer.unavailableReason();
    writeText(renderSupportNote, renderUnavailable);
    directUnavailable = directRenderer.unavailableReason();
    writeText(directSupportNote, directUnavailable);
    // Hold the last visible metadata while disabled controls await a coherent refresh.
    let current;
    try {
      current = await workflow.getMetadata();
    } catch (error) {
      selection.textContent = "Could not confirm the active sequence. Use Refresh.";
      tracks.textContent = identity.textContent = "";
      throw error;
    }
    canExport = current.state === "ready" && typeof current.selectionKey === "string";
    if (canExport) displayedSelectionKey = current.selectionKey;
    if (canExport) {
      const label = `${current.project} / ${current.sequence}`;
      const location = `Project path reported by Premiere: ${current.projectPath || "not available"}\nSequence GUID: ${current.sequenceGuid}`;
      displayedRenderOrigin = `Requested for: ${label}\n${location}`;
      writeText(selection, label);
      writeText(tracks, `${current.video} video · ${current.audio} audio · ${current.captions} caption tracks`);
      writeText(identity, location);
    } else {
      tracks.textContent = identity.textContent = "";
      if (current.state === "deadline") {
        selection.textContent = "Refresh timed out. Premiere did not confirm the active sequence. Try Refresh again.";
      } else if (current.state === "selection-changed") {
        selection.textContent = "Could not confirm the active sequence. Use Refresh.";
      } else {
        selection.textContent = current.state === "no-project"
          ? "Open a Premiere project to export."
          : `Select a sequence in ${current.project}.`;
      }
    }
  }

  function invalidateSelectionIfStale(error) {
    if (/active sequence (differs|changed)|sequence (duration|frame size or track counts) changed/i.test(error?.message || "")) {
      canExport = false;
      displayedSelectionKey = null;
      mediaStatus.textContent = "";
      selection.textContent = "The active sequence changed. Use Refresh.";
      tracks.textContent = identity.textContent = "";
    }
  }

  async function finishOperation() {
    while (refreshPending) {
      refreshPending = false;
      try { await refreshSelection(); } catch (_) {
        // Keep the original operation status and leave unverified actions disabled.
      }
    }
    setBusy(false);
  }

  async function run(label, action, refreshAfter = false) {
    if (busy) return;
    setBusy(true);
    setStatus(label, false);
    try {
      const result = await action();
      if (result?.state === "exported") {
        setStatus(`Exported ${result.name}:\n${result.path}\n\nOpen this XML in the VGit CLI.`, false);
      } else if (result?.state === "effects-exported") {
        setStatus(`Saved effect inventory for ${result.clips} clips:\n${result.path}\nThis is structure only, not a fidelity check.`, false);
      } else if (result?.state === "imported") {
        setStatus(`Saved a new review project:\n${result.path}\n\nSequences: ${result.names.join(", ")}\nCheck relinking and Premiere’s translation report.`, false);
      } else if (result?.state === "cancelled") {
        setStatus("Cancelled. No project changes made.", false);
      } else {
        setStatus("", false);
      }
      if (refreshAfter && result?.state === "imported") {
        try { await refreshSelection(); } catch (_) {
          selection.textContent = "Review project imported. Use Refresh to read its active sequence.";
        }
      }
    } catch (error) {
      invalidateSelectionIfStale(error);
      setStatus(error.message || String(error), true);
    } finally {
      await finishOperation();
    }
  }

  const refreshNow = async () => {
    if (busy) {
      refreshPending = true;
      return;
    }
    setBusy(true);
    selection.setAttribute("aria-busy", "true");
    try {
      await refreshSelection();
    } catch (_) {
      // The selection card itself already reports the failure.
    } finally {
      selection.setAttribute("aria-busy", "false");
      await finishOperation();
    }
  };
  refresh.addEventListener("click", refreshNow);
  exportButton.addEventListener("click", () => run("Choose a folder for the new XML export…", () => workflow.exportSequence(displayedSelectionKey)));
  effectsButton.addEventListener("click", () => run("Choose a folder for the clip effect inventory…", () => inspectEffects(displayedSelectionKey)));
  importButton.addEventListener("click", () => run("Choose XML you trust, then a folder for a new review project…", workflow.importIntoNewProject, true));
  mediaButton.addEventListener("click", async () => {
    if (busy || !canExport || renderPending || directBlocksRender() || !!ameHold) return;
    setBusy(true);
    setStatus("Checking direct timeline clips…", false, mediaStatus);
    try {
      const r = await preflightOfflineMedia(ppro, displayedSelectionKey);
      if (r.state === "stale-selection") {
        invalidateSelectionIfStale(new Error("The active sequence changed."));
        setStatus("Sequence changed. Refresh and check again.", true, mediaStatus);
      } else if (r.state === "observed" || r.state === "partial") {
        const result = !r.clips ? "No direct video or audio clips to check."
          : !r.checked ? "No clip could be confirmed online or offline."
          : `Premiere reports ${r.offline} offline among ${r.checked} checked clip references.`;
        const location = r.examples.length ? " " + r.examples.join(", ") + "." : "";
        const relink = r.offline ? " Use Link Media in Premiere, then run this check again." : "";
        const skipped = r.nested || r.unknown
          ? ` Not checked: ${r.nested} nested/multicam/merged, ${r.unknown} unknown. Inspect those clips in Premiere.`
          : "";
        setStatus(result + location + relink + skipped + " Not a media identity or render check.",
          r.offline > 0 || (r.clips > 0 && r.state === "partial"), mediaStatus);
      } else {
        const message = r.state === "deadline" ? "Media check timed out. No result. Try the check again when Premiere is ready."
          : r.state === "unavailable" ? "This Premiere build cannot report offline status here. No result. Check the clips in Premiere."
          : "Could not inspect this selection. No result. Check the clips in Premiere.";
        setStatus(message, true, mediaStatus);
      }
    } catch (_) { setStatus("Premiere could not complete the media check. No result.", true, mediaStatus); }
    finally { await finishOperation(); }
  });
  renderButton.addEventListener("click", async () => {
    if (busy || renderPending || directBlocksRender() || !!ameHold || renderUnavailable || !canExport) return;
    setBusy(true);
    const origin = displayedRenderOrigin; // Keep the submitted cut, not whichever cut is active later.
    setStatus("Choose an Adobe Media Encoder .epr preset, then an output folder…", false, renderStatus);
    try {
      const result = await renderer.queueSequence(displayedSelectionKey);
      if (result.state === "cancelled") {
        setStatus("Cancelled. Nothing was queued.", false, renderStatus);
        return;
      }
      if (result.state === "submission-unknown") {
        ameHold = { path: result.path, origin };
        setStatus(renderNote(`${result.reason} Check Media Encoder before allowing another render.`, origin, result.path), true, renderStatus, "unverified");
        return;
      }
      renderPending = true;
      setStatus(renderNote(`Queued ${result.name} in Media Encoder. Start the render there if it hasn’t started.`, origin, result.path), false, renderStatus, "queued");
      void result.completion.then((outcome) => {
        renderPending = false;
        if (outcome.state === "file-observed") {
          setStatus(renderNote(`Media Encoder reported completion. File found (${outcome.size} bytes); content not verified.`, origin, outcome.path), false, renderStatus, "artifact");
        } else {
          if (outcome.mayStillBeActive) ameHold = { path: outcome.path, origin };
          const next = outcome.mayStillBeActive ? " Check Media Encoder before choosing Allow another render." : "";
          setStatus(renderNote(`Render not verified. ${outcome.reason}${next}`, origin, outcome.path), true, renderStatus, "unverified");
        }
        setBusy(busy);
      });
    } catch (error) {
      invalidateSelectionIfStale(error);
      setStatus(error.message || String(error), true, renderStatus);
    } finally {
      await finishOperation();
    }
  });
  function showDirectRequest(extra = "", isError = false) {
    const { result, observation, released, origin } = directRequest;
    const note = released
      ? "You allowed another render. This did not complete or cancel the previous request."
      : "Check Premiere before allowing another render.";
    const details = [extra, `${result.reason} Completion is not verified. ${note}`, observation].filter(Boolean).join("\n");
    setStatus(renderNote(details, origin, result.path), isError || result.request === "declined", directStatus, "unverified");
  }

  directButton.addEventListener("click", async () => {
    if (busy || renderPending || directBlocksRender() || !!ameHold || directUnavailable || !canExport) return;
    setBusy(true);
    const origin = displayedRenderOrigin;
    setStatus("Choose an .epr video preset, then an output folder. The request runs in Premiere, not Media Encoder.", false, directStatus);
    try {
      const result = await directRenderer.requestSequence(displayedSelectionKey);
      if (result.state === "cancelled") {
        if (!directRequest) setStatus("Cancelled. No export requested.", false, directStatus);
        else showDirectRequest("No new export requested.");
        return;
      }
      directRequest = { result, origin, observation: "", released: false };
      showDirectRequest();
    } catch (error) {
      invalidateSelectionIfStale(error);
      const message = error.message || String(error);
      if (directRequest) showDirectRequest(message, true);
      else setStatus(message, true, directStatus);
    } finally {
      await finishOperation();
    }
  });

  inspectButton.addEventListener("click", async () => {
    if (busy || !directRequest) return;
    setBusy(true);
    try {
      const { size, timedOut } = await directRequest.result.inspect();
      if (timedOut) directRequest.observation = "The output check timed out. You can check again.";
      else if (size === null) directRequest.observation = "No file could be read at the expected path yet.";
      else directRequest.observation = `A file is present (${size} bytes). It may still be incomplete.`;
      showDirectRequest();
    } finally {
      await finishOperation();
    }
  });

  releaseButton.addEventListener("click", () => {
    if (busy || (!directBlocksRender() && !ameHold)) return;
    if (ameHold) {
      const { path, origin } = ameHold;
      ameHold = null;
      setStatus(renderNote("You allowed another render. The prior request is not cancelled or verified.", origin, path), false, renderStatus, "unverified");
    }
    if (directBlocksRender()) {
      directRequest.released = true;
      showDirectRequest();
    }
    setBusy(false);
  });
  return refreshNow;
}

let refreshPanel;
entrypoints.setup({
  panels: {
    vgitInterchange: {
      show() {
        refreshPanel = refreshPanel || wire();
        if (refreshPanel) void refreshPanel();
      },
    },
  },
});
