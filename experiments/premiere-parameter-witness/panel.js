"use strict";
const ppro = require("premierepro");
const { capture, compare } = require("./witness.js");
let baseline, pendingPair, busy = false;
const button = document.getElementById("capture"), next = document.getElementById("compare");
const status = document.getElementById("status");
async function run(isBaseline) {
  if (busy) return;
  busy = true;
  const accepted = pendingPair;
  pendingPair = null;
  next.textContent = "Compare to baseline";
  if (isBaseline) baseline = null;
  button.disabled = next.disabled = true;
  status.textContent = "Reading the selected clip twice…";
  try {
    const snapshot = await capture(ppro);
    if (isBaseline) {
      baseline = snapshot;
      status.textContent = "Baseline captured. Keep this panel loaded, then select the matching clip and compare.";
    } else {
      if (baseline.path !== snapshot.path && !accepted) {
        const pair = { from: baseline.path, to: snapshot.path };
        compare(baseline,snapshot,pair);
        pendingPair = pair;
        next.textContent = "Confirm these two files";
        status.textContent = "Different project files. Baseline: " + pair.from + ". Selected: " + pair.to +
          ". If this is your intended copy, confirm to read it again. Matching parameters do not establish file lineage.";
        return;
      }
      if (accepted && (accepted.from !== baseline.path || accepted.to !== snapshot.path)) {
        throw new Error("Selection changed after you reviewed the paths. No comparison was made.");
      }
      const r=compare(baseline,snapshot,accepted);
      status.textContent = (r.state === "different" ? "Different: " + r.differences.slice(0,4).join("; ")
        : r.state === "inconclusive" ? "Inconclusive." : "Observed parameter values and reported keyframe modes match.") +
        " Checked " + r.checked + " parameters; " + r.missing.length + " unobserved parameters or private components. Not a render or editability test.";
    }
  } catch (error) {status.textContent=error.message || "No verified result.";}
  finally {busy=false;button.disabled=false;next.disabled=!baseline;}
}
button.addEventListener("click",()=>run(true));
next.addEventListener("click",()=>run(false));
require("uxp").entrypoints.setup({panels:{parameterWitness:{show(){}}}});
