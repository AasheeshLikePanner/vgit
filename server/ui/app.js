// vgit review UI: pick a branch and a version, play it, see and play what
// changed, merge, and decide conflicts. No build step, no dependencies.

const $ = (s) => document.querySelector(s);
const state = {
  branches: {}, labels: {}, branch: null, log: [], commit: null,
  tl: null, rate: 24, diff: null, changed: new Set(), sig: "",
};

// ---------- helpers ----------

function el(tag, props = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k === "class") e.className = v;
    else if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null && v !== false) e.setAttribute(k, v === true ? "" : v);
  }
  for (const k of kids.flat()) if (k != null) e.append(k); // strings become text: names from files are never HTML
  return e;
}

async function api(path, body) {
  const r = await fetch(path, body === undefined ? {} : {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
  });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(j.error || r.statusText), { status: r.status });
  return j;
}

const rat = (v) => {
  if (typeof v === "number") return v;
  const [n, d] = String(v ?? 0).split("/");
  return d ? Number(n) / Number(d) : Number(n);
};

function tc(sec, rate = state.rate) {
  const fps = Math.round(rate) || 24;
  let f = Math.floor(sec * rate + 1e-6);
  const ff = f % fps; f = Math.floor(f / fps);
  const p = (n) => String(n).padStart(2, "0");
  return `${p(Math.floor(f / 3600))}:${p(Math.floor(f / 60) % 60)}:${p(f % 60)}:${p(ff)}`;
}

function ago(t) {
  const s = (Date.now() - new Date(t)) / 1000;
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return new Date(t).toLocaleDateString();
}

const short = (h) => String(h).slice(0, 10);

// ---------- player: fragmented-MP4 pieces appended through Media Source ----------

class Player {
  constructor(video) {
    this.v = video;
    this.gen = 0;
    video.addEventListener("seeking", () => this.pump());
    video.addEventListener("timeupdate", () => this.pump());
    video.addEventListener("waiting", () => this.pump());
  }

  async load(commit, at = 0) {
    if (this.commit === commit && this.sb) { this.seek(at); return; }
    const gen = ++this.gen;
    this.commit = commit;
    this.sb = null;
    const { pieces } = await api(`/api/play/${commit}/pieces.json`);
    if (gen !== this.gen) return;
    this.pieces = pieces;
    this.have = new Set();
    const ms = new MediaSource();
    this.v.src = URL.createObjectURL(ms);
    await new Promise((r) => ms.addEventListener("sourceopen", r, { once: true }));
    if (gen !== this.gen) return;
    URL.revokeObjectURL(this.v.src);
    this.ms = ms;
    this.sb = ms.addSourceBuffer('video/mp4; codecs="avc1.42E01E, mp4a.40.2"');
    this.sb.mode = "segments"; // each piece is placed by timestampOffset
    ms.duration = pieces.length ? pieces[pieces.length - 1].end : 0;
    this.seek(at);
  }

  seek(t) {
    this.v.currentTime = Math.max(0, Math.min(t, (this.ms?.duration || 0) - 0.01));
    this.pump();
  }

  index(t) {
    const i = this.pieces.findIndex((p) => t >= p.start && t < p.end);
    return i < 0 ? this.pieces.length - 1 : i;
  }

  // keep the piece under the playhead and the next two appended
  async pump() {
    if (!this.sb) return;
    if (this.busy) { this.again = true; return; }
    this.busy = true;
    const gen = this.gen;
    try {
      do {
        this.again = false;
        const i0 = this.index(this.v.currentTime);
        for (let i = i0; i < Math.min(i0 + 3, this.pieces.length); i++) {
          if (this.have.has(i)) continue;
          const r = await fetch(`/api/play/${this.commit}/${i}.mp4`);
          if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || `piece ${i}: ${r.status}`);
          const buf = await r.arrayBuffer();
          if (gen !== this.gen) return;
          await this.append(i, buf);
          if (gen !== this.gen) return;
          this.have.add(i);
          if (this.again) break; // the playhead jumped: start again from there
        }
      } while (this.again && gen === this.gen);
      showMsg("");
    } catch (e) {
      if (gen === this.gen) showMsg(`Playback: ${e.message}`);
    } finally {
      if (gen === this.gen) this.busy = false;
    }
  }

  async append(i, buf) {
    const done = () => new Promise((res, rej) => {
      this.sb.addEventListener("updateend", res, { once: true });
      this.sb.addEventListener("error", rej, { once: true });
    });
    this.sb.timestampOffset = this.pieces[i].start;
    try {
      this.sb.appendBuffer(buf);
    } catch (e) {
      if (e.name !== "QuotaExceededError") throw e;
      // buffer full: drop what is far from the playhead, then retry once
      const t = this.v.currentTime, end = this.ms.duration;
      if (t > 20) { this.sb.remove(0, t - 10); await done(); }
      if (t + 30 < end) { this.sb.remove(t + 30, end); await done(); }
      for (const k of [...this.have]) {
        const p = this.pieces[k];
        if (p.end < t - 10 || p.start > t + 30) this.have.delete(k);
      }
      this.sb.timestampOffset = this.pieces[i].start;
      this.sb.appendBuffer(buf);
    }
    await done();
  }

  // plays [from, to) of a version and resolves when it gets there
  async range(commit, from, to) {
    await this.load(commit, Math.max(0, from));
    await this.v.play().catch(() => {});
    await new Promise((res) => {
      const tick = () => {
        if (this.v.currentTime >= to || this.v.paused || this.commit !== commit) {
          this.v.removeEventListener("timeupdate", tick);
          res();
        }
      };
      this.v.addEventListener("timeupdate", tick);
    });
    this.v.pause();
  }
}

