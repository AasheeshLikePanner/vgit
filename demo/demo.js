// The prepared merge, laid out like vgit's review UI. Everything shown comes
// from demo.json, which scripts/realmedia/conflictdemo.py writes from what
// vgit stored and rendered.
const $ = s => document.querySelector(s);
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const btn = (cls, text) => { const b = el("button", cls, text); b.type = "button"; return b; };
const pill = (cls, text) => el("span", `pill ${cls}`, text);
// Branch names differ at both ends (agent/…/pass-2): keep both, cut the middle.
const mid = (s, n = 34) => (s.length <= n ? s : `${s.slice(0, Math.ceil(n * 0.45))}…${s.slice(s.length - Math.floor(n * 0.45))}`);
const named = (tag, cls, full, n) => { const e = el(tag, cls, mid(full, n)); if (e.textContent !== full) e.title = full; return e; };
const NS = "http://www.w3.org/2000/svg";
const svg = (tag, attrs) => { const e = document.createElementNS(NS, tag); for (const k in attrs) e.setAttribute(k, attrs[k]); return e; };

let D, view = "merge", picks = {}, committed = false, total = 1, sequenceEnd = 0, compare = 0;
const RATE = 24;
const HEADLINE = {
  Trim: "Shot 2 · both moved its start",
  Title: "Lower third · both replaced the graphic",
  Music: "Music · lowered on one side, removed on the other",
  Grade: "Shot 3 · both changed the grade",
};
// which clip each conflict is about, in the editor's words
const CLIP = { Trim: "Shot 2", Title: "Lower third", Music: "Music", Grade: "Shot 3" };
const EDITOR = { main: "Editor", agent: "Agent" };

// ---- what each view is -----------------------------------------------------
const key = (over = {}) => D.conflicts.map(c => ((over[c.what] ?? picks[c.what]) === "agent" ? "a" : "m")).join("");
const fileOf = v => (v === "merge" ? `choose-${key()}` : v);
const layoutOf = v => (v === "merge" ? D.combos[key()] : D.versions[v]);
const lenOf = lay => lay.tracks.reduce((end, track) =>
  track.clips.reduce((last, c) => Math.max(last, c.start + c.dur), end), 0);
const decided = () => D.conflicts.filter(c => picks[c.what]).length;
const sideIn = (what, v) => (v === "base" ? "base" : v === "editor" ? "main" : v === "agent" ? "agent" : picks[what] || "main");

// ---- viewer: two videos, so switching versions never flashes black -------
const vids = [$("#va"), $("#vb")];
let front = vids[0];
vids[1].dataset.back = "";
let loadToken = 0;

async function show(file, t, play) {
  const id = ++loadToken;
  const url = `media/${file}.mp4`;
  if (front.dataset.file === file) {
    front.currentTime = t;
    if (play) front.play().catch(() => {});
    return id;
  }
  const back = vids.find(v => v !== front);
  back.dataset.file = file;
  // a new src resets the element to 0 a moment later: wait for the new file's
  // metadata, never trust readyState left over from the previous one
  const ready = new Promise(r => back.addEventListener("loadedmetadata", r, { once: true }));
  back.src = url;
  await ready;
  if (id !== loadToken) return 0;
  back.currentTime = Math.min(t, back.duration - 1 / RATE);
  await new Promise(r => back.addEventListener("seeked", r, { once: true }));
  if (id !== loadToken) return 0;
  const wasPlaying = !front.paused;
  front.pause();
  delete back.dataset.back;
  front.dataset.back = "";
  front = back;
  if (play || wasPlaying) front.play().catch(() => {});
  return id;
}

let tagTimer;
function setTag(text, side, immediate = false) {
  const tag = $("#tag");
  clearTimeout(tagTimer);
  const update = () => {
    tag.textContent = text;
    side ? (tag.dataset.side = side) : delete tag.dataset.side;
    tag.classList.remove("swap");
  };
  if (immediate || tag.textContent === text) update();
  else {
    tag.classList.add("swap");
    tagTimer = setTimeout(update, 100);
  }
}

function viewLabel(v) {
  if (v === "merge") return committed ? "Merged" : "Your merge";
  if (v === "base") return "Before both";
  const x = D.versions[v];
  return `${x.branch} · ${x.author}`;
}

// Switch what is on screen, keeping the playhead where it is.
async function open(v, { play = false, at } = {}) {
  endCompare(false);
  compare++;
  view = v;
  const t = at ?? front.currentTime ?? 0;
  renderHistory();
  renderHeader();
  renderDetail();
  renderTimeline();
  setTag(viewLabel(v), v === "editor" ? "main" : v === "agent" ? "agent" : null);
  $("#viewing").textContent = v === "merge" ? `merge ${key().split("").join(" ")}` : `version ${D.versions[v].version}`;
  await show(fileOf(v), Math.min(t, lenOf(layoutOf(v)) - 1 / RATE), play);
}

