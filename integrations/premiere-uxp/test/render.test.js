"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const { createRenderWorkflow } = require("../render.js");
const { createDirectRenderWorkflow } = require("../render-direct.js");
const { nativeJoin } = require("../workflow.js");

function folder(nativePath, entries = []) {
  return {
    nativePath, entries, isFolder: true, name: nativePath.split(/[\\/]/).at(-1),
    async getEntries() { return [...entries]; },
    async createFolder(name) {
      assert.ok(!entries.some((entry) => entry.name.toLowerCase() === name.toLowerCase()));
      const child = folder(nativeJoin(nativePath, name));
      entries.push(child);
      return child;
    },
    async getEntry(name) {
      const entry = entries.find((entry) => entry.name === name);
      if (!entry) throw new Error("no such file");
      return entry;
    },
  };
}

function file(path, size = 150) {
  const name = path.split(/[\\/]/).at(-1);
  return { nativePath: path, name, isFile: true, async getMetadata() { return { size }; } };
}

function fixture(options = {}) {
  const listeners = new Set();
  const calls = [];
  const sequence = {
    name: "The Final Edit", guid: "sequence", getEndTime: async () => ({ ticks: "254016000000" }),
    getFrameSize: async () => ({ width: 1920, height: 1080 }),
    getVideoTrackCount: async () => 2, getAudioTrackCount: async () => 2, getCaptionTrackCount: async () => 0,
  };
  const project = { name: "Studio", guid: "project", path: "C:\\Projects\\Studio.prproj", async getActiveSequence() { return sequence; } };
  const parent = folder("C:\\Review Renders");
  const preset = file("C:\\Presets\\H264.epr");
  preset.bytes = new Uint8Array(150).fill(42);
  const binaryFormat = Symbol("binary");
  preset.read = async ({ format }) => { assert.equal(format, binaryFormat); return preset.bytes.buffer; };
  const encoder = {
    isAMEInstalled: true,
    async exportSequence(...args) { calls.push(args); return true; },
    startBatchEncode() { assert.fail("must not start unrelated encodes in AME"); },
  };
  const ppro = {
    Project: { async getActiveProject() { return project; } },
    EncoderManager: {
      getManager: () => encoder,
      EVENT_RENDER_COMPLETE: "render-complete",
      async getExportFileExtension(actualSequence, path) {
        assert.equal(actualSequence, sequence);
        assert.equal(path, preset.nativePath);
        return ".MP4";
      },
    },
    Constants: { ExportType: { QUEUE_TO_AME: 0, IMMEDIATELY: 1 } },
    EventManager: {
      addEventListener(object, event, callback, capture) {
        assert.equal(object, encoder);
        assert.equal(event, "render-complete");
        assert.equal(capture, false);
        listeners.add(callback);
      },
      removeEventListener(object, event, callback, capture) {
        assert.equal(object, encoder);
        assert.equal(event, "render-complete");
        assert.equal(capture, false);
        assert.ok(listeners.delete(callback));
      },
    },
  };
  const uxp = {
    async getFolder() { return parent; },
    async getFileForOpening(config) {
      assert.deepEqual(config, { types: ["epr"], allowMultiple: false });
      return preset;
    },
  };
  const settings = {
    binaryFormat,
    now: () => new Date("2026-12-20T01:02:03.000Z"),
    timeoutMs: 1000,
    delay: async () => {},
    ...options,
  };
  function emit(event) { for (const listener of listeners) listener(event); }
  function write(path, size) { parent.entries.at(-1).entries.push(file(path, size)); }
  return { ppro, uxp, parent, preset, encoder, sequence, project, calls, listeners, settings, emit, write,
    renderer: createRenderWorkflow(ppro, uxp, settings) };
}

test("Adobe queue acceptance is not completion, and confirmation needs its exact local output", async () => {
  const h = fixture();
  const queued = await h.renderer.queueSequence();
  assert.equal(queued.state, "queued");
  assert.equal(queued.name, h.sequence.name);
  assert.match(queued.path, /VGit-render-.+\\review\.mp4$/);
  assert.deepEqual(h.calls, [[h.sequence, 0, queued.path, h.preset.nativePath, true]]);
  assert.deepEqual(h.parent.entries[0].entries, []);
  let settled = false;
  void queued.completion.then(() => { settled = true; });
  h.write(queued.path, 412);
  h.emit({ jobID: "other", outputFiles: ["C:\\Other\\review.mp4"] });
  h.emit({ jobID: "another output type", outputFiles: queued.path });
  await new Promise(setImmediate);
  assert.equal(settled, false);
  h.emit({ jobID: "right", outputFiles: [queued.path.replace(/\\/g, "/")] });
  assert.deepEqual(await queued.completion, { state: "file-observed", path: queued.path, size: 412 });
  assert.equal(h.listeners.size, 0);
});

test("stalled Adobe submission leaves no listener and does not adopt late success", async () => {
  const h = fixture({ submissionTimeoutMs: 10 });
  let finish;
  h.encoder.exportSequence = async (...args) => {
    h.calls.push(args);
    return new Promise((resolve) => { finish = resolve; });
  };
  const unknown = await h.renderer.queueSequence();
  assert.equal(unknown.state, "submission-unknown");
  assert.match(unknown.reason, /queue confirmation timed out.*may still be queued/);
  assert.equal(h.listeners.size, 0);
  const path = h.calls[0][2];
  h.write(path, 412);
  finish(true);
  h.emit({ outputFiles: [path] });
  await new Promise(setImmediate);
  assert.equal(h.calls.length, 1);
  assert.equal(h.listeners.size, 0);
});

