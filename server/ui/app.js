// vgit review UI: pick a branch and a version, play it, see and play what
// changed, merge, and decide conflicts. No build step, no dependencies.

const $ = (s) => document.querySelector(s);
const state = {
  branches: {}, labels: {}, branch: null, log: [], commit: null,
  tl: null, rate: 24, changed: new Set(), sig: "",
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

async function api(path, body, signal) {
  const r = await fetch(path, body === undefined ? { signal } : {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), signal,
  });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(j.error || r.statusText), { status: r.status });
  return j;
}

// Only used for timeline and diff reads addressed by full commit hashes.
// Join overlapping requests in this tab, never retain a response or a failure.
const pendingVersionReads = new Map();
function readVersion(path) {
  const existing = pendingVersionReads.get(path);
  if (existing) return existing;
  if (pendingVersionReads.size >= 8) return api(path);
  const read = api(path).finally(() => pendingVersionReads.delete(path));
  pendingVersionReads.set(path, read);
  return read;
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
    this.hold = $("#hold-frame");
    const reveal = () => {
      if (this.sb && video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA && !video.seeking) this.hold.hidden = true;
    };
    video.addEventListener("loadeddata", reveal);
    video.addEventListener("seeked", reveal);
    video.addEventListener("seeking", () => this.pump());
    video.addEventListener("timeupdate", () => this.pump());
    video.addEventListener("waiting", () => this.pump());
  }

  async load(commit, at = 0, reload = false) {
    if (!reload && this.commit === commit && this.sb) { this.seek(at); return true; }
    this.requests?.abort();
    this.requests = new AbortController();
    const { signal } = this.requests;
    const gen = ++this.gen;
    const firstLoad = !this.commit;
    this.v.pause();
    if (this.hold.hidden && this.v.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) {
      this.hold.width = this.v.videoWidth;
      this.hold.height = this.v.videoHeight;
      this.hold.getContext("2d").drawImage(this.v, 0, 0);
      this.hold.hidden = false;
    }
    this.commit = commit;
    this.sb = null;
    const target = this.loadingSeek = { at }; // only the load that owns this target consumes it
    this.incomplete = false;
    this.busy = this.again = false;
    try {
      const { pieces, fingerprint } = await api(`/api/play/${commit}/pieces.json`, undefined, signal);
      if (signal.aborted) return false;
      this.fingerprint = fingerprint;
      this.pieces = pieces;
      this.have = new Set();
      if (!pieces.length) {
        this.v.removeAttribute("src");
        this.v.load();
        this.hold.hidden = true;
        return true;
      }
      if (firstLoad) {
        // A single exact frame can arrive while the first playable segment encodes.
        const frame = new Image();
        this.poster = frame;
        frame.onload = () => {
          if (this.poster !== frame || gen !== this.gen || this.v.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) return;
          this.hold.width = frame.naturalWidth;
          this.hold.height = frame.naturalHeight;
          this.hold.getContext("2d").drawImage(frame, 0, 0);
          this.hold.hidden = false;
        };
        if (!this.scrubbing) frame.src = `/api/frame/${commit}?t=${Math.max(0, target.at)}&review=1`;
      }
      const ms = new MediaSource();
      const url = URL.createObjectURL(ms);
      try {
        const ready = this.waitFor(ms, "sourceopen", signal);
        this.v.src = url;
        await ready;
      } finally {
        URL.revokeObjectURL(url);
      }
      if (gen !== this.gen) return false;
      this.ms = ms;
      this.sb = ms.addSourceBuffer('video/mp4; codecs="avc1.42E01E, mp4a.40.2"');
      this.sb.mode = "segments";
      this.duration = pieces[pieces.length - 1].end;
      ms.duration = this.duration;
      this.seek(target.at);
      return true;
    } catch (err) {
      if (signal.aborted) return false;
      throw err;
    } finally {
      if (this.loadingSeek === target) this.loadingSeek = null;
    }
  }

  waitFor(target, event, signal, action) {
    return new Promise((resolve, reject) => {
      const listeners = new AbortController();
      const finish = (fn, value) => { listeners.abort(); fn(value); };
      if (signal.aborted) { reject(signal.reason); return; }
      const options = { signal: listeners.signal };
      signal.addEventListener("abort", () => finish(reject, signal.reason), options);
      target.addEventListener(event, () => finish(resolve), options);
      target.addEventListener("error", () => finish(reject, new Error("The browser could not decode playback.")), options);
      try { action?.(); } catch (err) { finish(reject, err); }
    });
  }

  seek(t) {
    if (!this.sb) {
      if (this.loadingSeek) this.loadingSeek.at = t;
      return false; // nothing is seeking in the video element yet
    }
    const at = Math.max(0, Math.min(t, this.duration - 0.001));
    const moving = Math.abs(this.v.currentTime - at) >= 0.0001;
    const destination = this.index(at);
    if (this.pieceRequest && this.pieceRequest.index !== destination && !this.have.has(destination)) {
      this.pieceRequest.controller.abort();
    }
    if (moving) {
      this.scrubbing = false;
      this.v.currentTime = at;
    }
    this.pump();
    return moving || this.v.seeking;
  }

  prioritizeScrub(active) {
    this.scrubbing = active;
    if (active) {
      this.poster?.removeAttribute("src");
      this.poster = null;
      this.pieceRequest?.controller.abort();
    }
    if (!active) this.pump();
  }

  index(t) {
    let lo = 0, hi = this.pieces.length;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (t < this.pieces[mid].end) hi = mid;
      else lo = mid + 1;
    }
    return Math.min(lo, this.pieces.length - 1);
  }

  // keep the piece under the playhead and the next two appended
  async pump() {
    if (!this.sb || this.scrubbing) return;
    if (this.busy) { this.again = true; return; }
    this.busy = true;
    const gen = this.gen;
    const { signal } = this.requests;
    try {
      do {
        this.again = false;
        const i0 = this.index(this.v.currentTime);
        for (let i = i0; !this.scrubbing && i < Math.min(i0 + 3, this.pieces.length); i++) {
          if (this.have.has(i)) continue;
          const controller = new AbortController();
          const request = { controller, index: i };
          this.pieceRequest = request;
          let buf, r;
          try {
            r = await fetch(`/api/play/${this.commit}/${i}.mp4?h=${this.pieces[i].hash || ""}`, {
              signal: AbortSignal.any([signal, controller.signal]),
            });
            if (!r.ok) {
              const message = (await r.json().catch(() => ({}))).error || `piece ${i}: ${r.status}`;
              throw Object.assign(new Error(message), { status: r.status });
            }
            buf = await r.arrayBuffer();
          } catch (error) {
            if (!controller.signal.aborted || signal.aborted) throw error;
            this.again = true;
            break;
          } finally {
            if (this.pieceRequest === request) this.pieceRequest = null;
          }
          if (gen !== this.gen) return;
          this.incomplete ||= r.headers.has("X-Vgit-Playback-Incomplete");
          await this.append(i, buf, signal);
          if (gen !== this.gen) return;
          this.have.add(i);
          if (this.again) break; // the playhead jumped: start again from there
        }
      } while (this.again && gen === this.gen && !this.scrubbing);
      if (gen === this.gen && !this.scrubbing) {
        const last = this.pieces.length - 1;
        if (this.index(this.v.currentTime) >= last - 2 && this.have.has(last) && this.ms.readyState === "open") {
          this.ms.endOfStream();
        }
        this.staleCommit = null;
        showMsg(this.incomplete ? "Some footage is offline. Reload playback after restoring it." : "");
      }
    } catch (e) {
      if (gen === this.gen && !signal.aborted) {
        if (e.status === 409 && this.staleCommit !== this.commit) {
          this.staleCommit = this.commit;
          const resume = !this.v.paused, at = this.v.currentTime;
          this.v.dispatchEvent(new Event("pieceerror"));
          try {
            if (await this.load(this.commit, at, true) && resume && gen + 1 === this.gen) {
              await this.v.play().catch(() => {});
            }
          } catch (err) {
            if (gen + 1 === this.gen) showMsg(`Playback: ${err.message}`);
          }
          return;
        }
        showMsg(`Playback: ${e.message}`);
        this.v.dispatchEvent(new CustomEvent("pieceerror", { detail: e.message }));
        this.v.pause();
      }
    } finally {
      if (gen === this.gen) this.busy = false;
    }
  }

  async append(i, buf, signal) {
    const sb = this.sb;
    const start = this.pieces[i].start;
    const append = () => {
      sb.timestampOffset = start;
      sb.appendBuffer(buf);
    };
    try {
      await this.waitFor(sb, "updateend", signal, append);
    } catch (err) {
      if (err.name !== "QuotaExceededError" || signal.aborted) throw err;
      const t = this.v.currentTime, end = this.ms.duration;
      if (t > 20) await this.waitFor(sb, "updateend", signal, () => sb.remove(0, t - 10));
      if (t + 30 < end) await this.waitFor(sb, "updateend", signal, () => sb.remove(t + 30, end));
      for (const k of this.have) {
        const p = this.pieces[k];
        if (p.start < t - 10 || p.end > t + 30) this.have.delete(k);
      }
      await this.waitFor(sb, "updateend", signal, append);
    }
  }

  // Resolve on the target, end of media or interruption, including a pause
  // before the browser has emitted its first timeupdate.
  async range(commit, from, to, reportError) {
    // A reversed or empty mark must not orphan a range that is already playing.
    if (Math.max(0, from) >= (this.sb && this.commit === commit ? Math.min(to, this.duration) : to)) return false;
    // Same-revision ranges reuse the source buffer, so a new range must retire
    // the old endpoint listener even when no media request is cancelled.
    this.activeRange?.abort();
    const active = this.activeRange = new AbortController();
    try {
      if (!await this.load(commit, Math.max(0, from)) || active.signal.aborted || !this.sb) return false;
      to = Math.min(to, this.duration);
      if (from >= to) return false;
      const signal = AbortSignal.any([this.requests.signal, active.signal]);
      const v = this.v;
      return await new Promise((resolve) => {
        const listeners = new AbortController();
        const finish = (completed) => { listeners.abort(); resolve(completed); };
        const options = { signal: listeners.signal };
        signal.addEventListener("abort", () => finish(false), options);
        v.addEventListener("pause", () => { if (v.paused) finish(v.ended); }, options);
        v.addEventListener("ended", () => finish(true), options);
        v.addEventListener("error", () => finish(false), options);
        v.addEventListener("pieceerror", (event) => {
          // A stale-manifest retry or ordinary interruption has no render error.
          if (event.detail) reportError?.(event.detail);
          finish(false);
        }, options);
        v.addEventListener("timeupdate", () => {
          if (v.currentTime >= to) { finish(true); v.pause(); }
        }, options);
        v.play().catch(() => finish(false));
      });
    } finally {
      if (this.activeRange === active) this.activeRange = null;
    }
  }

}

