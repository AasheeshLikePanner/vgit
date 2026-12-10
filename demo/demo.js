const player = document.querySelector("#player");
const now = document.querySelector("#now");
const result = document.querySelector("#result");
const previews = document.querySelectorAll("[data-preview]");
const names = { editor: "Editor", agent: "Agent" };
let request = 0;

function selectPreview(side) {
  previews.forEach(button => button.setAttribute("aria-pressed", String(button.dataset.preview === side)));
}

async function play(side, fullCut) {
  const id = ++request;
  const name = names[side];
  selectPreview(fullCut ? null : side);
  result.textContent = fullCut ? `${name}’s cut kept · conflict resolved` : "";
  now.textContent = fullCut ? "Resolved sequence" : `Shot 2 · ${name}`;
  player.src = `media/${fullCut ? "chosen-" : ""}${side}.mp4`;
  try {
    await player.play();
  } catch (error) {
    if (id === request && error.name !== "AbortError") {
      result.textContent = "Playback could not start. Use the video controls to retry.";
    }
  }
}

previews.forEach(button => button.addEventListener("click", () => play(button.dataset.preview, false)));
document.querySelectorAll("[data-pick]").forEach(button => {
  button.addEventListener("click", () => play(button.dataset.pick, true));
});

document.querySelector("#reset").addEventListener("click", () => {
  request++;
  player.pause();
  player.removeAttribute("src");
  player.load();
  selectPreview(null);
  result.textContent = "";
  now.textContent = "Sound on · Shot 2";
});