test("Adobe queue refuses Save As while its output folder is being prepared", async () => {
  const h = fixture();
  const create = h.parent.createFolder.bind(h.parent);
  h.parent.createFolder = async (name) => {
    const out = await create(name);
    h.project.path += ".other";
    return out;
  };
  await assert.rejects(h.renderer.queueSequence(), /active sequence changed/);
  assert.deepEqual(h.calls, []);
  assert.equal(h.listeners.size, 0);
});

test("same-path same-size replacement after format inspection does not queue", async () => {
  const h = fixture();
  h.uxp.getFolder = async () => {
    h.preset.bytes[149] = 43;
    return h.parent;
  };
  await assert.rejects(h.renderer.queueSequence(), /preset changed during setup.*no review was queued/);
  assert.deepEqual(h.calls, []);
  assert.equal(h.listeners.size, 0);
});

test("a change in active sequence during the final preset read does not queue", async () => {
  const h = fixture();
  const read = h.preset.read;
  let count = 0;
  h.preset.read = async (options) => {
    if (++count === 2) h.sequence.guid = "a different sequence";
    return read(options);
  };
  await assert.rejects(h.renderer.queueSequence(), /active sequence changed/);
  assert.deepEqual(h.calls, []);
});

test("an oversized preset is refused before reading or asking for a destination", async () => {
  const h = fixture();
  h.preset.getMetadata = async () => ({size: 4 * 1024 * 1024 + 1});
  h.preset.read = () => assert.fail("oversized .epr read");
  h.uxp.getFolder = () => assert.fail("unexpected destination picker");
  await assert.rejects(h.renderer.queueSequence(), /at most 4 MiB/);
  assert.deepEqual(h.calls, []);
});

test("a callback before Adobe resolves submission is correlated only after acceptance", async () => {
  const h = fixture();
  h.encoder.exportSequence = async (seq, type, path) => {
    h.write(path, 8192);
    h.emit({ outputFiles: [path] });
    return true;
  };
  const result = await h.renderer.queueSequence();
  assert.equal(result.state, "queued");
  assert.deepEqual(await result.completion, { state: "file-observed", path: result.path, size: 8192 });
});

test("callback without a readable nonempty video is not counted as success", async () => {
  for (const size of [undefined, 0]) {
    const h = fixture();
    const queued = await h.renderer.queueSequence();
    if (size === 0) h.write(queued.path, 0);
    h.emit({ outputFiles: [queued.path] });
    const result = await queued.completion;
    assert.equal(result.state, "unverified");
    assert.match(result.reason, /could not verify a nonempty output/);
    assert.equal(h.listeners.size, 0);
  }
});

test("matching Adobe completion cannot confirm a file entry at a different path", async () => {
  const h = fixture();
  const q = await h.renderer.queueSequence();
  h.parent.entries.at(-1).getEntry = async (name) => file("C:/Different/" + name, 412);
  h.emit({ outputFiles: [q.path] });
  const result = await q.completion;
  assert.equal(result.state, "unverified");
  assert.equal(h.listeners.size, 0);
});

test("completion retries bounded filesystem visibility, not an unrelated host event", async () => {
  let makeVisible;
  const h = fixture({ delay: async () => makeVisible() });
  const queued = await h.renderer.queueSequence();
  makeVisible = () => h.write(queued.path, 200);
  h.emit({ outputFiles: [queued.path] });
  assert.deepEqual(await queued.completion, { state: "file-observed", path: queued.path, size: 200 });
});

test("a present file without an Adobe completion event remains unverified", async () => {
  const h = fixture({ timeoutMs: 5 });
  const queued = await h.renderer.queueSequence();
  h.write(queued.path, 200);
  const result = await queued.completion;
  assert.equal(result.state, "unverified");
  assert.match(result.reason, /tracking timed out/);
  assert.equal(h.listeners.size, 0);
});

test("declined or thrown Adobe submission releases tracking even after an early matching event", async () => {
  for (const throws of [false, true]) {
    const h = fixture();
    h.encoder.exportSequence = async (seq, type, path) => {
      h.write(path, 800);
      h.emit({ outputFiles: [path] });
      if (throws) throw new Error("Encoder disconnected");
      return false;
    };
    if (throws) { const result = await h.renderer.queueSequence(); assert.equal(result.state, "submission-unknown"); assert.match(result.reason, /Encoder disconnected/); }
    else await assert.rejects(h.renderer.queueSequence(), /did not accept.*Check Media Encoder/);
    assert.equal(h.listeners.size, 0);
  }
});

test("malformed queue acknowledgment cannot adopt an early completion", async () => {
  for (const acknowledgment of ["false", {}, 1, undefined]) {
    const h = fixture();
    h.encoder.exportSequence = async (seq, type, path) => {
      h.calls.push([seq, type, path]);
      h.write(path, 800);
      h.emit({ outputFiles: [path] });
      return acknowledgment;
    };
    const result = await h.renderer.queueSequence();
    assert.equal(result.state, "submission-unknown");
    assert.match(result.reason, /invalid queue confirmation.*may still be queued/);
    assert.equal(h.calls.length, 1);
    assert.equal(h.listeners.size, 0);
  }
});

test("incompatible hosts and AME installations never prompt or queue", async () => {
  for (const unavailable of ["api", "manager", "ame"]) {
    const h = fixture();
    if (unavailable === "api") delete h.ppro.EventManager.removeEventListener;
    else if (unavailable === "manager") h.ppro.EncoderManager.getManager = () => { throw new Error("unavailable"); };
    else h.encoder.isAMEInstalled = false;
    h.uxp.getFileForOpening = () => assert.fail("must not prompt");
    assert.match(h.renderer.unavailableReason(), /Export workspace/);
    await assert.rejects(h.renderer.queueSequence(), /Export workspace/);
    assert.deepEqual(h.calls, []);
  }
});