const video = $("#video");
const player = new Player(video);

function showMsg(t) {
  $("#msg").hidden = !t;
  $("#msg").textContent = t;
}

function tag(t) {
  $("#tag").hidden = !t;
  $("#tag").textContent = t || "";
  $("#tag").classList.toggle("after", t === "AFTER");
}

$("#playBtn").addEventListener("click", () => (video.paused ? video.play() : video.pause()));
video.addEventListener("play", () => { $("#playBtn").textContent = "❚❚"; $("#playBtn").ariaLabel = "Pause"; });
video.addEventListener("pause", () => { $("#playBtn").textContent = "▶"; $("#playBtn").ariaLabel = "Play"; });
video.addEventListener("timeupdate", () => { $("#time").value = tc(video.currentTime); drawStrip(); });
document.addEventListener("keydown", (e) => {
  if (e.target.closest("input, select, textarea, dialog")) return;
  if (e.code === "Space") { e.preventDefault(); $("#playBtn").click(); }
  if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
    e.preventDefault();
    const step = (e.shiftKey ? 1 : 1 / state.rate) * (e.key === "ArrowLeft" ? -1 : 1);
    video.pause();
    player.seek(video.currentTime + step);
  }
});

// ---------- timeline strip ----------

const strip = $("#strip");
let lanes = [];

function layout() {
  const t = state.tl;
  lanes = [];
  if (!t) return;
  const by = new Map();
  for (const [id, it] of Object.entries(t.timeline.items)) {
    const sp = t.spans[id];
    if (!sp || it.kind === "gap") continue;
    const lane = it.anchor ? it.anchor.lane : 0;
    if (!by.has(lane)) by.set(lane, []);
    by.get(lane).push({ id, it, s: sp.start, e: sp.end });
  }
  const order = [...by.keys()].sort((a, b) => b - a); // V2 above V1, audio below
  lanes = order.map((l) => ({ lane: l, items: by.get(l), kind: t.timeline.lanes?.[l]?.kind || (l < 0 ? "Audio" : "Video") }));
}

function drawStrip() {
  const dpr = devicePixelRatio || 1;
  const w = strip.clientWidth, h = strip.clientHeight;
  if (strip.width !== w * dpr || strip.height !== h * dpr) { strip.width = w * dpr; strip.height = h * dpr; }
  const g = strip.getContext("2d");
  g.setTransform(dpr, 0, 0, dpr, 0, 0);
  g.clearRect(0, 0, w, h);
  const dur = state.tl?.duration || 0;
  if (!dur || !lanes.length) return;
  const css = getComputedStyle(document.documentElement);
  const col = (n) => css.getPropertyValue(n).trim();
  const lh = Math.min(26, (h - 8) / lanes.length);
  const x = (s) => (s / dur) * w;
  g.font = "11px system-ui";
  lanes.forEach((ln, r) => {
    const y = 4 + r * lh;
    for (const c of ln.items) {
      const x0 = x(c.s), x1 = Math.max(x0 + 1, x(c.e));
      if (c.it.kind === "transition") {
        g.fillStyle = "#fff8";
        g.fillRect(x0 - 2, y, 4, lh - 3);
        continue;
      }
      g.fillStyle = state.changed.has(c.id) ? col("--change")
        : ln.kind === "Audio" ? col("--audio") : c.it.media?.startsWith?.("ref:") ? col("--title") : col("--video");
      g.fillRect(x0, y, x1 - x0 - 1, lh - 3);
      if (x1 - x0 > 40) {
        g.fillStyle = "#fff";
        g.save(); g.beginPath(); g.rect(x0, y, x1 - x0 - 4, lh); g.clip();
        g.fillText(c.it.name || "", x0 + 4, y + lh / 2 + 1);
        g.restore();
      }
    }
  });
  g.textBaseline = "middle";
  const px = x(video.currentTime);
  g.fillStyle = "#fff";
  g.fillRect(px - 1, 0, 2, h);
}