// The same moment on each side: editor's, then the agent's.
function momentOf(what, lay) {
  const v1 = lay.tracks.find(t => t.track === "V1").clips;
  if (what === "Trim") return Math.max(0, v1[1].start - 0.8);
  if (what === "Grade") return Math.max(0, v1[2].start - 0.6);
  return what === "Title" ? 0 : 0.4;
}
// ---- compare: keep both edits ready and play only the one on screen ---------
let cmp = null;

function waitForMedia(video, event, start) {
  return new Promise((resolve, reject) => {
    const finish = error => {
      clearTimeout(timer);
      video.removeEventListener(event, ready);
      video.removeEventListener("error", failed);
      error ? reject(error) : resolve();
    };
    const ready = () => finish();
    const failed = () => finish(new Error("Preview could not load."));
    const timer = setTimeout(() => finish(new Error("Preview took too long to load.")), 4000);
    video.addEventListener(event, ready, { once: true });
    video.addEventListener("error", failed, { once: true });
    start();
  });
}

function cueCompare(video, time) {
  const target = Math.max(0, Math.min(time, video.duration - 1 / RATE));
  if (!video.seeking && Math.abs(video.currentTime - target) < 0.5 / RATE) return;
  return waitForMedia(video, "seeked", () => { video.currentTime = target; });
}

function playCompare(video) {
  video.play().catch(error => {
    if (cmp && front === video && error.name !== "AbortError") toast("Press Play to start the preview.");
  });
}

async function compareBoth(c) {
  const timelineFocus = document.activeElement?.matches(".clip.openable:focus-visible");
  endCompare(false);
  const run = ++compare;
  loadToken++; // cancel any half-finished version switch
  const keys = { main: key({ [c.what]: "main" }), agent: key({ [c.what]: "agent" }) };
  const clip = side => D.combos[keys[side]].tracks.flatMap(track => track.clips).find(item => item.item === c.item);
  const mainClip = clip("main");
  const agentClip = clip("agent");
  const mainRange = mainClip ?? agentClip;
  const agentRange = agentClip ?? mainClip;
  const at = { main: mainRange.start, agent: agentRange.start };
  const span = { main: mainRange.dur, agent: agentRange.dur };
  const [vm, vg] = vids;
  const ear = picks[c.what] ?? "main";
  vids.forEach(v => v.pause());
  try {
    await Promise.all([["main", vm], ["agent", vg]].map(async ([side, video]) => {
      const file = `choose-${keys[side]}`;
      if (video.dataset.file !== file || video.readyState < HTMLMediaElement.HAVE_METADATA) {
        video.dataset.file = file;
        await waitForMedia(video, "loadedmetadata", () => { video.src = `media/${file}.mp4`; });
      }
      if (run === compare && side === ear) await cueCompare(video, at[side]);
    }));
  } catch (error) {
    if (run === compare) {
      toast(error.message);
      show(fileOf(view), momentOf(c.what, layoutOf(view)), false);
    }
    return;
  }
  if (run !== compare) return;
  cmp = { c, at, keys, span, ear, vm, vg, switchID: 0 };
  vm.dataset.role = "main";
  vg.dataset.role = "agent";
  delete vm.dataset.back;
  delete vg.dataset.back;
  $(".screen").dataset.compare = "";
  $("#wipe").hidden = false;
  showCompareSide(cmp.ear);
  renderDetail();
  renderTimeline();
  if (timelineFocus) $(`#tracks .clip.choose.${cmp.ear}`)?.focus({ preventScroll: true });
  playCompare(front);
}

async function setEar(side) {
  if (!cmp) return;
  const session = cmp;
  const id = ++session.switchID;
  if (side === session.ear) return;
  const previous = front;
  const next = side === "main" ? session.vm : session.vg;
  const offset = Math.max(0, Math.min(session.span[side], previous.currentTime - session.at[session.ear]));
  try {
    await cueCompare(next, session.at[side] + offset);
  } catch (error) {
    if (cmp === session && id === session.switchID) toast(error.message);
    return;
  }
  if (cmp !== session || id !== session.switchID) return;
  const playing = !previous.paused;
  previous.pause();
  showCompareSide(side);
  renderTimeline();
  if (playing && offset < session.span[side]) playCompare(next);
}