test("bad preset or non-video/path extension never creates a destination", async () => {
  for (const bad of ["/tmp/notes.xml", undefined, "png", "mp3", "mxf", "../mp4", "mp4/evil"]) {
    const h = fixture();
    if (bad?.endsWith(".xml")) h.uxp.getFileForOpening = async () => file(bad);
    else h.ppro.EncoderManager.getExportFileExtension = async () => bad;
    await assert.rejects(h.renderer.queueSequence(), /preset/);
    assert.deepEqual(h.parent.entries, []);
    assert.deepEqual(h.calls, []);
  }
  const h = fixture();
  h.uxp.getFileForOpening = async () => file("/tmp/empty.epr", 0);
  await assert.rejects(h.renderer.queueSequence(), /empty or unreadable/);
  assert.deepEqual(h.parent.entries, []);
});

test("cancelling either picker does not create files or register callbacks", async () => {
  for (const picker of ["getFileForOpening", "getFolder"]) {
    const h = fixture();
    h.uxp[picker] = async () => null;
    assert.deepEqual(await h.renderer.queueSequence(), { state: "cancelled" });
    assert.deepEqual(h.parent.entries, []);
    assert.deepEqual(h.calls, []);
    assert.equal(h.listeners.size, 0);
  }
});

test("no project or active sequence cannot start an Adobe export", async () => {
  const h = fixture();
  h.ppro.Project.getActiveProject = async () => null;
  await assert.rejects(h.renderer.queueSequence(), /Open a project with an active sequence first/);
  assert.deepEqual(h.parent.entries, []);
  assert.deepEqual(h.calls, []);
});

test("switching project in either picker or sequence before submission never queues the wrong edit", async () => {
  for (const picker of ["getFileForOpening", "getFolder", "createFolder"]) {
    const h = fixture();
    const owner = picker === "createFolder" ? h.parent : h.uxp;
    const native = owner[picker].bind(owner);
    owner[picker] = async (...args) => {
      const result = await native(...args);
      if (picker === "createFolder") h.sequence.guid = "other sequence";
      else h.project.guid = "other project";
      return result;
    };
    await assert.rejects(h.renderer.queueSequence(), /active sequence changed/);
    assert.deepEqual(h.calls, []);
    assert.equal(h.listeners.size, 0);
  }
});

test("repeated requests get distinct fresh directories and never reuse a populated destination", async () => {
  const h = fixture();
  const first = await h.renderer.queueSequence();
  h.write(first.path, 150);
  h.emit({ outputFiles: [first.path] });
  await first.completion;
  const second = await h.renderer.queueSequence();
  assert.notEqual(first.path, second.path);
  assert.deepEqual(h.parent.entries[1].entries, []);
  h.write(second.path, 100);
  h.emit({ outputFiles: [second.path] });
  await second.completion;
  assert.equal((await h.parent.entries[0].entries[0].getMetadata()).size, 150);

  const other = fixture();
  other.parent.createFolder = async () => folder("C:\\NotFresh", [file("C:\\NotFresh\\review.mp4")]);
  await assert.rejects(other.renderer.queueSequence(), /verify a new, empty/);
  assert.deepEqual(other.calls, []);
});

test("real panel entrypoint keeps queue status separate from interchange and suppresses double clicks", async () => {
  const h = fixture();
  const ids = ["refresh", "export", "import", "effects", "check-offline-media", "offline-media-status", "render", "render-support", "render-status", "render-direct", "inspect-direct", "release-direct", "render-direct-support", "render-direct-status", "selection", "tracks", "selection-identity", "status"];
  const nodes = new Map(ids.map((id) => [id, {
    callbacks: [], disabled: true, textContent: "", attributes: {},
    addEventListener(event, callback) { assert.equal(event, "click"); this.callbacks.push(callback); },
    setAttribute(name, value) { this.attributes[name] = value; },
  }]));
  let panels;
  vm.runInNewContext(fs.readFileSync(`${__dirname}/../panel.js`, "utf8"), {
    document: { getElementById: (id) => nodes.get(id) },
    require(name) {
      if (name === "premierepro") return h.ppro;
      if (name === "uxp") return {
        entrypoints: { setup: (entrypoints) => { panels = entrypoints.panels; } },
        storage: { localFileSystem: h.uxp },
      };
      if (name === "./render.js") return { createRenderWorkflow: () => h.renderer };
      if (name === "./render-direct.js") return require("../render-direct.js");
      if (name === "./offline-media-preflight.js") return require("../offline-media-preflight.js");
      if (name === "./effects.js") return require("../effects.js");
      if (name === "./workflow.js") return require("../workflow.js");
      throw new Error(`unexpected module ${name}`);
    },
  });
  panels.vgitInterchange.show();
  await new Promise(setImmediate);
  const button = nodes.get("render");
  const status = nodes.get("render-status");
  assert.equal(button.disabled, false);
  const displayedIdentity = nodes.get("selection-identity").textContent;
  const originalPicker = h.uxp.getFileForOpening;
  let stalePickerCalls = 0;
  h.uxp.getFileForOpening = async () => { stalePickerCalls++; return null; };
  h.project.getActiveSequence = async () => ({ ...h.sequence, guid: "different-sequence", name: "Other Edit" });
  await button.callbacks[0]();
  assert.equal(stalePickerCalls, 0);
  assert.match(status.textContent, /Refresh/);
  assert.equal(h.calls.length, 0);
  assert.equal(h.parent.entries.length, 0);
  assert.equal(h.listeners.size, 0);
  assert.ok(displayedIdentity);
  assert.equal(nodes.get("selection-identity").textContent, "");
  assert.equal(button.disabled, true);
  h.project.getActiveSequence = async () => h.sequence;
  h.uxp.getFileForOpening = originalPicker;
  await nodes.get("refresh").callbacks[0]();
  const submit = button.callbacks[0]();
  assert.equal(button.disabled, true);
  await button.callbacks[0]();
  await submit;
  assert.equal(button.disabled, true);
  assert.equal(h.calls.length, 1);
  assert.match(status.textContent, /^Queued The Final Edit/);
  assert.equal(nodes.get("export").disabled, false);
  panels.vgitInterchange.show();
  await new Promise(setImmediate);
  assert.match(status.textContent, /^Queued The Final Edit/);
  assert.equal(button.callbacks.length, 1);
  const [, , path] = h.calls[0];
  h.write(path, 10);
  h.emit({ outputFiles: [path] });
  await new Promise(setImmediate);
  assert.match(status.textContent, /^Media Encoder reported completion. File found \(10 bytes\)/);
  assert.equal(button.disabled, false);

  let resumePicker;
  const originalFolderPicker = h.uxp.getFolder;
  h.uxp.getFolder = () => new Promise((resolve) => { resumePicker = resolve; });
  const pending = button.callbacks[0]();
  await new Promise(setImmediate);
  h.project.getActiveSequence = async () => ({ ...h.sequence, guid: "new-sequence", name: "New Cut" });
  panels.vgitInterchange.show();
  assert.match(nodes.get("selection").textContent, /The Final Edit/);
  assert.equal(button.disabled, true);
  await originalFolderPicker().then(resumePicker);
  await pending;
  assert.match(nodes.get("selection").textContent, /New Cut/);
  assert.match(status.textContent, /Refresh/);
  assert.equal(h.calls.length, 1);
  assert.equal(button.disabled, false);
});

