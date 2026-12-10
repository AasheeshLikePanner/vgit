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
    this.busy = this.again = false; // a pump of the old version may never clear these itself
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
          const r = await fetch(`/api/play/${this.commit}/${i}.mp4?h=${this.pieces[i].hash || ""}`);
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
  const e = $("#tag");
  const set = () => { e.textContent = t || ""; e.classList.toggle("after", t === "AFTER" || t === "THEIRS"); e.classList.remove("swap"); };
  if (t && !e.hidden && e.textContent !== t) {   // BEFORE -> AFTER: blur bridges the two states
    e.classList.add("swap");
    setTimeout(set, 110);
  } else set();
  e.hidden = !t;
}

$("#playBtn").addEventListener("click", () => (video.paused ? video.play() : video.pause()));
video.addEventListener("play", () => { document.body.dataset.playing = ""; $("#playBtn").ariaLabel = "Pause"; });
video.addEventListener("pause", () => { delete document.body.dataset.playing; $("#playBtn").ariaLabel = "Play"; });
const step = (n) => { video.pause(); player.seek(video.currentTime + n / state.rate); };
$("#prevBtn").addEventListener("click", () => step(-1));
$("#nextBtn").addEventListener("click", () => step(1));
video.addEventListener("timeupdate", () => { $("#time").value = tc(video.currentTime); redraw(); });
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

// ---------- timeline: ruler, track heads, filmstrip + waveform clips, playhead ----------
// The canvas is only as wide as the viewport and draws at the scroll offset, so zoom
// never makes a huge canvas, and only clips on screen are drawn (1,000+ items stay fast).

const strip = $("#strip"), scroller = $("#scroller"), inner = $("#inner");
const RULER = 24, LH = 38;
let lanes = [], zoom = 1, raf = 0;
const redraw = () => raf || (raf = requestAnimationFrame(() => { raf = 0; drawStrip(); }));
const laneName = (l) => (l < 0 ? `A${-l}` : `V${l + 1}`);
const fullW = () => Math.max(scroller.clientWidth, scroller.clientWidth * zoom);

function layout() {
  const t = state.tl;
  lanes = [];
  if (t) {
    const by = new Map();
    for (const [id, it] of Object.entries(t.timeline.items)) {
      const sp = t.spans[id];
      if (!sp || it.kind === "gap") continue;
      const lane = it.anchor ? it.anchor.lane : 0;
      if (!by.has(lane)) by.set(lane, []);
      by.get(lane).push({ id, it, s: rat(sp.start), e: rat(sp.end) });
    }
    lanes = [...by.keys()].sort((a, b) => b - a).map((l) => ({ lane: l, items: by.get(l), audio: l < 0 }));
  }
  $("#heads").replaceChildren(...lanes.map((l) => el("div", {}, laneName(l.lane))));
}

// thumbnails and waveforms load through one small queue; caches are bounded
const cache = new Map(), jobs = [];
let running = 0;
function fetchJob(key, load) {
  if (cache.has(key)) return cache.get(key);
  cache.set(key, null);
  for (const k of cache.keys()) { if (cache.size <= 600) break; cache.delete(k); } // oldest first
  jobs.push({ key, load });
  runJobs();
  return null;
}
function runJobs() {
  while (running < 3 && jobs.length) {
    const { key, load } = jobs.shift();
    running++;
    load().then((v) => cache.set(key, v), () => cache.set(key, false)).finally(() => { running--; redraw(); runJobs(); });
  }
}
const thumb = (t) => fetchJob(`t:${state.commit}:${t.toFixed(1)}`, () => new Promise((res, rej) => {
  const img = new Image();
  img.onload = () => res(img); img.onerror = rej;
  img.src = `/api/frame/${state.commit}?t=${t.toFixed(1)}`;
}));
const peaks = (id, n) => fetchJob(`p:${state.commit}:${id}`, async () => {
  const r = await fetch(`/api/waveform/${state.commit}?item=${encodeURIComponent(id)}&n=${n}`);
  if (!r.ok) throw new Error("no audio");
  return new Uint8Array(await r.arrayBuffer());
});

