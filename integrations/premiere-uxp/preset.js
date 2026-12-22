"use strict";

const MAX_PRESET_BYTES = 4 * 1024 * 1024;

async function readPreset(entry, format, read = (operation) => operation()) {
  const size = (await read(() => entry.getMetadata())).size;
  if (!Number.isSafeInteger(size) || size <= 0) throw new Error("The selected preset is empty or unreadable.");
  if (size > MAX_PRESET_BYTES) throw new Error("Choose an .epr preset of at most 4 MiB.");
  if (format === undefined || typeof entry.read !== "function") {
    throw new Error("Premiere could not inspect the selected preset as binary data.");
  }
  const data = await read(() => entry.read({ format }));
  if (!(data instanceof ArrayBuffer) || data.byteLength !== size) {
    throw new Error("The preset changed or could not be read. Choose it again.");
  }
  // Own the buffer even if the host reuses the backing memory for a later read.
  return new Uint8Array(data.slice(0));
}

function samePreset(initial, final) {
  return initial.length === final.length && initial.every((byte, index) => byte === final[index]);
}

module.exports = { readPreset, samePreset };