new ResizeObserver(drawStrip).observe(strip);

// hover / drag shows the exact frame at once (a JPEG); release seeks the player
let dragging = false, scrubT = -1, scrubBusy = false;
const timeAt = (e) => {
  const r = strip.getBoundingClientRect();
  return Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * (state.tl?.duration || 0);
};
function preview(t) {
  scrubT = t;
  if (scrubBusy || !state.commit) return;
  scrubBusy = true;
  const want = t;
  const img = new Image();
  img.onload = img.onerror = () => {
    scrubBusy = false;
    if (dragging && img.naturalWidth) { $("#scrub").src = img.src; $("#scrub").hidden = false; }
    if (dragging && scrubT !== want) preview(scrubT);
  };
  img.src = `/api/frame/${state.commit}?t=${want.toFixed(3)}`;
}
strip.addEventListener("pointerdown", (e) => {
  dragging = true;
  strip.setPointerCapture(e.pointerId);
  video.pause();
  const t = timeAt(e);
  $("#time").value = tc(t);
  preview(t);
});
strip.addEventListener("pointermove", (e) => {
  if (!dragging) return;
  const t = timeAt(e);
  $("#time").value = tc(t);
  preview(t);
});
strip.addEventListener("pointerup", (e) => {
  dragging = false;
  player.seek(timeAt(e));
  video.addEventListener("seeked", () => { $("#scrub").hidden = true; }, { once: true });
});

// ---------- branches, history, detail ----------

async function refresh() {
  const { branches, labels } = await api("/api/branches");
  const sig = JSON.stringify([branches, labels]);
  if (sig === state.sig) return;
  const moved = state.branch && state.branches[state.branch] !== branches[state.branch];
  state.sig = sig;
  state.branches = branches || {};
  state.labels = labels || {};
  if (!state.branch || !(state.branch in state.branches)) {
    const st = await api("/api/status").catch(() => ({}));
    state.branch = st.branch in state.branches ? st.branch : Object.keys(state.branches)[0];
  }
  renderSide();
  if (!state.branch) { $("#title").textContent = "No versions yet"; return; }
  await loadLog(moved || !state.commit);
}

function renderSide() {
  const tips = new Map();
  const ul = $("#branches");
  ul.replaceChildren(...Object.keys(state.branches).sort().map((b) =>
    el("li", {
      tabindex: 0, "aria-current": String(b === state.branch),
      onclick: () => pickBranch(b), onkeydown: (e) => e.key === "Enter" && pickBranch(b),
    }, el("span", {}, b), el("small", {}, short(state.branches[b]).slice(0, 7)))));
  $("#labels").replaceChildren(...Object.keys(state.labels).sort().map((l) =>
    el("li", { tabindex: 0, onclick: () => pickCommit(state.labels[l]) }, el("span", {}, `🏷 ${l}`))));
  if (!Object.keys(state.labels).length) $("#labels").append(el("li", { class: "muted" }, "none"));
  return tips;
}

async function pickBranch(b) {
  state.branch = b;
  renderSide();
  await loadLog(true);
}

async function loadLog(selectTip) {
  state.log = await api(`/api/log?rev=${encodeURIComponent(state.branch)}&n=200`) || [];
  const refs = {};
  for (const [b, h] of Object.entries(state.branches)) (refs[h] ||= []).push(b);
  for (const [l, h] of Object.entries(state.labels)) (refs[h] ||= []).push(`🏷 ${l}`);
  $("#commits").replaceChildren(...state.log.map((c) =>
    el("li", {
      tabindex: 0, "data-h": c.hash, "aria-current": String(c.hash === state.commit),
      onclick: () => pickCommit(c.hash), onkeydown: (e) => e.key === "Enter" && pickCommit(c.hash),
    },
    el("span", { class: "msg" }, c.message, c.conflicts?.length ? el("span", { class: "badge" }, ` ${c.conflicts.length} ` ) : null),
    el("span", { class: "meta" }, `${c.author} · ${ago(c.time)} · ${short(c.hash).slice(0, 7)} `,
      refs[c.hash] ? el("span", { class: "refs" }, refs[c.hash].join(", ")) : null))));
  if (selectTip && state.log.length) await pickCommit(state.log[0].hash);
}