function showCompareSide(side) {
  cmp.ear = side;
  front = side === "main" ? cmp.vm : cmp.vg;
  cmp.vm.muted = side !== "main";
  cmp.vg.muted = side !== "agent";
  cmp.vm.toggleAttribute("data-active", side === "main");
  cmp.vg.toggleAttribute("data-active", side === "agent");
  setTag(side === "main" ? "main · editor" : mid(D.agent_branch, 30), side, true);
  $("#tag").hidden = false;
  $("#wipe").dataset.ear = side;
  document.querySelectorAll("#wipe .ear button").forEach(b => b.setAttribute("aria-pressed", String(b.dataset.ear === side)));
  document.querySelectorAll(".clip.choose").forEach(h => h.toggleAttribute("data-hearing", h.classList.contains(side)));
  const card = document.querySelector(`.card[data-what="${cmp.c.what}"]`);
  if (card) card.dataset.playing = side;
}

// Leave compare; reshow puts what is being reviewed back on screen, at the moment.
function endCompare(reshow = true) {
  if (!cmp) return;
  const { c } = cmp;
  cmp = null;
  vids.forEach(v => { v.pause(); v.muted = false; delete v.dataset.role; v.removeAttribute("data-active"); });
  vids.forEach(v => v.toggleAttribute("data-back", v !== front));
  delete $(".screen").dataset.compare;
  $("#wipe").hidden = true;
  setTag(viewLabel(view), null);
  document.querySelectorAll(".card[data-playing]").forEach(cd => delete cd.dataset.playing);
  if (reshow) {
    compare++;
    renderDetail();
    renderTimeline();
    show(fileOf(view), momentOf(c.what, layoutOf(view)), false);
  }
}

function decide(c, side) {
  endCompare(false);
  picks[c.what] = side;
  committed = false;
  open("merge", { play: true, at: momentOf(c.what, D.combos[key()]) });
}

// ---- history: the branches as lanes ---------------------------------------
function renderHistory() {
  const rows = [
    { v: "merge", lane: 0, msg: `Merge ${D.agent_branch}`, who: "editor", hash: committed ? D.combos[key()].version : D.merge },
    { v: "editor", lane: 0, ...D.versions.editor },
    { v: "agent", lane: 1, ...D.versions.agent },
    { v: "base", lane: 0, ...D.versions.base },
  ];
  const list = $("#commits");
  list.replaceChildren();
  const H = 54, X = [18, 34], y = i => i * H + H / 2;
  const g = svg("svg", { class: "graph", viewBox: `0 0 44 ${H * rows.length}`, preserveAspectRatio: "none", "aria-hidden": "true" });
  const main = "#8a8a8e", agent = "#8f82ff";
  g.append(
    svg("path", { d: `M${X[0]} ${y(0)} V${y(3)}`, stroke: main, "stroke-width": 1.5, fill: "none" }),
    svg("path", { d: `M${X[0]} ${y(3)} C${X[0]} ${y(3) - 20} ${X[1]} ${y(3) - 14} ${X[1]} ${y(2) + 10} V${y(2)} V${y(1)} C${X[1]} ${y(0) + 16} ${X[0]} ${y(0) + 22} ${X[0]} ${y(0)}`, stroke: agent, "stroke-width": 1.5, fill: "none" }),
  );
  rows.forEach((r, i) => {
    const cur = view === r.v;
    const color = r.lane ? agent : r.v === "merge" && !committed ? "#ff5c5c" : "#e6e6e6";
    g.append(svg("circle", { cx: X[r.lane], cy: y(i), r: cur ? 5 : 4, fill: r.v === "merge" && !committed ? "#0e0e0f" : color, stroke: color, "stroke-width": 1.5 }));
    const li = el("li");
    li.tabIndex = 0;
    li.setAttribute("aria-current", String(cur));
    const msg = el("div", "msg");
    const m = el("span", null, r.msg ?? r.message);
    m.title = m.textContent;
    msg.append(m);
    if (r.v === "merge") msg.append(committed ? pill("chip-good", "committed") : pill("chip-bad", `${D.conflicts.length - decided()} to decide`));
    if (r.agent) msg.append(pill("chip-agent", "agent"));
    const meta = el("div", "meta");
    meta.append(el("span", null, `${r.who ?? r.author} · ${String(r.hash ?? r.version).slice(0, 10)}`));
    if (r.v === "merge") meta.append(pill("chip-ref", "main"));
    if (r.v === "agent") { const p = pill("chip-ref", mid(D.agent_branch, 26)); p.title = D.agent_branch; meta.append(p); }
    li.append(msg, meta);
    const go = () => open(r.v);
    li.addEventListener("click", go);
    li.addEventListener("keydown", e => { if (e.key === "Enter") go(); });
    list.append(li);
  });
  list.prepend(g);
}

