const assert = require("node:assert/strict");
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright");

async function bench() {
  const browser = await chromium.launch({ channel: "chrome" });
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    const base = process.argv[2];
    const timelineResponse = page.waitForResponse(response => new URL(response.url()).pathname === "/api/timeline");
    await page.goto(base, { waitUntil: "domcontentloaded" });
    const timeline = await (await timelineResponse).json();
    assert(timeline.duration > 55, "expected the mixed-rate source fixture");
    const strip = page.locator("#strip");
    const image = page.locator("#scrub");
    const rect = await strip.boundingBox();
    assert(rect && rect.width > 500 && rect.height > 20, "timeline canvas must be visible");
    const y = rect.y + 15;
    const xAt = fraction => Math.round(rect.x + fraction * rect.width);
    await strip.evaluate(canvas => {
      canvas.addEventListener("pointermove", () => { window.scrubStarted = performance.now(); }, { capture: true });
    });
    const results = [];
    function isFrame(response) {
      const url = new URL(response.url());
      return url.pathname === `/api/frame/${timeline.commit}`;
    }
    async function displayed(target) {
      return image.evaluate(async (img, { target, duration }) => {
        const deadline = performance.now() + 30000;
        while (performance.now() < deadline) {
          const time = Number(new URL(img.src || location.href).searchParams.get("t"));
          if (!img.hidden && Math.abs(time - target) < duration / 400 && img.naturalWidth > 0) {
            await img.decode();
            return { time, ms: Math.round(performance.now() - window.scrubStarted), pixels: img.naturalWidth };
          }
          await new Promise(requestAnimationFrame);
        }
        throw new Error(`No decoded scrub frame near ${target}s`);
      }, { target, duration: timeline.duration });
    }
    const targets = [0.10, 0.22, 0.36, 0.48, 0.61, 0.73, 0.86, 0.96];
    for (const phase of ["cold", "repeat"]) {
      for (const fraction of targets) {
        // Same canvas pixel in both passes so the repeat requests the same frame.
        const x = xAt(fraction);
        const target = (x - rect.x) / rect.width * timeline.duration;
        const response = phase === "cold"
          ? page.waitForResponse(r => isFrame(r) && Math.abs(Number(new URL(r.url()).searchParams.get("t")) - target) < 0.14,
            { timeout: 30000 })
          : null;
        await page.mouse.move(x, y);
        const sample = await displayed(target);
        if (response) {
          const r = await response;
          assert.equal(r.status(), 200);
          assert.equal(r.headers()["x-vgit-playback-incomplete"], undefined, "offline slate");
        }
        results.push({ phase, ...sample });
        console.log(`${phase} ${sample.time.toFixed(3)}s → ${sample.ms} ms (${sample.pixels}px)`);
      }
    }
    for (const fraction of targets.slice(0, 7)) await page.mouse.move(xAt(fraction), y);
    const final = xAt(targets.at(-1));
    await page.mouse.move(final, y);
    const latest = await displayed((final - rect.x) / rect.width * timeline.duration);
    console.log(`burst settled on ${latest.time.toFixed(3)}s in ${latest.ms} ms after the last pointer event`);
    function summary(phase) {
      const times = results.filter(row => row.phase === phase).map(row => row.ms).sort((a, b) => a - b);
      return `${phase}: median ${(times[3] + times[4]) / 2} ms, max ${times.at(-1)} ms (${times.length} targets)`;
    }
    console.log(summary("cold"));
    console.log(summary("repeat"));
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
}
bench().catch(error => { console.error(error); process.exitCode = 1; });
