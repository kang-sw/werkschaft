"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const read = file => fs.readFileSync(path.join(__dirname, "assets", file), "utf8");

function load(extra = {}) {
  const context = vm.createContext({ window: { WsCompanion: {} }, URLSearchParams, console, ...extra });
  for (const file of [
    "dashboard-companion-vrm-variants.js", "dashboard-companion-vrm-pose-beats.js", "dashboard-companion-vrm-pose.js",
    "dashboard-companion-vrm-ik.js", "dashboard-companion-vrm-clip.js", "dashboard-companion-clip-v2.js",
    "dashboard-companion-rig-studio-model.js"
  ]) vm.runInContext(read(file), context, { filename: file });
  return context;
}

test("sentinel std seeds map only real std clips and every key is a sentinel", () => {
  const rs = load().window.WsCompanion.rigStudio;
  assert.deepEqual(Object.keys(rs.SENTINEL_STD_SEED), [...rs.SENTINEL_KEYS]);
  for (const key of rs.SENTINEL_KEYS) assert.equal(rs.SENTINEL_STD_SEED[key], "std:motion/" + key);
  for (const key of Object.keys(rs.SENTINEL_STD_SEED)) assert.ok(rs.SENTINEL_KEYS.includes(key));
  for (const ref of Object.values(rs.SENTINEL_STD_SEED)) {
    assert.ok(fs.existsSync(path.join(__dirname, "assets/companion/clip-std", ref.slice(4) + ".clip2.json")), ref);
  }
});

test("legacy v1 sentinel skeleton remains available for conversion", () => {
  const rs = load().window.WsCompanion.rigStudio;
  assert.equal(rs.makeSentinelSeedClip, undefined);
  const clip = rs.makeDefaultClip("phone_hold");
  assert.equal(clip.schema, "ws-companion-clip/v1");
  assert.equal(clip.key, "phone_hold");
  assert.equal(clip.keyframes.length, 2);
});

test("a clips_v2 sentinel shows as saved override and opens as clip-v2 (v1 file ignored)", () => {
  const rs = load().window.WsCompanion.rigStudio;
  const items = new Map();
  rs.mergeManifestIntoItems(items, {
    sentinels: { laptop_work: { kind: "clip", file: "clips/laptop_work.clip.json" } },
    clips_v2: { sentinels: { laptop_work: { loop: true }, idle: { loop: true } } }
  });
  for (const key of ["laptop_work", "idle"]) {
    const item = items.get(key);
    assert.equal(item.kind, "clip-v2");
    assert.equal(item.saved, true);
    assert.equal(item.isSentinel, true);
    assert.equal(item.file, "clips-v2/" + key + ".clip2.json");
  }
  assert.equal(items.has("phone_hold"), false);
});

function seedHarness(pack, fetchImpl) {
  const calls = [];
  const state = { packInfo: pack, rev: "r1", manifest: {}, items: new Map(), selectedKey: "idle" };
  const selected = [];
  const banners = [];
  const context = load({
    document: { getElementById: () => ({}) },
    fetch: async (url, options) => { calls.push({ url, options }); return fetchImpl(url, options); }
  });
  const C = context.window.WsCompanion;
  C._rigStudio = {
    state,
    history: { flushPendingTx() {}, pruneKey() {}, recordSavedItem() {} },
    selectClip: async key => { selected.push(key); state.selectedKey = key; },
    showBanner: message => banners.push(message)
  };
  vm.runInContext(read("dashboard-companion-rig-studio-sentinel.js"), context);
  state.items.set("laptop_work", { key: "laptop_work", isSentinel: true, kind: "builtin", saved: false });
  return { S: C._rigStudio, state, calls, selected, banners };
}

const ok = data => ({ ok: true, json: async () => data });

test("mapped sentinel override seeds from std via the daemon, rebinds the catalog, and selects the v2 clip", async () => {
  const h = seedHarness({ id: "demo", renderer: "vrm" }, async url => url.includes("/pack.json")
    ? ok({ clips_v2: { sentinels: { laptop_work: { loop: true } } } })
    : ok({ unpacked: ["laptop_work"], skipped: [], pack: { id: "demo", rev: "r2", renderer: "vrm" } }));
  assert.equal(await h.S.seedSentinelFromStd(h.state.items.get("laptop_work")), true);
  assert.equal(h.calls[0].url, "/api/companion/packs/demo/clips-v2/unpack");
  assert.deepEqual(JSON.parse(h.calls[0].options.body), { refs: ["std:motion/laptop_work"], sentinel: "laptop_work", overwrite: false });
  assert.match(h.calls[1].url, /pack\.json\?rev=r2$/);
  assert.equal(h.state.rev, "r2");
  const item = h.state.items.get("laptop_work");
  assert.equal(item.kind, "clip-v2");
  assert.equal(item.saved, true);
  assert.deepEqual(h.selected, ["laptop_work"]);
});

test("a refused seed keeps the built-in placeholder and reports the daemon error", async () => {
  const h = seedHarness({ id: "demo", renderer: "vrm" }, async () => ({ ok: false, status: 409, json: async () => ({ error: "fork this pack first" }) }));
  assert.equal(await h.S.seedSentinelFromStd(h.state.items.get("laptop_work")), false);
  assert.deepEqual(h.banners, ["fork this pack first"]);
  assert.equal(h.state.items.get("laptop_work").kind, "builtin");
  assert.deepEqual(h.selected, []);
});

test("unknown sentinel keys never call the daemon seed", async () => {
  const h = seedHarness({ id: "demo", renderer: "vrm" }, async () => ok({}));
  assert.equal(await h.S.seedSentinelFromStd({ key: "unknown", isSentinel: true, kind: "builtin" }), false);
  assert.equal(h.calls.length, 0);
});

test("double clicks send one request and a pack switch drops the stale result", async () => {
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const h = seedHarness({ id: "demo", renderer: "vrm" }, async url => {
    if (url.includes("/pack.json")) { await gate; return ok({ clips_v2: { sentinels: { laptop_work: {} } } }); }
    return ok({ unpacked: ["laptop_work"], skipped: [], pack: { id: "demo", rev: "r2" } });
  });
  const item = h.state.items.get("laptop_work");
  const first = h.S.seedSentinelFromStd(item);
  assert.equal(await h.S.seedSentinelFromStd(item), false);
  await new Promise(resolve => setImmediate(resolve));
  h.state.packInfo = { id: "other", renderer: "vrm" };
  release();
  assert.equal(await first, false);
  assert.equal(h.calls.filter(c => c.url.endsWith("/unpack")).length, 1);
  assert.equal(h.state.rev, "r1");
  assert.equal(h.state.items.get("laptop_work").kind, "builtin");
  assert.deepEqual(h.selected, []);
  assert.deepEqual(h.banners, []);
});

test("a non-JSON daemon reply reports a concise failure", async () => {
  const h = seedHarness({ id: "demo", renderer: "vrm" }, async () => ({ ok: true, status: 200, json: async () => { throw new SyntaxError("x"); } }));
  assert.equal(await h.S.seedSentinelFromStd(h.state.items.get("laptop_work")), false);
  assert.deepEqual(h.banners, ["Seed failed (200)"]);
});
