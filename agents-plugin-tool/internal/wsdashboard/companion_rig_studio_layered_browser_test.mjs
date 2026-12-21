// Run by TestCompanionRigStudioLayeredCaptureBrowser: Rig Studio Mode D
// layered replay capture end to end in headless Chromium against the real
// built bundles, SM update worker, Studio stage and live Stage memory slot.
// Assertions cover the PNG contact sheet, timestamped layer/fade/mark/spawn
// timelines (TTL expiry, owner change, sticker eviction, horizon TTL), live
// Studio + closure + host-RAM memory restoration, local preview with
// expandable/copyable events, a solo capture baseline, and a real SSE
// layered command bounded-cancelled while held at replay sandbox readiness with
// no late upload, preview, mutation or state drift.
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
const localRequire = createRequire(import.meta.url);
const { applyDefaultTimeouts, waitUntil } = localRequire("../wstestutil/js/testwait.cjs");
const playwrightRequire = createRequire((process.env.NODE_PATH || "") + "/");
const { chromium } = playwrightRequire(process.env.WS_PLAYWRIGHT_MODULE);

const [base, packID, shots, controlURL] = process.argv.slice(2);
assert.ok(base && packID && shots && controlURL, "expected base, packID, shots dir and control URL");
const STAGE_RID = "alpha01";
const MEMORY_SUFFIX = "/state-machine/memory";
const SMOKE_TIMES = [0, 1.15, 2.3, 3.45];

async function shot(page, name) {
  fs.mkdirSync(shots, { recursive: true });
  await page.screenshot({ path: path.join(shots, name) });
}

async function studioReady(page) {
  await page.waitForFunction(id => {
    const state = window.WsRigStudio?.getState();
    const debug = window.WsRigStudio?.getStageDebug?.();
    return state?.packId === id && debug?.ready && debug.renderCount >= 3;
  }, packID);
}

async function simData(page, key) {
  return page.evaluate(k => document.getElementById("studioSim")?.dataset[k] ?? "", key);
}

