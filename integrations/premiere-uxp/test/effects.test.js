"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { createEffectInspector } = require("../effects.js");

const tick = (ticks) => ({ ticks });
function host() {
  let report;
  const calls = [];
  const param = {
    areKeyframesSupported: async () => true,
    getKeyframeListAsTickTimes: () => [tick("9007199254740993"), tick("9007199254740994")],
  };
  const component = { getMatchName: async () => "PR.ADBE Test", getParamCount: () => 1, getParam: () => param };
  const item = {
    getStartTime: async () => tick("0"), getEndTime: async () => tick("9007199254741000"),
    getInPoint: async () => tick("60"), getOutPoint: async () => tick("130"),
    getComponentChain: async () => ({ getComponentCount: () => 1, getComponentAtIndex: () => component }),
  };
  const track = { getTrackItems(type, empty) { assert.equal(type, 1); assert.equal(empty, false); return [item]; } };
  const sequence = { guid: "test", getVideoTrackCount: async () => 1, getAudioTrackCount: async () => 1,
    getVideoTrack: async () => track, getAudioTrack: async () => track };
  const project = { guid: "project", path: "/demo.prproj", getActiveSequence: async () => sequence };
  const ppro = { Project: { getActiveProject: async () => project }, Constants: { TrackItemType: { CLIP: 1 } } };
  const nativePath = "/new";
  const folder = { isFolder: true, nativePath, getEntries: async () => [],
    createFile: async (name, opt) => {
      assert.deepEqual(opt, { overwrite: false });
      calls.push("create");
      return { isFile: true, nativePath: nativePath + "/" + name,
        async write(value) { calls.push("write"); report = value; }, async read() { return report; } };
    } };
  const parent = { getEntries: async () => [], createFolder: async () => { calls.push("folder"); return folder; } };
  const uxfs = { getFolder: async () => { calls.push("picker"); return parent; } };
  const key = JSON.stringify([JSON.stringify(["project", "test"]), "/demo.prproj"]);
  return { run: createEffectInspector(ppro, uxfs), key, calls, project, item, param, sequence, report: () => JSON.parse(report) };
}

test("native inventory keeps clip effect order and exact A/V ticks without implying fidelity", async () => {
  const h = host();
  assert.deepEqual(await h.run(h.key), { state: "effects-exported", path: "/new/clip-effects.json", clips: 2 });
  const report = h.report();
  assert.equal(report.nonAtomic, true);
  assert.ok(report.unobserved.includes("render fidelity"));
  assert.equal(report.totals.keyframes, 4);
  for (const [i, kind] of ["video", "audio"].entries()) {
    const track = report.tracks[i];
    assert.equal(track.kind, kind);
    assert.equal(track.clips[0].endTime, "9007199254741000");
    assert.deepEqual(track.clips[0].components[0].parameters[0].keyframeTicks, ["9007199254740993", "9007199254740994"]);
  }
  assert.deepEqual(h.calls, ["picker", "folder", "create", "write"]);
});

test("stale inspection refuses before entering the folder picker", async () => {
  const h = host();
  await assert.rejects(h.run("previous"), /differs/);
  assert.deepEqual(h.calls, []);
});

test("Save As during effect read does not publish an inventory", async () => {
  const h = host();
  h.param.getKeyframeListAsTickTimes = () => { h.project.path = "/Save As.prproj"; return []; };
  await assert.rejects(h.run(h.key), /active sequence changed/);
  assert.deepEqual(h.calls, ["picker"]);
});

test("no report is published for unsafe numeric ticks or oversized inventory", async () => {
  const h = host();
  h.param.getKeyframeListAsTickTimes = () => [tick(9007199254740993)];
  await assert.rejects(h.run(h.key), /exact tick string/);
  assert.deepEqual(h.calls, ["picker"]);

  const large = host();
  large.sequence.getVideoTrackCount = async () => 513;
  await assert.rejects(large.run(large.key), /tracks limit/);
  assert.deepEqual(large.calls, ["picker"]);
});