const video = $("#video");
const player = new Player(video);

function showMsg(t) {
  $("#msg").hidden = !t;
  $("#msg").textContent = t;
}

let tagTimer;
function tag(t) {
  clearTimeout(tagTimer);
  const e = $("#tag");
  const set = () => { e.textContent = t || ""; e.classList.toggle("after", t === "AFTER" || t === "THEIRS"); e.classList.remove("swap"); };
  if (t && !e.hidden && e.textContent !== t) {   // BEFORE -> AFTER: blur bridges the two states
    e.classList.add("swap");
    tagTimer = setTimeout(set, 110);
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
const runningJobs = new Map(); // request → cache key
let stripScope = { commit: null };
function switchStripRevision(commit) {
  if (stripScope.commit === commit) return;
  stripScope = { commit }; // A → B → A must not let the first A publish late.
  const forgetPending = (key) => { if (cache.get(key) === null) cache.delete(key); };
  for (const { key } of jobs) forgetPending(key);
  jobs.length = 0;
  for (const [request, key] of runningJobs) {
    forgetPending(key);
    request.abort();
  }
  runningJobs.clear();
}
function fetchJob(commit, key, load) {
  if (commit !== stripScope.commit) return null; // previous canvas while new metadata loads
  if (cache.has(key)) return cache.get(key);
  cache.set(key, null);
  for (const k of cache.keys()) { if (cache.size <= 600) break; cache.delete(k); } // oldest first
  jobs.push({ key, load });
  runJobs();
  return null;
}
function runJobs() {
  if (scrubRequest || dragging || scrubSeek || scrubIdle) return;
  while (runningJobs.size < 3 && jobs.length) {
    const { key, load } = jobs.shift();
    const request = new AbortController();
    const scope = stripScope;
    runningJobs.set(request, key);
    load(request.signal).then((v) => {
      if (scope === stripScope) cache.set(key, v);
    }, () => {
      if (scope !== stripScope) return;
      if (request.signal.aborted) cache.delete(key);
      else cache.set(key, false);
    }).finally(() => {
      runningJobs.delete(request);
      if (scope === stripScope) { redraw(); runJobs(); }
    });
  }
}
const thumb = (t) => {
  const commit = state.tl.commit;
  const frameTime = t.toFixed(2);
  const key = `t:${commit}:${frameTime}`;
  return fetchJob(commit, key, async (signal) => {
    const response = await fetch(`/api/frame/${commit}?t=${frameTime}&review=1`, { signal });
    if (!response.ok) throw new Error("Frame unavailable");
    const url = URL.createObjectURL(await response.blob());
    const img = new Image();
    img.src = url;
    try {
      await img.decode();
    } finally {
      URL.revokeObjectURL(url);
    }
    if (response.headers.has("X-Vgit-Playback-Incomplete")) {
      setTimeout(() => { if (cache.get(key) === img) cache.delete(key); }, 5000);
    }
    return img;
  });
};
const peaks = (id, n) => {
  const commit = state.tl.commit;
  return fetchJob(commit, `p:${commit}:${id}:${n}`, async (signal) => {
    const r = await fetch(`/api/waveform/${commit}?item=${encodeURIComponent(id)}&n=${n}`, { signal });
    if (!r.ok) throw new Error("no audio");
    return new Uint8Array(await r.arrayBuffer());
  });
};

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

// Hover requests one exact frame. A paused pointer takes priority over an older
// request, while continuous dragging keeps at most one fetch in flight.
const scrubImage = $("#scrub");
let dragging = false, scrubTarget, scrubRequest, scrubTimer, scrubURL, scrubIdle;
function wakeBackground() {
  clearTimeout(scrubIdle);
  scrubIdle = null;
  player.prioritizeScrub(false);
  runJobs();
}
const timeAt = (e) => {
  const r = strip.getBoundingClientRect();
  const f = Math.max(0, Math.min(1, (e.clientX - r.left + scroller.scrollLeft) / fullW()));
  const duration = state.tl?.duration || 0;
  const frame = 1 / (rat(state.tl?.timeline.rate) || state.rate);
  return Math.min(f * duration, Math.max(0, duration - frame));
};
async function fetchScrub() {
  const target = scrubTarget;
  if (!target || scrubRequest) return;
  const request = new AbortController();
  scrubRequest = request;
  for (const job of runningJobs.keys()) job.abort();
  let url;
  try {
    const response = await fetch(target.frame, { signal: request.signal });
    if (!response.ok || scrubTarget !== target || state.tl?.commit !== target.commit) return;
    url = URL.createObjectURL(await response.blob());
    const frame = new Image();
    frame.src = url;
    await frame.decode();
    if (request.signal.aborted || scrubTarget !== target || state.tl?.commit !== target.commit) return;
    if (scrubURL) URL.revokeObjectURL(scrubURL);
    scrubURL = url;
    url = null;
    scrubImage.src = scrubURL;
    scrubImage.dataset.frame = target.frame;
    scrubImage.hidden = false;
  } catch {
    // Keep the last good picture if a frame request fails or is superseded.
  } finally {
    if (url) URL.revokeObjectURL(url);
    clearTimeout(scrubTimer);
    scrubRequest = null;
    if (scrubTarget && scrubTarget !== target) fetchScrub();
    else if (!dragging && !scrubSeek) {
      clearTimeout(scrubIdle);
      scrubIdle = setTimeout(wakeBackground, 350);
    }
  }
}
function preview(t) {
  const commit = state.tl?.commit;
  const rate = rat(state.tl?.timeline.rate) || state.rate;
  if (!commit || !(rate > 0)) return;
  // Address the same frame for every pixel that lands within it. Use the
  // frame midpoint so decimal formatting cannot round onto the prior frame.
  const sec = (Math.floor(t * rate) + 0.5) / rate;
  const frame = `/api/frame/${commit}?t=${sec.toFixed(6)}&review=1`;
  if (scrubTarget?.frame === frame) return;
  clearTimeout(scrubIdle);
  scrubIdle = null;
  scrubTarget = { commit, frame };
  if (!player.scrubbing) player.prioritizeScrub(true);
  if (!scrubRequest) {
    fetchScrub();
  } else {
    clearTimeout(scrubTimer);
    const current = scrubRequest;
    scrubTimer = setTimeout(() => current.abort(), 80);
  }
}
function stopScrub() {
  scrubTarget = null;
  clearTimeout(scrubTimer);
  scrubRequest?.abort();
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
  const t = timeAt(e);
  if (dragging) $("#time").value = tc(t);
  preview(t);
});
strip.addEventListener("pointerleave", () => {
  if (!dragging) {
    stopScrub();
    scrubImage.hidden = true;
    if (!scrubSeek) wakeBackground();
  }
});
let scrubSeek;
function finishScrubSeek() {
  scrubSeek?.abort();
  scrubSeek = null;
  stopScrub();
  scrubImage.hidden = true;
  wakeBackground();
}
strip.addEventListener("pointerup", (e) => {
  dragging = false;
  scrubSeek?.abort();
  scrubSeek = new AbortController();
  for (const event of ["seeked", "emptied", "error", "pieceerror"]) {
    video.addEventListener(event, finishScrubSeek, { signal: scrubSeek.signal });
  }
  const destination = timeAt(e);
  // Keep the exact scrub image loading while the playable piece catches up.
  preview(destination);
  if (!player.seek(destination)) finishScrubSeek();
});
strip.addEventListener("pointercancel", () => {
  dragging = false;
  stopScrub();
  finishScrubSeek();
});
video.addEventListener("play", () => {
  stopScrub();
  finishScrubSeek();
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

let historyRequest = 0, versionRequest = 0;

async function refresh() {
  const { branches, labels } = await api("/api/branches");
  const sig = JSON.stringify([branches, labels]);
  if (sig === state.sig) return;
  const moved = state.branch && state.branches[state.branch] !== branches?.[state.branch];
  state.sig = sig;
  state.branches = branches || {};
  state.labels = labels || {};
  if (!state.branch || !(state.branch in state.branches)) {
    const st = await api("/api/status").catch(() => ({}));
    state.branch = st.branch in state.branches ? st.branch : Object.keys(state.branches)[0];
  }
  renderSide();
  if (!state.branch) { $("#title").textContent = "No versions yet"; return; }
  await loadLog(!state.pinned && (moved || !state.commit));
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
    el("li", { tabindex: 0, onclick: () => pickFromHistory(state.labels[l], true) }, el("span", {}, `🏷 ${l}`))));
  if (!Object.keys(state.labels).length) $("#labels").append(el("li", { class: "muted" }, "none"));
  return tips;
}

async function pickBranch(b) {
  if (b !== state.branch) versionRequest++;
  state.branch = b;
  renderSide();
  await loadLog(true);
}

async function loadLog(selectTip) {
  const branch = state.branch;
  const request = ++historyRequest;
  const versionAtStart = versionRequest;
  const log = await api(`/api/log?rev=${encodeURIComponent(branch)}&n=200`) || [];
  if (request !== historyRequest || branch !== state.branch) return;
  state.log = log;
  const refs = {};
  for (const [b, h] of Object.entries(state.branches)) (refs[h] ||= []).push(b);
  for (const [l, h] of Object.entries(state.labels)) (refs[h] ||= []).push(`🏷 ${l}`);
  if (!state.log.length) { $("#commits").replaceChildren(el("li", { class: "empty" }, "No versions on this branch yet.")); return; }
  $("#commits").replaceChildren(...state.log.map((c) =>
    el("li", {
      tabindex: 0, "data-h": c.hash, "aria-current": String(c.hash === state.commit),
      onclick: () => pickFromHistory(c.hash, c.hash !== state.branches[branch]),
      onkeydown: (e) => e.key === "Enter" && pickFromHistory(c.hash, c.hash !== state.branches[branch]),
    },
    el("span", { class: "msg", title: c.message }, c.message, c.conflicts?.length ? el("span", { class: "badge" }, ` ${c.conflicts.length} ` ) : null),
    el("span", { class: "meta" }, `${c.author} · ${ago(c.time)} · ${short(c.hash).slice(0, 7)} `,
      refs[c.hash] ? el("span", { class: "refs", title: refs[c.hash].join(", ") }, refs[c.hash][0] + (refs[c.hash].length > 1 ? ` +${refs[c.hash].length - 1}` : "")) : null))));
  if (selectTip && versionAtStart === versionRequest && state.log.length) await pickCommit(state.log[0].hash);
  else if (state.reviewVersion && state.reviewVersion.request === versionRequest) updateVersionHeader(state.reviewVersion);
}

function updateVersionHeader({ h, branch, name, message, merge, belongs }) {
  const version = short(h);
  $("#title").textContent = merge ? `${name} — Merge preview` : name;
  const subtitle = $("#subtitle");
  subtitle.textContent = merge ? `${version} · ${merge.from} → ${merge.into}`
    : state.branches[branch] === h ? `${version} · Latest on ${branch}`
    : belongs ? `${version} · Earlier on ${branch}` : `${version} · Pinned version`;
  subtitle.title = merge ? `${subtitle.textContent} · ${h}` : `${subtitle.textContent} · ${message} · ${h}`;
}

function pickFromHistory(h, pinned) {
  showMsg("");
  return pickCommit(h, undefined, pinned).catch((err) => showMsg(`Couldn't open version ${short(h)}: ${err.message}`));
}

async function pickCommit(h, frame, pinned = false) {
  const request = ++versionRequest;
  const branch = state.branch;
  const belongs = state.log.some((entry) => entry.hash === h);
  if (!pinned || state.mergePreview?.Commit !== h) state.mergePreview = null;
  const merge = state.mergePreview;
  comparison++;
  setShuttle(0); // pause also stops a reverse jog, which runs on a timer
  const current = () => request === versionRequest && state.branch === branch && state.mergePreview === merge;
  let c, tlj, diff;
  try {
    c = state.log.find((x) => x.hash === h) || (await api(`/api/log?rev=${h}&n=1`))[0];
    const baseline = merge?.review.destination || c.parents?.[0];
    [tlj, diff] = await Promise.all([
      readVersion(`/api/timeline?rev=${h}`),
      baseline ? readVersion(`/api/diff?a=${baseline}&b=${h}`) : null,
    ]);
  } catch (err) {
    if (current()) throw err;
    return; // A newer selection owns error reporting too.
  }
  if (!current()) return;
  // The user can jog the old view again while this metadata request is pending.
  if (shuttle) setShuttle(0);
  // Until metadata is ready the old timeline, strip and action target are still visible.
  state.commit = h;
  state.pinned = pinned;
  state.focus = null;
  switchStripRevision(h);
  for (const li of $("#commits").children) li.setAttribute("aria-current", String(li.dataset.h === h));
  state.reviewTimeline = state.tl = tlj;
  state.rate = rat(tlj.timeline.rate) || 24;
  state.changed = new Set((diff?.changes || []).map((x) => x.item));
  state.reviewVersion = { request, h, branch, name: tlj.timeline.name || "Untitled", message: c.message, merge, belongs };
  updateVersionHeader(state.reviewVersion);
  $("#dur").textContent = `/ ${tc(tlj.duration)}`;
  layout();
  redraw();
  const apply = merge ? renderMergePreview(merge, tlj) : null;
  if (!merge) renderDetail(c, tlj, diff);
  tag("");
  const at = merge ? 0 : frame === undefined ? video.currentTime || 0 : frame / state.rate;
  const loaded = await player.load(h, at).catch((e) => showMsg(`Playback: ${e.message}`));
  if (apply && state.mergePreview === merge && loaded) apply.disabled = false;
}

const decidedCount = (merge) => Object.keys(merge.review?.choices || {}).length;

function renderMergePreview(merge, timeline) {
  const detail = $("#detail");
  const conflicts = merge.Conflicts || [];
  const keep = el("button", { type: "button", class: "primary", disabled: true, onclick: () => applyReviewedMerge(merge, keep) }, "Apply merge");
  const back = el("button", { type: "button", class: "ghost", onclick: () => {
    state.mergePreview = null;
    if (merge.returnTo) pickCommit(merge.returnTo).catch((e) => showMsg(e.message));
    else loadLog(true).catch((e) => showMsg(e.message));
  } }, "Discard preview");
  detail.replaceChildren(el("h3", {}, "Merge preview"),
    el("p", { class: "muted" }, `${merge.from} → ${merge.into}`),
    el("p", {}, conflicts.length ? `${conflicts.length} ${conflicts.length === 1 ? "edit needs" : "edits need"} a choice. The preview plays ${merge.into} in those spots until you choose.` : "Play the combined cut before applying it."),
    ...(decidedCount(merge) ? [el("p", { class: "muted" }, `${decidedCount(merge)} decided in this preview. Applying the merge saves ${decidedCount(merge) === 1 ? "that choice" : "those choices"} with it.`)] : []),
    el("div", { class: "acts" }, keep, back));
  if (conflicts.length) detail.append(el("ul", { class: "conflicts" }, conflicts.map((c) => conflictRow(c, timeline.timeline.items, false, true))));
  if (merge.Warnings?.length) detail.append(...syncWarnings(merge.Warnings, timeline.timeline.items));
  return keep;
}

async function applyReviewedMerge(merge, button) {
  if (state.mergePreview !== merge) return;
  if (player.commit !== merge.Commit || player.fingerprint !== merge.review.playback) {
    alertIn($("#detail"), "Open a fresh preview before applying this merge.");
    return;
  }
  button.disabled = true;
  try {
    const result = await api("/api/merge", { from: merge.from, into: merge.into, review: merge.review });
    state.mergePreview = null;
    await pickBranch(merge.into);
    state.sig = "";
    await refresh();
    showMsg(result.Conflicts?.length ? "Merge saved. Choose which edits to keep." : "Merge saved.");
  } catch (err) {
    if (state.mergePreview === merge) alertIn($("#detail"), err.message);
    else showMsg(err.message);
  } finally {
    button.disabled = false;
  }
}

function renderDetail(c, tlj, diff) {
  const d = $("#detail");
  const items = tlj.timeline.items;
  const snapshot = el("p", { class: "muted", role: "status" }, "Local Premiere backup status: checking…");
  const kids = [
    el("h3", {}, c.message),
    el("p", { class: "muted" }, `${c.author} · ${new Date(c.time).toLocaleString()} · ${c.parents?.length > 1 ? "merge" : "version"} ${short(c.hash)}`),
    snapshot,
    el("button", { type: "button", onclick: () => openReview(c) }, "Review version"),
  ];
  if (c.parents?.length) { // history moves in editing words: undo this change, take it into another idea
    const acts = el("div", { class: "acts" },
      el("button", { type: "button", onclick: (e) => historyAct(e, "undo", c.hash, state.branch) }, "Undo this change"));
    const others = Object.keys(state.branches).filter((b) => b !== state.branch).sort();
    if (others.length && !c.conflicts?.length) {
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
  if (c.warnings?.length) kids.push(...syncWarnings(c.warnings, items));

  kids.push(changeSection(c, diff));
  d.replaceChildren(...kids);
  // A snapshot is mutable local storage, unlike the immutable timeline/diff
  // reads. Do not coalesce/cache it or block playback on its status.
  const request = versionRequest;
  const current = () => request === versionRequest && state.commit === c.hash && snapshot.isConnected;
  api(`/api/premiere-snapshot?rev=${encodeURIComponent(c.hash)}`).then((out) => {
    if (!current()) return;
    snapshot.textContent = out.commit === c.hash && out.status === "present-unverified"
      ? "Local Premiere snapshot entry present (not verified) · timeline review only"
      : out.commit === c.hash && out.status === "absent"
      ? "No local Premiere snapshot · VGit timeline review"
      : "Local Premiere backup status unavailable";
  }).catch(() => {
    if (current()) snapshot.textContent = "Local Premiere backup status unavailable";
  });
}

function syncWarnings(warnings, items) {
  return [el("div", { class: "section" }, "Sync warnings"), el("ul", { class: "changes" }, warnings.map((w) =>
    el("li", {}, el("span", { class: "what warn" },
      `${items[w.item]?.name || w.item} ${w.lost ? "lost what it was lined up with" : `drifted ${rat(w.drift).toFixed(2)}s`} (${w.side})`),
      el("button", { type: "button", onclick: () => player.seek(rat(w.at)) }, "Go"))))];
}

function changeSection(commit, previous) {
  const content = el("div");
  const branches = Object.keys(state.branches).filter((b) => b !== state.branch).sort();
  const select = el("select", { id: "changeBaseline" },
    el("option", { value: "" }, "Previous save"),
    branches.map((b) => el("option", { value: b }, `Shared cut with ${b}`)));
  let request;

  function render(diff, message) {
    const regions = diff?.regions || [];
    content.replaceChildren(el("p", { class: "muted", role: "status" },
      message || (diff ? diff.summary || "No changes" : "First version.")));
    if (!regions.length) return;
    const list = el("ul", { class: "changes change-list" });
    const more = el("button", { type: "button", class: "ghost more-changes" });
    let shown = 0;
    function appendChanges() {
      const batch = regions.slice(shown, shown + 100);
      list.append(...batch.map((r) => el("li", {},
        el("span", { class: "what" }, r.what),
        r.before || r.after ? el("button", { type: "button", class: "ghost", onclick: (event) => playChange(diff, r, event.currentTarget.closest("li")) }, "▶ Play change") : null)));
      shown += batch.length;
      more.hidden = shown === regions.length;
      more.textContent = `Show more changes (${regions.length - shown} left)`;
    }
    more.addEventListener("click", appendChanges);
    appendChanges();
    content.append(list, more);
  }

  select.addEventListener("change", async () => {
    if (state.commit !== commit.hash) return;
    request?.abort();
    request = new AbortController();
    const { signal } = request;
    const target = state.branches[select.value];
    comparison++;
    video.pause();
    tag("");
    if (state.tl !== state.reviewTimeline) {
      showTimeline(state.reviewTimeline);
      player.load(commit.hash).catch((err) => showMsg(`Playback: ${err.message}`));
    } else {
      state.focus = null;
    }
    state.changed = new Set();
    redraw();
    if (select.value) render(null, "Comparing versions…");
    try {
      if (select.value && !target) throw new Error("That branch is no longer available.");
      const diff = select.value ? await api(`/api/diff?a=${target}&b=${commit.hash}&shared=1`, undefined, signal) : previous;
      if (signal.aborted || !content.isConnected || state.commit !== commit.hash) return;
      state.changed = new Set((diff?.changes || []).map((x) => x.item));
      render(diff);
      redraw();
    } catch (err) {
      if (!signal.aborted && content.isConnected && state.commit === commit.hash) render(null, err.message);
    }
  });

  render(previous);
  return el("section", {}, el("h4", { class: "section" }, "What changed"),
    branches.length ? el("label", { class: "change-baseline", for: "changeBaseline" }, "Compare with", select) : null,
    content);
}

function showTimeline(timeline, item = null) {
  switchStripRevision(timeline.commit);
  finishScrubSeek();
  state.tl = timeline;
  state.rate = rat(timeline.timeline.rate) || 24;
  state.focus = item;
  $("#dur").textContent = `/ ${tc(timeline.duration)}`;
  layout();
  redraw();
}

// before, then after: the same moment in both versions, with a little context
let comparison = 0;
async function playChange(diff, r, row) {
  const run = ++comparison;
  let side = "comparison";
  row?.querySelector(".err")?.remove();
  const failed = (reason) => {
    if (run !== comparison) return;
    const text = `Couldn’t play ${side}: ${reason}`;
    if (row) alertIn(row, text); else showMsg(text);
  };
  const own = state.reviewTimeline, returnAt = player.commit === own.commit ? video.currentTime : 0;
  setShuttle(0);
  const pad = 1.5, cap = 8; // a long clip plays its first 8 s, not all of it
  try {
    for (const [revision, span, label] of [[diff.a, r.before, "BEFORE"], [diff.b, r.after, "AFTER"]]) {
      if (!span) continue;
      side = label.toLowerCase();
      const timeline = revision === own.commit ? own : await readVersion(`/api/timeline?rev=${revision}`);
      if (run !== comparison) return;
      showTimeline(timeline, r.item);
      tag(label);
      const start = Math.max(0, span.start - pad);
      if (!await player.range(revision, start, Math.min(span.end + pad, start + cap), failed)) break;
    }
  } catch (err) {
    failed(err.message);
  } finally {
    if (run === comparison) {
      tag("");
      showTimeline(own);
      if (player.commit !== own.commit) await player.load(own.commit, returnAt).catch((err) => showMsg(`Playback: ${err.message}`));
    }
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

// In a merge preview, a choice re-runs the preview with it added: the cut
// plays with the decision, and applying the merge saves it in the same step.
async function choosePreview(merge, cf, choice, li) {
  if (state.mergePreview !== merge) return;
  const choices = { ...(merge.review?.choices || {}), [cf.id]: choice };
  li.querySelectorAll("button").forEach((b) => (b.disabled = true));
  try {
    const res = await api("/api/merge/preview", { from: merge.from, into: merge.into, choices });
    if (state.mergePreview !== merge) return;
    state.mergePreview = { ...res, from: merge.from, into: merge.into, returnTo: merge.returnTo };
    await pickCommit(res.Commit, undefined, true);
  } catch (err) {
    li.querySelectorAll("button").forEach((b) => (b.disabled = false));
    alertIn(li, err.status === 409 ? "A branch moved. Open a fresh preview." : err.message);
  }
}

function conflictRow(cf, items, tip, preview = false) {
  const branch = state.branch, expect = state.commit;
  const name = items[cf.item]?.name || cf.item || "timeline";
  const what = {
    same_cell: { in: "two different starts", out: "two different endings" }[cf.field] || `both changed ${cf.field || "it"}`,
    delete_vs_modify: cf.field === "position"
      ? "one side deleted it, the other moved it"
      : "one side deleted it, the other changed it",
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
        await api("/api/resolve", { branch, expect, id: cf.id, choice });
        state.sig = "";
        await refresh();
      } catch (err) {
        e.target.closest("li").querySelectorAll("button").forEach((b) => (b.disabled = false));
        if (err.status === 409) {
          await refresh();
          showMsg("The branch moved. Review the latest version before choosing.");
        } else alertIn(e.target.closest("li"), err.message);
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
      preview
        ? [["ours", "Keep this branch's"], ["theirs", "Take merged-in"], ["base", "Use original"]].map(([choice, label]) =>
          el("button", { type: "button", onclick: (e) => choosePreview(state.mergePreview, cf, choice, e.target.closest("li")) }, label))
        : [act("ours", "Keep this branch's"), act("theirs", "Take merged-in"), act("base", "Use original")]));
}

// Show, don't list: play the disputed moment as it is with this branch's choice,
// then as it would be with the merged-in one (a preview version, nothing decided),
// labelled on the picture, the clip outlined on the timeline.
async function compareConflict(cf, btn) {
  const run = ++comparison;
  const li = btn.closest("li");
  const commit = state.commit, own = state.reviewTimeline;
  const returnAt = video.currentTime;
  btn.disabled = true;
  const ask = (choice) => api(`/api/preview?rev=${commit}&id=${encodeURIComponent(cf.id)}&choice=${choice}`)
    .then(async (p) => ({ ...p, timeline: await api(`/api/timeline?rev=${p.commit}`) }))
    .catch((e) => ({ error: e.message }));
  const choices = [ask("ours"), ask("theirs")];
  try {
    for (const [i, label] of ["YOURS", "THEIRS"].entries()) {
      const p = await choices[i];
      if (run !== comparison) break;
      if (p.error) { alertIn(li, `${label === "YOURS" ? "Yours" : "Theirs"} cannot be shown: ${p.error}`); continue; }
      const sp = p.span || p.before || { start: 0, end: 3 };
      showTimeline(p.timeline, cf.item);
      tag(label);
      const start = Math.max(0, Math.min(sp.start, p.timeline.duration) - 1.5);
      if (!await player.range(p.commit, start, Math.min(sp.end + 1.5, start + 8))) break;
    }
  } catch (err) {
    if (run === comparison) alertIn(li, err.message);
  } finally {
    btn.disabled = false;
    if (run === comparison) {
      showTimeline(own);
      tag("");
      if (player.commit !== commit) await player.load(commit, returnAt).catch((e) => showMsg(`Playback: ${e.message}`));
      redraw();
    }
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

let mergeRequest;
$("#mergeDlg").addEventListener("close", () => mergeRequest?.abort());
$("#mergeBtn").addEventListener("click", () => {
  const f = $("#mergeForm");
  const others = Object.keys(state.branches).filter((b) => b !== state.branch);
  fillBranches(f.from, state.mergePreview?.from || others[0]);
  fillBranches(f.into, state.mergePreview?.into || state.branch);
  f.querySelector(".err").hidden = true;
  $("#mergeDlg").showModal();
});

$("#mergeForm").addEventListener("submit", async (e) => {
  if (e.submitter?.value !== "ok") return;
  e.preventDefault(); // stay open until the server answers
  const f = e.target, err = f.querySelector(".err");
  if (f.from.value === f.into.value) { err.textContent = "Pick two different branches."; err.hidden = false; return; }
  const from = f.from.value, into = f.into.value;
  const returnTo = state.mergePreview?.returnTo || state.commit;
  mergeRequest?.abort();
  const request = new AbortController();
  mergeRequest = request;
  const controls = [f.from, f.into, e.submitter];
  controls.forEach((control) => { control.disabled = true; });
  err.hidden = true;
  try {
    const res = await api("/api/merge/preview", { from, into }, request.signal);
    if (request.signal.aborted || !$("#mergeDlg").open) return;
    if (res.up_to_date) {
      err.textContent = `${into} already has everything from ${from}.`;
      err.hidden = false;
      return;
    }
    $("#mergeDlg").close();
    state.mergePreview = { ...res, from, into, returnTo };
    await pickCommit(res.Commit, undefined, true);
  } catch (x) {
    if ($("#mergeDlg").open && !request.signal.aborted) {
      err.textContent = x.message;
      err.hidden = false;
    } else if (x.name !== "AbortError") showMsg(x.message);
  } finally {
    if (mergeRequest === request) {
      mergeRequest = null;
      controls.forEach((control) => { control.disabled = false; });
    }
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
    await pickBranch(f.name.value.trim());
    state.sig = "";
    await refresh();
  } catch (x) {
    err.textContent = x.message;
    err.hidden = false;
  }
});

// ---------- version review ----------

const reviewDialog = $("#reviewDlg");
let reviewContext;

function reviewTime(frame, rate) { return tc(frame / rate, rate); }

async function openReview(c) {
  comparison++;
  video.pause();
  tag("");
  if (state.tl !== state.reviewTimeline) showTimeline(state.reviewTimeline);
  const time = player.commit === c.hash && player.sb ? Math.min(video.currentTime, player.duration) : 0;
  const rate = state.rate;
  const end = player.commit === c.hash && player.sb ? player.duration : state.reviewTimeline.duration;
  const frame = Math.max(0, Math.min(Math.floor(time * rate + 1e-6), Math.ceil(end * rate - 1e-6) - 1));
  const context = { commit: c.hash, rate, frame, busy: true };
  reviewContext = context;
  $("#reviewForm").reset();
  $("#reviewError").textContent = "";
  $("#reviewVersion").textContent = `${c.message} · ${short(c.hash)}`;
  $("#reviewNoteLabel").textContent = `Note at ${reviewTime(frame, rate)}`;
  $("#reviewLink").hidden = true;
  $("#reviewStatus").textContent = "Loading review…";
  $("#reviewNotes").replaceChildren();
  $("#reviewApprove").disabled = true;
  $("#reviewReload").hidden = true;
  $("#reviewForm button[type=submit]").disabled = true;
  reviewDialog.showModal();
  try {
    context.view = await api(`/api/review/${c.hash}`);
  } catch (err) {
    if (reviewContext === context) $("#reviewStatus").textContent = err.message;
  } finally {
    context.busy = false;
    renderReview(context);
  }
}

function renderReview(context) {
  if (context !== reviewContext || !reviewDialog.open || !context.view) return;
  const v = context.view;
  const current = v.approvals.filter((e) => e.fingerprint === v.fingerprint);
  const outdated = v.approvals.length > current.length;
  const own = v.approvals.find((e) => e.author === v.author);
  const approved = own?.fingerprint === v.fingerprint;
  const matchingPlayback = player.commit === context.commit && player.fingerprint === v.fingerprint && !!player.sb;
  const status = $("#reviewStatus");
  status.textContent = current.length ? `Approved by ${current.map((e) => e.author).join(", ")}` :
    outdated ? "Playback changed since approval" : "Awaiting approval";
  if (!v.can_approve) status.textContent = v.approval_blocker;
  else if (matchingPlayback && player.incomplete) status.textContent = "Restore missing footage and reload playback before approving";
  const approve = $("#reviewApprove");
  approve.textContent = approved ? "Withdraw approval" : "Approve version";
  approve.disabled = context.busy || (!approved &&
    (!v.can_approve || !matchingPlayback || player.incomplete || video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA));
  $("#reviewReload").hidden = matchingPlayback && !player.incomplete || approved;
  $("#reviewReload").disabled = context.busy;
  $("#reviewForm button[type=submit]").disabled = context.busy;

  if (context.renderedView === v) return;
  context.renderedView = v;
  $("#reviewNotes").replaceChildren(...v.notes.map((note) =>
    el("li", {},
      el("button", { type: "button", class: "ghost mono", onclick: async () => {
        reviewDialog.close();
        try { await pickCommit(context.commit, note.frame, true); } catch (err) { showMsg(err.message); }
      } }, reviewTime(note.frame, context.rate)),
      el("span", { class: "muted" }, note.author),
      el("p", {}, note.text))));
}

async function saveReview(context, change) {
  if (!context?.view || context.busy) return false;
  context.busy = true;
  $("#reviewError").textContent = "";
  renderReview(context);
  try {
    context.view = await api(`/api/review/${context.commit}`, change);
    return true;
  } catch (err) {
    if (err.status === 409) {
      context.view = await api(`/api/review/${context.commit}`).catch(() => context.view);
    }
    if (reviewContext === context) $("#reviewError").textContent = err.message;
    return false;
  } finally {
    context.busy = false;
    renderReview(context);
  }
}

$("#reviewForm").addEventListener("submit", async (e) => {
  e.preventDefault();
  const context = reviewContext;
  const input = $("#reviewText"), text = input.value;
  if (await saveReview(context, { kind: "note", frame: context.frame, text }) &&
      context === reviewContext && input.value === text) input.value = "";
});

$("#reviewApprove").addEventListener("click", () => {
  const context = reviewContext, v = context.view;
  const approved = v.approvals.some((e) => e.author === v.author && e.fingerprint === v.fingerprint);
  saveReview(context, { kind: approved ? "revoke" : "approve", expect: player.fingerprint });
});

$("#reviewReload").addEventListener("click", async () => {
  const context = reviewContext;
  context.busy = true;
  renderReview(context);
  try {
    if (player.commit === context.commit) await player.load(context.commit, context.frame / context.rate, true);
    else await pickCommit(context.commit, context.frame, true);
    context.view = await api(`/api/review/${context.commit}`);
    $("#reviewError").textContent = "";
  } catch (err) {
    if (context === reviewContext) $("#reviewError").textContent = err.message;
  } finally {
    context.busy = false;
    renderReview(context);
  }
});

for (const event of ["loadeddata", "seeked", "emptied"]) {
  video.addEventListener(event, () => { if (reviewContext) renderReview(reviewContext); });
}

$("#reviewShare").addEventListener("click", async () => {
  const context = reviewContext;
  const url = new URL("/", location.href);
  url.searchParams.set("v", context.commit);
  url.searchParams.set("frame", String(context.frame));
  try {
    await navigator.clipboard.writeText(url.href);
    if (context === reviewContext) $("#reviewError").textContent = "Frame link copied.";
  } catch {
    if (context !== reviewContext) return;
    const field = $("#reviewLink");
    field.hidden = false;
    field.value = url.href;
    field.select();
  }
});

// ---------- start: and stay current as editors and agents commit ----------

async function start() {
  const params = new URLSearchParams(location.search);
  const version = params.get("v");
  const frame = Number(params.get("frame") || 0);
  const shared = /^[0-9a-f]{64}$/.test(version || "") && Number.isSafeInteger(frame) && frame >= 0;
  state.pinned = shared;
  await refresh();
  if (shared) {
    try {
      await pickCommit(version, frame, true);
    } catch {
      await loadLog(true);
      showMsg("This shared version is unavailable in this repository.");
    }
  }
}

start().catch((e) => { $("#title").textContent = "Can't reach vgit"; showMsg(e.message); });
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
