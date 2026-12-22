"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const manifest = require("../manifest.json");
const { createWorkflow, isXmeml, nativeJoin } = require("../workflow.js");

const now = () => new Date("2026-12-20T01:02:03.000Z");
const payload = '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE xmeml>\n<xmeml version="4"><sequence/></xmeml>';
const guid = (id) => ({ toString: () => id });

function folder(nativePath, initial = []) {
  const files = [...initial];
  return {
    name: nativePath.split(/[\\/]/).at(-1), nativePath, isFolder: true, files,
    getEntries: async () => [...files],
    getEntry: async (name) => files.find((entry) => entry.name === name),
    async createFolder(name) {
      assert.equal(files.some((file) => file.name.toLowerCase() === name.toLowerCase()), false);
      const next = folder(nativeJoin(nativePath, name));
      files.push(next);
      return next;
    },
  };
}
function file(name, nativePath, body = payload) {
  return {
    name, nativePath, isFile: true,
    getMetadata: async () => ({ size: Buffer.byteLength(body) }),
    read: async () => body,
  };
}
function host(overrides = {}) {
  const history = [];
  const active = {
    name: "Active Edit",
    guid: guid("timeline"),
    getVideoTrackCount: async () => 2,
    getAudioTrackCount: async () => 3,
    getCaptionTrackCount: async () => 1,
  };
  const original = {
    name: "Original",
    guid: guid("original"),
    path: "/documents/Original.prproj",
    getActiveSequence: async () => active,
    importFiles: async () => assert.fail("must not import into original project"),
    save: async () => assert.fail("must not save original project"),
  };
  const dest = folder("C:\\Edit Review");
  const reviewProject = {
    imported: false,
    async getSequences() { return this.imported ? [{ name: "Merged Edit" }] : []; },
    getRootItem: async () => ({ name: "review-root" }),
    async importFiles(paths, suppressUI, targetBin, asNumberedStills) {
      history.push(["import", paths, suppressUI, targetBin, asNumberedStills]);
      this.imported = true;
      return true;
    },
    async save() { history.push(["save", this.path]); return true; },
  };
  Object.assign(reviewProject, overrides.reviewProject || {});
  const ppro = {
    Project: {
      getActiveProject: async () => original,
      async createProject(path) {
        history.push(["create", path]);
        reviewProject.path = path;
        return reviewProject;
      },
    },
    ProjectConverter: {
      async exportAsFinalCutProXML(seq, path, quiet) {
        history.push(["export", seq.name, path, quiet]);
        dest.files.at(-1).files.push(file("sequence.xml", path));
        return true;
      },
    },
  };
  const uxfs = {
    getFolder: async () => dest,
    async getFileForOpening(options) {
      assert.deepEqual(options, { types: ["xml"], allowMultiple: false });
      return file("merged.xml", "C:\\Timeline\\merged.xml");
    },
    ...overrides.fs,
  };
  return { ppro, uxfs, dest, history, active, original, reviewProject, workflow: createWorkflow(ppro, uxfs, now) };
}

test("panel manifest requests only separately selected files and folders", () => {
  assert.equal(manifest.host.app, "premierepro");
  assert.equal(manifest.host.minVersion, "26.2.0");
  assert.deepEqual(manifest.requiredPermissions, { localFileSystem: "request" });
  assert.match(fs.readFileSync(`${__dirname}/../${manifest.main}`, "utf8"), /script src="panel\.js"/);
});

test("host-native target paths preserve drive, UNC, and root", () => {
  assert.equal(nativeJoin("C:\\", "x.xml"), "C:\\x.xml");
  assert.equal(nativeJoin("\\\\studio\\work", "x.xml"), "\\\\studio\\work\\x.xml");
  assert.equal(nativeJoin("/", "x.xml"), "/x.xml");
  assert.equal(nativeJoin("/Volumes/Shoot 1/", "x.xml"), "/Volumes/Shoot 1/x.xml");
  assert.equal(nativeJoin("/Volumes/Shoot\\1/", "x.xml"), "/Volumes/Shoot\\1/x.xml");
});

