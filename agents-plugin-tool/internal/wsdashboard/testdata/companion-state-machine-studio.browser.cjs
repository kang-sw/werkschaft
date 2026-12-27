// Run by TestCompanionStateMachineStudioBrowser: Rig Studio's Event Simulator
// on a local VRM pack that starts without a state-machine.js, with the docked
// stage open in a second tab. Agent file writes go through the Go side
// ("QA" lines on stdout, acks with the binding's <ws-studio-context> on stdin).
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const readline = require("node:readline");
const { pathToFileURL } = require("node:url");
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);

const [base, packID, shots] = process.argv.slice(2);
const STAGE_RID = "alpha01";
const VALIDATION = "/api/companion/studio/state-machine-validation";

let seq = 0;
const pending = new Map();
const input = readline.createInterface({ input: process.stdin });
input.on("line", line => {
  const ack = JSON.parse(line), entry = pending.get(ack.id);
  if (entry) { pending.delete(ack.id); entry(ack); }
});
function host(data) {
  return new Promise(resolve => { const id = ++seq; pending.set(id, resolve); console.log("QA " + JSON.stringify({ id, ...data })); });
}

// A script with its own beat for a replying lead, and no opinion otherwise.
const SCRIPT_V2 = `export function onEvent(event, ctx) {
  if (event.kind === "lead:state_change" && event.payload && event.payload.phase === "replying") {
    return { id: "sm_studio_v2", priority: 30, durationMs: 4000, expression: "happy" };
  }
  return null;
}
export function tick(dtMs, ctx) { return null; }
`;
// Initializes fine, then never returns from a handler: the watchdog's case.
const HOSTILE = `export function onEvent(event, ctx) { for (;;) {} }
export function tick(dtMs, ctx) { return null; }
`;

const sim = page => page.locator("#studioSim");
const simData = (page, key) => page.evaluate(key => document.getElementById("studioSim")?.dataset[key] ?? "", key);

async function waitSim(page, key, want, timeout = 20_000) {
  await page.waitForFunction(([key, want]) => document.getElementById("studioSim")?.dataset[key] === want, [key, want], { timeout })
    .catch(async error => {
      const log = await page.locator("#studioSimLog li").allTextContents();
      throw new Error("simulator " + key + "=" + JSON.stringify(await simData(page, key)) + " want " + want + "; log: " + log.join(" | ") + ": " + error.message);
    });
}

/** The next validation POST and its parsed body. */
async function nextValidation(page, etag) {
  const response = await page.waitForResponse(r => new URL(r.url()).pathname === VALIDATION && r.request().postDataJSON()?.etag === etag, { timeout: 30_000 });
  return { status: response.status(), body: response.request().postDataJSON() };
}

async function studioReady(page) {
  await page.waitForFunction(id => {
    const state = window.WsRigStudio?.getState();
    return state?.packId === id && window.WsRigStudio.getStageDebug()?.ready && window.WsRigStudio.getStageDebug().renderCount >= 3;
  }, packID, { timeout: 45_000 });
}

async function openStage(page) {
  // A background tab gets no animation frames; the stage renders in front.
  await page.bringToFront();
  await page.goto(base + "/s/" + STAGE_RID);
  await page.frameLocator(".sframe.on").locator("#grid").waitFor();
  await page.evaluate(pack => document.dispatchEvent(new CustomEvent("ws-companion-config", {
    detail: { enabled: true, director: "rules", pack, preset: "" },
  })), packID);
  await page.waitForFunction(pack => {
    const state = window.WsCompanion?.debugStage?.();
    return state?.pack === pack && state.renderer === "vrm" && state.vrm?.loaded && state.vrm.framesRendered >= 2;
  }, packID, { timeout: 35_000 }).catch(async error => {
    throw new Error("stage " + JSON.stringify(await page.evaluate(() => window.WsCompanion?.debugStage?.() ?? null)) + ": " + error.message);
  });
  // Every engine report the stage makes from here on, in order.
  await page.evaluate(() => {
    window.__smReports = [];
    window.addEventListener("ws-companion-state-machine", event => window.__smReports.push(event.detail));
  });
}

