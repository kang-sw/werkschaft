// Companion VRM lifecycle hardening: GPU/CPU resource release and hidden-tab pause.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { pathToFileURL } = require("node:url");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const NAMES = ["builtins", "scenes", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm-spring", "vrm"];

function makeEl(tag, doc) {
  const el = {
    tagName: tag.toUpperCase(), className: "", hidden: false, width: 0, height: 0,
    offsetWidth: 160, offsetHeight: 32, children: [], dataset: {}, attrs: {}, listeners: {},
    classList: { add() {}, remove() {}, contains: () => false },
    ownerDocument: doc,
    styleVars: {},
    style: {
      setProperty(k, v) { el.styleVars[k] = String(v); },
      getPropertyValue(k) { return el.styleVars[k] ?? ""; },
      removeProperty(k) { delete el.styleVars[k]; }
    },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(type, fn, opts) {
      (this.listeners[type] ||= []).push(fn);
      opts?.signal?.addEventListener("abort", () => { this.listeners[type] = this.listeners[type].filter(f => f !== fn); });
    },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    appendChild(n) { this.children.push(n); return n; },
    append(...items) { this.children.push(...items); },
    prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); },
    replaceChildren(...items) { this.children = [...items]; },
    remove() {}, setPointerCapture() {}, focus() {},
    getContext(kind) {
      if (kind !== "2d") return null;
      const noop = () => {};
      return { canvas: this, clearRect: noop, drawImage: noop, setTransform: noop, save: noop, restore: noop, translate: noop, rotate: noop, beginPath: noop, closePath: noop, moveTo: noop, lineTo: noop, arc: noop, ellipse: noop, stroke: noop, fill: noop, getImageData: () => ({ data: [] }) };
    },
    getBoundingClientRect() { return { left: 0, top: 0, right: 160, bottom: 32, width: 160, height: 32 }; },
    all() { return this.children.flatMap(c => [c, ...(c && c.all ? c.all() : [])]); },
    contains(o) { return o === this || this.all().includes(o); },
    querySelector() { return null; }, querySelectorAll() { return []; }
  };
  return el;
}

async function makeHarness({ parse, compile, onReady }) {
  const { THREE } = await import(pathToFileURL(path.join(__dirname, "assets", "companion-vrm-runtime.mjs")).href);
  const calls = { pixelRatios: [], rendered: 0, updates: 0, dts: [], deepDispose: 0, raf: [], cancelled: [], closed: new Map() };
  const doc = { hidden: false, listeners: {}, createElement: tag => makeEl(tag, doc),
    documentElement: { dataset: { rid: "s1" }, classList: { contains: () => false }, hasAttribute: () => true, addEventListener() {} },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    fire(hidden) { this.hidden = hidden; for (const fn of [...(this.listeners.visibilitychange || [])]) fn({ type: "visibilitychange" }); } };
  let rafId = 0;
  const context = vm.createContext({
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
    document: doc, URLSearchParams, AbortController, setTimeout, clearTimeout,
    performance: { now: () => 0 },
    requestAnimationFrame: fn => { calls.raf.push({ id: ++rafId, fn }); return rafId; },
    cancelAnimationFrame: id => { calls.cancelled.push(id); calls.raf = calls.raf.filter(r => r.id !== id); },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
  });
  for (const name of NAMES) vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  const C = context.window.WsCompanion;
  class StubRenderer {
    constructor() { this.shadowMap = { enabled: true }; this.info = { render: { calls: 1, triangles: 12 } }; }
    setClearColor() {} setPixelRatio(r) { calls.pixelRatios.push(r); } setSize() {} dispose() {} forceContextLoss() {}
    render() { calls.rendered++; }
  }
  if (compile) StubRenderer.prototype.compileAsync = compile;
  const image = () => { const img = { close() { calls.closed.set(img, (calls.closed.get(img) || 0) + 1); } }; calls.closed.set(img, 0); return img; };
  const makeTex = () => { const t = new THREE.Texture(); t.image = image(); return t; };
  function makeVrmObject() {
    const shared = makeTex(), other = makeTex();
    const root = new THREE.Group();
    const head = new THREE.Object3D(); head.name = "head"; head.position.set(0, 1.45, 0); root.add(head);
    const chest = new THREE.Object3D(); chest.name = "chest"; chest.position.set(0, 1.18, 0); root.add(chest);
    for (const [map, alphaMap] of [[shared, other], [shared, null]]) {
      const mesh = new THREE.Mesh(new THREE.BoxGeometry(0.3, 0.5, 0.2), new THREE.MeshBasicMaterial({ map, alphaMap }));
      mesh.position.set(0, 1.3, 0); root.add(mesh);
    }
    const presets = { neutral: {}, blink: {}, happy: {}, sad: {}, angry: {}, relaxed: {}, surprised: {} };
    return { shared, other, root, vrm: {
      meta: { metaVersion: "1" }, scene: root,
      humanoid: { getNormalizedBoneNode: n => (n === "head" ? head : n === "chest" ? chest : null), update() { calls.updates++; root.updateMatrixWorld(true); } },
      expressionManager: { presetExpressionMap: presets, customExpressionMap: {}, expressions: Object.keys(presets).map(expressionName => ({ expressionName })), setValue() {}, update() {} },
      lookAt: { target: null, update(dt) { calls.dts.push(dt); } }, update(dt) { calls.updates++; calls.dts.push(dt); root.updateMatrixWorld(true); } } };
  }
  C.vrmRuntimeLoader = async () => ({
    THREE: { ...THREE, WebGLRenderer: StubRenderer },
    GLTFLoader: class { register() {} parseAsync() { return parse(makeVrmObject); } },
    VRMLoaderPlugin: class {}, VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() { calls.deepDispose++; } },
    createVRMAnimationClip: () => ({})
  });
  const errors = [];
  const rig = C.makeVrmRig({ id: "vrm-life", rev: "r1", renderer: "vrm", modelFile: "a.vrm", manifest: {}, expressionMap: {}, animations: {} }, { onError: e => errors.push(e), onReady });
  return { rig, doc, calls, errors, makeEl: tag => makeEl(tag, doc), THREE };
}

