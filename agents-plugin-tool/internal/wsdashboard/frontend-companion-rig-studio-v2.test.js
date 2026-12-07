"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function node(tag = "div") {
  const handlers = new Map();
  return {
    tag, children: [], style: {}, dataset: {},
    classList: { add() {}, remove() {}, toggle() {} },
    setAttribute() {},
    append(...children) { children.forEach(child => this.appendChild(child)); },
    appendChild(child) { this.children.push(child); child.parentNode = this; },
    replaceChildren(...children) { this.children = []; this.append(...children); },
    querySelector(tag) { return this.children.find(child => child.tag === tag); },
    querySelectorAll(tag) { return this.children.filter(child => child.tag === tag); },
    closest() { return null; },
    getBoundingClientRect() { return { left: 52, width: 400 }; },
    addEventListener(event, handler) { handlers.set(event, handler); },
    dispatch(event, extra = {}) { return handlers.get(event)?.({ target: this, ...extra }); }
  };
}

async function mountStudio(options = {}) {
  const nodes = new Map();
  const byId = id => {
    if (!nodes.has(id)) nodes.set(id, node());
    return nodes.get(id);
  };
  const document = {
    documentElement: node(),
    getElementById: byId,
    createElement: node,
    createDocumentFragment: node,
    createTextNode: text => ({ nodeType: 3, nodeValue: text }),
    querySelectorAll: () => [],
    addEventListener() {}
  };
  const location = new URL("http://studio/rig-studio" + (options.search || ""));
  const window = { WsCompanion: {}, WsRigStudioBoot: { stdRefs: ["std:pose/test"] },
    localStorage: options.storage, history: { replaceState(_state, _title, url) {
      const next = new URL(url, location); location.href = next.href;
    } }, addEventListener() {} };
  const manifest = {
    model: "model.vrm",
    actions: [
      { key: "motion", kind: "clip", file: "clips/motion.clip.json", description: "Shadowed" },
      { key: "legacy", kind: "clip", file: "clips/legacy.clip.json", description: "Legacy action", extra: 17 }
    ],
    sentinels: { idle: { kind: "vrma", file: "clips/idle.vrma" } },
    clips_v2: {
      actions: [{ key: "motion", description: "Version two", expose: true }, { key: "other" }],
      sentinels: { idle: {} }
    }
  };
  const response = data => ({ ok: true, json: async () => data });
  const requests = [];
  const fetch = async (url, requestOptions) => {
    if (requestOptions.method) {
      requests.push({ url, options: requestOptions });
      return response({ pack: { id: "demo", rev: "r2" } });
    }
    if (url === "/api/companion/packs") {
      return response({ packs: options.packs || ["demo", "second"].map(id => ({ id, renderer: "vrm", rev: "r1" })) });
    }
    assert.match(url, /^\/api\/companion\/packs\/(demo|second)\/pack.json\?rev=r1$/);
    await options.beforeManifest?.(url);
    if (options.fail === "manifest") throw Error("manifest unavailable");
    return response(manifest);
  };

  const v2 = { schema: "ws-companion-clip/v2", loop: [0.25, 1], steps: [] };
  const raw = JSON.stringify(v2, null, 2) + "\n";
  Object.freeze(v2.loop);
  Object.freeze(v2);
  const asset = { raw, document: v2, duration: 2, loop: [250, 1000] };
  const opens = [];
  const previews = [];
  let stageEvents;
  const C = window.WsCompanion;
  C.rigStudioStage = { createStage(events) {
    stageEvents = events;
    return {
      loadVrm: async () => { if (options.fail === "model") throw Error("model unavailable"); return null; },
      applyClipSample() {},
      applyClipV2: (...args) => previews.push(args),
      setTheme() {}, setSlot() {}, setProp() {}, setPlaying() {}, stopVrma() {}
    };
  } };

  const context = vm.createContext({
    window, document, fetch, URL, location, URLSearchParams, AbortController,
    setTimeout: () => 1, clearTimeout() {}, console
  });
  const load = file => vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", file), "utf8"), context, { filename: file });
  for (const file of [
    "dashboard-companion-vrm-variants.js",
    "dashboard-companion-vrm-pose-beats.js",
    "dashboard-companion-vrm-pose.js",
    "dashboard-companion-vrm-ik.js",
    "dashboard-companion-vrm-clip.js",
    "dashboard-companion-clip-v2.js",
    "dashboard-companion-rig-studio-model.js",
    "dashboard-companion-rig-studio-history.js",
    "dashboard-companion-rig-studio-timeline.js"
  ]) load(file);
  C.clipV2.open = async (pack, key, signal) => {
    if (options.fail === "clip" || (options.fail === "switch" && key === "other")) throw Error("clip unavailable");
    opens.push({ pack, key, signal });
    return asset;
  };
  const studio = C._rigStudio;
  const legacyReads = [];
  C.fetchPackClip = async (_pack, file) => {
    legacyReads.push(file);
    if (file === "clips/late.clip.json") return { json: C.rigStudio.makeDefaultClip("late"), rev: "r3" };
    return { json: file === "clips/legacy.clip.json" ? C.rigStudio.makeDefaultClip("legacy") : v2 };
  };
  load("dashboard-companion-rig-studio.js");
  await new Promise(resolve => setImmediate(resolve));

  return { studio, window, byId, opens, previews, stageEvents, v2, raw, asset, legacyReads, requests, manifest, C, location };
}