test("duration drift on the same sequence cannot queue a full review", async () => {
  const h = fixture();
  const pick = h.uxp.getFolder;
  h.uxp.getFolder = async () => {
    h.sequence.getEndTime = async () => ({ ticks: "508032000000" });
    return pick();
  };
  await assert.rejects(h.renderer.queueSequence(), /duration changed/);
  assert.deepEqual(h.calls, []);
  assert.deepEqual(h.parent.entries, []);
  assert.equal(h.listeners.size, 0);
});

test("refuses an unsafe numeric tick value instead of rounding the duration", async () => {
  const h = fixture();
  h.sequence.getEndTime = async () => ({ ticks: 9007199254740992 });
  await assert.rejects(h.renderer.queueSequence(), /exact sequence end/);
  assert.deepEqual(h.calls, []);
});

test("in-app export uses IMMEDIATELY and remains unverified even with a matching nonempty file", async () => {
  const h = fixture();
  Object.defineProperty(h.encoder, "isAMEInstalled", { get() { assert.fail("direct export must not depend on AME"); } });
  Object.defineProperty(h.ppro, "EventManager", { get() { assert.fail("a global event cannot prove this export"); } });
  h.encoder.exportSequence = async (...args) => { h.calls.push(args); h.write(args[2], 412); return true; };
  const direct = createDirectRenderWorkflow(h.ppro, h.uxp, h.settings);
  assert.equal(direct.unavailableReason(), "");
  const first = await direct.requestSequence();
  assert.equal(first.state, "unverified");
  assert.equal(first.request, "acknowledged");
  assert.equal(first.completion, undefined);
  assert.match(first.path, /VGit-premiere-export-.+\\review\.mp4$/);
  assert.deepEqual(h.calls, [[h.sequence, 1, first.path, h.preset.nativePath, true]]);
  assert.deepEqual(await first.inspect(), { state: "unverified", path: first.path, size: 412 });
  const second = await direct.requestSequence();
  assert.notEqual(first.path, second.path);
  h.parent.entries.at(-1).getEntry = async () => file("C:\\Different\\review.mp4", 100);
  assert.deepEqual(await second.inspect(), { state: "unverified", path: second.path, size: null });
});

test("in-app export cancellation and stale selection do not call Adobe or fall back to the queue", async () => {
  for (const picker of ["getFileForOpening", "getFolder"]) {
    const h = fixture();
    h.uxp[picker] = async () => null;
    const direct = createDirectRenderWorkflow(h.ppro, h.uxp, h.settings);
    assert.deepEqual(await direct.requestSequence(), { state: "cancelled" });
    assert.deepEqual(h.parent.entries, []);
    assert.deepEqual(h.calls, []);
  }
  for (const change of ["save-as", "duration", "same-size-preset"]) {
    const h = fixture();
    const open = h.uxp.getFolder;
    h.uxp.getFolder = async () => {
      if (change === "save-as") h.project.path += ".other";
      if (change === "duration") h.sequence.getEndTime = async () => ({ ticks: "508032000000" });
      if (change === "same-size-preset") h.preset.read = async () => new Uint8Array(150).fill(1).buffer;
      return open();
    };
    const direct = createDirectRenderWorkflow(h.ppro, h.uxp, h.settings);
    await assert.rejects(direct.requestSequence(), /active sequence changed|sequence duration changed|preset changed/);
    assert.deepEqual(h.parent.entries, []);
    assert.deepEqual(h.calls, []);
  }
});