const closedOnce = (calls, ...texs) => texs.forEach(t => assert.equal(calls.closed.get(t.image), 1));

test("stale parse after dispose releases gltf.scene and closes its ImageBitmaps", async () => {
  let release, built;
  const h = await makeHarness({ parse: make => new Promise(res => { release = () => { built = make(); res({ scene: built.root, userData: { vrm: built.vrm } }); }; }) });
  const mounting = h.rig.mount(h.makeEl("div"), { width: 340, height: 240, dpr: 1 });
  while (!release) await new Promise(r => setImmediate(r));
  h.rig.dispose();
  const before = h.calls.deepDispose;
  release();
  await mounting;
  closedOnce(h.calls, built.shared, built.other);
  assert.equal(h.calls.deepDispose, before + 1);
  assert.equal(h.errors.length, 0);
});

test("invalid VRM payload disposes gltf.scene and closes bitmaps before throwing", async () => {
  let built;
  const h = await makeHarness({ parse: async make => { built = make(); return { scene: built.root, userData: {} }; } });
  await h.rig.mount(h.makeEl("div"), { width: 340, height: 240, dpr: 1 });
  closedOnce(h.calls, built.shared, built.other);
  assert.equal(h.calls.deepDispose >= 1, true);
  assert.equal(h.errors.length, 1);
  assert.match(String(h.errors[0].message), /valid VRM/);
  assert.equal(h.rig.debugState().loaded, false);
  h.rig.dispose();
});

test("dispose closes shared ImageBitmaps once and calls deepDispose", async () => {
  let built;
  const h = await makeHarness({ parse: async make => { built = make(); return { scene: built.root, userData: { vrm: built.vrm } }; } });
  await h.rig.mount(h.makeEl("div"), { width: 340, height: 240, dpr: 1 });
  assert.equal(h.rig.debugState().loaded, true);
  assert.equal(h.calls.closed.get(built.shared.image), 0, "live textures stay open");
  const before = h.calls.deepDispose;
  h.rig.dispose();
  closedOnce(h.calls, built.shared, built.other);
  assert.equal(h.calls.deepDispose, before + 1);
});