test("Studio retains pinned v2 AST/playback while explicit permissions guard authoring and legacy controls", async () => {
  const { studio, window, byId, opens, previews, stageEvents, v2, raw, asset, legacyReads, requests, manifest, C } = await mountStudio();
  const item = studio.getSelectedItem();
  // Nonlocal/standard permission is distinct from the v2 schema.
  for (const row of studio.state.items.values()) if (row.kind === "clip-v2") row.readOnly = true;
  studio.renderTimeline(); studio.renderInspector(); studio.syncTopBar();
  assert.equal(item.kind, "clip-v2");
  assert.equal(item.clip, v2);
  assert.equal(item.description, "Version two");
  assert.equal(item.expose_to_agent, true);
  assert.equal(item.v2Asset.raw, raw);
  assert.equal(studio.state.items.get("idle").kind, "clip-v2");
  assert.equal(studio.state.items.get("other").kind, "clip-v2");
  assert.equal(opens.length, 1);
  assert.equal(opens[0].key, "motion");
  assert.equal(opens[0].pack.id, "demo");
  assert.equal(opens[0].pack.rev, "r1");
  assert.equal(opens[0].pack.manifest, manifest);
  assert.deepEqual(legacyReads, []);
  assert.match(byId("lane").children[0].textContent, /read-only|clip_v2_readonly_note/i);
  assert.equal(byId("inspBody").children.length, 0);
  assert.equal(byId("btnPlay").disabled, false);
  for (const id of ["btnLoop", "btnSave"]) {
    assert.equal(byId(id).disabled, true, id);
  }

  byId("track").dispatch("pointerdown", { clientX: 152 });
  assert.deepEqual(previews.at(-1), [asset, 0.5, 0]);
  byId("btnPlay").dispatch("click");
  stageEvents.onPlayStep(1.25);
  assert.deepEqual(previews.at(-1), [asset, 1.75, 1.25]);
  assert.equal(byId("tlTime").children[0].textContent, "0.25");
  byId("btnLoop").dispatch("click");
  stageEvents.onGizmoDrag({ kind: "prop", propId: "laptop", offset: [1, 0, 0] });
  assert.equal(studio.state.calibrationDirty, false);
  assert.equal(item.dirty, false);

  item.dirty = true;
  await window.WsRigStudio.saveAllDirty();
  await studio.deleteClipFromPack(item);
  await studio.deleteClipFromPack({ key: "motion", saved: true, kind: "clip" });
  assert.deepEqual(requests, []);

  await studio.selectClip("legacy");
  const legacy = studio.getSelectedItem();
  legacy.clip.keyframes[0].head.yaw_deg = 12;
  legacy.clip.keyframes[0].metadata = { retained: true };
  studio.history.syncItemDirty(legacy);
  await studio.selectClip("idle");
  assert.equal(studio.getSelectedItem().v2Asset, asset);
  assert.equal(byId("btnSave").disabled, false, "the pack can still save its dirty v1 row");
  await window.WsRigStudio.saveAllDirty();
  assert.equal(requests.length, 1);
  const [{ url, options }] = requests;
  assert.equal(url, "/api/companion/packs/demo/clips/legacy");
  assert.equal(options.method, "PUT");
  assert.equal(options.headers["If-Match"], '"r1"');
  const payload = JSON.parse(options.body);
  assert.deepEqual(Object.keys(payload).sort(), ["clip", "entry"]);
  assert.equal(payload.entry.extra, 17);
  assert.equal(payload.clip.schema, "ws-companion-clip/v1");
  assert.deepEqual(payload.clip.keyframes[0].metadata, { retained: true });
  assert.equal(JSON.stringify(v2, null, 2) + "\n", raw);

  studio.state.items.set("late", { key: "late", saved: true, kind: "clip", file: "clips/late.clip.json" });
  await studio.selectClip("late");
  assert.equal(studio.state.rev, "r2", "a legacy retry cannot move Studio past its manifest revision");
  assert.equal(studio.getSelectedItem().clip, undefined);
  assert.equal(byId("studioBannerReload").hidden, false);

  // An unexpected v2 document from a legacy namespace stays out of v1 editors.
  studio.state.items.set("wrong_schema", { key: "wrong_schema", saved: true, kind: "clip" });
  await studio.selectClip("wrong_schema");
  assert.equal(studio.getSelectedItem().kind, "clip-v2");
  assert.equal(studio.getSelectedItem().clip, undefined);
  assert.equal(byId("btnPlay").disabled, true);
  assert.throws(() => C.rigStudio.buildPutPayload({ key: "wrong_schema", kind: "clip", clip: v2 }), /read-only/i);
});