function drawStrip() {
  const dur = state.tl?.duration || 0;
  const vw = scroller.clientWidth, w = fullW(), sl = scroller.scrollLeft;
  const h = RULER + Math.max(1, lanes.length) * LH + 6;
  inner.style.width = `${w}px`; inner.style.height = `${h}px`;
  strip.style.width = `${vw}px`; strip.style.height = `${h}px`;
  const dpr = devicePixelRatio || 1;
  if (strip.width !== Math.round(vw * dpr) || strip.height !== Math.round(h * dpr)) {
    strip.width = Math.round(vw * dpr); strip.height = Math.round(h * dpr);
  }
  const g = strip.getContext("2d");
  g.setTransform(dpr, 0, 0, dpr, 0, 0);
  g.clearRect(0, 0, vw, h);
  if (!dur) return;
  const css = getComputedStyle(document.documentElement);
  const col = (n) => css.getPropertyValue(n).trim();
  const x = (s) => (s / dur) * w - sl;           // screen x of a time
  g.textBaseline = "middle";

  // marked range (I / O)
  if (state.markIn != null || state.markOut != null) {
    const a = x(state.markIn ?? 0), b = x(state.markOut ?? dur);
    g.fillStyle = "#ffffff14"; g.fillRect(a, 0, b - a, h);
    g.fillStyle = "#fff";
    if (state.markIn != null) g.fillRect(a, 0, 1.5, RULER);
    if (state.markOut != null) g.fillRect(b - 1.5, 0, 1.5, RULER);
  }

  // ruler
  const steps = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 1800, 3600];
  const stepS = steps.find((v) => (v / dur) * w >= 72) || 7200;
  g.font = `10px ${col("--mono")}`;
  g.fillStyle = col("--faint"); g.strokeStyle = "#ffffff12"; g.lineWidth = 1;
  for (let t = Math.floor(Math.max(0, (sl / w) * dur) / stepS) * stepS; t <= dur && x(t) < vw; t += stepS) {
    const px = Math.round(x(t)) + .5;
    g.beginPath(); g.moveTo(px, RULER - 8); g.lineTo(px, RULER); g.stroke();
    g.fillText(`${Math.floor(t / 60)}:${String(Math.floor(t % 60)).padStart(2, "0")}`, px + 4, 10);
  }

  lanes.forEach((ln, r) => {
    const y = RULER + r * LH;
    for (const c of ln.items) {
      const x0 = x(c.s), x1 = Math.max(x0 + 2, x(c.e));
      if (x1 < -4 || x0 > vw + 4) continue;       // off screen: skip
      const cw = x1 - x0 - 1, ch = LH - 4;
      if (c.it.kind === "transition") { g.fillStyle = "#ffffff55"; g.fillRect(x0 - 2, y + 2, 4, ch); continue; }
      const isTitle = String(c.it.media || "").startsWith("ref:");
      g.save();
      g.beginPath(); g.roundRect(x0, y + 2, cw, ch, 6); g.clip();
      g.fillStyle = ln.audio ? col("--audio") : isTitle ? col("--title") : col("--video");
      g.fillRect(x0, y + 2, cw, ch);
      const span = c.e - c.s;
      if (!ln.audio && !isTitle && cw > 12) {
        const tw = Math.round(ch * 16 / 9);         // filmstrip: one frame per tile, visible tiles only
        for (let tx = x0 + Math.floor(Math.max(0, -x0) / tw) * tw; tx < Math.min(x1, vw); tx += tw) {
          const t = c.s + Math.min(span - .05, Math.max(0, ((tx + tw / 2 - x0) / (x1 - x0)) * span));
          const img = thumb(Math.max(0, t));
          if (img) g.drawImage(img, tx, y + 2, tw, ch);
        }
      }
      if (ln.audio && cw > 8) {
        const n = Math.max(16, Math.min(1500, Math.round(span * 20)));
        const pk = peaks(c.id, n);
        if (pk) {
          g.fillStyle = col("--good");
          const mid = y + 2 + ch / 2;
          for (let px = Math.max(x0, 0); px < Math.min(x1, vw); px += 2) {
            const v = Math.sqrt(pk[Math.min(n - 1, Math.floor(((px - x0) / (x1 - x0)) * n))] / 255); // sqrt: quiet audio stays readable
            const bh = Math.max(1, v * (ch - 4));
            g.fillRect(px, mid - bh / 2, 1.2, bh);
          }
        }
      }
      if (cw > 36) {
        const gr = g.createLinearGradient(0, y + 2, 0, y + 20);
        gr.addColorStop(0, "#000a"); gr.addColorStop(1, "#0000");
        g.fillStyle = gr; g.fillRect(x0, y + 2, cw, 18);
        g.fillStyle = "#fff"; g.font = "500 11px system-ui";
        g.fillText(c.it.name || "", Math.max(x0, 0) + 6, y + 11, Math.max(0, Math.min(x1, vw) - Math.max(x0, 0) - 10));
      }
      g.restore();
      if (state.focus === c.id || state.changed.has(c.id)) {
        g.strokeStyle = state.focus === c.id ? col("--bad") : col("--change"); g.lineWidth = state.focus === c.id ? 3 : 2;
        g.beginPath(); g.roundRect(x0 + 1, y + 3, cw - 2, ch - 2, 5); g.stroke();
      }
    }
  });

  // playhead: line + handle on the ruler; follow it while playing
  const px = x(Math.min(video.currentTime, dur));
  g.fillStyle = "#fff"; g.fillRect(px - .75, 0, 1.5, h);
  g.beginPath(); g.roundRect(px - 5, 2, 10, 14, 3); g.fill();
  if (!video.paused && !dragging && (px < 20 || px > vw - 40)) scroller.scrollLeft = Math.max(0, sl + px - vw * .2);
}

