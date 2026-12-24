"use strict";
// Companion (Ch. 3) behavior tests split from onboarding.test.cjs to keep each
// test file under 40,960 bytes.
const test = require("node:test");
const assert = require("node:assert/strict");
const { h, page, flush, ONBOARDING_FILES } = require("./onboarding-fake-dom.cjs");

const DONE = "dashboard.onboarding_completed";
const PACK = "dashboard.companion_pack";
const ENABLED = "dashboard.companion_enabled";
const LEVEL = "dashboard.companion_level";
const LANG = "workflow.lang";

function routes(over) {
  return Object.assign({
    "GET /api/config/snapshot": { entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }] },
    "/support/choices": { harnesses: [{ harness: "claude", available: true }, { harness: "codex", available: false, error: "codex: not found" }, { harness: "agy", available: true }] },
    "/api/account/status": { harness_auth: [{ harness: "agy", available: true, auth_required: true, sign_in: { state: "idle" } }], pi_runtime: { installed: false } },
    "POST /api/config/set": { ok: true },
    "POST /api/config/reset": { ok: true },
    "/api/companion/packs": { packs: [] }
  }, over || {});
}
function open(opts) {
  opts = opts || {};
  return page({
    mode: opts.mode || "index", local: opts.local, frame: opts.frame, pathname: opts.pathname, search: opts.search,
    routes: routes(opts.routes), parent: opts.parent,
    build: (doc, win) => {
      if (opts.home !== false) doc.body.appendChild(h(doc, "main#grid.dgrid", [h(doc, "div.dlanding", [h(doc, "div.dlogo")])]));
      if (opts.build) opts.build(doc, win);
    },
    files: ONBOARDING_FILES
  });
}
const NS = (p) => p.win.WsOnboarding;
const q = (p, sel) => p.doc.querySelector(sel);
const qa = (p, sel) => p.doc.querySelectorAll(sel);
const plain = (v) => JSON.parse(JSON.stringify(v));
const sets = (p) => p.log.filter((c) => c.method === "POST" && c.url === "/api/config/set").map((c) => c.body);
const chapter = (p) => q(p, ".wob").getAttribute("data-chapter");
const item = (p, id) => q(p, `.wob-toc-item[data-chapter=${id}]`);
const badge = (p) => q(p, "[data-onboarding-badge]");
const snap = (extra) => ({
  entries: [{ key: DONE, value: false }, { key: LANG, value: "English" }]
    .filter((e) => !(extra || []).some((x) => x.key === e.key))
    .concat(extra || [])
});


const toggle = (p) => q(p, "[data-onboarding-weather-toggle]");
const card = (p) => q(p, "[data-onboarding-weather]");
function weatherPage(extra) {
  let enabled = false;
  return open({
    build: (doc, win) => { win.Intl = { DateTimeFormat: () => ({ resolvedOptions: () => ({ timeZone: "Asia/Seoul" }) }) }; },
    routes: Object.assign({
      "/api/weather/state": () => ({ enabled, cityLabel: enabled ? "London" : "Seoul" }),
      "POST /api/config/set": (url, opts) => { enabled = JSON.parse(opts.body).value; return { ok: true }; }
    }, extra)
  });
}
test("weather opt-in is global, timezone-aware, optional, and notifies mounted clients", async () => {
  const p = weatherPage();
  await flush();
  assert.match(card(p).text(), /Seoul/);
  assert.equal(toggle(p).getAttribute("aria-checked"), "false");
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo");
  const status = NS(p).status;
  assert.equal(status({ companionLevel: "messenger", weatherEnabled: false }).vrm, true);
  assert.equal(status({ companionLevel: "off", weatherEnabled: true }).vrm, false);
  assert.ok(p.log.some(c => c.url === "/api/weather/state?tz=Asia%2FSeoul"));
  toggle(p).click();
  await flush();
  assert.deepEqual(sets(p), [{ scope: "global", key: "dashboard.weather_enabled", value: true }]);
  assert.equal(toggle(p).getAttribute("aria-checked"), "true");
  assert.match(card(p).text(), /London/);
  assert.equal(item(p, "vrm").getAttribute("data-status"), "todo");
  const ch = p.channels.find(c => c.name === "ws-weather-config");
  assert.deepEqual(plain(ch.sent), [{ type: "weather-config-changed" }]);
  assert.equal(ch.closed, true);
  assert.ok(p.storage.get("ws.weather.config.changed.v1"));
  toggle(p).click();
  await flush();
  assert.equal(toggle(p).getAttribute("aria-checked"), "false");
  assert.equal(sets(p)[1].value, false);
});
test("weather handles old daemons and refused saves without changing opt-in or notifying", async () => {
  const old = weatherPage({ "/api/weather/state": { status: 404, body: {} } });
  await flush();
  assert.equal(toggle(old).disabled, true);
  assert.match(card(old).text(), /js.weather.onboarding_unavailable/);
  assert.ok(q(old, "[data-onboarding-weather-settings]"));
  const failed = weatherPage({ "POST /api/config/set": { status: 500, body: {} } });
  await flush();
  toggle(failed).click();
  await flush();
  assert.equal(toggle(failed).getAttribute("aria-checked"), "false");
  assert.equal(toggle(failed).disabled, false);
  assert.match(card(failed).text(), /js.weather.onboarding_save_failed/);
  assert.equal(failed.channels.filter(c => c.name === "ws-weather-config").length, 0);
  assert.equal(failed.storage.has("ws.weather.config.changed.v1"), false);
});
test("weather card has no polling and links to canonical Appearance settings", () => {
  const fs = require("node:fs"), path = require("node:path");
  const source = require("./onboarding-fake-dom.cjs").read("dashboard-onboarding-vrm.js");
  assert.doesNotMatch(source, /setInterval|setTimeout|requestAnimationFrame/);
  assert.match(source, /ctx.openSettings\("\/settings\?section=scenery"\)/);
  for (const name of ["dashboard-onboarding-vrm.js", "dashboard-onboarding-vrm-ui.js"]) {
    const raw = fs.readFileSync(path.join(__dirname, "../assets", name), "utf8");
    assert.ok(Buffer.byteLength(raw) < 40960, name);
    assert.doesNotMatch(raw, /\r/, name);
  }
});
