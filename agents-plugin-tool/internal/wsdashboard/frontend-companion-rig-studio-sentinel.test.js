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
  assert.deepEqual({ ...rs.SENTINEL_STD_SEED }, { idle: "std:pose/idle-relaxed", laptop_work: "std:motion/laptop_work" });
  for (const key of Object.keys(rs.SENTINEL_STD_SEED)) assert.ok(rs.SENTINEL_KEYS.includes(key));
  for (const ref of Object.values(rs.SENTINEL_STD_SEED)) {
    assert.ok(fs.existsSync(path.join(__dirname, "assets/companion/clip-std", ref.slice(4) + ".clip2.json")), ref);
  }
});

test("unmapped sentinel seed falls back to the default skeleton or adopts a stage pose snapshot", () => {
  const rs = load().window.WsCompanion.rigStudio;
  assert.deepEqual(JSON.parse(JSON.stringify(rs.makeSentinelSeedClip("phone_hold"))), JSON.parse(JSON.stringify(rs.makeDefaultClip("phone_hold"))));
  const clip = rs.makeSentinelSeedClip("phone_hold", { head: { yaw_deg: 9, pitch_deg: 0, roll_deg: 0, lean_deg: 0, turn_deg: 0 }, hands: { right: { ik: [0.1, 0.2, 0.3] } } });
  assert.equal(clip.schema, "ws-companion-clip/v1");
  for (const kf of clip.keyframes) {
    assert.equal(kf.head.yaw_deg, 9);
    assert.deepEqual([...kf.hands.right.ik], [0.1, 0.2, 0.3]);
    assert.ok(kf.hands.left.ik);
  }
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

test("unmapped sentinels never call the daemon seed", async () => {
  const h = seedHarness({ id: "demo", renderer: "vrm" }, async () => ok({}));
  assert.equal(await h.S.seedSentinelFromStd({ key: "phone_hold", isSentinel: true, kind: "builtin" }), false);
  assert.equal(h.calls.length, 0);
});