const selectionKey = "ws.rig-studio.last-selection.v1";
function storage(saved) {
  let raw = typeof saved === "string" ? saved : JSON.stringify(saved);
  return { getItem(key) { assert.equal(key, selectionKey); return raw; },
    setItem(key, value) { assert.equal(key, selectionKey); raw = value; },
    saved() { return JSON.parse(raw); } };
}

for (const [name, saved, search, packId, clipKey] of [
  ["reload", { packId: "second", clipKey: "other" }, "", "second", "other"],
  ["explicit overrides", { packId: "second", clipKey: "other" }, "?pack=demo&clip=idle", "demo", "idle"],
  ["explicit clip only", { packId: "second", clipKey: "other" }, "?clip=idle", "second", "idle"],
  ["different pack drops clip", { packId: "second", clipKey: "other" }, "?pack=demo", "demo", "motion"],
  ["missing clip", { packId: "demo", clipKey: "deleted" }, "", "demo", "motion"],
  ["missing pack", { packId: "deleted", clipKey: "other" }, "", "demo", "motion"],
  ["standard clip", { packId: "second", clipKey: "std:pose/test" }, "", "second", "std:pose/test"],
  ["missing standard", { packId: "demo", clipKey: "std:pose/deleted" }, "", "demo", "motion"]
]) test("Studio selection persistence: " + name, async () => {
  const store = storage(saved);
  const { studio, byId, location } = await mountStudio({ storage: store, search });
  assert.equal(studio.state.packInfo.id, packId);
  assert.equal(studio.state.selectedKey, clipKey);
  assert.equal(byId("studioBanner").hidden, true);
  assert.equal(byId("studioError").hidden, true);
  assert.equal(location.searchParams.get("pack"), packId);
  assert.deepEqual(store.saved(), { packId, clipKey });
  const reloaded = await mountStudio({ storage: store });
  assert.equal(reloaded.studio.state.selectedKey, clipKey);
  assert.equal(reloaded.studio.state.packInfo.id, packId);
  await studio.selectClip("legacy");
  assert.deepEqual(store.saved(), { packId, clipKey: "legacy" });
  await studio.loadPackAndBoot("demo");
  assert.equal(store.saved().packId, "demo");
});

for (const [name, store] of [
  ["corrupt", storage("{invalid")],
  ["denied", { getItem() { throw Error("denied"); }, setItem() { throw Error("quota"); } }],
  ["quota", { getItem() { return null; }, setItem() { throw Error("quota"); } }]
]) test("Studio tolerates storage " + name, async () => {
  const { studio, byId } = await mountStudio({ storage: store });
  assert.equal(studio.state.selectedKey, "motion");
  assert.equal(byId("studioBanner").hidden, true);
});

test("Explicit missing pack retains error screen", async () => {
  const { byId, studio } = await mountStudio({ storage: storage({ packId: "demo" }), search: "?pack=deleted" });
  assert.equal(studio.state.packInfo, null);
  assert.equal(byId("studioError").hidden, false);
});

for (const fail of ["manifest", "model", "clip"]) test("Failed " + fail + " load preserves last successful selection", async () => {
  const prior = { packId: "second", clipKey: "other" };
  const store = storage(prior);
  const { byId } = await mountStudio({ storage: store, search: "?pack=demo&clip=motion", fail });
  assert.deepEqual(store.saved(), prior);
  assert.equal(byId("studioBanner").hidden, false);
});

test("Failed clip switch preserves last successful selection", async () => {
  const store = storage({ packId: "demo", clipKey: "motion" });
  const { studio, byId } = await mountStudio({ storage: store, fail: "switch" });
  await studio.selectClip("other");
  assert.deepEqual(store.saved(), { packId: "demo", clipKey: "motion" });
  assert.equal(byId("studioBanner").hidden, false);
});


test("fork permissions update while the new pack manifest is still loading", async () => {
  let entered, release;
  const started = new Promise(resolve => { entered = resolve; });
  const gate = new Promise(resolve => { release = resolve; });
  const f = await mountStudio({
    packs: [{ id: "demo", renderer: "vrm", rev: "r1", origin: { kind: "official" } },
      { id: "second", renderer: "vrm", rev: "r1", origin: { kind: "local" } }],
    async beforeManifest(url) { if (url.includes("/second/")) { entered(); await gate; } }
  });
  assert.equal(f.byId("studioForkBanner").hidden, false);
  const boot = f.window.WsRigStudio.loadPack("second");
  try {
    await started;
    assert.equal(f.studio.state.packInfo.id, "second");
    assert.equal(f.byId("studioForkBanner").hidden, true, "local fork needs no further fork during asset load");
  } finally { release(); await boot; }
  await f.window.WsRigStudio.loadPack("demo");
  assert.equal(f.byId("studioForkBanner").hidden, false, "returning to an official pack restores the banner");
});