async function pickCommit(h) {
  state.commit = h;
  for (const li of $("#commits").children) li.setAttribute("aria-current", String(li.dataset.h === h));
  const c = state.log.find((x) => x.hash === h) || (await api(`/api/log?rev=${h}&n=1`))[0];
  const [tlj, diff] = await Promise.all([
    api(`/api/timeline?rev=${h}`),
    c.parents?.length ? api(`/api/diff?a=${c.parents[0]}&b=${h}`) : null,
  ]);
  if (state.commit !== h) return;
  state.tl = tlj;
  state.rate = rat(tlj.timeline.rate) || 24;
  state.diff = diff;
  state.changed = new Set((diff?.changes || []).map((x) => x.item));
  $("#title").textContent = `${tlj.timeline.name || "Untitled"} — ${state.branch}`;
  $("#subtitle").textContent = `${c.message} · ${short(h)}`;
  $("#dur").textContent = `/ ${tc(tlj.duration)}`;
  layout();
  drawStrip();
  renderDetail(c, tlj, diff);
  tag("");
  await player.load(h, video.currentTime || 0).catch((e) => showMsg(`Playback: ${e.message}`));
}

function renderDetail(c, tlj, diff) {
  const d = $("#detail");
  const items = tlj.timeline.items;
  const kids = [
    el("h3", {}, c.message),
    el("p", { class: "muted" }, `${c.author} · ${new Date(c.time).toLocaleString()} · ${c.parents?.length > 1 ? "merge" : "version"} ${short(c.hash)}`),
  ];

  if (c.conflicts?.length) {
    const tip = state.branches[state.branch] === c.hash;
    kids.push(el("h3", {}, `${c.conflicts.length} decision${c.conflicts.length > 1 ? "s" : ""} to make`),
      el("p", { class: "muted" }, tip
        ? "The cut plays with this branch's choice for each one. Keep it, or take the other side."
        : "Decisions are made on the newest version of a branch."),
      el("ul", { class: "conflicts" }, c.conflicts.map((cf) => conflictRow(cf, items, tip))));
  }
  if (c.warnings?.length) {
    kids.push(el("h3", {}, "Sync warnings"), el("ul", { class: "changes" }, c.warnings.map((w) =>
      el("li", {}, el("span", { class: "what warn" },
        `${items[w.item]?.name || w.item} ${w.lost ? "lost what it was lined up with" : `drifted ${rat(w.drift).toFixed(2)}s`} (${w.side})`),
        el("button", { type: "button", onclick: () => player.seek(rat(w.at)) }, "Go")))));
  }

  if (!diff) {
    kids.push(el("p", { class: "muted" }, "First version."));
  } else {
    kids.push(el("h3", {}, "What changed"), el("p", { class: "muted" }, diff.summary || "no changes"));
    const regions = diff.regions || [];
    if (regions.length) {
      kids.push(el("ul", { class: "changes" }, regions.slice(0, 300).map((r) =>
        el("li", {},
          el("span", { class: "what" }, el("span", { class: "kind" }, r.kind), r.what),
          el("button", { type: "button", onclick: () => playChange(diff, r) }, "▶ Play the change")))));
      if (regions.length > 300) kids.push(el("p", { class: "muted" }, `and ${regions.length - 300} more`));
    }
  }
  d.replaceChildren(...kids);
}

// before, then after: the same moment in both versions, with a little context
async function playChange(diff, r) {
  const pad = 1.5;
  try {
    if (r.before) {
      tag("BEFORE");
      await player.range(diff.a, r.before.start - pad, r.before.end + pad);
    }
    if (r.after) {
      tag("AFTER");
      await player.range(diff.b, r.after.start - pad, r.after.end + pad);
    }
  } finally {
    tag("");
    if (player.commit !== state.commit) await player.load(state.commit, r.after?.start ?? 0);
  }
}

const fmtVal = (raw) => {
  if (raw === undefined || raw === null) return "—";
  const s = JSON.stringify(raw);
  if (/^"-?\d+(\/\d+)?"$/.test(s)) return `${rat(raw).toFixed(3)} s`;
  if (raw && typeof raw === "object" && "in" in raw && "out" in raw)
    return `${raw.name || raw.id}: ${rat(raw.in).toFixed(2)}–${rat(raw.out).toFixed(2)} s`;
  return s.length > 140 ? s.slice(0, 140) + "…" : s;
};