test("a project switch inside the final getActiveSequence read cannot submit to either encoder", async () => {
  for (const mode of ["direct", "ame"]) {
    for (const boundary of ["different-guid", "different-path", "closed"]) {
      const h = fixture();
      const originalPath = h.project.path;
      const originalGuid = h.project.guid;
      let active = h.project;
      let readsAfterFolder = 0;
      const other = {
        ...h.project,
        guid: boundary === "different-guid" ? "other-project" : originalGuid,
        path: boundary === "different-path" ? originalPath + ".other" : originalPath,
        getActiveSequence: async () => ({ ...h.sequence, guid: "other-sequence" }),
      };
      h.ppro.Project.getActiveProject = async () => active;
      const create = h.parent.createFolder.bind(h.parent);
      h.parent.createFolder = async (name) => {
        const child = await create(name);
        h.project.getActiveSequence = async () => {
          // The first post-folder lookup is before duration/structure checks.
          // The second is the last identity read before native submission.
          if (++readsAfterFolder === 2) {
            await Promise.resolve();
            active = boundary === "closed" ? null : other;
          }
          return h.sequence;
        };
        return child;
      };
      const action = mode === "direct"
        ? createDirectRenderWorkflow(h.ppro, h.uxp, h.settings).requestSequence()
        : h.renderer.queueSequence();
      // Avoid a live AME completion timer on the exact buggy path.
      const clearUnexpectedQueue = action.then((result) => {
        if (mode === "ame") h.emit({ outputFiles: [result.path] });
        return result;
      });
      await assert.rejects(clearUnexpectedQueue, /active sequence changed/);
      assert.equal(readsAfterFolder, 2);
      assert.equal(h.project.path, originalPath);
      assert.equal(h.project.guid, originalGuid);
      assert.deepEqual(h.calls, []);
      assert.equal(h.listeners.size, 0);
      assert.deepEqual(h.parent.entries[0].entries, []);
    }
  }
});

test("in-app export will not overwrite a file appearing during folder setup", async () => {
  const h = fixture();
  const create = h.parent.createFolder.bind(h.parent);
  let existing;
  h.parent.createFolder = async (name) => {
    const child = await create(name);
    const list = child.getEntries.bind(child);
    let checks = 0;
    child.getEntries = async () => {
      if (++checks === 2) {
        existing = file(nativeJoin(child.nativePath, "review.mp4"), 350);
        child.entries.push(existing);
      }
      return list();
    };
    return child;
  };
  const direct = createDirectRenderWorkflow(h.ppro, h.uxp, h.settings);
  await assert.rejects(direct.requestSequence(), /folder is no longer empty.*no export was requested/i);
  assert.deepEqual(h.calls, []);
  assert.equal(h.parent.entries[0].entries[0], existing);
  assert.equal((await existing.getMetadata()).size, 350);
});

test("in-app export rejects same-duration frame or track changes during setup", async () => {
  const scenarios = [
    ["getFrameSize", { width: 1080, height: 1920 }, "picker"],
    ["getVideoTrackCount", 3, "after-folder"],
    ["getAudioTrackCount", 1, "after-folder"],
    ["getCaptionTrackCount", 1, "after-folder"],
  ];
  for (const [getter, updated, phase] of scenarios) {
    const h = fixture();
    const end = await h.sequence.getEndTime();
    if (phase === "picker") {
      const pick = h.uxp.getFolder;
      h.uxp.getFolder = async () => {
        h.sequence[getter] = async () => updated;
        return pick();
      };
    } else {
      const create = h.parent.createFolder.bind(h.parent);
      h.parent.createFolder = async (name) => {
        const child = await create(name);
        h.sequence[getter] = async () => updated;
        return child;
      };
    }
    const direct = createDirectRenderWorkflow(h.ppro, h.uxp, h.settings);
    await assert.rejects(direct.requestSequence(), /frame size or track counts changed/);
    assert.deepEqual(await h.sequence.getEndTime(), end);
    assert.deepEqual(h.calls, []);
  }
});

test("in-app export refuses undocumented frame dimensions or an unreadable track count before prompting", async () => {
  for (const malformed of ["frame", "count", "unavailable"]) {
    const h = fixture();
    h.uxp.getFileForOpening = () => assert.fail("bad sequence state must not prompt");
    if (malformed === "frame") h.sequence.getFrameSize = async () => ({ width: Infinity, height: 1080 });
    if (malformed === "count") h.sequence.getAudioTrackCount = async () => -1;
    if (malformed === "unavailable") h.sequence.getCaptionTrackCount = async () => { throw new Error("Host closed"); };
    const direct = createDirectRenderWorkflow(h.ppro, h.uxp, h.settings);
    await assert.rejects(direct.requestSequence(), /frame size.*no export was requested/i);
    assert.deepEqual(h.calls, []);
  }
});