test("reads only the active sequence and accurately reports missing state", async () => {
  const h = host();
  assert.deepEqual(await h.workflow.getMetadata(), {
    state: "ready", project: "Original", sequence: "Active Edit",
    projectPath: "/documents/Original.prproj",
    selectionKey: JSON.stringify([JSON.stringify(["original", "timeline"]), "/documents/Original.prproj"]),
    sequenceGuid: "timeline", video: 2, audio: 3, captions: 1,
  });
  h.original.getActiveSequence = async () => null;
  assert.deepEqual(await h.workflow.getMetadata(), { state: "no-sequence", project: "Original" });
  h.ppro.Project.getActiveProject = async () => null;
  assert.deepEqual(await h.workflow.getMetadata(), { state: "no-project" });
  assert.deepEqual(h.history, []);
});

test("different project wrappers with the same GUID and path are a stable selection", async () => {
  const h = host();
  const wrappers = [];
  h.ppro.Project.getActiveProject = async () => {
    const wrapper = { ...h.original, guid: guid("original") };
    wrappers.push(wrapper);
    return wrapper;
  };
  const metadata = await h.workflow.getMetadata();
  assert.equal(metadata.state, "ready");
  assert.equal(metadata.sequence, "Active Edit");
  assert.equal((await h.workflow.exportSequence(metadata.selectionKey)).state, "exported");
  assert.ok(wrappers.length >= 5);
  assert.equal(new Set(wrappers).size, wrappers.length);
});

test("project switch while reading a no-sequence wrapper is reported as changed", async () => {
  const h = host();
  let active = h.original;
  h.ppro.Project.getActiveProject = async () => active;
  h.original.getActiveSequence = async () => {
    await Promise.resolve();
    active = { ...h.original, path: "/documents/Other.prproj" };
    return null;
  };
  assert.deepEqual(await h.workflow.getMetadata(), { state: "selection-changed" });
});

test("metadata refuses a same-handle Save As while loading track counts", async () => {
  const h = host();
  h.active.getAudioTrackCount = async () => {
    h.original.path = "/documents/Save As.prproj";
    return 3;
  };
  assert.deepEqual(await h.workflow.getMetadata(), { state: "selection-changed" });
  assert.deepEqual(h.history, []);
});

test("native export uses a new directory, never overwrites, and keeps translation UI", async () => {
  const h = host();
  const a = await h.workflow.exportSequence();
  const b = await h.workflow.exportSequence();
  assert.equal(a.state, "exported");
  assert.equal(b.state, "exported");
  assert.notEqual(a.path, b.path);
  assert.deepEqual(h.history, [["export", "Active Edit", a.path, false], ["export", "Active Edit", b.path, false]]);
  assert.deepEqual(h.dest.files.map((e) => e.files.map((f) => f.name)), [["sequence.xml"], ["sequence.xml"]]);
});

test("export is not reported without nonempty XML", async () => {
  const h = host();
  h.ppro.ProjectConverter.exportAsFinalCutProXML = async () => true;
  await assert.rejects(h.workflow.exportSequence(), /no nonempty XML/);
});

test("export rejects foreign or displaced XML even when Adobe reports success", async () => {
  for (const mode of ["foreign", "wrong path", "oversize"]) {
    const h = host();
    h.ppro.ProjectConverter.exportAsFinalCutProXML = async (_seq, path) => {
      const entry = file("sequence.xml", mode === "wrong path" ? path + ".other" : path, mode === "foreign" ? "<fcpxml/>" : payload);
      if (mode === "oversize") {
        entry.getMetadata = async () => ({ size: 70 * 1024 * 1024 });
        entry.read = async () => assert.fail("oversized file must not be read");
      }
      h.dest.files.at(-1).files.push(entry);
      return true;
    };
    await assert.rejects(h.workflow.exportSequence(), /could not verify/);
  }
});

test("export stops if user changes active timeline during picker", async () => {
  const h = host();
  h.uxfs.getFolder = async () => { h.active.guid = guid("different"); return h.dest; };
  await assert.rejects(h.workflow.exportSequence(), /active sequence changed/);
  assert.deepEqual(h.history, []);
  assert.equal(h.dest.files.length, 0);
});

test("export refuses Save As on the same project handle while choosing destination", async () => {
  const h = host();
  h.uxfs.getFolder = async () => {
    h.original.path = "/documents/Retargeted.prproj";
    return h.dest;
  };
  await assert.rejects(h.workflow.exportSequence(), /active sequence changed/);
  assert.deepEqual(h.history, []);
  assert.equal(h.dest.files.length, 0);
});