function conflictRow(cf, items, tip) {
  const name = items[cf.item]?.name || cf.item || "timeline";
  const what = {
    same_cell: `both changed ${cf.field || "it"}`,
    delete_vs_modify: "one side deleted it, the other changed it",
    divergent_move: "moved to different places",
    orphan: "what it was attached to was deleted",
    anchor_out_of_range: "its anchor fell outside the clip",
    invalid_combination: "both edits together leave nothing",
    meta: `both changed ${cf.field}`,
  }[cf.kind] || cf.kind;
  const act = (choice, label) => el("button", {
    type: "button", class: choice === "ours" ? "" : "", disabled: !tip,
    onclick: async (e) => {
      e.target.closest("li").querySelectorAll("button").forEach((b) => (b.disabled = true));
      try {
        await api("/api/resolve", { branch: state.branch, id: cf.id, choice });
        state.sig = "";
        await refresh();
      } catch (err) {
        alertIn(e.target.closest("li"), err.message);
      }
    },
  }, label);
  const sp = state.tl?.spans?.[cf.item];
  return el("li", {},
    el("span", { class: "what" }, el("span", { class: "kind" }, cf.kind.replace(/_/g, " ")), `${name}: ${what}`),
    el("div", { class: "vals" },
      el("span", {}, "this branch"), el("code", {}, fmtVal(cf.ours)),
      el("span", {}, "merged in"), el("code", {}, fmtVal(cf.theirs)),
      el("span", {}, "before both"), el("code", {}, fmtVal(cf.base))),
    el("div", { class: "acts" },
      sp ? el("button", { type: "button", class: "ghost", onclick: () => { player.seek(Math.max(0, sp.start - 1)); video.play(); } }, "▶ Watch") : null,
      act("ours", "Keep this branch's"), act("theirs", "Take merged-in"), act("base", "Use original")));
}

function alertIn(node, text) {
  node.querySelector(".err")?.remove();
  node.append(el("p", { class: "err", role: "alert" }, text));
}

// ---------- dialogs ----------

function fillBranches(sel, pick) {
  sel.replaceChildren(...Object.keys(state.branches).sort().map((b) => el("option", { value: b, selected: b === pick }, b)));
}

$("#mergeBtn").addEventListener("click", () => {
  const f = $("#mergeForm");
  const others = Object.keys(state.branches).filter((b) => b !== state.branch);
  fillBranches(f.from, others[0]);
  fillBranches(f.into, state.branch);
  f.querySelector(".err").hidden = true;
  $("#mergeDlg").showModal();
});

$("#mergeForm").addEventListener("submit", async (e) => {
  if (e.submitter?.value !== "ok") return;
  e.preventDefault(); // stay open until the server answers
  const f = e.target, err = f.querySelector(".err");
  if (f.from.value === f.into.value) { err.textContent = "Pick two different branches."; err.hidden = false; return; }
  try {
    const res = await api("/api/merge", { from: f.from.value, into: f.into.value });
    $("#mergeDlg").close();
    state.branch = f.into.value;
    state.sig = "";
    await refresh();
    await loadLog(true);
    if (res.up_to_date) showMsg(`${f.into.value} already has everything from ${f.from.value}.`);
    else if (res.Conflicts?.length) showMsg(`Merged with ${res.Conflicts.length} decision(s) to make — see below.`);
    else showMsg(res.FastForward ? "Fast-forwarded." : "Merged cleanly.");
  } catch (x) {
    err.textContent = x.message;
    err.hidden = false;
  }
});

$("#newBranch").addEventListener("click", () => {
  const f = $("#branchForm");
  f.reset();
  fillBranches(f.from, state.branch);
  f.querySelector(".err").hidden = true;
  $("#branchDlg").showModal();
});

$("#branchForm").addEventListener("submit", async (e) => {
  if (e.submitter?.value !== "ok") return;
  e.preventDefault();
  const f = e.target, err = f.querySelector(".err");
  try {
    await api("/api/branch", { name: f.name.value.trim(), from: state.commit && f.from.value === state.branch ? state.commit : f.from.value });
    $("#branchDlg").close();
    state.branch = f.name.value.trim();
    state.sig = "";
    await refresh();
  } catch (x) {
    err.textContent = x.message;
    err.hidden = false;
  }
});

// ---------- start: and stay current as editors and agents commit ----------

refresh().catch((e) => { $("#title").textContent = "Can't reach vgit"; showMsg(e.message); });
setInterval(() => { if (!document.hidden) refresh().catch(() => {}); }, 3000);