/** Waits until the stage reports status after report index from. */
async function stageReports(page, from, status) {
  await page.waitForFunction(([from, status]) => window.__smReports.slice(from).some(r => r.status === status), [from, status], { timeout: 20_000 })
    .catch(async error => { throw new Error("stage reports " + JSON.stringify(await page.evaluate(() => window.__smReports)) + " want " + status + ": " + error.message); });
}

let token = 0;
async function postLead(page, activity, kind) {
  const frame = page.frames().find(f => new URL(f.url()).pathname === "/s/" + STAGE_RID && f !== page.mainFrame());
  assert.ok(frame, "session frame for " + STAGE_RID);
  await frame.evaluate(({ rid, activity, kind, token }) => {
    window.parent.postMessage({
      wsShell: "companion-context", sessionId: rid, routeKind: "session", harness: "claude", model: "",
      activity, openAskCount: 0, runningSubagents: 0, events: [{ kind, token }], landmarks: {},
      rightColActive: false, drawerOpen: false, sessionInactive: false,
    }, location.origin);
  }, { rid: STAGE_RID, activity, kind, token: "sm-studio-" + (++token) });
}

async function waitScenario(page, want) {
  await page.waitForFunction(want => document.querySelector(".ws-companion")?.dataset.scenario === want, want, { timeout: 5_000 })
    .catch(async error => { throw new Error("scenario " + JSON.stringify(await page.evaluate(() => document.querySelector(".ws-companion")?.dataset.scenario)) + " want " + want + ": " + error.message); });
}

async function shot(page, name) {
  fs.mkdirSync(shots, { recursive: true });
  const file = path.join(shots, name + ".png");
  await page.screenshot({ path: file });
  console.log("screenshot " + file);
}