test("export rechecks the active project after preparing the destination", async () => {
  const h = host();
  const createFolder = h.dest.createFolder.bind(h.dest);
  h.dest.createFolder = async (name) => {
    const created = await createFolder(name);
    h.original.path = "/documents/Retargeted.prproj";
    return created;
  };
  await assert.rejects(h.workflow.exportSequence(), /active sequence changed/);
  assert.deepEqual(h.history, []);
  assert.equal(h.dest.files.length, 1);
  assert.deepEqual(h.dest.files[0].files, []);
});

test("XML conversion will not export a stale project returned by the last sequence read", async () => {
  const h = host();
  let active = h.original;
  const originalPath = h.original.path;
  h.ppro.Project.getActiveProject = async () => active;
  const create = h.dest.createFolder.bind(h.dest);
  h.dest.createFolder = async (name) => {
    const child = await create(name);
    h.original.getActiveSequence = async () => {
      await Promise.resolve();
      active = { ...h.original, guid: guid("other-project"), path: "/documents/Other.prproj" };
      return h.active;
    };
    return child;
  };
  await assert.rejects(h.workflow.exportSequence(), /active sequence changed/);
  assert.equal(h.original.path, originalPath);
  assert.deepEqual(h.history, []);
  assert.deepEqual(h.dest.files[0].files, []);
});

test("older host without converter gets an actionable manual fallback", async () => {
  const h = host();
  h.ppro.ProjectConverter = undefined;
  await assert.rejects(h.workflow.exportSequence(), /File > Export > Final Cut Pro XML/);
  assert.deepEqual(h.dest.files, []);
});

test("return import creates and saves only a distinct scratch project", async () => {
  const h = host();
  const result = await h.workflow.importIntoNewProject();
  assert.equal(result.state, "imported");
  assert.deepEqual(result.names, ["Merged Edit"]);
  assert.deepEqual(h.history, [
    ["create", result.path],
    ["import", ["C:\\Timeline\\merged.xml"], false, { name: "review-root" }, false],
    ["save", result.path],
  ]);
  assert.match(result.path, /VGit-review-.+\\VGit-review\.prproj$/);
});

test("return import refuses a nonempty or unexpected returned Project handle", async () => {
  const h = host({ reviewProject: { getSequences: async () => [{ name: "Already there" }] } });
  await assert.rejects(h.workflow.importIntoNewProject(), /expected empty review project/);
  assert.deepEqual(h.history.map(([method]) => method), ["create"]);
  const other = host();
  other.ppro.Project.createProject = async () => other.original;
  await assert.rejects(other.workflow.importIntoNewProject(), /expected empty review project/);
});

test("return import refuses a same-handle path change during root lookup", async () => {
  const h = host({ reviewProject: {
    async getRootItem() {
      this.path = "C:\\Documents\\Other.prproj";
      return { name: "other-root" };
    },
  } });
  await assert.rejects(h.workflow.importIntoNewProject(), /review project path changed/);
  assert.deepEqual(h.history.map(([action]) => action), ["create"]);
});

test("return import rejects a replacement valid XML of the same size", async () => {
  const initial = payload.replace("<sequence/>", "<sequence><name>A</name></sequence>");
  const replacement = initial.replace("<name>A", "<name>B");
  let source = initial;
  const entry = file("merged.xml", "C:\\Timeline\\merged.xml", initial);
  entry.read = async () => source;
  const h = host({ fs: { getFileForOpening: async () => entry } });
  h.uxfs.getFolder = async () => {
    source = replacement;
    return h.dest;
  };
  assert.equal(Buffer.byteLength(initial), Buffer.byteLength(replacement));
  assert.equal(isXmeml(replacement), true);
  await assert.rejects(h.workflow.importIntoNewProject(), /selected XML changed/);
  assert.deepEqual(h.history.map(([action]) => action), ["create"]);
});

