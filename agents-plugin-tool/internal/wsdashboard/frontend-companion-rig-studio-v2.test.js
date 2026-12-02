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

test("Studio retains pinned v2 AST/playback while explicit permissions guard authoring and legacy controls", async () => {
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
  const window = { WsCompanion: {}, addEventListener() {} };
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
  const fetch = async (url, options) => {
    if (options.method) {
      requests.push({ url, options });
      return response({ pack: { id: "demo", rev: "r2" } });
    }
    if (url === "/api/companion/packs") {
      return response({ packs: [{ id: "demo", renderer: "vrm", rev: "r1" }] });
    }
    assert.equal(url, "/api/companion/packs/demo/pack.json?rev=r1");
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
      loadVrm: async () => null,
      applyClipSample() {},
      applyClipV2: (...args) => previews.push(args),
      setTheme() {}, setSlot() {}, setMode() {}, setProp() {}, setPlaying() {}, stopVrma() {}
    };
  } };

  const context = vm.createContext({
    window, document, fetch, URLSearchParams, AbortController,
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
    "dashboard-companion-rig-studio-timeline.js",
    "dashboard-companion-rig-studio-inspector.js"
  ]) load(file);
  C.clipV2.open = async (pack, key, signal) => {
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
  assert.match(byId("lane").children[0].textContent, /read-only/i);
  assert.equal(byId("inspHead").querySelector("button"), undefined);
  assert.equal(byId("inspBody").children.length, 0);
  assert.equal(byId("vDur").textContent, "2.0s");
  assert.equal(byId("btnPlay").disabled, false);
  for (const id of ["btnLoop", "pDur", "pEase", "btnSnap", "btnSave", "btnExport"]) {
    assert.equal(byId(id).disabled, true, id);
  }

  byId("track").dispatch("pointerdown", { clientX: 152 });
  assert.deepEqual(previews.at(-1), [asset, 0.5, 0]);
  byId("btnPlay").dispatch("click");
  stageEvents.onPlayStep(1.25);
  assert.deepEqual(previews.at(-1), [asset, 1.75, 1.25]);
  assert.equal(byId("tlTime").children[0].textContent, "0.25");
  byId("btnLoop").dispatch("click");
  byId("btnSnap").dispatch("click");
  stageEvents.onGizmoDrag({ kind: "prop", propId: "laptop", offset: [1, 0, 0] });
  assert.equal(studio.state.calibrationDirty, false);
  assert.equal(item.dirty, false);

  item.dirty = true;
  await window.WsRigStudio.saveAllDirty();
  await studio.deleteClipFromPack(item);
  await studio.deleteClipFromPack({ key: "motion", saved: true, kind: "clip" });
  studio.state.pendingVrmaFile = {};
  byId("impKeyInp").value = "motion";
  byId("impReplaceChk").checked = true;
  await byId("impSubmit").dispatch("click");
  assert.equal(byId("impSubmit").disabled, true);
  assert.match(byId("impErr").textContent, /read-only/i);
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