// ---- header: what you are looking at, and the one thing to do there --------
const AGENT_COLOR = "#8f82ff";
const branchOf = v => (v === "agent" ? D.agent_branch : v === "base" ? null : "main");
function renderHeader() {
  const left = D.conflicts.length - decided();
  const merged = D.combos[key()].version;
  const v = D.versions[view];
  const b = branchOf(view);
  $("#refName").textContent = b ? mid(b, 28) : "shared cut";
  $("#refBtn").title = b ?? "Shared cut";
  $("#refDot").style.background = view === "agent" ? AGENT_COLOR : "#e6e6e6";
  $("#subtitle").textContent =
    view === "merge" ? (committed ? `merged · version ${merged}` : `merging ${mid(D.agent_branch, 26)} · ${left ? `${left} of ${D.conflicts.length} to decide` : "ready to commit"}`)
      : view === "base" ? `the cut both started from · version ${v.version}`
        : `${v.author} · version ${v.version}${view === "editor" && committed ? " · before the merge" : ""}`;
  const a = $("#action");
  // one action per view: commit while merging, start over after, back to the merge elsewhere
  a.className = view === "merge" && !committed ? "primary" : "";
  a.textContent = view !== "merge" ? (committed ? "Open the merged cut" : "Back to the merge") : committed ? "Start over" : "Commit merge";
  // the rail follows the branch you are on
  document.querySelectorAll("#branches li").forEach(li => li.setAttribute("aria-current", String(li.dataset.branch === b)));
  const mainSmall = document.querySelector('#branches li[data-branch="main"] small');
  if (mainSmall) mainSmall.textContent = `${committed ? "editor" : D.versions.editor.author} · ${(committed ? merged : D.versions.editor.version).slice(0, 7)}${committed ? " · merged" : ""}`;
}

// ---- the switcher: branches and versions in one menu -------------------------
function renderMenu() {
  const menu = $("#refMenu");
  menu.replaceChildren();
  const item = (label, sub, dot, v, chip, isBranch = false) => {
    const b = btn("item", "");
    b.setAttribute("role", "menuitemradio");
    b.setAttribute("aria-checked", String(view === v));
    const d = el("span", "dot");
    d.style.background = dot;
    const text = el("span", "text");
    // branch names keep both ends; messages read from the start
    const l = isBranch ? named("span", "label", label, 40) : el("span", "label", label);
    if (!isBranch) l.title = label;
    if (chip) l.append(chip);
    text.append(l, el("span", "sub", sub));
    b.append(d, text);
    b.addEventListener("click", () => { menu.hidePopover(); open(v); });
    menu.append(b);
  };
  menu.append(el("p", "group", "Branches"));
  item("main", committed ? `merged · ${D.combos[key()].version.slice(0, 7)}` : `${D.versions.editor.author} · ${D.versions.editor.version.slice(0, 7)}`, "#e6e6e6", committed ? "merge" : "editor", null, true);
  item(D.agent_branch, `${D.versions.agent.author} · ${D.versions.agent.version.slice(0, 7)}`, AGENT_COLOR, "agent", pill("chip-agent", "agent"), true);
  menu.append(el("p", "group", "Versions"));
  item(committed ? `Merge ${D.agent_branch}` : "Your merge, in progress", committed ? `on main · ${D.combos[key()].version.slice(0, 7)}` : `${D.conflicts.length - decided()} of ${D.conflicts.length} to decide`, committed ? "#e6e6e6" : "#ff5c5c", "merge");
  item(D.versions.editor.message, `main · ${D.versions.editor.version.slice(0, 7)}`, "#e6e6e6", "editor");
  item(D.versions.agent.message, `${mid(D.agent_branch, 24)} · ${D.versions.agent.version.slice(0, 7)}`, AGENT_COLOR, "agent");
  item(D.versions.base.message, `shared · ${D.versions.base.version.slice(0, 7)}`, "#8a8a8e", "base");
}