test("return import rechecks the scratch path after the final XML read", async () => {
  const entry = file("merged.xml", "C:\\Timeline\\merged.xml");
  const h = host({ fs: { getFileForOpening: async () => entry } });
  let reads = 0;
  entry.read = async () => {
    if (++reads === 2) h.reviewProject.path = "C:\\Documents\\Other.prproj";
    return payload;
  };
  await assert.rejects(h.workflow.importIntoNewProject(), /review project path changed/);
  assert.deepEqual(h.history.map(([action]) => action), ["create"]);
});

test("return import does not save a retargeted handle after listing imported sequences", async () => {
  const h = host({ reviewProject: {
    async getSequences() {
      if (!this.imported) return [];
      this.path = "C:\\Documents\\Other.prproj";
      return [{ name: "Merged Edit" }];
    },
  } });
  await assert.rejects(h.workflow.importIntoNewProject(), /review project path changed/);
  assert.deepEqual(h.history.map(([action]) => action), ["create", "import"]);
});

test("host failure or missing imported sequence does not save a partial review project", async () => {
  for (const result of [false, true]) {
    const h = host({ reviewProject: { importFiles: async () => result } });
    await assert.rejects(h.workflow.importIntoNewProject(), result ? /no sequences/ : /rejected/);
    assert.equal(h.history.some(([method]) => method === "save"), false);
  }
});

test("picker cancellations and bad XML do not create new files", async () => {
  const h = host();
  h.uxfs.getFolder = async () => null;
  assert.deepEqual(await h.workflow.exportSequence(), { state: "cancelled" });
  assert.deepEqual(await h.workflow.importIntoNewProject(), { state: "cancelled" });
  h.uxfs.getFileForOpening = async () => null;
  assert.deepEqual(await h.workflow.importIntoNewProject(), { state: "cancelled" });
  h.uxfs.getFileForOpening = async () => file("legacy.xml", "/legacy.xml", "<fcpxml />");
  await assert.rejects(h.workflow.importIntoNewProject(), /Expected a Final Cut Pro 7 XML/);
  h.uxfs.getFileForOpening = async () => file("legacy.prproj", "/legacy.prproj");
  await assert.rejects(h.workflow.importIntoNewProject(), /not a .prproj/);
  h.uxfs.getFileForOpening = async () => ({ ...file("large.xml", "/large.xml"), getMetadata: async () => ({ size: 2 ** 27 }), read: () => assert.fail("oversize XML was read") });
  await assert.rejects(h.workflow.importIntoNewProject(), /at most 64 MiB/);
  assert.deepEqual(h.history, []);
  assert.deepEqual(h.dest.files, []);
});

test("xmeml preflight accepts Premiere/VGit preambles but rejects foreign roots and DTDs", () => {
  assert.equal(isXmeml(payload), true);
  assert.equal(isXmeml("\uFEFF\n" + payload), true);
  assert.equal(isXmeml("<xmeml version='5'><sequence/></xmeml>"), true);
  assert.equal(isXmeml("<fcpxml version='1.10'><sequence/></fcpxml>"), false);
  assert.equal(isXmeml('<!DOCTYPE xmeml SYSTEM "fixture.dtd"><xmeml/>'), false);
  assert.equal(isXmeml('<!DOCTYPE xmeml [<!ENTITY remote "example">]><xmeml/>'), false);
  assert.equal(isXmeml("<!-- <xmeml> --> <fcpxml>"), false);
});