test("disposeVrmScene tolerates throwing close() and deepDispose", async () => {
  const h = await makeHarness({ parse: async () => ({}) });
  const t = new h.THREE.Texture();
  t.image = { close() { throw new Error("boom"); } };
  const mesh = new h.THREE.Mesh(new h.THREE.BoxGeometry(), new h.THREE.MeshBasicMaterial({ map: t }));
  const scene = new h.THREE.Group(); scene.add(mesh);
  // Reach the helper through a fresh load of the avatar module.
  const ctx = vm.createContext({ window: { WsCompanion: { vrmExprInternals: { DEG: 1, BASE_FOV: 1, vrmGestures: {} }, vrmMath: { conjugateVrm0Euler() {} } } } });
  for (const name of ["motion", "actuators", "avatar"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-vrm-${name}.js`), ctx);
  }
  assert.doesNotThrow(() => ctx.window.WsCompanion.vrmAvatar.disposeVrmScene(scene, { deepDispose() { throw new Error("x"); } }));
  assert.doesNotThrow(() => ctx.window.WsCompanion.vrmAvatar.disposeVrmScene(null, null));
});

async function loadedRig() {
  const h = await makeHarness({ parse: async make => { const b = make(); return { scene: b.root, userData: { vrm: b.vrm } }; } });
  await h.rig.mount(h.makeEl("div"), { width: 340, height: 240, dpr: 1 });
  assert.equal(h.rig.debugState().loaded, true);
  const view = h.rig.view("stand", null, "idle", []);
  return { ...h, view };
}

test("hidden document halts VRM draws and cancels the pending lighting frame; visible resumes", async () => {
  const h = await loadedRig();
  h.rig.setSceneLighting({});
  assert.equal(h.calls.raf.length, 1);
  const pendingId = h.calls.raf[0].id;
  h.view.render(1, { x: 0, y: 0 }, null, {});
  const drawn = h.calls.rendered, updates = h.calls.updates;
  assert.ok(drawn > 0);

  h.doc.fire(true);
  assert.deepEqual(h.calls.cancelled, [pendingId]);
  assert.equal(h.calls.raf.length, 0);
  h.view.render(2, { x: 0, y: 0 }, null, {});
  assert.equal(h.calls.rendered, drawn);
  assert.equal(h.calls.updates, updates);

  h.doc.fire(false);
  h.view.render(500, { x: 0, y: 0 }, null, {});
  assert.equal(h.calls.rendered, drawn + 1, "visible tab draws again");
  assert.equal(h.calls.updates, updates + 1);
  h.rig.dispose();
});

test("wake resets dt so a long hidden gap uses the default step", async () => {
  const h = await loadedRig();
  h.view.render(1, { x: 0, y: 0 }, null, {});
  h.view.render(1.05, { x: 0, y: 0 }, null, {});
  assert.ok(Math.abs(h.calls.dts.at(-1) - 0.05) < 1e-9, "visible dt follows the clock");
  h.doc.fire(true);
  h.doc.fire(false);
  h.view.render(1000, { x: 0, y: 0 }, null, {});
  assert.equal(h.calls.dts.at(-1), 0.016);
  h.rig.dispose();
});

test("explicit pause stays paused across hidden to visible; dispose removes the listener", async () => {
  const h = await loadedRig();
  h.rig.pause();
  h.doc.fire(true);
  h.doc.fire(false);
  const drawn = h.calls.rendered;
  h.view.render(3, { x: 0, y: 0 }, null, {});
  assert.equal(h.calls.rendered, drawn, "pause() survives visibility wake");
  h.rig.resume();
  h.view.render(4, { x: 0, y: 0 }, null, {});
  assert.equal(h.calls.rendered, drawn + 1);
  const count = () => (h.doc.listeners.visibilitychange || []).length;
  const mounted = count();
  assert.ok(mounted >= 1);
  h.rig.dispose();
  assert.equal(count(), mounted - 1, "dispose removes exactly the rig's listener");
});

test("overlapping parses: the older parse resolving last is discarded, the newer one wins", async () => {
  const pending = [], built = [];
  const h = await makeHarness({ parse: make => new Promise(res => pending.push(() => { const b = make(); built.push(b); res({ scene: b.root, userData: { vrm: b.vrm } }); })) });
  const container = h.makeEl("div");
  const mounting = h.rig.mount(container, { width: 340, height: 240, dpr: 1 });
  while (pending.length < 1) await new Promise(r => setImmediate(r));
  // A context restore starts parse B while parse A is still in flight.
  const canvas = container.children[0].children[0];
  canvas.dispatchEvent?.({ type: "webglcontextlost", preventDefault() {} });
  for (const fn of [...(canvas.listeners.webglcontextlost || [])]) fn({ preventDefault() {} });
  for (const fn of [...(canvas.listeners.webglcontextrestored || [])]) fn({});
  while (pending.length < 2) await new Promise(r => setImmediate(r));
  pending[1](); // B resolves first and wins
  while (!h.rig.debugState().loaded) await new Promise(r => setImmediate(r));
  pending[0](); // A resolves last
  await mounting;
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  closedOnce(h.calls, built[1].shared, built[1].other); // A's textures (built second) closed
  assert.equal(h.calls.closed.get(built[0].shared.image), 0, "winning pack stays open");
  assert.equal(h.rig.debugState().loaded, true);
  h.rig.dispose();
});

test("dashboard VRM stage caps renderer DPR at 1.5 across mount, overlay setViewport, resize, syncFxCanvasSize, and syncSlotStyleVars", async () => {
  const seen = {};
  for (const dpr of [1, 1.25, 2, 3]) {
    const h = await makeHarness({ parse: async make => { const b = make(); return { scene: b.root, userData: { vrm: b.vrm } }; } });
    const container = h.makeEl("div");
    await h.rig.mount(container, { width: 340, height: 240, dpr });
    seen[dpr] = Math.max(...h.calls.pixelRatios);
    const fxCanvas = container.all().find(el => el.tagName === "CANVAS" && String(el.className).includes("fx"));
    assert.ok(fxCanvas, "fxCanvas should exist");
    fxCanvas.hidden = false;
    h.rig.resize(300, 220, 2.5);
    assert.equal(h.calls.pixelRatios.at(-1), 1.5);
    assert.equal(fxCanvas.width, 450);
    assert.equal(fxCanvas.height, 330);
    h.rig.dispose();
  }
  assert.deepEqual(seen, { 1: 1, 1.25: 1.25, 2: 1.5, 3: 1.5 });

  // Overlay mode: mount viewport, setViewport, resize, syncFxCanvasSize, and syncSlotStyleVars.
  const ov = await makeHarness({ parse: async make => { const b = make(); return { scene: b.root, userData: { vrm: b.vrm } }; } });
  const ovContainer = ov.makeEl("div");
  await ov.rig.mount(ovContainer, {
    width: 240, height: 280,
    anchorRect: { left: 10.3, top: 20, width: 240, height: 280 },
    viewport: { width: 800, height: 600, dpr: 2.5 }
  });
  assert.equal(ov.rig.getRenderMetrics().viewport.dpr, 1.5);
  assert.equal(ov.calls.pixelRatios.at(-1), 1.5);
  // 10.3 snapped to 1.5 DPR = Math.round(10.3 * 1.5) / 1.5 = 10px (whereas 2.5 DPR would give 10.4px).
  assert.equal(ovContainer.style.getPropertyValue("--vrm-slot-left"), "10px");

  const ovFx = ovContainer.all().find(el => el.tagName === "CANVAS" && String(el.className).includes("fx"));
  assert.ok(ovFx);
  ovFx.hidden = false;
  ov.rig.setViewport(1000, 700, 3);
  assert.equal(ov.rig.getRenderMetrics().viewport.dpr, 1.5);
  assert.equal(ov.calls.pixelRatios.at(-1), 1.5);
  assert.equal(ovFx.width, 1500);
  assert.equal(ovFx.height, 1050);

  ov.rig.resize(260, 300, 2.25);
  assert.equal(ov.rig.getRenderMetrics().viewport.dpr, 1.5);
  assert.equal(ov.calls.pixelRatios.at(-1), 1.5);
  assert.equal(ovFx.width, 1500);
  assert.equal(ovFx.height, 1050);
  ov.rig.dispose();
});

test("parseVrmBuffer invokes downscaleVrmTextures: shrinks >1024px mesh maps, closes old bitmaps, preserves vrm.meta.thumbnailImage", async () => {
  let texMesh, texThumb, texSmall, imgMesh, imgThumb, imgSmall;
  const h = await makeHarness({
    parse: async make => {
      const b = make();
      const mkImg = (w, height) => {
        const img = { width: w, height, close() { h.calls.closed.set(img, (h.calls.closed.get(img) || 0) + 1); } };
        h.calls.closed.set(img, 0);
        return img;
      };
      imgMesh = mkImg(2048, 1024);
      imgThumb = mkImg(2048, 2048);
      imgSmall = mkImg(512, 512);
      texMesh = new b.vrm.scene.children[2].material.map.constructor();
      texMesh.image = imgMesh;
      texThumb = new texMesh.constructor();
      texThumb.image = imgThumb;
      texSmall = new texMesh.constructor();
      texSmall.image = imgSmall;
      b.vrm.scene.children[2].material.map = texMesh;
      b.vrm.scene.children[2].material.alphaMap = texSmall;
      b.vrm.scene.children[3].material.map = texThumb;
      b.vrm.meta.thumbnailImage = imgThumb;
      return { scene: b.root, userData: { vrm: b.vrm } };
    }
  });
  await h.rig.mount(h.makeEl("div"), { width: 340, height: 240, dpr: 1 });
  assert.equal(h.rig.debugState().loaded, true);
  assert.notEqual(texMesh.image, imgMesh);
  assert.equal(texMesh.image.width, 1024);
  assert.equal(texMesh.image.height, 512);
  assert.equal(h.calls.closed.get(imgMesh), 1, "unshared oversized mesh bitmap is closed after downscale");
  assert.notEqual(texThumb.image, imgThumb);
  assert.equal(texThumb.image.width, 1024);
  assert.equal(texThumb.image.height, 1024);
  assert.equal(h.calls.closed.get(imgThumb), 0, "vrm.meta.thumbnailImage stays open");
  assert.equal(texSmall.image, imgSmall);
  assert.equal(h.calls.closed.get(imgSmall), 0, "<=1024px texture is untouched");
  h.rig.dispose();
});


test("dispose during compileAsync discards the candidate without drawing", async () => {
  let entered, release, built;
  const compiling = new Promise(resolve => { entered = resolve; });
  const held = new Promise(resolve => { release = resolve; });
  const h = await makeHarness({
    parse: async make => { built = make(); return { scene: built.root, userData: { vrm: built.vrm } }; },
    compile: () => { entered(); return held; }
  });
  const mounting = h.rig.mount(h.makeEl("div"));
  await compiling;
  assert.equal(h.calls.rendered, 0);
  h.rig.dispose();
  release();
  await mounting;
  assert.equal(h.calls.rendered, 0);
  assert.equal(h.calls.deepDispose, 1);
  closedOnce(h.calls, built.shared, built.other);
});

test("compileAsync rejection falls back to first draw", async () => {
  let compiled = 0;
  const h = await makeHarness({
    parse: async make => { const b = make(); return { scene: b.root, userData: { vrm: b.vrm } }; },
    compile: async () => { compiled++; throw new Error("driver unavailable"); }
  });
  await h.rig.mount(h.makeEl("div"));
  assert.equal(compiled, 1);
  assert.ok(h.calls.rendered > 0);
  assert.deepEqual(h.errors, []);
  h.rig.dispose();
});


test("a stale compile completion cannot dispose the restored successor", async () => {
  let entered, release, restored;
  const compiling = new Promise(resolve => { entered = resolve; });
  const held = new Promise(resolve => { release = resolve; });
  const ready = new Promise(resolve => { restored = resolve; });
  const built = [];
  let compiles = 0;
  const h = await makeHarness({
    parse: async make => { const b = make(); built.push(b); return { scene: b.root, userData: { vrm: b.vrm } }; },
    compile: () => { if (++compiles === 1) { entered(); return held; } return Promise.resolve(); },
    onReady: restored
  });
  const container = h.makeEl("div");
  const mounting = h.rig.mount(container);
  await compiling;
  const canvas = container.all().find(el => el.className === "ws-companion-vrm-canvas");
  for (const fn of canvas.listeners.webglcontextlost) fn({ preventDefault() {} });
  for (const fn of canvas.listeners.webglcontextrestored) fn();
  await ready;
  assert.equal(built.length, 2);
  assert.equal(h.rig.debugState().loaded, true);
  const draws = h.calls.rendered;
  release();
  await mounting;
  assert.equal(h.rig.debugState().loaded, true);
  assert.equal(h.calls.rendered, draws);
  closedOnce(h.calls, built[0].shared, built[0].other);
  assert.equal(h.calls.closed.get(built[1].shared.image), 0);
  h.rig.dispose();
  closedOnce(h.calls, built[1].shared, built[1].other);
});