// ---- the panel under the history ------------------------------------------
function renderDetail() {
  const box = $("#detail");
  box.replaceChildren();
  if (view !== "merge") {
    const v = D.versions[view];
    const h = el("h3", "clamp", v.message);
    h.title = v.message;
    box.append(h, el("p", "sub mono", `${v.author} · ${mid(v.branch, 40)} · ${v.version}`));
    if (view === "base") {
      box.append(el("p", "section", "The cut both versions started from."));
    } else {
      box.append(el("p", "section", "What changed since the shared cut"));
      const ul = el("ul", "changes");
      for (const c of D.conflicts) {
        const li = el("li");
        li.append(el("span", "clipname", CLIP[c.what]), el("span", null, c.sides[view === "editor" ? "main" : "agent"]));
        ul.append(li);
      }
      box.append(ul);
    }
    const back = btn("ghost", "← Back to the merge");
    back.style.marginTop = "12px";
    back.addEventListener("click", () => open("merge"));
    box.append(back);
    return;
  }
  const left = D.conflicts.length - decided();
  const h = el("h3", "clamp", `Merge ${D.agent_branch} into main`);
  h.title = h.textContent;
  box.append(h, el("p", "sub mono", committed ? `editor · version ${D.combos[key()].version} · on main` : `editor · ${D.merge} · not saved yet`));
  const call = el("p", left ? "callout" : "callout done");
  const b = el("b", null, committed ? "Committed." : left ? `${left} decision${left > 1 ? "s" : ""} to make.` : "Every conflict is decided.");
  call.append(b, document.createTextNode(committed ? ` main now points at version ${D.combos[key()].version}, the cut playing above. The editor’s and the agent’s versions stay in the history.`
    : left ? " Until you choose, the cut plays main’s side of each. Click a red clip in the timeline or Compare to switch between the two edits."
      : " Commit to save this cut as a version of main."));
  box.append(call);
  const cards = el("div", "cards");
  for (const c of D.conflicts) {
    const card = el("article", picks[c.what] ? "card decided" : "card");
    const head = el("div", "head");
    if (picks[c.what]) {
      head.append(pill("chip-good", picks[c.what] === "main" ? "kept main" : "took agent’s"), el("b", null, HEADLINE[c.what]));
      if (!committed) {
        const undo = btn("ghost undo", "Change");
        undo.addEventListener("click", () => { delete picks[c.what]; open("merge", { at: momentOf(c.what, D.combos[key()]) }); });
        head.append(undo);
      }
      card.append(head);
      cards.append(card);
      continue;
    }
    head.append(el("span", "cdot"), el("b", null, HEADLINE[c.what]));
    // the two sides as options; while comparing, the one you hear is lit
    const dl = el("div", "opts");
    const by = c.what === "Grade" ? "drawn by the editing app" : null;
    for (const side of ["main", "agent"]) {
      const o = el("div", `opt ${side}`);
      o.dataset.side = side;
      const who = el("span", "who");
      who.append(named("code", null, side === "main" ? "main" : D.agent_branch, 30));
      if (side === "agent") who.append(pill("chip-agent", "agent"));
      const val = el("span", "val", c.sides[side]);
      if (by) val.append(el("span", "by", ` · ${by}`));
      const now = el("span", "now");
      now.append(el("i"), el("i"), el("i"), document.createTextNode("Playing"));
      o.append(el("span", "dot"), who, now, val);
      o.title = "While comparing, click to switch to this version";
      o.addEventListener("click", () => { if (cmp?.c.what === c.what) setEar(side); });
      dl.append(o);
    }
    const before = el("p", "before-both");
    before.append(el("span", null, "Before both: "), document.createTextNode(c.sides.base));
    const acts = el("div", "acts");
    card.dataset.what = c.what;
    const comparing = cmp?.c.what === c.what;
    const cb = btn("play-both", "");
    cb.append(svg("svg", { viewBox: "0 0 16 16", "aria-hidden": "true" }));
    cb.firstChild.append(svg("path", { d: "M8 2v12M2.5 4h4v8h-4zM9.5 4h4v8h-4z", fill: "none", stroke: "currentColor", "stroke-width": "1.4", "stroke-linejoin": "round" }));
    cb.append(el("span", "label", comparing ? "Stop comparing" : "Compare"));
    cb.addEventListener("click", () => (cmp?.c.what === c.what ? endCompare() : compareBoth(c)));
    if (comparing) card.dataset.playing = cmp.ear;
    const keep = btn("primary", "Keep main");
    keep.addEventListener("click", () => decide(c, "main"));
    const take = btn("", "Take agent’s");
    take.addEventListener("click", () => decide(c, "agent"));
    acts.append(cb, keep, take);
    card.append(head, dl, before, acts);
    // explain once, on the first decision still open
    if (!cards.querySelector(".hint")) card.append(el("p", "hint", "Switch between the editor and agent with 1 and 2, or click the picture. Then keep the edit you want."));
    cards.append(card);
  }
  box.append(cards);
}