test("the plugin entrypoint wires buttons once and presents the completed result", async () => {
  const vm = require("node:vm");
  const ids = ["refresh", "export", "import", "effects", "check-offline-media", "offline-media-status", "render", "render-support", "render-status", "render-direct", "inspect-direct", "release-direct", "render-direct-support", "render-direct-status", "selection", "tracks", "selection-identity", "status"];
  const nodes = new Map(ids.map((id) => [id, {
    callbacks: [], disabled: false, textContent: "", attributes: {},
    addEventListener(event, cb) { assert.equal(event, "click"); this.callbacks.push(cb); },
    setAttribute(name, value) { this.attributes[name] = value; },
  }]));
  const h = host();
  let entrypoints;
  vm.runInNewContext(fs.readFileSync(`${__dirname}/../panel.js`, "utf8"), {
    document: { getElementById: (id) => nodes.get(id) },
    require(name) {
      if (name === "premierepro") return h.ppro;
      if (name === "uxp") return {
        entrypoints: { setup: (registered) => { entrypoints = registered; } },
        storage: { localFileSystem: h.uxfs },
      };
      if (name === "./workflow.js") return { createWorkflow: () => h.workflow };
      if (name === "./render.js") return require("../render.js");
      if (name === "./render-direct.js") return require("../render-direct.js");
      if (name === "./offline-media-preflight.js") return require("../offline-media-preflight.js");
      if (name === "./effects.js") return require("../effects.js");
      throw new Error(`unexpected module ${name}`);
    },
  });
  const { show } = entrypoints.panels[manifest.entrypoints[0].id];
  show();
  await new Promise(setImmediate);
  assert.match(nodes.get("selection").textContent, /Original \/ Active Edit/);
  assert.equal(nodes.get("selection-identity").textContent,
    "Project path reported by Premiere: /documents/Original.prproj\nSequence GUID: timeline");
  assert.equal(nodes.get("export").disabled, false);
  assert.equal(nodes.get("render").disabled, true);
  assert.match(nodes.get("render-support").textContent, /does not expose review rendering/);
  assert.equal(nodes.get("check-offline-media").disabled, false);
  // This host has no ClipProjectItem API; no false clear, picker, or render call.
  await nodes.get("check-offline-media").callbacks[0]();
  assert.match(nodes.get("offline-media-status").textContent, /No result/);
  assert.deepEqual(h.history, []);
  const liveMetadata = h.workflow.getMetadata;
  h.workflow.getMetadata = async () => ({state:"deadline"});
  await nodes.get("refresh").callbacks[0]();
  assert.match(nodes.get("selection").textContent, /timed out/);
  assert.equal(nodes.get("check-offline-media").disabled, true);
  assert.equal(nodes.get("export").disabled, true);
  assert.equal(nodes.get("offline-media-status").textContent, "");
  h.workflow.getMetadata = liveMetadata;
  show();
  await new Promise(setImmediate);
  assert.equal(nodes.get("export").callbacks.length, 1);
  const clickExport = nodes.get("export").callbacks[0];
  const originalFolder = h.uxfs.getFolder;
  let staleFolderCalls = 0;
  h.uxfs.getFolder = async () => { staleFolderCalls++; return null; };
  h.original.path = "/documents/Save As.prproj";
  await clickExport();
  assert.equal(staleFolderCalls, 0);
  assert.match(nodes.get("status").textContent, /Refresh/);
  assert.deepEqual(h.history, []);
  h.uxfs.getFolder = originalFolder;
  const previousIdentity = nodes.get("selection-identity").textContent;
  const refreshing = nodes.get("refresh").callbacks[0]();
  assert.equal(nodes.get("selection-identity").textContent, previousIdentity);
  assert.match(nodes.get("selection").textContent, /active sequence changed/);
  assert.equal(nodes.get("export").disabled, true);
  await refreshing;
  assert.match(nodes.get("selection-identity").textContent, /Save As/);
  const exporting = clickExport();
  assert.equal(nodes.get("export").disabled, true);
  await clickExport();
  await exporting;
  assert.equal(h.history.filter(([method]) => method === "export").length, 1);
  assert.match(nodes.get("status").textContent, /Exported Active Edit/);
  const exportedStatus = nodes.get("status").textContent;
  const again = nodes.get("refresh").callbacks[0]();
  assert.equal(nodes.get("selection").attributes["aria-busy"], "true");
  await again;
  assert.equal(nodes.get("selection").attributes["aria-busy"], "false");
  assert.equal(nodes.get("status").textContent, exportedStatus);
  await nodes.get("import").callbacks[0]();
  assert.match(nodes.get("status").textContent, /Saved a new review project/);
  assert.match(nodes.get("status").textContent, /Merged Edit/);
});

test("optional external Premiere-exported fixture passes the panel's XML preflight", {
  skip: !process.env.VGIT_PREMIERE_XML_FIXTURE,
}, async () => {
  const path = process.env.VGIT_PREMIERE_XML_FIXTURE;
  const { basename } = require("node:path");
  const real = fs.readFileSync(path, "utf8");
  const h = host({ fs: { getFileForOpening: async () => file(basename(path), path, real) } });
  const result = await h.workflow.importIntoNewProject();
  assert.equal(result.state, "imported");
  assert.equal(h.history.find(([action]) => action === "import")[1][0], path);
});