for (const mode of ["direct", "ame"]) {
  function request(h) {
    return mode === "direct" ? createDirectRenderWorkflow(h.ppro, h.uxp, h.settings).requestSequence()
      : h.renderer.queueSequence();
  }
  test(`${mode} refuses same-duration frame or track changes`, async () => {
    for (const [getter, value] of [
      ["getFrameSize", { width: 1080, height: 1920 }],
      ["getVideoTrackCount", 3], ["getAudioTrackCount", 1], ["getCaptionTrackCount", 1],
    ]) {
      const h = fixture();
      const pick = h.uxp.getFolder;
      h.uxp.getFolder = async () => { h.sequence[getter] = async () => value; return pick(); };
      await assert.rejects(request(h), /frame size or track counts changed/);
      assert.deepEqual(h.calls, []); assert.equal(h.listeners.size, 0);
    }
  });
  test(`${mode} refuses a late occupant during final host reads`, async () => {
    const h = fixture();
    const create = h.parent.createFolder.bind(h.parent);
    h.parent.createFolder = async (name) => {
      const child = await create(name);
      let added = false;
      const getter = h.sequence.getFrameSize;
      h.sequence.getFrameSize = async () => {
        if (!added) { child.entries.push(file(nativeJoin(child.nativePath, "review.mp4"), 350)); added = true; }
        return getter();
      };
      return child;
    };
    await assert.rejects(request(h), /no longer empty/);
    assert.deepEqual(h.calls, []); assert.equal(h.listeners.size, 0);
    assert.equal((await h.parent.entries[0].entries[0].getMetadata()).size, 350);
  });
  test(`${mode} bounds preparation but not the interactive pickers`, async () => {
    const h = fixture({ preparationTimeoutMs: 25 });
    let late, nextReads = 0;
    h.ppro.Project.getActiveProject = () => new Promise((resolve) => { late = resolve; });
    h.project.getActiveSequence = async () => { nextReads++; return h.sequence; };
    await assert.rejects(request(h), /preparation timed out/i);
    late(h.project); await new Promise(setImmediate);
    assert.equal(nextReads, 0); assert.deepEqual(h.calls, []); assert.equal(h.listeners.size, 0);
    const retry = fixture({ preparationTimeoutMs: 25 });
    const preset = retry.uxp.getFileForOpening;
    const folder = retry.uxp.getFolder;
    retry.uxp.getFileForOpening = async (...args) => { await new Promise(r => setTimeout(r, 60)); return preset(...args); };
    retry.uxp.getFolder = async (...args) => { await new Promise(r => setTimeout(r, 60)); return folder(...args); };
    const result = await request(retry);
    assert.equal(retry.calls.length, 1);
    if (mode === "ame") {
      retry.write(result.path, 412);
      retry.emit({ outputFiles: [result.path] });
      assert.equal((await result.completion).size, 412);
    } else assert.equal(result.request, "acknowledged");
  });
  test(`${mode} final folder lookup timing out cannot dispatch after recovering`, async () => {
    const h = fixture({ preparationTimeoutMs: 25 });
    const create = h.parent.createFolder.bind(h.parent);
    let late;
    h.parent.createFolder = async (name) => {
      const child = await create(name), get = child.getEntries.bind(child);
      let checks = 0;
      child.getEntries = () => ++checks === (mode === "direct" ? 3 : 2) ? new Promise(resolve => { late = resolve; }) : get();
      return child;
    };
    await assert.rejects(request(h), /preparation timed out/i);
    late([]); await new Promise(setImmediate);
    assert.deepEqual(h.calls, []); assert.equal(h.listeners.size, 0);
  });
}

test("an output folder retargeted during final host reads cannot receive a request", async () => {
  const h = fixture();
  const create = h.parent.createFolder.bind(h.parent);
  h.parent.createFolder = async (name) => {
    const child = await create(name);
    const getFrameSize = h.sequence.getFrameSize;
    h.sequence.getFrameSize = async () => {
      child.nativePath += "-retargeted";
      return getFrameSize();
    };
    return child;
  };
  const direct = createDirectRenderWorkflow(h.ppro, h.uxp, h.settings);
  await assert.rejects(direct.requestSequence(), /folder changed.*no export was requested/i);
  assert.deepEqual(h.calls, []);
});

test("in-app export rejects unsupported hosts, formats and malformed binary reads", async () => {
  for (const defect of ["no-constant", "no-export", "format", "string-preset", "no-binary-format"]) {
    const h = fixture();
    if (defect === "no-constant") delete h.ppro.Constants.ExportType.IMMEDIATELY;
    if (defect === "no-export") delete h.encoder.exportSequence;
    if (defect === "format") h.ppro.EncoderManager.getExportFileExtension = async () => "mp4/escape";
    if (defect === "string-preset") h.preset.read = async () => "150";
    const settings = defect === "no-binary-format" ? { ...h.settings, binaryFormat: undefined } : h.settings;
    const direct = createDirectRenderWorkflow(h.ppro, h.uxp, settings);
    await assert.rejects(direct.requestSequence(), /Export workspace|preset changed|selected preset as binary/i);
    assert.deepEqual(h.parent.entries, []);
    assert.deepEqual(h.calls, []);
  }
});

test("direct export treats refusal, throw, and timeout separately without retrying", async () => {
  for (const answer of ["declined", "throws", "timeout", "malformed"]) {
    const h = fixture();
    let lateAnswer;
    h.encoder.exportSequence = async (...args) => {
      h.calls.push(args);
      if (answer === "declined") return false;
      if (answer === "throws") throw new Error("Disconnected");
      if (answer === "timeout") return new Promise((resolve) => { lateAnswer = resolve; });
      return "true";
    };
    const direct = createDirectRenderWorkflow(h.ppro, h.uxp, { ...h.settings, submissionTimeoutMs: 10 });
    const result = await direct.requestSequence();
    assert.equal(result.state, "unverified");
    assert.equal(result.request, answer === "declined" ? "declined" : "unknown");
    assert.equal(result.completion, undefined);
    assert.deepEqual(h.calls, [[h.sequence, 1, result.path, h.preset.nativePath, true]]);
    assert.equal((await result.inspect()).size, null);
    h.write(result.path, 20);
    lateAnswer?.(true);
    assert.deepEqual(await result.inspect(), { state: "unverified", path: result.path, size: 20 });
    assert.equal(result.request, answer === "declined" ? "declined" : "unknown");
  }
});