// ---- timeline ---------------------------------------------------------------
// The timeline shows the merge as it plays. A conflict opens a second lane
// under the track so either version can be kept or revisited.
const TRACKS = [["V2", "title", "Titles"], ["V1", "video", "Video"], ["A2", "audio", "Music"]];
function renderTimeline() {
  const main = cmp ? D.combos[cmp.keys.main] : layoutOf(view);
  const agent = cmp ? D.combos[cmp.keys.agent] : null;
  const activeSide = cmp?.ear;
  const active = activeSide === "agent" ? agent : main;
  sequenceEnd = lenOf(active);
  const width = Math.max(lenOf(main), agent ? lenOf(agent) : 0, 1 / RATE);
  if (total !== width) {
    total = width;
    renderRuler();
  }
  const tracks = $("#tracks");
  const heads = $("#heads");
  tracks.replaceChildren();
  heads.replaceChildren();
  const pct = s => `${(s / total) * 100}%`;
  const merging = view === "merge" && !committed;
  const activate = (box, action) => {
    box.tabIndex = 0;
    box.setAttribute("role", "button");
    box.addEventListener("pointerdown", e => e.stopPropagation());
    box.addEventListener("click", action);
    box.addEventListener("keydown", e => {
      if (e.key !== "Enter" && e.key !== " ") return;
      e.preventDefault();
      e.stopPropagation();
      action();
    });
  };

  const clipBox = (c, kind, file, fileLen, side) => {
    const box = el("div", `clip ${kind === "video" ? "" : kind}`);
    box.style.left = pct(c.start);
    box.style.width = pct(c.dur);
    box.title = `${c.name} · ${c.start.toFixed(2)}–${(c.start + c.dur).toFixed(2)} s`;
    if (kind === "video") {
      box.style.backgroundImage = `url(media/${file}.jpg)`;
      box.style.backgroundSize = `${(fileLen / c.dur) * 100}% 100%`;
      box.style.backgroundPosition = `${fileLen > c.dur ? (c.start / (fileLen - c.dur)) * 100 : 0}% 0`;
    }
    let label = c.name;
    if (kind === "title") label = D.conflicts.find(x => x.what === "Title").sides[side].replace(/[“”]/g, "");
    if (kind === "audio") {
      const gain = side === "base" ? D.music_gain.base : D.music_gain.editor;
      box.append(wave(D.music_peaks, Math.pow(10, (gain - D.music_gain.base) / 20)));
    }
    box.append(el("span", "label", label));
    return box;
  };
  const choosable = (box, c, side) => {
    box.classList.add("choose", side);
    box.setAttribute("aria-label", `Keep ${EDITOR[side]}’s edit: ${c.sides[side]}`);
    box.removeAttribute("title");
    if (cmp?.ear === side) box.dataset.hearing = "";
    const kept = picks[c.what] === side;
    box.setAttribute("aria-pressed", String(kept));
    box.append(el("span", `badge side-${side}${kept ? " is-kept" : ""}`, kept ? `✓ ${EDITOR[side]}` : EDITOR[side]));
    activate(box, () => {
      decide(c, side);
      $(`.openable[data-conflict="${c.what}"]`)?.focus({ preventScroll: true });
    });
  };
  const openable = (box, conflict) => {
    const { what } = conflict;
    const kept = picks[what];
    box.classList.add("openable");
    box.dataset.conflict = what;
    box.dataset.state = kept ? "decided" : "open";
    if (kept) box.dataset.kept = kept;
    box.setAttribute("aria-expanded", "false");
    box.setAttribute("aria-label", kept ? `${CLIP[what]}. ${EDITOR[kept]}’s edit kept. Change choice` : `${CLIP[what]}. Compare edits`);
    // no words on the clip: an undecided clip is drawn as a stack of two (its
    // shadow is the other version); a decided one carries a check in its side's colour
    if (kept) {
      const check = el("span", "kept-check");
      check.setAttribute("aria-hidden", "true");
      box.append(check);
    }
    box.title = kept ? `${EDITOR[kept]}’s edit kept · click to change` : "Two versions · click to compare";
    activate(box, () => compareBoth(conflict));
  };
  const removedClip = c => {
    const box = el("div", "clip removed");
    box.style.left = pct(c.start);
    box.style.width = pct(c.dur);
    box.append(el("span", "label", "Music removed"));
    return box;
  };

  for (const [name, kind, label] of TRACKS) {
    const row = el("div", `track ${name.toLowerCase()}`);
    const head = el("div", `head ${name.toLowerCase()}`);
    const clipsOn = layout => layout?.tracks.find(t => t.track === name)?.clips ?? [];
    const mainClips = clipsOn(main);
    const agentClips = clipsOn(agent);
    const comparedTrack = cmp && [...mainClips, ...agentClips].some(c => c.item === cmp.c.item);
    const sideOnTrack = comparedTrack ? "main" : activeSide;
    head.append(el("b", null, name), el("span", null, comparedTrack ? EDITOR.main : label));
    const lay = comparedTrack ? main : active;
    const clips = clipsOn(lay);
    const file = cmp ? `choose-${cmp.keys[sideOnTrack]}` : fileOf(view);
    const fileLen = lenOf(lay);
    for (const c of clips) {
      const what = D.conflicts.find(x => x.item === c.item)?.what;
      const conflict = what && D.conflicts.find(x => x.what === what);
      const side = kind === "title" ? (cmp?.c.what === "Title" ? "main" : sideIn("Title", view)) : kind === "audio" ? (cmp?.c.what === "Music" ? "main" : sideIn("Music", view)) : null;
      const box = clipBox(c, kind, file, fileLen, side);
      if (what && merging) {
        if (cmp?.c.what === what) choosable(box, conflict, "main");
        else openable(box, conflict);
      }
      row.append(box);
    }
    if (!clips.length && kind === "audio") {
      if (merging && picks.Music === "agent") {
        const music = D.conflicts.find(c => c.what === "Music");
        const original = D.combos[key({ Music: "main" })].tracks.find(t => t.track === name).clips.find(c => c.item === music.item);
        const box = removedClip(original);
        openable(box, music);
        row.append(box);
      } else row.append(el("span", "gone", "No music in this version"));
    }
    tracks.append(row);
    heads.append(head);

    // Expand only the disputed clip, at its position in the alternate cut.
    if (!comparedTrack) continue;
    const alt = el("div", `track alt ${name.toLowerCase()}`);
    const altHead = el("div", `head alt ${name.toLowerCase()}`);
    altHead.append(el("b", null, "↳"), el("span", null, EDITOR.agent));
    const alternate = agentClips.find(c => c.item === cmp.c.item);
    if (alternate) {
      const box = clipBox(alternate, kind, `choose-${cmp.keys.agent}`, lenOf(agent), "agent");
      choosable(box, cmp.c, "agent");
      alt.append(box);
    } else {
      const mc = mainClips.find(c => c.item === cmp.c.item);
      const gone = removedClip(mc);
      choosable(gone, cmp.c, "agent");
      alt.append(gone);
    }
    tracks.append(alt);
    heads.append(altHead);
  }
}

