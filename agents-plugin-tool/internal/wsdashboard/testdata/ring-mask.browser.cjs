// Production ring geometry and raster isolation at every discrete beat.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
(async () => {
  const browser = await chromium.launch({ headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 96, height: 96 }, deviceScaleFactor: 1 });
    const assets = path.join(__dirname, "../assets");
    const motion = fs.readFileSync(path.join(assets, "dashboard-motion.css"), "utf8");
    const keyframes = fs.readFileSync(path.join(__dirname, "../../wswhiteboard/assets/page.css"), "utf8").match(/@keyframes ws-ring-chase[^\n]*/)[0];
    assert.ok(!keyframes.includes("stroke-dashoffset"));
    await page.setContent('<style>' + motion + keyframes +
      ':root{--T8:1s;--hb-ring:#fff}body{margin:0;background:#111}.hud-ring{position:absolute;left:32px;top:32px;width:24px;height:24px;border-radius:7px}.hud-emblem{position:absolute;left:35px;top:35px;width:18px;height:18px;background:#375a91}</style><div class="hud-emblem"></div><div class="hud-ring"></div>');
    await page.addScriptTag({ content: 'var doc=document;\n' + fs.readFileSync(path.join(assets, "dashboard-animation.js"), "utf8") + '\nanimationRingSvg(document.querySelector(".hud-ring"), true);' });
    await page.evaluate(() => document.getAnimations().forEach(a => a.pause()));
    const mask = page.locator(".ws-ring-mask").first();
    const bounds = await mask.boundingBox();
    const center = await page.screenshot({ clip: { x: 40, y: 40, width: 8, height: 8 } });
    for (let step = 0; step < 8; step++) {
      await page.evaluate(step => document.getAnimations().forEach(a => { a.currentTime = step * 125; }), step);
      assert.deepEqual(await mask.boundingBox(), bounds, "stationary mask at beat " + step);
      assert.deepEqual(await page.screenshot({ clip: { x: 40, y: 40, width: 8, height: 8 } }), center, "no center fill at beat " + step);
      assert.equal(await mask.evaluate(e => getComputedStyle(e).transform), "none");
      assert.equal(await mask.evaluate(e => getComputedStyle(e).borderRadius), "7px");
    }
    await page.evaluate(() => document.getAnimations().forEach(a => a.play()));
    await page.waitForTimeout(250); // Warm compositor layers before measuring paints.
    const cdp = await page.context().newCDPSession(page);
    await cdp.send("Tracing.start", { categories: "devtools.timeline", transferMode: "ReturnAsStream" });
    await page.waitForTimeout(1100); // Observe a complete eight-beat animation cycle.
    const complete = new Promise(resolve => cdp.once("Tracing.tracingComplete", resolve));
    await cdp.send("Tracing.end");
    const { stream } = await complete;
    let trace = "";
    for (;;) {
      const chunk = await cdp.send("IO.read", { handle: stream });
      trace += chunk.data;
      if (chunk.eof) break;
    }
    await cdp.send("IO.close", { handle: stream });
    const paints = JSON.parse(trace).traceEvents.filter(e => e.name === "Paint");
    assert.equal(paints.length, 0, "steady-state sweeps never paint");
    console.log("PASS ring masks: 8 stationary beats, no center fill, zero steady-state Paint events");
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