async function mountRenderPanel(h, directOptions = {}) {
  const ids = ["refresh", "export", "import", "effects", "check-offline-media", "offline-media-status", "render", "render-support", "render-status", "render-direct", "inspect-direct", "release-direct", "render-direct-support", "render-direct-status", "selection", "tracks", "selection-identity", "status"];
  const nodes = new Map(ids.map((id) => [id, {
    callbacks: [], disabled: true, textContent: "", attributes: {},
    addEventListener(_event, callback) { this.callbacks.push(callback); },
    setAttribute(name, value) { this.attributes[name] = value; },
  }]));
  let panels;
  vm.runInNewContext(fs.readFileSync(`${__dirname}/../panel.js`, "utf8"), {
    document: { getElementById: (id) => nodes.get(id) },
    require(name) {
      if (name === "premierepro") return h.ppro;
      if (name === "uxp") return {
        entrypoints: { setup: (opts) => { panels = opts.panels; } },
        storage: { localFileSystem: h.uxp, formats: { binary: h.settings.binaryFormat } },
      };
      if (name === "./render-direct.js") return {
        createDirectRenderWorkflow: (ppro, uxp, options) => createDirectRenderWorkflow(ppro, uxp, { ...options, ...directOptions }),
      };
      return require(`../${name.slice(2)}`);
    },
  });
  panels.vgitInterchange.show();
  await new Promise(setImmediate);
  return { nodes, refreshView: () => panels.vgitInterchange.show() };
}

test("in-app button stays independent of AME gate, and inspecting it cannot clear an acknowledged request", async () => {
  const h = fixture();
  h.encoder.isAMEInstalled = false;
  const { nodes } = await mountRenderPanel(h);
  const button = nodes.get("render-direct");
  const check = nodes.get("inspect-direct");
  const status = nodes.get("render-direct-status");
  assert.equal(button.disabled, false);
  assert.equal(check.disabled, true);
  assert.equal(nodes.get("render").disabled, true);
  const request = button.callbacks[0]();
  assert.equal(button.disabled, true);
  await button.callbacks[0]();
  await request;
  assert.equal(h.calls.length, 1);
  assert.equal(h.calls[0][1], 1);
  assert.equal(check.disabled, false);
  assert.match(status.textContent, /acknowledged.*not verified/);
  assert.equal(status.attributes["data-phase"], "unverified");
  assert.equal(nodes.get("render-status").textContent, "");
  assert.equal(nodes.get("status").textContent, "");
  await check.callbacks[0]();
  assert.match(status.textContent, /No file could be read/);
  h.write(h.calls[0][2], 1200);
  await check.callbacks[0]();
  assert.match(status.textContent, /A file is present \(1200 bytes\).*still be incomplete/);
  assert.equal(status.attributes["data-phase"], "unverified");
  assert.equal(button.disabled, true);
  assert.equal(nodes.get("release-direct").disabled, false);
  await button.callbacks[0]();
  assert.equal(h.calls.length, 1);
});

test("the panel holds a timed-out direct request across late success, refresh, and both retry buttons", async () => {
  const h = fixture();
  let reply;
  h.encoder.exportSequence = async (...args) => {
    h.calls.push(args);
    return new Promise((resolve) => { reply = resolve; });
  };
  const { nodes, refreshView } = await mountRenderPanel(h, { submissionTimeoutMs: 5 });
  const direct = nodes.get("render-direct");
  const ame = nodes.get("render");
  const inspect = nodes.get("inspect-direct");
  const release = nodes.get("release-direct");
  const status = nodes.get("render-direct-status");
  assert.equal(ame.disabled, false);
  assert.equal(release.disabled, true);
  await direct.callbacks[0]();
  const path = h.calls[0][2];
  assert.match(status.textContent, /did not answer in time.*may still be running/);
  assert.equal(direct.disabled, true);
  assert.equal(ame.disabled, true);
  assert.equal(release.disabled, false);

  await direct.callbacks[0]();
  await ame.callbacks[0]();
  assert.equal(h.calls.length, 1);
  assert.equal(h.listeners.size, 0);
  assert.equal(h.parent.entries.length, 1);

  h.write(path, 765);
  reply(true);
  refreshView();
  await new Promise(setImmediate);
  await inspect.callbacks[0]();
  assert.match(status.textContent, /765 bytes/);
  assert.ok(status.textContent.endsWith(path));
  assert.equal(status.attributes["data-phase"], "unverified");
  assert.equal(direct.disabled, true);
  assert.equal(ame.disabled, true);

  await release.callbacks[0]();
  assert.match(status.textContent, /did not complete or cancel/);
  assert.equal(status.attributes["data-phase"], "unverified");
  assert.equal(direct.disabled, false);
  assert.equal(ame.disabled, false);
  assert.equal(release.disabled, true);
  assert.equal(h.calls.length, 1);
  assert.equal(inspect.disabled, false);

  const choosePreset = h.uxp.getFileForOpening;
  h.uxp.getFileForOpening = async () => null;
  await direct.callbacks[0]();
  assert.match(status.textContent, /No new export requested/);
  assert.ok(status.textContent.endsWith(path));
  h.uxp.getFileForOpening = async () => { throw new Error("Preset picker unavailable"); };
  await direct.callbacks[0]();
  assert.match(status.textContent, /Preset picker unavailable/);
  assert.ok(status.textContent.endsWith(path));
  await inspect.callbacks[0]();
  assert.match(status.textContent, /765 bytes/);
  assert.equal(h.calls.length, 1);

  h.uxp.getFileForOpening = choosePreset;
  h.encoder.exportSequence = async (...args) => { h.calls.push(args); return true; };
  await direct.callbacks[0]();
  assert.equal(h.calls.length, 2);
  const nextPath = h.calls[1][2];
  assert.notEqual(path, nextPath);
  assert.ok(status.textContent.endsWith(nextPath));
  assert.equal(direct.disabled, true);
  assert.equal((await h.parent.entries[0].getEntry("review.mp4").then((file) => file.getMetadata())).size, 765);
});

