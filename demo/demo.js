// Everything here comes from demo.json, written by
// scripts/realmedia/conflictdemo.py from what vgit stored and rendered.
const $ = s => document.querySelector(s);
const player = $("#player");
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const button = (cls, text) => { const b = el("button", cls, text); b.type = "button"; return b; };

let data, picks, tab = "merge", request = 0;

const comboKey = () => data.conflicts.map(c => picks[c.what] === "agent" ? "a" : "m").join("");
const decided = () => data.conflicts.filter(c => picks[c.what]).length;

function layoutOf(name) {
  return name === "merge" ? data.combos[comboKey()] : data.versions[name];
}

// Where a conflict happens in a version: so choosing plays the moment itself.
function momentOf(what, lay) {
  const v1 = lay.tracks.find(t => t.track === "V1").clips;
  if (what === "Trim") return Math.max(0, v1[1].start - 1);
  if (what === "Grade") return Math.max(0, v1[2].start - 0.5);
  return 0;
}

async function play(file, label, at = 0) {
  const id = ++request;
  $("#now").textContent = label;
  if (!player.src.endsWith(file)) {
    player.src = file;
    await new Promise(r => player.addEventListener("loadedmetadata", r, { once: true }));
    if (id !== request) return;
  }
  player.currentTime = at;
  try { await player.play(); } catch (e) {
    if (id === request && e.name !== "AbortError") $("#result").textContent = "Playback could not start. Use the video controls.";
  }
}

function playMerge(at = 0) {
  play(`media/choose-${comboKey()}.mp4`, decided() === data.conflicts.length ? "Your merge · resolved" : "Your merge", at);
}

function renderConflicts() {
  const list = $("#conflicts");
  list.replaceChildren();
  for (const c of data.conflicts) {
    const li = el("li", "conflict");
    li.dataset.state = picks[c.what] ? "decided" : "open";
    const head = el("div", "chead");
    head.append(el("span", "kind", c.what), el("span", "before", `Before: ${c.sides.base}`));
    const opts = el("div", "options");
    for (const side of ["main", "agent"]) {
      const v = data.versions[side === "main" ? "editor" : "agent"];
      const b = button("option");
      b.setAttribute("aria-pressed", String(picks[c.what] === side));
      const who = el("span", "who");
      who.append(el("code", null, v.branch));
      if (v.agent) who.append(el("span", "tag", "agent"));
      b.append(who, el("span", "what", c.sides[side]));
      if (c.what === "Grade") b.append(el("span", "by", "drawn by the editing app"));
      b.addEventListener("click", () => {
        picks[c.what] = side;
        renderConflicts();
        if (tab !== "merge") selectTab("merge", false);
        else renderTimeline();
        playMerge(momentOf(c.what, layoutOf("merge")));
      });
      opts.append(b);
    }
    li.append(head, opts);
    list.append(li);
  }
  const n = decided(), all = data.conflicts.length;
  $("#count").textContent = n === all ? "Merge resolved" : `${all - n} of ${all} conflicts left`;
  $("#left").textContent = n === all ? "This is the cut vgit commits" : "Undecided ones play the editor’s side, as vgit does";
  $("#result").textContent = n === all ? `vgit resolve, ${all} times: version ${data.combos[comboKey()].version}` : "";
}

const TABS = [
  ["merge", "Your merge"],
  ["editor", null],
  ["agent", null],
  ["base", "Before both"],
];

function renderTabs() {
  const bar = $("#tabs");
  bar.replaceChildren();
  for (const [key, label] of TABS) {
    const b = button("tab");
    b.setAttribute("role", "tab");
    b.setAttribute("aria-selected", String(tab === key));
    if (label) b.append(label);
    else {
      const v = data.versions[key];
      b.append(el("code", null, v.branch));
      if (v.agent) b.append(el("span", "tag", "agent"));
      b.append(el("span", "author", v.author));
    }
    b.addEventListener("click", () => selectTab(key, true));
    bar.append(b);
  }
}

function selectTab(key, andPlay) {
  tab = key;
  renderTabs();
  renderTimeline();
  if (!andPlay) return;
  if (key === "merge") playMerge();
  else play(`media/${key}.mp4`, key === "base" ? "Before both" : `${data.versions[key].branch} · ${data.versions[key].author}`);
}

function renderTimeline() {
  const lay = layoutOf(tab);
  const total = Math.max(...Object.values(data.versions).map(v => v.tracks[0].clips.reduce((t, c) => Math.max(t, c.start + c.dur), 0)));
  const ids = new Set(data.conflicts.map(c => c.item));
  const order = ["V2", "V1", "A2"];
  const box = $("#timeline");
  box.replaceChildren();
  const ruler = el("div", "ruler");
  for (let s = 0; s <= Math.floor(total); s += 2) {
    const t = el("span", null, `${s}s`);
    t.style.left = `${(s / total) * 100}%`;
    ruler.append(t);
  }
  box.append(el("span", "lane-name"), ruler);
  for (const name of order) {
    const track = lay.tracks.find(t => t.track === name) || { clips: [] };
    const lane = el("div", name === "A2" ? "lane sound" : "lane");
    for (const c of track.clips) {
      const what = data.conflicts.find(x => x.item === c.item)?.what;
      const b = el("div", ids.has(c.item) ? "clip disputed" : "clip");
      b.style.left = `${(c.start / total) * 100}%`;
      b.style.width = `${(c.dur / total) * 100}%`;
      b.title = `${c.name} · ${c.start.toFixed(2)}–${(c.start + c.dur).toFixed(2)} s`;
      b.append(el("span", null, c.name));
      if (what && tab === "merge") b.dataset.state = picks[what] ? "decided" : "open";
      lane.append(b);
    }
    if (!track.clips.length && name === "A2") lane.append(el("span", "empty", "no music"));
    box.append(el("span", "lane-name", name), lane);
  }
  const v = tab === "merge" ? null : data.versions[tab];
  $("#caption").textContent = tab === "merge"
    ? "The merge as you have decided it so far. Outlined clips are in conflict."
    : `${v.message} · version ${v.version}${v.agent ? " · saved on an agent branch" : ""}`;
}

$("#reset").addEventListener("click", () => {
  picks = {};
  renderConflicts();
  selectTab("merge", false);
  request++;
  player.pause();
  player.removeAttribute("src");
  player.load();
  $("#now").textContent = "Your merge";
});

fetch("demo.json?v=1796930301")
  .then(r => r.json())
  .then(d => {
    data = d;
    picks = {};
    renderConflicts();
    renderTabs();
    renderTimeline();
  })
  .catch(() => { $("#result").textContent = "The merge data could not load."; });
