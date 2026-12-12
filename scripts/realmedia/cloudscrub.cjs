const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright");
const scrubTimeout = Number(process.env.VGIT_SCRUB_TIMEOUT_MS || 30000);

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
    await page.waitForFunction(() => {
      const bounds = document.querySelector("#strip")?.getBoundingClientRect();
      return bounds && bounds.width > 500 && bounds.height > 20;
    });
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
      return image.evaluate(async (img, { target, duration, timeout }) => {
        const deadline = performance.now() + timeout;
        while (performance.now() < deadline) {
          const frame = img.dataset.frame;
          const src = img.currentSrc;
          const time = frame ? Number(new URL(frame, location.href).searchParams.get("t")) : NaN;
          if (!img.hidden && img.complete && src === img.src && Math.abs(time - target) < duration / 400 && img.naturalWidth > 0) {
            try {
              await img.decode();
            } catch (error) {
              if (src === img.src) throw error;
            }
            if (src === img.src && frame === img.dataset.frame && !img.hidden) {
              return { time, ms: Math.round(performance.now() - window.scrubStarted), pixels: img.naturalWidth };
            }
          }
          await new Promise(requestAnimationFrame);
        }
        throw new Error(`No decoded scrub frame near ${target}s`);
      }, { target, duration: timeline.duration, timeout: scrubTimeout });
    }
    // Start beyond the first three playback pieces loaded on page open.
    const targets = [0.12, 0.22, 0.36, 0.48, 0.61, 0.73, 0.86, 0.96];
    for (const phase of ["cold", "repeat"]) {
      for (const fraction of targets) {
        // Same canvas pixel in both passes so the repeat requests the same frame.
        const x = xAt(fraction);
        const target = (x - rect.x) / rect.width * timeline.duration;
        const response = phase === "cold"
          ? page.waitForResponse(r => isFrame(r) && Math.abs(Number(new URL(r.url()).searchParams.get("t")) - target) < 0.14,
            { timeout: scrubTimeout })
          : null;
        const [sample, r] = await Promise.all([page.mouse.move(x, y).then(() => displayed(target)), response]);
        if (r) {
          assert.equal(r.status(), 200);
          assert.equal(r.headers()["x-vgit-playback-incomplete"], undefined, "offline slate");
          if (process.env.VGIT_PREPARE_REVIEW === "1") {
            assert.equal(r.headers()["x-vgit-frame-source"], "playback", "expected a prepared frame");
          }
          if (process.env.VGIT_REQUIRE_RAW === "1") {
            assert.equal(r.headers()["x-vgit-frame-source"], undefined, "cold scrub came from a playback piece");
            const digest = createHash("sha256").update(await r.body()).digest("hex");
            console.log(`frame-sha256 ${sample.time.toFixed(6)} ${digest}`);
          }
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
    // Start an unvisited request against the 4K source, then jump to one of
    // the frames warmed by the first pass.
    const slowX = xAt(0.57);
    const slowTarget = (slowX - rect.x) / rect.width * timeline.duration;
    await Promise.all([
      page.waitForRequest(request => {
        const url = new URL(request.url());
        return url.pathname === `/api/frame/${timeline.commit}` && Math.abs(Number(url.searchParams.get("t")) - slowTarget) < 0.14;
      }, { timeout: 5000 }),
      page.mouse.move(slowX, y),
    ]);
    const hotX = xAt(targets[1]);
    await page.mouse.move(hotX, y);
    const replacement = await displayed((hotX - rect.x) / rect.width * timeline.duration);
    assert(replacement.ms < 900, `Latest frame waited on obsolete work: ${replacement.ms} ms`);
    console.log(`warm target replaced an unvisited request in ${replacement.ms} ms`);
    console.log(summary("cold"));
    console.log(summary("repeat"));
    await page.mouse.down();
    const drop = xAt(0.425); // a piece outside the warm-up positions
    await page.mouse.move(drop, y, { steps: 8 });
    const released = performance.now();
    await page.mouse.up();
    const dropTime = (drop - rect.x) / rect.width * timeline.duration;
    const landing = await page.evaluate(async ({ target, duration, timeout }) => {
      const image = document.querySelector("#scrub");
      const video = document.querySelector("#video");
      const start = performance.now();
      let exactStill;
      while (performance.now() < start + timeout) {
        const time = image.dataset.frame ? Number(new URL(image.dataset.frame, location.href).searchParams.get("t")) : NaN;
        if (exactStill === undefined && !image.hidden && image.complete && image.naturalWidth > 0 &&
            Math.abs(time - target) < duration / 400) exactStill = performance.now() - start;
        if (video.paused && !video.seeking && video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA &&
            Math.abs(video.currentTime - target) < 0.14 && image.hidden) {
          return { exactStill, player: performance.now() - start };
        }
        await new Promise(requestAnimationFrame);
      }
      throw new Error(`No decoded player frame near ${target}s after release`);
    }, { target: dropTime, duration: timeline.duration, timeout: scrubTimeout });
    const elapsed = Math.round(performance.now() - released);
    const firstPicture = Math.round(Math.max(0, elapsed - landing.player) + (landing.exactStill ?? landing.player));
    console.log(`drag release at ${dropTime.toFixed(3)}s → exact picture in ${firstPicture} ms, decoded player frame in ${elapsed} ms`);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
}
bench().catch(error => { console.error(error); process.exitCode = 1; });
