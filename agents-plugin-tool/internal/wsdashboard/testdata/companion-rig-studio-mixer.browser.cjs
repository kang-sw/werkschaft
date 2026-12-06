// Run by TestCompanionRigStudioMixerBrowser: Rig Studio Event Simulator
// parity in headless Chromium for a declarative `update` script playing a
// looping base, masked one-shot overlay re-triggered by seq, named section,
// zero update-result traffic on holds, clip:mark + swapLaptop round-trip,
// and untouched selected clip / playhead / play state throughout.
"use strict";
const assert = require("node:assert/strict");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, packID] = process.argv.slice(2);

async function studioReady(page) {
  await page.waitForFunction(id => {
    const state = window.WsRigStudio?.getState();
    return state?.packId === id && window.WsRigStudio.getStageDebug()?.ready && window.WsRigStudio.getStageDebug().renderCount >= 3;
  }, packID, { timeout: 45_000 });
}

async function waitSim(page, key, want, timeout = 20_000) {
  await page.waitForFunction(([k, w]) => document.getElementById("studioSim")?.dataset[k] === w, [key, want], { timeout })
    .catch(async error => {
      const got = await page.evaluate(k => document.getElementById("studioSim")?.dataset[k] ?? "", key);
      const log = await page.locator("#studioSimLog li").allTextContents();
      throw new Error("simulator " + key + "=" + JSON.stringify(got) + " want " + want + "; log: " + log.join(" | ") + ": " + error.message);
    });
}

async function readOwnerState(page) {
  return page.evaluate(() => {
    const st = window.WsCompanion?._rigStudio?.state;
    return {
      selectedKey: st?.selectedKey ?? "",
      playTime: st?.playTime ?? -1,
      v2Total: st?.v2Total ?? -1,
      playing: Boolean(st?.playing),
    };
  });
}