new ResizeObserver(redraw).observe(scroller);
scroller.addEventListener("scroll", redraw, { passive: true });
$("#zoom").addEventListener("input", (e) => {
  const mid = (scroller.scrollLeft + scroller.clientWidth / 2) / fullW();
  zoom = Number(e.target.value);
  inner.style.width = `${fullW()}px`;            // widen first so scrollLeft can move
  scroller.scrollLeft = mid * fullW() - scroller.clientWidth / 2;
  drawStrip();
});

// hover shows the exact frame at once (a JPEG); click or drag seeks the player
let dragging = false, hovering = false, scrubT = -1, scrubBusy = false;
const timeAt = (e) => {
  const r = strip.getBoundingClientRect();
  const f = Math.max(0, Math.min(1, (e.clientX - r.left + scroller.scrollLeft) / fullW()));
  return f * (state.tl?.duration || 0);
};
function preview(t) {
  scrubT = t;
  if (scrubBusy || !state.commit) return;
  scrubBusy = true;
  const want = t, img = new Image();
  img.onload = img.onerror = () => {
    scrubBusy = false;
    if ((dragging || hovering) && img.naturalWidth) { $("#scrub").src = img.src; $("#scrub").hidden = false; }
    if ((dragging || hovering) && scrubT !== want) preview(scrubT);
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
  if (!dragging && !video.paused) return;     // don't fight playback
  hovering = !dragging;
  const t = timeAt(e);
  if (dragging) $("#time").value = tc(t);
  preview(t);
});
strip.addEventListener("pointerleave", () => {
  hovering = false;
  if (!dragging) $("#scrub").hidden = true;
});
strip.addEventListener("pointerup", (e) => {
  dragging = false;
  player.seek(timeAt(e));
  video.addEventListener("seeked", () => { $("#scrub").hidden = true; }, { once: true });
});

