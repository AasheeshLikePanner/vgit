// Everything on this page comes from demo.json, which
// scripts/realmedia/dialoguelab.sh writes from what vgit stored.
const player = document.querySelector("#player");
const now = document.querySelector("#now");
const result = document.querySelector("#result");
const sidesEl = document.querySelector("#sides");
let request = 0;
let data;

const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const dur = s => s.out - s.in;
const secs = x => `${x.toFixed(2)} s`;

function strip(side) {
  const total = Math.max(...["base", "editor", "agent"].map(k => data[k].shots.reduce((t, s) => t + dur(s), 0)));
  const row = el("div", "strip");
  row.setAttribute("role", "img");
  side.shots.forEach((s, i) => {
    const shot = el("div", i === data.disputed_shot ? "shot disputed" : "shot", String(i + 1));
    shot.style.flexBasis = `${(dur(s) / total) * 100}%`;
    if (i === data.disputed_shot) {
      const at = (data.line_starts - s.in) / dur(s);
      const mark = el("i", at < 0 ? "line clipped" : "line");
      mark.style.left = `${Math.max(0, at) * 100}%`;
      shot.append(mark);
    }
    row.append(shot);
  });
  const shot = side.shots[data.disputed_shot];
  const base = data.base.shots[data.disputed_shot];
  const lead = data.line_starts - shot.in;
  const note = lead >= 0
    ? `Starts ${secs(shot.in - base.in)} later · the line begins ${secs(lead)} in`
    : `Starts ${secs(shot.in - base.in)} later · cuts ${secs(-lead)} into the line`;
  row.setAttribute("aria-label", `Three shots; shot 2 ${note.toLowerCase()}`);
  return [row, el("p", lead >= 0 ? "note" : "note warn", note)];
}

function card(key) {
  const side = data[key];
  const c = el("article", "side");
  c.dataset.side = key;
  const head = el("div", "head");
  head.append(el("code", "branch", side.branch));
  if (side.agent) head.append(el("span", "tag", "agent"));
  head.append(el("span", "author", side.author));
  c.append(head, el("p", "message", side.message), el("p", "version", `version ${side.version}`), ...strip(side));
  const buttons = el("div", "buttons");
  const play = el("button", "play", "Play this cut");
  play.type = "button";
  play.setAttribute("aria-pressed", "false");
  play.addEventListener("click", () => show(key, false));
  const keep = el("button", "keep", "Keep this one");
  keep.type = "button";
  keep.addEventListener("click", () => show(key, true));
  buttons.append(play, keep);
  c.append(buttons);
  return c;
}

async function show(key, keep) {
  const id = ++request;
  const side = data[key];
  sidesEl.querySelectorAll(".play").forEach(b => b.setAttribute("aria-pressed", String(!keep && b.closest(".side").dataset.side === key)));
  sidesEl.querySelectorAll(".side").forEach(c => c.classList.toggle("kept", keep && c.dataset.side === key));
  result.textContent = keep ? `Kept ${side.branch} (${side.author}) · conflict resolved, whole cut playing` : "";
  now.textContent = keep ? "Resolved cut" : `Shot 2 · ${side.branch}`;
  player.src = `media/${keep ? "chosen-" : ""}${key}.mp4`;
  try {
    await player.play();
  } catch (error) {
    if (id === request && error.name !== "AbortError") result.textContent = "Playback could not start. Use the video controls to retry.";
  }
}

document.querySelector("#reset").addEventListener("click", () => {
  request++;
  player.pause();
  player.removeAttribute("src");
  player.load();
  sidesEl.querySelectorAll(".play").forEach(b => b.setAttribute("aria-pressed", "false"));
  sidesEl.querySelectorAll(".side").forEach(c => c.classList.remove("kept"));
  result.textContent = "";
  now.textContent = "Sound on";
});

fetch("demo.json")
  .then(r => r.json())
  .then(d => { data = d; sidesEl.append(card("editor"), card("agent")); })
  .catch(() => { result.textContent = "The conflict data could not load."; });