async function readMixer(page) {
  return page.evaluate(() => window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.() ?? null);
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"],
  });
  const errors = [];
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: "dark" });
  await context.addInitScript(() => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error("No service workers in fixture"); };
    window.__smStats = { updateResult: 0, alive: 0 };
    window.addEventListener("message", ev => {
      const d = ev.data;
      if (!d || typeof d !== "object") return;
      if (d.type === "update-result") window.__smStats.updateResult++;
      else if (d.type === "alive") window.__smStats.alive++;
    });
  });

  const page = await context.newPage();
  page.on("pageerror", err => errors.push("pageerror: " + err.message));
  try {
    await page.goto(base + "/companion/studio?pack=" + encodeURIComponent(packID));
    await studioReady(page);
    await waitSim(page, "status", "active");
    await waitSim(page, "contract", "update");

    // Lock an explicit owner clip selection and non-zero playhead before opening Mode D.
    await page.evaluate(async () => {
      const S = window.WsCompanion._rigStudio;
      await S.selectClip("desk_loop");
      S.setPlaying(false);
      S.state.playTime = 0.42;
      S.state.v2Total = 0.42;
      S.evaluateCurrentPose();
    });
    const beforePaused = await readOwnerState(page);
    assert.equal(beforePaused.selectedKey, "desk_loop");
    assert.equal(beforePaused.playTime, 0.42);
    assert.equal(beforePaused.v2Total, 0.42);
    assert.equal(beforePaused.playing, false);

    // Open Mode D: update loop activates and plays the looping base layer.
    await page.locator('[data-drawer-tab="sm"]').click();
    await waitSim(page, "playback", "update");
    await page.waitForFunction(() => {
      const m = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const base = m?.layers?.find(l => l.id === "base");
      return base && base.clip === "desk_loop" && base.weight > 0.5 && base.time > 0.05;
    }, null, { timeout: 15_000 });
    const t0 = (await readMixer(page)).layers.find(l => l.id === "base").time;
    await page.waitForFunction(prev => {
      const base = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.()?.layers?.find(l => l.id === "base");
      return base && base.time !== prev;
    }, t0, { timeout: 5_000 });
    const stageWhileRunning = await page.evaluate(() => window.WsRigStudio?.getStageDebug?.() || null);
    assert.equal(stageWhileRunning?.frameDriverActive, true, "simulator mixer drives frames through the single stage rAF");

    // Hold check: across >=1s of steady hold (proven by an alive ack), ZERO update-result messages arrive.
    const holdStart = await page.evaluate(() => ({ ...window.__smStats }));
    await page.waitForFunction(prevAlive => window.__smStats.alive > prevAlive, holdStart.alive, { timeout: 5_000 });
    const holdEnd = await page.evaluate(() => ({ ...window.__smStats }));
    assert.equal(holdEnd.updateResult, holdStart.updateResult,
      "zero Worker update-result messages emitted during steady hold: " + JSON.stringify({ holdStart, holdEnd }));
    console.log("hold verified: alive=" + holdEnd.alive + ", updateResult unchanged=" + holdEnd.updateResult);

    // Masked one-shot overlay + clip:mark + re-trigger by seq.
    await page.locator("#studioSim details").evaluateAll(els => els.forEach(el => { el.open = true; }));
    await page.locator('[data-sim-preset="lead_tool"]').first().click();
    await page.waitForFunction(() => {
      const m = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const ov = m?.layers?.find(l => l.id === "greet");
      return ov && ov.clip === "wave_hi" && ov.weight > 0.05 && !ov.finished;
    }, null, { timeout: 10_000 });

    // Wait for wave_peak clip:mark to fire into the simulator log and overlay to finish.
    await page.waitForFunction(() => {
      const items = [...document.querySelectorAll("#studioSimLog li")].map(el => el.textContent || "");
      return items.some(line => line.includes("clip:mark") && line.includes("wave_peak"));
    }, null, { timeout: 10_000 });
    await page.waitForFunction(() => {
      const m = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const ov = m?.layers?.find(l => l.id === "greet");
      return ov && ov.finished === true && ov.weight === 0;
    }, null, { timeout: 10_000 });

    // Re-trigger the same overlay via incremented seq.
    await page.locator('[data-sim-preset="lead_tool"]').first().click();
    await page.waitForFunction(() => {
      const m = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const ov = m?.layers?.find(l => l.id === "greet");
      return ov && ov.clip === "wave_hi" && !ov.finished && ov.weight > 0.05;
    }, null, { timeout: 10_000 });
    console.log("masked overlay + seq re-trigger + clip:mark verified");

    // Named section ("groove": 0.5s..1.5s inside desk_loop).
    await page.locator('[data-sim-preset="lead_replying"]').first().click();
    await page.waitForFunction(() => /"section": "groove"/.test(document.getElementById("studioSimIntent")?.textContent || ""), null, { timeout: 10_000 });
    await page.waitForFunction(() => {
      const base = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.()?.layers?.find(l => l.id === "base");
      return base && base.clip === "desk_loop" && base.time >= 0.5 && base.time <= 1.55;
    }, null, { timeout: 10_000 });
    console.log("named section groove verified");

    // session:switch -> pendingLaptopSwap -> ctx.swapLaptop() clears flag and logs entry.
    await page.locator('[data-sim-preset="session_switch"]').first().click();
    await page.waitForFunction(() => {
      const items = [...document.querySelectorAll("#studioSimLog li")].map(el => el.textContent || "");
      return items.some(line => line.includes("swapLaptop"));
    }, null, { timeout: 10_000 });
    await waitSim(page, "pendingSwap", "false");
    console.log("pendingLaptopSwap / swapLaptop round-trip verified");

    // Hard invariant: owner selection, playhead, and play state are untouched during and after Stop.
    assert.deepEqual(await readOwnerState(page), beforePaused, "owner state untouched while simulator runs");
    await page.locator('[data-sim-action="stop"]').click();
    await waitSim(page, "playback", "idle");
    assert.equal(await readMixer(page), null, "stopping clears simulator mixer lanes");
    const stageAfterStop = await page.evaluate(() => window.WsRigStudio?.getStageDebug?.() || null);
    assert.equal(stageAfterStop?.frameDriverActive, false, "stopping detaches stage frame driver");
    assert.deepEqual(await readOwnerState(page), beforePaused, "owner state untouched after stopping simulator");

    // Second check: when owner clip is already playing (state.playing === true), simulator suspends
    // stage transport without mutating state.playing or advancing state.playTime/v2Total while active.
    await page.evaluate(() => {
      const S = window.WsCompanion._rigStudio;
      S.state.playTime = 0.25;
      S.state.v2Total = 0.25;
      S.setPlaying(true);
    });
    const beforePlaying = await readOwnerState(page);
    assert.equal(beforePlaying.playing, true);
    await page.locator('[data-sim-preset="lead_tool"]').first().click();
    await waitSim(page, "playback", "update");
    await page.waitForFunction(() => {
      const base = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.()?.layers?.find(l => l.id === "base");
      return base && base.weight > 0.5;
    }, null, { timeout: 10_000 });
    const frozenAt = await readOwnerState(page);
    assert.equal(frozenAt.selectedKey, beforePlaying.selectedKey);
    assert.equal(frozenAt.playing, true, "state.playing stays true without mutation");
    await page.waitForFunction(prevAlive => window.__smStats.alive > prevAlive,
      await page.evaluate(() => window.__smStats.alive), { timeout: 5_000 });
    const stillFrozen = await readOwnerState(page);
    assert.equal(stillFrozen.playTime, frozenAt.playTime, "owner playTime does not drift while simulator owns VRM");
    assert.equal(stillFrozen.v2Total, frozenAt.v2Total, "owner v2Total does not drift while simulator owns VRM");
    assert.equal(stillFrozen.playing, true);
    await page.locator('[data-sim-action="stop"]').click();
    await waitSim(page, "playback", "idle");
    assert.equal((await readOwnerState(page)).selectedKey, beforePlaying.selectedKey);
    assert.equal((await readOwnerState(page)).playing, true);
    console.log("owner playing=true transport suspension and invariant verified");

    assert.deepEqual(errors, [], "no page errors");
    console.log("PASS companion-rig-studio-mixer");
  } finally {
    await browser.close();
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