// keys (instant: no animation on keyboard actions). J/K/L shuttle, I/O mark a range, \ plays it.
let shuttle = 0, shuttleTimer = 0;
function setShuttle(dir) {
  clearInterval(shuttleTimer);
  shuttle = dir;
  if (dir < 0) {                                  // browsers can't play backwards: step back
    video.pause();
    shuttleTimer = setInterval(() => player.seek(video.currentTime + dir * 0.1 * Math.abs(dir)), 100);
  } else if (dir > 0) { video.playbackRate = dir; video.play(); }
  else { video.playbackRate = 1; video.pause(); }
}
document.addEventListener("keydown", (e) => {
  if (e.target.closest("input, select, textarea, dialog") || e.metaKey || e.ctrlKey || e.altKey) return;
  const k = e.key.toLowerCase();
  if (k === "k") setShuttle(0);
  else if (k === "l") setShuttle(shuttle > 0 ? Math.min(shuttle * 2, 4) : 1);
  else if (k === "j") setShuttle(shuttle < 0 ? Math.max(shuttle * 2, -4) : -1);
  else if (k === "i") { state.markIn = video.currentTime; redraw(); }
  else if (k === "o") { state.markOut = video.currentTime; redraw(); }
  else if (k === "x") { state.markIn = state.markOut = null; redraw(); }
  else if (e.key === "\\" && state.markIn != null) {
    e.preventDefault();
    player.range(state.commit, state.markIn, state.markOut ?? state.tl.duration);
  }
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
    }, el("span", { title: b }, b), el("small", {}, short(state.branches[b]).slice(0, 7)))));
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
  if (!state.log.length) { $("#commits").replaceChildren(el("li", { class: "empty" }, "No versions on this branch yet.")); return; }
  $("#commits").replaceChildren(...state.log.map((c) =>
    el("li", {
      tabindex: 0, "data-h": c.hash, "aria-current": String(c.hash === state.commit),
      onclick: () => pickCommit(c.hash), onkeydown: (e) => e.key === "Enter" && pickCommit(c.hash),
    },
    el("span", { class: "msg", title: c.message }, c.message, c.conflicts?.length ? el("span", { class: "badge" }, ` ${c.conflicts.length} ` ) : null),
    el("span", { class: "meta" }, `${c.author} · ${ago(c.time)} · ${short(c.hash).slice(0, 7)} `,
      refs[c.hash] ? el("span", { class: "refs", title: refs[c.hash].join(", ") }, refs[c.hash][0] + (refs[c.hash].length > 1 ? ` +${refs[c.hash].length - 1}` : "")) : null))));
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
  redraw();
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
  if (c.parents?.length) { // history moves in editing words: undo this change, take it into another idea
    const acts = el("div", { class: "acts" },
      el("button", { type: "button", onclick: (e) => historyAct(e, "undo", c.hash, state.branch) }, "Undo this change"));
    const others = Object.keys(state.branches).filter((b) => b !== state.branch).sort();
    if (others.length) {
      const sel = el("select", { "aria-label": "Branch to take it into" }, others.map((b) => el("option", { value: b }, b)));
      acts.append(el("button", { type: "button", onclick: (e) => historyAct(e, "take", c.hash, sel.value) }, "Take this change into"), sel);
    }
    kids.push(acts);
  }

  if (c.conflicts?.length) {
    const tip = state.branches[state.branch] === c.hash;
    kids.push(el("div", { class: "callout" }, el("strong", {}, `${c.conflicts.length} decision${c.conflicts.length > 1 ? "s" : ""} to make. `),
      tip ? "The cut already plays with this branch's choice for each. Keep it, or take the other side."
        : "Decisions are made on the newest version of a branch."),
      el("ul", { class: "conflicts" }, c.conflicts.map((cf) => conflictRow(cf, items, tip))));
  }
  if (c.warnings?.length) {
    kids.push(el("div", { class: "section" }, "Sync warnings"), el("ul", { class: "changes" }, c.warnings.map((w) =>
      el("li", {}, el("span", { class: "what warn" },
        `${items[w.item]?.name || w.item} ${w.lost ? "lost what it was lined up with" : `drifted ${rat(w.drift).toFixed(2)}s`} (${w.side})`),
        el("button", { type: "button", onclick: () => player.seek(rat(w.at)) }, "Go")))));
  }

  if (!diff) {
    kids.push(el("p", { class: "muted" }, "First version."));
  } else {
    kids.push(el("div", { class: "section" }, `What changed · ${diff.summary || "nothing"}`));
    const regions = diff.regions || [];
    if (regions.length) {
      kids.push(el("ul", { class: "changes" }, regions.slice(0, 300).map((r) =>
        el("li", {},
          el("span", { class: "what", title: r.what }, el("span", { class: "kind" }, r.kind), r.what),
          el("button", { type: "button", class: "ghost", onclick: () => playChange(diff, r) }, "▶ Play change")))));
      if (regions.length > 300) kids.push(el("p", { class: "muted" }, `and ${regions.length - 300} more`));
    }
  }
  d.replaceChildren(...kids);
}