function wave(peaks, amp) {
  const w = peaks.length, h = 20, top0 = Math.max(...peaks);
  const s = svg("svg", { viewBox: `0 0 ${w} ${h}`, preserveAspectRatio: "none", "aria-hidden": "true" });
  let top = `M0 ${h / 2}`, bottom = "";
  peaks.forEach((p, i) => {
    const a = Math.max(0.04, (p / top0) * amp) * (h / 2);
    top += ` L${i} ${h / 2 - a}`;
    bottom = ` L${i} ${h / 2 + a}` + bottom;
  });
  s.append(svg("path", { d: `${top}${bottom.replace(/^ L/, " L")} Z` }));
  return s;
}

function renderRuler() {
  const ruler = $("#ruler");
  ruler.replaceChildren();
  for (let s = 0; s <= total + 1e-6; s += 0.5) {
    const tick = el("i", Number.isInteger(s) ? "major" : "");
    tick.style.left = `${(s / total) * 100}%`;
    ruler.append(tick);
    if (Number.isInteger(s) && s % 2 === 0 && s < total - 0.6) {
      const lab = el("span", null, `00:${String(s).padStart(2, "0")}`);
      lab.style.left = `${(s / total) * 100}%`;
      ruler.append(lab);
    }
  }
}

function renderStatic() {
  const branches = $("#branches");
  for (const [name, v] of [["main", D.versions.editor], [D.agent_branch, D.versions.agent]]) {
    const li = el("li");
    li.dataset.branch = name;
    li.tabIndex = 0;
    const go = () => open(name === "main" ? (committed ? "merge" : "editor") : "agent");
    li.addEventListener("click", go);
    li.addEventListener("keydown", e => { if (e.key === "Enter") go(); });
    const n = el("span", "name");
    const dot = el("span", "dot");
    dot.style.background = v.agent ? "#8f82ff" : "#e6e6e6";
    n.append(dot, named("code", null, name, 24));
    if (v.agent) n.append(pill("chip-agent", "agent"));
    const who = el("small", null, `${v.author} · ${v.version.slice(0, 7)}`);
    who.title = who.textContent;
    li.append(n, who);
    branches.append(li);
  }
}

// ---- clock, playhead, scrubbing, keys ---------------------------------------
const tc = t => {
  const f = Math.round(t * RATE);
  const p = n => String(n).padStart(2, "0");
  return `00:${p(Math.floor(f / RATE / 60))}:${p(Math.floor(f / RATE) % 60)}:${p(f % RATE)}`;
};
function tick() {
  const t = front.ended ? sequenceEnd : Math.min(front.currentTime || 0, sequenceEnd);
  if (cmp && !front.paused && t >= cmp.at[cmp.ear] + cmp.span[cmp.ear]) front.pause();
  $("#playhead").style.left = `${(t / total) * 100}%`;
  $("#time").textContent = tc(t);
  $("#dur").textContent = `/ ${tc(sequenceEnd)}`;
  document.body.toggleAttribute("data-playing", !front.paused && !front.ended);
  requestAnimationFrame(tick);
}

function seekTimeline(t) {
  if (cmp) cmp.switchID++;
  else compare++;
  const end = Math.min(sequenceEnd, front.duration);
  if (Number.isFinite(end)) front.currentTime = Math.max(0, Math.min(t, end - 1 / RATE));
}