async function waitSim(page, key, want) {
  await page.waitForFunction(([k, w]) => document.getElementById("studioSim")?.dataset[k] === w, [key, want])
    .catch(async error => {
      const log = await page.locator("#studioSimLog li").allTextContents().catch(() => []);
      throw new Error("simulator " + key + "=" + JSON.stringify(await simData(page, key)) + " want " + want +
        "; log: " + log.join(" | ") + ": " + error.message);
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

async function liveIntent(page) {
  return (await page.locator("#studioSimIntent").textContent()) || "";
}

async function waitIntent(page, want) {
  await page.waitForFunction(w => (document.getElementById("studioSimIntent")?.textContent || "").includes(w), want)
    .catch(async error => {
      const log = await page.locator("#studioSimLog li").allTextContents().catch(() => []);
      throw new Error("simulator intent did not include " + JSON.stringify(want) + "; intent: " +
        (await liveIntent(page)).slice(0, 1000) + "; log: " + log.join(" | ") + ": " + error.message);
    });
}

async function closePreview(page) {
  await page.locator("#studioCapturePreview header button").click();
  await page.locator("#studioCapturePreview").waitFor({ state: "detached" });
}

async function waitPreviewImage(page) {
  await page.waitForFunction(() => {
    const img = document.querySelector("#studioCapturePreview img");
    return !!img && img.complete && img.naturalWidth > 0 && img.naturalHeight > 0;
  });
}

async function daemonMemory(page) {
  return page.evaluate(async id => {
    const response = await fetch("/api/companion/packs/" + encodeURIComponent(id) + "/state-machine/memory", { credentials: "same-origin" });
    return {
      status: response.status,
      expiresAtMs: response.headers.get("x-companion-memory-expires-at-ms"),
      body: response.status === 200 ? await response.json() : null,
    };
  }, packID);
}

async function openStage(page) {
  await page.goto(base + "/s/" + STAGE_RID);
  await page.frameLocator(".sframe.on").locator("#grid").waitFor();
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent("ws-companion-config", {
    detail: { enabled: true, director: "rules", pack, preset: "" },
  })), packID);
  await page.waitForFunction(pack => {
    const state = window.WsCompanion?.debugStage?.();
    return state?.pack === pack && state.renderer === "vrm" && state.vrm?.loaded && state.vrm.framesRendered >= 2;
  }, packID).catch(async error => {
    throw new Error("stage " + JSON.stringify(await page.evaluate(() => window.WsCompanion?.debugStage?.() ?? null)) + ": " + error.message);
  });
  await page.waitForFunction(() => window.WsCompanion?.debugStage?.()?.vrm?.expression === "happy")
    .catch(async error => {
      throw new Error("live stage did not reach memory-backed happy: " + JSON.stringify(await page.evaluate(() => window.WsCompanion?.debugStage?.() ?? null)) + ": " + error.message);
    });
}

function near(value, want) { return Math.abs(value - want) <= 0.011; }

function assertLayeredEvents(events) {
  assert.ok(Array.isArray(events) && events.length > 0, "layered_events is a nonempty array");
  assert.ok(events.length <= 256, "layered_events respects the 256-event cap: " + events.length);
  for (let i = 0; i < events.length; i++) {
    const e = events[i];
    assert.ok(e && typeof e === "object", "event object at " + i);
    assert.ok(Number.isFinite(e.t_sec) && e.t_sec >= 0 && e.t_sec <= SMOKE_TIMES[SMOKE_TIMES.length - 1] + 1e-6,
      "event t_sec in horizon at " + i + ": " + JSON.stringify(e));
    if (i > 0) assert.ok(e.t_sec >= events[i - 1].t_sec - 1e-9, "events are timestamp-sorted at " + i + ": " + JSON.stringify(events[i - 1]) + " / " + JSON.stringify(e));
  }
  const ofType = type => events.filter(e => e.type === type);
  const layers = ofType("layer");
  const fades = ofType("fade");
  const marks = ofType("mark");
  const spawns = ofType("spawn");
  assert.equal(events.length, layers.length + fades.length + marks.length + spawns.length,
    "only layer/fade/mark/spawn events are recorded");
  const check = (e, want, label) => {
    assert.ok(e, "missing " + label);
    assert.ok(near(e.t_sec, want.t), label + " t=" + e.t_sec + " want " + want.t + ": " + JSON.stringify(e));
    for (const [key, value] of Object.entries(want)) {
      if (key === "t") continue;
      assert.deepEqual(e[key], value, label + " " + key + ": " + JSON.stringify(e));
    }
  };

  // Layers: base enters at t=0, the masked greet overlay enters at 0.30s and
  // exits after its 0.6s one-shot (with 0.08s fade) at 1.00s.
  assert.equal(layers.length, 3, "layer enter/exit events: " + JSON.stringify(layers));
  check(layers[0], { t: 0, type: "layer", lane: "base", clip: "desk_loop", action: "enter" }, "base enter");
  check(layers[1], { t: 0.3, type: "layer", lane: "greet", clip: "wave_hi", action: "enter" }, "greet enter");
  check(layers[2], { t: 1.0, type: "layer", lane: "greet", clip: "wave_hi", action: "exit" }, "greet exit");

  assert.equal(fades.length, 7, "fade events: " + JSON.stringify(fades));
  check(fades[0], { t: 0, type: "fade", lane: "base", clip: "desk_loop", phase: "in", weight: 0 }, "base fade in 0");
  check(fades[1], { t: 0.25, type: "fade", lane: "base", clip: "desk_loop", phase: "in", weight: 1 }, "base fade in 1");
  check(fades[2], { t: 0.3, type: "fade", lane: "greet", clip: "wave_hi", phase: "in", weight: 0 }, "greet fade in 0");
  check(fades[3], { t: 0.4, type: "fade", lane: "greet", clip: "wave_hi", phase: "in", weight: 1 }, "greet fade in 1");
  check(fades[4], { t: 1.0, type: "fade", lane: "greet", clip: "wave_hi", phase: "out", weight: 0 }, "greet fade out");
  check(fades[5], { t: 2.05, type: "fade", lane: "base", clip: "desk_loop", phase: "out", weight: 0 }, "base fade out");
  check(fades[6], { t: 2.3, type: "fade", lane: "base", clip: "desk_loop", phase: "in", weight: 1 }, "base fade in after switch");

  // Marks are stamped at the end of the 50ms replay sub-step that crossed them.
  assert.equal(marks.length, 3, "clip mark events: " + JSON.stringify(marks));
  check(marks[0], { t: 0.6, type: "mark", clip: "wave_hi", mark: "wave_peak", lane: "greet" }, "wave_peak mark");
  check(marks[1], { t: 1.05, type: "mark", clip: "desk_loop", mark: "base_beat", lane: "base" }, "first base_beat mark");
  check(marks[2], { t: 3.1, type: "mark", clip: "desk_loop", mark: "base_beat", lane: "base" }, "restarted base_beat mark");

  assert.equal(spawns.length, 25, "spawn lifecycle events: " + JSON.stringify(spawns));
  const one = (id, action) => {
    const hits = spawns.filter(e => e.id === id && e.action === action);
    assert.equal(hits.length, 1, id + " " + action + " count: " + JSON.stringify(spawns));
    return hits[0];
  };
  // TTL expiry: wave_peak spawns ttl_dot at 0.60s with TTL 700ms -> released at 1.30s
  // (alive in the 1.15s tile, expired by the 2.30s tile).
  const ttlSpawn = one("ttl_dot", "spawn");
  check(ttlSpawn, { t: 0.6, type: "spawn", id: "ttl_dot", action: "spawn", seq: 1, kind: "sticker",
    asset_id: "qa_dot", anchor: "palm_r", ttl_ms: 700 }, "ttl_dot spawn");
  const ttlDespawn = one("ttl_dot", "despawn");
  check(ttlDespawn, { t: 1.3, type: "spawn", id: "ttl_dot", action: "despawn", seq: 1, kind: "sticker",
    asset_id: "qa_dot", anchor: "palm_r", ttl_ms: 700 }, "ttl_dot despawn");

  // Owner change: base_beat spawns owner_spark at 1.05s; the 2.05s session switch
  // changes the base identity and despawns it at 2.25s. The restarted base's
  // 3.10s base_beat spawns a second owner_spark that survives to the horizon.
  const ownerSpawns = spawns.filter(e => e.id === "owner_spark" && e.action === "spawn");
  assert.equal(ownerSpawns.length, 2, "two owner_spark placements: " + JSON.stringify(spawns));
  check(ownerSpawns[0], { t: 1.05, type: "spawn", id: "owner_spark", action: "spawn", seq: 2, kind: "preset",
    asset_id: "sparkle", anchor: "head#top", ttl_ms: 5000 }, "first owner_spark spawn");
  check(ownerSpawns[1], { t: 3.1, type: "spawn", id: "owner_spark", action: "spawn", seq: 13, kind: "preset",
    asset_id: "sparkle", anchor: "head#top", ttl_ms: 5000 }, "second owner_spark spawn");
  const ownerDespawn = one("owner_spark", "despawn");
  check(ownerDespawn, { t: 2.25, type: "spawn", id: "owner_spark", action: "despawn", seq: 2, kind: "preset",
    asset_id: "sparkle", anchor: "head#top", ttl_ms: 5000 }, "owner_spark owner-change despawn");

  // Cap eviction: nine stickers at 1.50s; the oldest evict_0 is evicted in the
  // same update (8-sticker cap). final_dot at 2.10s evicts evict_1; the owner
  // change at 2.25s despawns evict_2..8.
  const evictSpawns = spawns.filter(e => e.action === "spawn" && /^evict_\d+$/.test(e.id));
  assert.equal(evictSpawns.length, 9, "all nine eviction stickers were attempted: " + JSON.stringify(spawns));
  for (let i = 0; i < 9; i++) {
    const s = evictSpawns.find(e => e.id === "evict_" + i);
    check(s, { t: 1.5, type: "spawn", id: "evict_" + i, action: "spawn", seq: i + 3, kind: "sticker",
      asset_id: "qa_dot", anchor: "head#top", ttl_ms: 5000 }, "evict_" + i + " spawn");
  }
  check(one("evict_0", "despawn"), { t: 1.5, type: "spawn", id: "evict_0", action: "despawn", seq: 3, kind: "sticker",
    asset_id: "qa_dot", anchor: "head#top", ttl_ms: 5000 }, "evict_0 cap despawn");
  check(one("evict_1", "despawn"), { t: 2.1, type: "spawn", id: "evict_1", action: "despawn", seq: 4, kind: "sticker",
    asset_id: "qa_dot", anchor: "head#top", ttl_ms: 5000 }, "evict_1 cap despawn");
  for (let i = 2; i < 9; i++) {
    check(one("evict_" + i, "despawn"), { t: 2.25, type: "spawn", id: "evict_" + i, action: "despawn", seq: i + 3,
      kind: "sticker", asset_id: "qa_dot", anchor: "head#top", ttl_ms: 5000 }, "evict_" + i + " owner-change despawn");
  }

  // Horizon TTL: smoke clip:mark idle/done at 2.10s spawns final_dot (TTL 900ms)
  // -> expires at 3.00s, before the 3.45s horizon.
  const finalSpawn = one("final_dot", "spawn");
  check(finalSpawn, { t: 2.1, type: "spawn", id: "final_dot", action: "spawn", seq: 12, kind: "sticker",
    asset_id: "qa_dot", anchor: "palm_r", ttl_ms: 900 }, "final_dot spawn");
  const finalDespawn = one("final_dot", "despawn");
  check(finalDespawn, { t: 3.0, type: "spawn", id: "final_dot", action: "despawn", seq: 12, kind: "sticker",
    asset_id: "qa_dot", anchor: "palm_r", ttl_ms: 900 }, "final_dot despawn");

  assert.equal(spawns.some(e => e.id === "memory_leak"), false, "replay never observed or leaked live memory");
  return { layers: layers.length, fades: fades.length, marks: marks.length, spawns: spawns.length };
}

(async () => {
  const browser = await chromium.launch({
    headless: true,
    args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"],
  });
  const errors = [];
  try {
    const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: "dark" });
    await context.addInitScript(() => {
      if (self !== top) return;
      const workers = navigator.serviceWorker;
      if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error("No service workers in fixture"); };
    });

    // Live Stage tab holding the real primary conductor's host RAM memory + daemon mirror.
    const stage = await context.newPage();
    applyDefaultTimeouts(stage);
    stage.on("pageerror", error => errors.push("Stage pageerror: " + error.message));
    const liveMirrorWait = stage.waitForResponse(r => new URL(r.url()).pathname.endsWith(MEMORY_SUFFIX) && r.request().method() === "POST");
    await openStage(stage);
    const liveMirror = await liveMirrorWait;
    assert.equal(liveMirror.status(), 200, "live stage ephemeral-memory mirror accepted");
    const memoryBefore = await daemonMemory(stage);
    assert.equal(memoryBefore.status, 200, "live daemon memory slot present: " + JSON.stringify(memoryBefore));
    assert.deepEqual(memoryBefore.body?.value, { phase: "live", n: 1 }, "live daemon memory value");
    assert.ok(Number.isFinite(Number(memoryBefore.expiresAtMs)) && Number(memoryBefore.expiresAtMs) > Date.now(), "live memory deadline is in the future");

    // Studio tab with Mode D, real SM update worker and stage.
    const page = await context.newPage();
    applyDefaultTimeouts(page);
    page.on("pageerror", error => errors.push("Studio pageerror: " + error.message));
    const studioMemoryRequests = [];
    const captureRequests = [];
    page.on("request", request => {
      const pathname = new URL(request.url()).pathname;
      if (pathname.endsWith(MEMORY_SUFFIX)) studioMemoryRequests.push(request.method() + " " + pathname);
      if (pathname === "/api/companion/studio/capture") captureRequests.push(request.method() + " " + pathname);
    });

    await page.goto(base + "/companion/studio?pack=" + encodeURIComponent(packID));
    await studioReady(page);
    // Wait until the Studio tab's pack-scoped SSE stream is connected.
    await waitUntil("Studio SSE client connected", async () => {
      const response = await fetch(controlURL + "/clients");
      if (!response.ok) return { ok: false, detail: "HTTP " + response.status };
      const body = await response.json();
      return { ok: body.clients > 0, detail: "clients=" + body.clients };
    });

    // Lock explicit owner selection/playhead/play state, then open Mode D.
    await page.evaluate(async () => {
      const S = window.WsCompanion._rigStudio;
      await S.selectClip("desk_loop");
      S.setPlaying(false);
      S.state.playTime = 0.42;
      S.state.v2Total = 0.42;
      S.evaluateCurrentPose();
    });
    const ownerBefore = await readOwnerState(page);
    assert.equal(ownerBefore.selectedKey, "desk_loop");
    assert.equal(ownerBefore.playTime, 0.42);
    assert.equal(ownerBefore.v2Total, 0.42);
    assert.equal(ownerBefore.playing, false);

    await page.locator('[data-drawer-tab="sm"]').click();
    await waitSim(page, "script", "yes");
    await waitSim(page, "contract", "update");
    await waitSim(page, "status", "active");
    await waitSim(page, "playback", "update");
    await page.locator("#studioSim details").evaluateAll(els => els.forEach(el => { el.open = true; }));
    await page.waitForFunction(() => {
      const m = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const base = m?.layers?.find(l => l.id === "base");
      return base && base.clip === "desk_loop" && base.weight > 0.5 && base.time > 0.05;
    });
    // Two live switches stamp persistent closure state ("surprised") that a reset live engine would lose.
    await page.locator('[data-sim-preset="session_switch"]').first().click();
    await waitIntent(page, '"expression": "wink"');
    await page.locator('[data-sim-preset="session_switch"]').first().click();
    await waitIntent(page, '"expression": "surprised"');
    await page.waitForFunction(() => {
      const m = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const base = m?.layers?.find(l => l.id === "base");
      return base && base.clip === "desk_loop" && base.weight > 0.5 && base.time > 0.05 &&
        window.WsRigStudio?.getStageDebug?.()?.frameDriverActive === true;
    });
    // Collapse chat so the manual Mode D capture exercises the local preview path.
    await page.evaluate(() => {
      const app = document.getElementById("studioApp");
      if (app && !app.classList.contains("rsa-chat-collapsed")) document.getElementById("studioChatCollapse")?.click();
    });
    await page.waitForFunction(() => document.getElementById("studioApp")?.classList.contains("rsa-chat-collapsed"));
    await page.waitForFunction(() => !document.getAnimations().some(a => a instanceof CSSTransition));

    const layeredButton = page.locator('[data-sim-action="layered-capture"]');
    await page.waitForFunction(() => {
      const button = document.querySelector('[data-sim-action="layered-capture"]');
      return !!button && !button.disabled && button.dataset.baseDisabled !== "true";
    });
    await layeredButton.scrollIntoViewIfNeeded();
    await shot(page, "mode-d-controls.png");
    await layeredButton.click();
    await page.waitForFunction(() => {
      const dialog = document.getElementById("studioCapturePreview");
      const banner = document.getElementById("studioBanner");
      return !!dialog || (!!banner && !banner.hidden);
    });
    if (!(await page.locator("#studioCapturePreview").count())) {
      const banner = await page.locator("#studioBannerText").textContent().catch(() => "");
      const log = await page.locator("#studioSimLog li").allTextContents().catch(() => []);
      throw new Error("layered capture failed before preview: " + banner + "; log: " + log.join(" | "));
    }
    await page.waitForFunction(() => {
      const button = document.querySelector('[data-sim-action="layered-capture"]');
      return !!button && !button.disabled;
    });
    await waitPreviewImage(page);
    assert.equal(await page.locator("#studioCapturePreview .rsa-capture-layered-details summary").count(), 1, "expandable layered events details");
    assert.equal(await page.locator('#studioCapturePreview [data-capture-action="copy-layered-json"]').count(), 1, "copy layered JSON button");
    assert.equal(await page.locator('#studioCapturePreview [data-capture-truncated="true"]').count(), 0, "layered events are not truncated");
    const events = JSON.parse(await page.locator("#studioCapturePreview .rsa-capture-layered-json").textContent());
    const counts = assertLayeredEvents(events);
    console.log("layered events verified: " + JSON.stringify(counts));

    const png = await page.evaluate(async () => {
      const img = document.querySelector("#studioCapturePreview img");
      const response = await fetch(img.src);
      const bytes = new Uint8Array(await response.arrayBuffer());
      let binary = "";
      const chunk = 0x8000;
      for (let i = 0; i < bytes.length; i += chunk) binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
      const canvas = document.createElement("canvas");
      canvas.width = img.naturalWidth;
      canvas.height = img.naturalHeight;
      const ctx = canvas.getContext("2d", { willReadFrequently: true });
      ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
      const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height).data;
      const greenByFrame = [0, 0, 0, 0];
      for (let y = 0; y < canvas.height; y++) {
        for (let x = 0; x < canvas.width; x++) {
          const i = (y * canvas.width + x) * 4;
          const r = pixels[i], g = pixels[i + 1], b = pixels[i + 2];
          if (g > 180 && r < 80 && b < 100 && g - r > 120 && g - b > 120) {
            greenByFrame[(y >= canvas.height / 2 ? 2 : 0) + (x >= canvas.width / 2 ? 1 : 0)]++;
          }
        }
      }
      return { b64: btoa(binary), naturalWidth: img.naturalWidth, naturalHeight: img.naturalHeight, greenByFrame };
    });
    const sheet = Buffer.from(png.b64, "base64");
    assert.ok(sheet.length > 1000, "contact sheet PNG is nonempty: " + sheet.length + " bytes");
    assert.deepEqual([...sheet.subarray(0, 8)], [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a], "contact sheet has a PNG signature");
    const sheetWidth = sheet.readUInt32BE(16), sheetHeight = sheet.readUInt32BE(20);
    assert.ok(sheetWidth > 0 && sheetHeight > 0 && sheetWidth <= 4096 && sheetHeight <= 4096,
      "PNG dimensions bounded: " + sheetWidth + "x" + sheetHeight);
    assert.equal(png.naturalWidth, sheetWidth);
    assert.equal(png.naturalHeight, sheetHeight);
    // Sprite alignment against the sampled tiles: qa_dot is the bright green
    // 32x32 sticker. ttl_dot (0.60s..1.30s) is only visible in the 1.15s tile;
    // final_dot (2.10s..3.00s) is visible in the 2.30s tile, not at 0.00s/3.45s.
    assert.equal(png.greenByFrame[0], 0, "t=0 tile shows no sticker before wave_peak spawn: " + JSON.stringify(png.greenByFrame));
    assert.ok(png.greenByFrame[1] > 500, "1.15s tile shows the live ttl_dot sticker before its 1.30s expiry: " + JSON.stringify(png.greenByFrame));
    assert.ok(png.greenByFrame[2] > 500, "2.30s tile shows final_dot after the 2.25s owner-change despawns: " + JSON.stringify(png.greenByFrame));
    assert.equal(png.greenByFrame[3], 0, "3.45s tile shows no final_dot after its 3.00s expiry: " + JSON.stringify(png.greenByFrame));
    fs.mkdirSync(shots, { recursive: true });
    fs.writeFileSync(path.join(shots, "contact-sheet.png"), sheet);
    fs.writeFileSync(path.join(shots, "layered-events.json"), JSON.stringify(events, null, 2));
    await shot(page, "layered-preview.png");
    await page.locator("#studioCapturePreview .rsa-capture-layered-details summary").click();
    await page.locator("#studioCapturePreview .rsa-capture-layered-json").waitFor({ state: "visible" });
    await page.locator("#studioCapturePreview .rsa-capture-layered-details").scrollIntoViewIfNeeded();
    await shot(page, "layered-preview-events.png");
    await closePreview(page);

    // Layered capture restored owner state, live simulator closure state and live mixer execution.
    assert.deepEqual(await readOwnerState(page), ownerBefore, "owner selection/playhead/playing restored after layered capture");
    await page.waitForFunction(() => {
      const debug = window.WsRigStudio?.getStageDebug?.();
      const mixer = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const base = mixer?.layers?.find(l => l.id === "base");
      return debug?.frameDriverActive === true && base?.clip === "desk_loop" && base.weight > 0.5;
    });
    assert.match(await liveIntent(page), /"expression": "surprised"/, "live simulator closure state preserved across replay");
    const liveTimeBefore = (await readMixer(page)).layers.find(l => l.id === "base").time;
    await page.waitForFunction(previous => {
      const base = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.()?.layers?.find(l => l.id === "base");
      return base && base.time !== previous;
    }, liveTimeBefore);
    assert.equal(captureRequests.length, 0, "local manual layered preview issues no capture upload");

    // Solo baseline capture for visual comparison with the layered contact sheet.
    await page.locator("#btnQuadCapture").click();
    await page.waitForFunction(() => !!document.getElementById("studioCapturePreview"));
    await waitPreviewImage(page);
    assert.equal(await page.locator("#studioCapturePreview .rsa-capture-layered").count(), 0, "solo baseline preview has no layered section");
    await shot(page, "solo-baseline.png");
    await closePreview(page);

    // Real SSE layered command held at replay sandbox readiness, bounded-cancelled by its deadline.
    await page.waitForFunction(() => document.getElementById("studioBanner")?.hidden === true);
    let holdSandbox = true;
    let heldResolve;
    const held = new Promise(resolve => { heldResolve = resolve; });
    let releaseResolve;
    const releaseGate = new Promise(resolve => { releaseResolve = resolve; });
    const sandboxRoute = async route => {
      if (!holdSandbox) {
        await route.continue().catch(() => undefined);
        return;
      }
      heldResolve();
      await releaseGate;
      await route.continue().catch(() => undefined);
    };
    await page.route("**/companion/state-machine-sandbox*", sandboxRoute);
    const replaySandboxRequest = page.waitForRequest(r => new URL(r.url()).pathname === "/companion/state-machine-sandbox");
    const publishResponse = await fetch(controlURL + "/publish-layered?capture_id=cancel_layered_1");
    assert.equal(publishResponse.status, 200, "daemon layered capture publish status");
    const published = await publishResponse.json();
    assert.ok(published.connected > 0, "layered SSE command reached the connected Studio tab");
    await replaySandboxRequest;
    await held;
    await page.waitForFunction(() => {
      const banner = document.getElementById("studioBanner");
      const text = document.getElementById("studioBannerText")?.textContent || "";
      return !!banner && !banner.hidden && /layered replay deadline exceeded/.test(text);
    });
    assert.equal(await page.locator("#studioCapturePreview").count(), 0, "cancelled layered capture shows no preview");
    assert.equal(captureRequests.length, 0, "cancelled layered capture uploads nothing");
    assert.deepEqual(await readOwnerState(page), ownerBefore, "owner state untouched by cancelled capture");
    await page.waitForFunction(() => {
      const button = document.querySelector('[data-sim-action="layered-capture"]');
      const mixer = window.WsCompanion?._rigStudio?.author?.getSimulatorMixerState?.();
      const base = mixer?.layers?.find(l => l.id === "base");
      return !!button && !button.disabled && base?.clip === "desk_loop" && base.weight > 0.5;
    });
    assert.match(await liveIntent(page), /"expression": "surprised"/, "live closure state untouched by cancelled capture");
    const rendersBeforeRelease = await page.evaluate(() => window.WsRigStudio.getStageDebug().renderCount);
    holdSandbox = false;
    releaseResolve();
    await page.waitForFunction(n => window.WsRigStudio.getStageDebug().renderCount >= n + 3, rendersBeforeRelease);
    await page.waitForFunction(() => document.querySelectorAll('iframe[title="companion state machine sandbox"]').length <= 1);
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    await page.unroute("**/companion/state-machine-sandbox*", sandboxRoute);
    assert.equal(await page.locator("#studioCapturePreview").count(), 0, "late readiness after cancellation never opens a preview");
    assert.equal(captureRequests.length, 0, "late readiness after cancellation never uploads");
    assert.deepEqual(await readOwnerState(page), ownerBefore, "late readiness after cancellation never mutates owner state");
    assert.match(await liveIntent(page), /"expression": "surprised"/, "late readiness after cancellation never mutates live closure state");

    // Live host RAM memory + daemon slot remained intact and Studio replay touched no memory route.
    assert.deepEqual(studioMemoryRequests, [], "Studio issued no ephemeral-memory route requests");
    assert.deepEqual(await daemonMemory(stage), memoryBefore, "daemon memory slot unchanged by layered capture and cancellation");
    await stage.bringToFront();
    const stageFramesBefore = await stage.evaluate(() => window.WsCompanion.debugStage().vrm.framesRendered);
    await stage.waitForFunction(n => {
      const debug = window.WsCompanion?.debugStage?.();
      return debug?.vrm?.framesRendered >= n + 2 && debug?.vrm?.expression === "happy";
    }, stageFramesBefore);
    assert.deepEqual(errors, [], "page errors: " + errors.join("\n"));
    console.log("PASS companion-rig-studio-layered");
  } catch (error) {
    if (errors.length) console.error("PAGE ERRORS", errors);
    throw error;
  } finally {
    await browser.close().catch(() => undefined);
  }
})().catch(error => {
  console.error(error && error.stack ? error.stack : String(error));
  process.exit(1);
});