(async () => {
  const { SMOKE_SEQUENCE } = await import(pathToFileURL(path.resolve(__dirname, "../../../frontend/src/lib/companion-rig-studio-author/sm-smoke.ts")).href);
  const { EVENT_PAYLOAD_KEYS } = await import(pathToFileURL(path.resolve(__dirname, "../../../frontend/src/lib/companion-state-machine/types.ts")).href);
  const expectedEventKinds = Object.keys(EVENT_PAYLOAD_KEYS).sort();
  const browser = await chromium.launch({ headless: true, args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader", "--ignore-gpu-blocklist"] });
  const errors = [];
  const context = await browser.newContext({ viewport: { width: 1680, height: 960 }, colorScheme: "dark" });
  await context.addInitScript(() => {
    if (self !== top) return;
    const workers = navigator.serviceWorker;
    if (workers) Object.getPrototypeOf(workers).register = async () => { throw new Error("No service workers in fixture"); };
  });
  const stage = await context.newPage();
  const page = await context.newPage();
  for (const [label, p] of [["stage", stage], ["studio", page]]) p.on("pageerror", error => errors.push(label + ": " + error.message));
  try {
    // The docked stage holds the script-less pack, which runs on the built-in
    // default conductor; the host reports "loading" until that engine is up.
    await openStage(stage);
    await stage.waitForFunction(() => document.querySelector(".ws-companion")?.dataset.stateMachine === "active");

    await page.bringToFront();
    await page.goto(base + "/companion/studio?pack=" + packID);
    await studioReady(page);
    await waitSim(page, "script", "no");
    assert.equal(await sim(page).isVisible(), false, "the simulator starts closed");
    await page.locator('[data-drawer-tab="sm"]').click();
    assert.equal(await sim(page).isVisible(), true);
    assert.equal(await page.locator('[data-drawer-tab="sm"]').getAttribute("aria-selected"), "true");
    await waitSim(page, "status", "builtin");
    assert.equal(await page.locator('[data-sim-action="start-builtin"]').isVisible(), true, "a script-less fork offers Start from built-in");
    assert.equal(await page.locator('[data-sim-action="retry"]').isVisible(), false);

    // Presets: the built-in engine's beat shows as live intent JSON.
    await page.locator('[data-sim-preset="approval"]').first().click();
    await page.waitForFunction(() => document.getElementById("studioSimIntent")?.dataset.empty === "false");
    assert.equal(JSON.parse(await page.locator("#studioSimIntent").textContent()).id, "attention_point");
    assert.match(await page.locator(".rsa-sim-meta").textContent(), /approval.*ms/);
    await page.locator('[data-sim-preset="lead_replying"]').first().click();
    await page.waitForFunction(() => /working_tatata/.test(document.getElementById("studioSimIntent")?.textContent || ""));
    await page.locator("#studioSim details").first().evaluate(el => el.open = true);
    await page.locator('[data-sim-preset="evening"]').first().click();
    await page.waitForFunction(() => /"timeOfDay": "evening"/.test(document.getElementById("studioSim")?.textContent || ""));

    // Custom JSON: a rejection names its reason; a valid event dispatches.
    await page.locator("#studioSim details").evaluateAll(els => els.forEach(el => el.open = true));
    await page.locator("#studioSimJson").fill('{"kind":"lead:dance"}');
    await page.locator('[data-sim-action="dispatch"]').click();
    await page.locator(".rsa-sim-reject").waitFor({ state: "visible" });
    assert.match(await page.locator(".rsa-sim-reject").textContent(), /lead:dance/);
    await page.locator("#studioSimJson").fill('{"kind":"lead:error","payload":{"failures":1}}');
    await page.locator('[data-sim-action="dispatch"]').click();
    await page.locator(".rsa-sim-reject").waitFor({ state: "hidden" });
    await page.waitForFunction(() => /gloom_fail/.test(document.getElementById("studioSimIntent")?.textContent || ""));
    assert.equal(await page.locator(".rsa-sim-source").textContent(), "lead:error");

    // Sequence dry run: one row per step, every event kind, a passing verdict.
    await page.locator('[data-sim-action="sequence"]').click();
    await page.waitForFunction(() => document.querySelector(".rsa-sim-verdict")?.dataset.ok === "true");
    const kinds = await page.locator(".rsa-sim-table tbody tr").evaluateAll(rows => rows.map(row => row.dataset.kind));
    assert.equal(kinds.length, SMOKE_SEQUENCE.length);
    assert.deepEqual([...new Set(kinds.filter(kind => kind !== "tick"))].sort(), expectedEventKinds, "every event kind");
    await shot(page, "studio-sim-dark");
    console.log("simulator: presets, custom JSON, sequence table verified on the built-in engine");

    // Start from built-in: GET the reference, PUT it with If-Match.
    const rev = await page.evaluate(() => window.WsCompanion._rigStudio.state.rev);
    const reference = await page.evaluate(async () => (await fetch("/api/companion/state-machine/reference.js")).text());
    const putRequest = page.waitForRequest(r => r.method() === "PUT" && new URL(r.url()).pathname === "/api/companion/packs/" + packID + "/state-machine");
    const stageMark = await stage.evaluate(() => window.__smReports.length);
    await page.locator('[data-sim-action="start-builtin"]').click();
    const put = await putRequest;
    assert.equal(put.headers()["if-match"], '"' + rev + '"');
    assert.equal(put.headers()["content-type"], "application/javascript");
    assert.equal(put.postData(), reference, "the PUT body is the reference script");
    const putBody = await (await put.response()).json();
    assert.equal(putBody.ok, true);
    const first = await nextValidation(page, putBody.etag);
    assert.equal(first.status, 204);
    assert.equal(first.body.ok, true, "the reference passes its smoke run: " + JSON.stringify(first.body.errors));
    assert.equal(first.body.packId, packID);
    assert.equal(first.body.steps.length, SMOKE_SEQUENCE.length);
    await waitSim(page, "script", "yes");
    await waitSim(page, "status", "active");
    assert.equal(await page.locator('[data-sim-action="start-builtin"]').isVisible(), false);
    assert.match((await host({ op: "context" })).context, /last_validation_error: \(none\)/);
    // The docked stage had no engine; the channel message attaches the script.
    await stageReports(stage, stageMark, "active");
    console.log("start from built-in: PUT, smoke, validation, stage attach verified");

    // An agent edit + Notify: SSE -> hot swap -> smoke -> POST -> binding.
    let mark = await stage.evaluate(() => window.__smReports.length);
    let validation = page.waitForResponse(r => new URL(r.url()).pathname === VALIDATION, { timeout: 30_000 });
    let ack = await host({ op: "agent", raw: SCRIPT_V2 });
    assert.equal(ack.error, undefined);
    let posted = (await validation).request().postDataJSON();
    assert.equal(posted.ok, true);
    assert.notEqual(posted.etag, putBody.etag);
    await waitSim(page, "etag", posted.etag);
    assert.match((await host({ op: "context" })).context, /last_validation_error: \(none\)/);
    await stageReports(stage, mark, "active");
    await stage.bringToFront();
    await postLead(stage, "replying", "session.replying");
    await waitScenario(stage, "sm_studio_v2");
    await postLead(stage, "idle", "session.idle");
    await page.bringToFront();
    await page.locator('[data-sim-preset="lead_replying"]').first().click();
    await page.waitForFunction(() => /sm_studio_v2/.test(document.getElementById("studioSimIntent")?.textContent || ""));
    console.log("agent edit: SSE hot swap, validation and docked-stage reload verified");

    // A hostile script: watchdog fallback in the log, validation ok:false.
    mark = await stage.evaluate(() => window.__smReports.length);
    validation = page.waitForResponse(r => new URL(r.url()).pathname === VALIDATION, { timeout: 30_000 });
    ack = await host({ op: "agent", raw: HOSTILE });
    assert.equal(ack.error, undefined);
    posted = (await validation).request().postDataJSON();
    assert.equal(posted.ok, false);
    assert.ok(posted.errors.some(text => /fallback|fell back/.test(text)), JSON.stringify(posted.errors));
    await waitSim(page, "status", "fallback");
    assert.ok(await page.locator('#studioSimLog li[data-kind="fallback"]').count() > 0, "the watchdog fallback is logged");
    assert.equal(await page.locator('[data-sim-action="retry"]').isVisible(), true);
    assert.match((await host({ op: "context" })).context, /last_validation_error: state-machine\.js: sandbox smoke run failed/);
    await stageReports(stage, mark, "loading");
    console.log("hostile script: watchdog fallback and failing validation verified");

    // A file the daemon rejects: state-machine-error in the simulator log.
    const errorsBefore = await page.locator('#studioSimLog li[data-kind="error"]').count();
    ack = await host({ op: "agent", raw: "export const x = 1;\u0000" });
    await page.waitForFunction(n => document.querySelectorAll('#studioSimLog li[data-kind="error"]').length > n, errorsBefore);
    assert.match(await page.locator('#studioSimLog li[data-kind="error"]').last().textContent(), /NUL/);

    // A good script again clears the binding's failure.
    validation = page.waitForResponse(r => new URL(r.url()).pathname === VALIDATION && r.request().postDataJSON()?.ok === true, { timeout: 30_000 });
    await host({ op: "agent", raw: SCRIPT_V2 });
    await validation;
    await waitSim(page, "status", "active");
    assert.match((await host({ op: "context" })).context, /last_validation_error: \(none\)/);
    await page.locator('[data-sim-action="sequence"]').click();
    await page.waitForFunction(() => document.querySelector(".rsa-sim-verdict")?.dataset.ok === "true" && document.getElementById("studioSim").dataset.busy === "false");
    await shot(page, "studio-sim-dark-script");

    // Light theme: the same panel on the light tokens (the page's light
    // theme is the light color scheme plus the theme attribute).
    await page.emulateMedia({ colorScheme: "light" });
    await page.evaluate(() => document.documentElement.setAttribute("data-theme", "light"));
    assert.equal(await page.locator("#studioSim").isVisible(), true);
    // Buttons fade their background (transition: background .15s); shoot once every transition settled.
    await page.waitForFunction(() => !document.getAnimations().some(a => a instanceof CSSTransition));
    await shot(page, "studio-sim-light");

    assert.deepEqual(errors, [], "page errors: " + errors.join("\n"));
    console.log("PASS state-machine Studio: built-in simulator / start-from-built-in / SSE smoke+validation / watchdog / sm-error log / stage hot-swap / themes");
  } catch (error) {
    console.error("DIAG", JSON.stringify({
      sim: await page.evaluate(() => ({ ...document.getElementById("studioSim")?.dataset })).catch(() => null),
      log: await page.locator("#studioSimLog li").allTextContents().catch(() => null),
      stage: await stage.evaluate(() => window.__smReports).catch(() => null),
      errors,
    }));
    await page.screenshot({ path: path.join(shots, "studio-sim-failure.png") }).catch(() => undefined);
    throw error;
  } finally { await browser.close(); input.close(); process.stdin.unref(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