// before, then after: the same moment in both versions, with a little context
async function playChange(diff, r) {
  const pad = 1.5, cap = 8; // a long clip plays its first 8 s, not all of it
  try {
    if (r.before) {
      tag("BEFORE");
      await player.range(diff.a, r.before.start - pad, Math.min(r.before.end + pad, r.before.start + cap));
    }
    if (r.after) {
      tag("AFTER");
      await player.range(diff.b, r.after.start - pad, Math.min(r.after.end + pad, r.after.start + cap));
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
  const act = (choice, label, cls = "") => el("button", {
    type: "button", class: cls, disabled: !tip,
    onclick: async (e) => {
      e.target.closest("li").querySelectorAll("button").forEach((b) => (b.disabled = true));
      try {
        await api("/api/resolve", { branch: state.branch, id: cf.id, choice });
        state.sig = "";
        await refresh();
      } catch (err) {
        e.target.closest("li").querySelectorAll("button").forEach((b) => (b.disabled = false));
        alertIn(e.target.closest("li"), `${err.message}. Decide the other one first, then come back to this.`);
      }
    },
  }, label);
  const sp = state.tl?.spans?.[cf.item];
  const compare = el("button", { type: "button", class: "primary", onclick: () => compareConflict(cf, compare) }, "▶ Compare both");
  return el("li", {},
    el("span", { class: "what" }, el("span", { class: "kind" }, cf.kind.replace(/_/g, " ")), `${name}: ${what}`),
    el("div", { class: "vals" },
      el("span", {}, "this branch"), el("code", {}, fmtVal(cf.ours)),
      el("span", {}, "merged in"), el("code", {}, fmtVal(cf.theirs)),
      el("span", {}, "before both"), el("code", {}, fmtVal(cf.base))),
    el("div", { class: "acts" },
      compare,
      act("ours", "Keep this branch's"), act("theirs", "Take merged-in"), act("base", "Use original")));
}

// Show, don't list: play the disputed moment as it is with this branch's choice,
// then as it would be with the merged-in one (a preview version, nothing decided),
// labelled on the picture, the clip outlined on the timeline.
async function compareConflict(cf, btn) {
  const li = btn.closest("li");
  btn.disabled = true;
  const ask = (choice) => api(`/api/preview?rev=${state.commit}&id=${encodeURIComponent(cf.id)}&choice=${choice}`)
    .catch((e) => ({ error: e.message }));
  const [ours, theirs] = await Promise.all([ask("ours"), ask("theirs")]);
  state.focus = cf.item;
  const own = state.tl; // the timeline shows the version that is playing
  try {
    for (const [label, p] of [["YOURS", ours], ["THEIRS", theirs]]) {
      if (p.error) { alertIn(li, `${label === "YOURS" ? "Yours" : "Theirs"} cannot be shown on its own: ${p.error}`); continue; }
      const sp = p.span || p.before || { start: 0, end: 3 };
      state.tl = await api(`/api/timeline?rev=${p.commit}`).catch(() => own);
      $("#dur").textContent = `/ ${tc(state.tl.duration)}`;
      layout();
      tag(label);
      await player.range(p.commit, Math.max(0, sp.start - 1.5), sp.end + 1.5);
    }
  } finally {
    state.tl = own;
    $("#dur").textContent = `/ ${tc(own.duration)}`;
    layout();
    tag("");
    state.focus = null;
    btn.disabled = false;
    if (player.commit !== state.commit) await player.load(state.commit, video.currentTime);
    redraw();
  }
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

// undo one change, or take one change into another branch; the result is a new
// version (with conflicts as decisions if a clip changed since)
async function historyAct(e, op, rev, branch) {
  const box = e.target.closest(".acts");
  box.querySelectorAll("button,select").forEach((b) => (b.disabled = true));
  try {
    const res = await api(`/api/${op}`, { rev, branch });
    state.branch = branch;
    state.sig = "";
    await refresh();
    await loadLog(true);
    const n = res.Conflicts?.length || 0;
    showMsg(`${op === "undo" ? "Undid" : "Took"} the change on ${branch}${n ? ` — ${n} decision${n > 1 ? "s" : ""} to make below` : ""}.`);
  } catch (err) {
    box.querySelectorAll("button,select").forEach((b) => (b.disabled = false));
    alertIn(box, err.message);
  }
}