function seekFrom(e) {
  const r = $("#lanes").getBoundingClientRect();
  const t = Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * total;
  seekTimeline(t);
}
$("#lanes").addEventListener("pointerdown", e => {
  if (e.button !== 0) return;
  $("#lanes").setPointerCapture(e.pointerId);
  seekFrom(e);
  const move = ev => seekFrom(ev);
  const up = () => $("#lanes").removeEventListener("pointermove", move);
  $("#lanes").addEventListener("pointermove", move);
  $("#lanes").addEventListener("lostpointercapture", up, { once: true });
});

const toggle = () => {
  if (cmp) {
    if (!front.paused) front.pause();
    else {
      const start = cmp.at[cmp.ear];
      if (front.ended || front.currentTime < start || front.currentTime >= start + cmp.span[cmp.ear] - 0.5 / RATE) {
        front.currentTime = start;
      }
      playCompare(front);
    }
    return;
  }
  compare++;
  front.paused || front.ended ? front.play().catch(() => {}) : front.pause();
};
const step = n => { front.pause(); seekTimeline(front.currentTime + n / RATE); };
$("#playBtn").addEventListener("click", toggle);
$("#prev").addEventListener("click", () => step(-1));
$("#next").addEventListener("click", () => step(1));
document.addEventListener("keydown", e => {
  const inControl = e.target instanceof Element && e.target.closest("button, input, a, li");
  if (inControl && !["ArrowLeft", "ArrowRight", "Escape", "1", "2"].includes(e.key)) return;
  if (e.key === " ") { e.preventDefault(); toggle(); }
  if (e.key === "Escape" && cmp) endCompare();
  if (cmp && (e.key === "1" || e.key === "2")) setEar(e.key === "1" ? "main" : "agent");
  if (e.key === "ArrowLeft") { e.preventDefault(); step(e.shiftKey ? -RATE : -1); }
  if (e.key === "ArrowRight") { e.preventDefault(); step(e.shiftKey ? RATE : 1); }
});
function toast(text) {
  const t = $("#toast");
  t.textContent = text;
  t.dataset.on = "";
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => delete t.dataset.on, 3600);
}
function startOver() {
  picks = {};
  committed = false;
  renderMenu();
  open("merge", { at: 0 });
}
$("#action").addEventListener("click", () => {
  if (view !== "merge") return open("merge");
  if (committed) return startOver();
  const left = D.conflicts.length - decided();
  if (left) {
    const first = [...document.querySelectorAll(".card:not(.decided)")][0];
    first?.scrollIntoView({ block: "nearest", behavior: "smooth" });
    toast(`Decide ${left} more conflict${left > 1 ? "s" : ""} first`);
    return;
  }
  committed = true;
  renderMenu();
  open("merge", { play: true, at: 0 });
  toast(`Saved on main as version ${D.combos[key()].version}`);
});
$("#aboutBtn").addEventListener("click", () => $("#about").showModal());
{
  // while comparing, a click on the picture flips to the other version
  $(".screen").addEventListener("click", e => {
    if (!cmp || e.target.closest("button")) return;
    setEar(cmp.ear === "main" ? "agent" : "main");
  });
  document.querySelectorAll("#wipe .ear button").forEach(b => b.addEventListener("click", () => setEar(b.dataset.ear)));
  $("#cmpDone").addEventListener("click", () => endCompare());
}
const menu = $("#refMenu");
menu.addEventListener("beforetoggle", e => {
  const opening = e.newState === "open";
  $("#refBtn").setAttribute("aria-expanded", String(opening));
  if (!opening) return;
  renderMenu();
  const r = $("#refBtn").getBoundingClientRect();
  menu.style.top = `${r.bottom + 6}px`;
  menu.style.left = `${Math.min(r.left, innerWidth - 336)}px`;
});
menu.addEventListener("toggle", e => { if (e.newState === "open") menu.querySelector('[aria-checked="true"]')?.focus(); });
menu.addEventListener("keydown", e => {
  if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
  e.preventDefault();
  const items = [...menu.querySelectorAll(".item")];
  const i = items.indexOf(document.activeElement);
  items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length].focus();
});

// The worst-case fixture is available by URL on localhost.
const local = ["localhost", "127.0.0.1"].includes(location.hostname);
const worst = local && new URLSearchParams(location.search).get("data") === "worst";
fetch(worst ? "demo.worst.json" : "demo.json?v=4e65d0db")
  .then(r => r.json())
  .then(d => {
    D = d;
    renderStatic();
    renderMenu();
    open("merge", { at: 0 });
    requestAnimationFrame(tick);
  })
  .catch(() => { $("#detail").textContent = "The merge data could not load."; });
