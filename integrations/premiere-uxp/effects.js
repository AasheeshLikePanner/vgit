"use strict";

const { createOutputFolder, currentSelection, nativeJoin, stableSelectionKey } = require("./workflow.js");

const filename = "clip-effects.json";
const limits = { tracks: 512, clips: 10000, components: 20000, parameters: 60000, keyframes: 100000 };

function ticks(time) {
  if (typeof time?.ticks !== "string" || !/^-?[0-9]{1,24}$/.test(time.ticks)) {
    throw new Error("Premiere did not return an exact tick string.");
  }
  return time.ticks;
}

function count(value, field, consume) {
  if (!Number.isSafeInteger(value) || value < 0) {
    throw new Error(`Premiere did not return a valid ${field} count.`);
  }
  consume(field, value);
  return value;
}

function list(value, field, consume) {
  if (!Array.isArray(value)) throw new Error(`Premiere did not return a ${field} list.`);
  count(value.length, field, consume);
  return value;
}

async function readEffects(sequence, clipType, checkSelection) {
  const totals = Object.fromEntries(Object.keys(limits).map((field) => [field, 0]));
  const consume = (field, amount) => {
    totals[field] += amount;
    if (totals[field] > limits[field]) throw new Error(`Native inventory exceeded the ${field} limit. No partial report was saved.`);
  };
  const tracks = [];
  for (const kind of ["Video", "Audio"]) {
    const n = count(await sequence[`get${kind}TrackCount`](), "tracks", consume);
    for (let index = 0; index < n; index++) {
      await checkSelection();
      const track = await sequence[`get${kind}Track`](index);
      const items = list(await track.getTrackItems(clipType, false), "clips", consume);
      const clips = [];
      for (let ordinal = 0; ordinal < items.length; ordinal++) {
        const item = items[ordinal];
        const span = {};
        for (const field of ["StartTime", "EndTime", "InPoint", "OutPoint"]) {
          span[field[0].toLowerCase() + field.slice(1)] = ticks(await item[`get${field}`]());
        }
        const chain = await item.getComponentChain();
        const components = [];
        const size = count(await chain.getComponentCount(), "components", consume);
        for (let i = 0; i < size; i++) {
          const component = await chain.getComponentAtIndex(i);
          const matchName = await component.getMatchName();
          if (typeof matchName !== "string" || !matchName.trim() || matchName.length > 1024) {
            throw new Error("Premiere did not identify a clip effect.");
          }
          const parameters = [];
          const paramCount = count(await component.getParamCount(), "parameters", consume);
          for (let j = 0; j < paramCount; j++) {
            const param = await component.getParam(j);
            const supports = await param.areKeyframesSupported();
            if (typeof supports !== "boolean") throw new Error("Premiere did not report keyframe support.");
            const keyframeTicks = supports
              ? list(await param.getKeyframeListAsTickTimes(), "keyframes", consume).map(ticks)
              : null;
            parameters.push({ index: j, keyframeTicks });
          }
          components.push({ matchName, parameters });
        }
        clips.push({ ordinal, ...span, components });
      }
      tracks.push({ kind: kind.toLowerCase(), index, clips });
    }
  }
  return { tracks, totals };
}

function createEffectInspector(ppro, fs, now = () => new Date()) {
  return async function exportClipEffects(expectedKey) {
    const active = await currentSelection(ppro);
    if (typeof expectedKey !== "string" || stableSelectionKey(active) !== expectedKey) {
      throw new Error("The active sequence differs from what is shown. Refresh the panel before inspecting.");
    }
    const clipType = ppro.Constants?.TrackItemType?.CLIP;
    if (!Number.isInteger(clipType)) throw new Error("This Premiere build does not expose clip inventory to UXP.");
    const parent = await fs.getFolder();
    if (!parent) return { state: "cancelled" };
    const checkSelection = async () => {
      if (stableSelectionKey(await currentSelection(ppro)) !== expectedKey) {
        throw new Error("The active sequence changed. No complete inventory was saved.");
      }
    };
    await checkSelection();
    const observed = await readEffects(active.sequence, clipType, checkSelection);
    await checkSelection();
    const folder = await createOutputFolder(parent, "effects", now());
    await checkSelection();
    const path = nativeJoin(folder.nativePath, filename);
    const file = await folder.createFile(filename, { overwrite: false });
    if (!file?.isFile || file.nativePath !== path) throw new Error("Could not verify the new inventory file path.");
    await checkSelection();
    const report = JSON.stringify({
      schema: "vgit.premiere.clip-effect-topology.v1",
      sequenceGuid: active.sequence.guid.toString(),
      nonAtomic: true,
      unobserved: ["parameter values", "interpolation", "transition effects", "nested contents",
        "track and sequence effects", "render fidelity"],
      ...observed,
    }, null, 2) + "\n";
    await file.write(report);
    if (await file.read() !== report) throw new Error("The saved inventory did not match the captured report.");
    return { state: "effects-exported", path, clips: observed.totals.clips };
  };
}

module.exports = { createEffectInspector };