test("hung direct output lookup or metadata releases inspection busy without releasing the render guard", async () => {
  for (const hang of ["lookup", "metadata"]) {
    const h = fixture();
    const { nodes } = await mountRenderPanel(h, { inspectionTimeoutMs: 5 });
    const direct = nodes.get("render-direct");
    const ame = nodes.get("render");
    const inspect = nodes.get("inspect-direct");
    const release = nodes.get("release-direct");
    const status = nodes.get("render-direct-status");
    const refresh = nodes.get("refresh");
    await direct.callbacks[0]();
    const path = h.calls[0][2];
    h.write(path, 412);
    const child = h.parent.entries[0];
    const output = child.entries[0];
    let late;
    let lateMetadataReads = 0;
    if (hang === "lookup") {
      const live = child.getEntry.bind(child);
      let calls = 0;
      child.getEntry = async (name) => ++calls === 1 ? new Promise((resolve) => { late = resolve; }) : live(name);
    } else {
      const live = output.getMetadata.bind(output);
      let calls = 0;
      output.getMetadata = async () => ++calls === 1 ? new Promise((resolve) => { late = resolve; }) : live();
    }

    const ongoing = inspect.callbacks[0]();
    assert.equal(refresh.disabled, true);
    await ongoing;
    assert.match(status.textContent, /output check timed out/);
    assert.ok(status.textContent.endsWith(path));
    assert.equal(refresh.disabled, false);
    assert.equal(inspect.disabled, false);
    assert.equal(release.disabled, false);
    assert.equal(direct.disabled, true);
    assert.equal(ame.disabled, true);

    await inspect.callbacks[0]();
    assert.match(status.textContent, /412 bytes/);
    const newest = status.textContent;
    if (hang === "lookup") {
      late({
        ...output,
        async getMetadata() { lateMetadataReads++; return { size: 9000 }; },
      });
    } else late({ size: 9000 });
    await new Promise(setImmediate);
    assert.equal(lateMetadataReads, 0);
    assert.equal(status.textContent, newest);
    assert.equal(status.attributes["data-phase"], "unverified");
    assert.equal(direct.disabled, true);
    assert.equal(ame.disabled, true);
    assert.equal(h.calls.length, 1);
  }
});

test("render status keeps its original project and sequence after switching timelines", async () => {
  for (const mode of ["render", "render-direct"]) {
    const h = fixture();
    const { nodes, refreshView } = await mountRenderPanel(h);
    await nodes.get(mode).callbacks[0]();
    const path = h.calls[0][2];
    // Both saved cuts have the same display names. Paths and GUIDs distinguish them.
    const other = { ...h.project, guid: "project-v2", path: "D:\\Cuts\\Studio.prproj",
      getActiveSequence: async () => ({ ...h.sequence, guid: "sequence-v2" }) };
    h.ppro.Project.getActiveProject = async () => other;
    refreshView(); await new Promise(setImmediate);
    assert.match(nodes.get("selection-identity").textContent, /sequence-v2/);
    h.write(path, 312);
    if (mode === "render") {
      h.emit({ outputFiles:[path] }); await new Promise(setImmediate);
    } else {
      await nodes.get("inspect-direct").callbacks[0]();
    }
    const status = nodes.get(mode === "render" ? "render-status" : "render-direct-status");
    assert.match(status.textContent, /Studio \/ The Final Edit/);
    assert.ok(status.textContent.includes(h.project.path));
    assert.match(status.textContent, /Sequence GUID: sequence(?:\n|$)/);
    assert.ok(status.textContent.endsWith(path));
    assert.ok(!status.textContent.includes("sequence-v2"));
    assert.match(status.textContent, /not verified/);
    assert.equal(h.calls.length, 1);
  }
});

test("offline checks distinguish no evidence from offline media and explain the next action", async () => {
  const h = fixture();
  h.ppro.Constants.TrackItemType = { CLIP: 1 };
  h.ppro.ClipProjectItem = { cast: item => item };
  const clip = (nested) => ({ getProjectItem: async () => ({
    isSequence: () => nested, isMulticamClip: () => false, isMergedClip: () => false,
    isOffline: () => { assert.equal(nested, false); return true; },
  }) });
  let items = [];
  h.sequence.getVideoTrackCount = () => 1;
  h.sequence.getAudioTrackCount = () => 0;
  h.sequence.getVideoTrack = () => ({ getTrackItems: () => items });
  const { nodes } = await mountRenderPanel(h);
  const check = nodes.get("check-offline-media").callbacks[0], status = nodes.get("offline-media-status");
  await check();
  assert.match(status.textContent, /No direct video or audio clips/);
  assert.doesNotMatch(status.textContent, /0 offline/);
  assert.equal(status.attributes["data-error"], "false");
  items = [clip(true)]; await check();
  assert.match(status.textContent, /No clip could be confirmed/);
  assert.match(status.textContent, /1 nested.*Inspect those clips/);
  assert.doesNotMatch(status.textContent, /0 offline/);
  items = [clip(false)]; await check();
  assert.match(status.textContent, /1 offline.*V1 clip 1.*Link Media.*again/);
  assert.equal(h.calls.length, 0);
});
