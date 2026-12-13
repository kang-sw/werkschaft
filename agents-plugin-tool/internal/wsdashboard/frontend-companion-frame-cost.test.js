const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");

function viewportHarness() {
  let now = 0, readCost = 0;
  const crumbs = [], writes = [], sizes = [];
  const doc = { createElement: tag => makeFakeElement(tag, doc) };
  const { C } = loadCompanion({
    document: doc, performance: { now: () => now },
    WsJank: { stage: (...args) => crumbs.push(args) }
  });
  C.vrmOverlayMath.readChromeBounds = (_el, _overlay, viewport) => {
    now += readCost;
    return { vw: viewport.width, vh: viewport.height, topbarH: 36, botbarH: 26 };
  };
  const container = makeFakeElement("div", doc), canvas = {};
  container.style.setProperty = (k, v) => { writes.push(k); container.style[k] = v; };
  const renderer = {
    setDrawingBufferSize(w, h, dpr) {
      sizes.push([w, h, dpr]); canvas.width = Math.floor(w * dpr); canvas.height = Math.floor(h * dpr);
    },
    setPixelRatio() { assert.fail("atomic sizing must avoid setPixelRatio's implicit resize"); },
    setSize() { assert.fail("atomic sizing must avoid a second backing reset"); }
  };
  const S = { container, canvas, renderer, camera: { updateProjectionMatrix() {} } };
  const vp = C.vrmViewport.create({ state: S });
  vp.initMountViewport({ viewport: { width: 1535, height: 863, dpr: 1.25 }, anchorRect: { left: 0, top: 600, width: 280, height: 240 } });
  writes.length = 0;
  return { C, S, vp, crumbs, writes, sizes, cost(value) { readCost = value; } };
}

test("companion viewport sizes backing buffer once per change and skips identical viewport and anchor work", () => {
  const h = viewportHarness();
  h.vp.applyViewportResize(true);
  assert.deepEqual(h.sizes, [[1535, 863, 1.25]]);
  assert.equal(h.S.container.style["--vrm-canvas-w"], "1534.4px");
  assert.equal(h.S.container.style["--vrm-canvas-h"], "862.4px");
  h.writes.length = 0;
  assert.equal(h.vp.setViewport(1535, 863, 1.25), false);
  assert.equal(h.vp.setAnchorRect({ left: 0, top: 600, width: 280, height: 240 }), false);
  assert.equal(h.writes.length, 0);
  h.vp.applyViewportResize();
  assert.equal(h.sizes.length, 1);
  h.vp.setAnchorRect({ left: 0, top: 580, width: 280, height: 260 });
  assert.equal(h.sizes.length, 1, "slot changes leave the full viewport backing buffer alone");
  h.vp.setViewport(1600, 900, 2);
  assert.deepEqual(h.sizes.at(-1), [1600, 900, 1.5]);
  h.S.renderer = { ...h.S.renderer };
  h.vp.applyViewportResize();
  assert.equal(h.sizes.length, 3, "a restored renderer gets its own initial backing size");
});

test("companion slow crumbs allocate only above the 16ms phase threshold", () => {
  const h = viewportHarness();
  h.cost(16);
  h.vp.applyViewportResize();
  assert.equal(h.crumbs.length, 0, "16ms normal work leaves no crumb");
  h.cost(17);
  h.vp.applyViewportResize();
  assert.deepEqual(h.crumbs, [["companion", "viewport.resize", 16, 17]]);
});

function layoutHarness() {
  const frames = new Map(), events = [];
  let id = 0;
  const raf = fn => { frames.set(++id, fn); return id; };
  const caf = key => { frames.delete(key); };
  const doc = { hidden: false, addEventListener() {}, createElement: tag => makeFakeElement(tag, doc) };
  doc.documentElement = makeFakeElement("html", doc);
  const win = {
    innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1,
    addEventListener() {}, localStorage: { getItem: () => null },
    requestAnimationFrame: raf, cancelAnimationFrame: caf
  };
  const { C, context } = loadCompanion({
    document: doc, window: win, getComputedStyle: () => ({ visibility: "visible", display: "flex" }),
    requestAnimationFrame: raf, cancelAnimationFrame: caf,
    ResizeObserver: class { observe() {} disconnect() {} }, MutationObserver: class { observe() {} disconnect() {} }
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "..", "wswhiteboard", "assets", "layout-phase.js"), "utf8"), context);
  C.stageGeometry.create = () => ({ syncLaptopHit() {}, syncUnreadPop() {} });
  C.stageBay = null;
  const el = () => makeFakeElement("div", doc);
  const rail = el(), slot = el();
  slot.hidden = true;
  rail.querySelector = sel => sel === "#rail-companion-slot" ? slot : null;
  rail.querySelectorAll = () => [slot];
  rail.getBoundingClientRect = () => { events.push("rail-read"); return { left: 0, top: 36, bottom: 934, width: 280, height: 898 }; };
  slot.getBoundingClientRect = () => { events.push("slot-read"); const height = parseInt(rail.style["--companion-slot"], 10) || 240; return { left: 0, top: 934 - height, bottom: 934, width: 280, height }; };
  rail.style.setProperty = (k, v) => { events.push("write:" + k); rail.style[k] = v; };
  const S = {
    rail, doc, root: doc.documentElement, options: {}, cancel: new AbortController(), node: el(),
    stageOverlay: el(), hit: el(), dock: el(), grip: el(), crown: el(), character: el(),
    menu: { hidden: true }, position: {}, home: {}, bodyBox: {}, characterHidden: true,
    rig: { setViewport() {}, setAnchorRect() {}, pause() {} }, entry: { refresh() {} }
  };
  const layout = C.stageLayout.create(S, { isVrm: () => true, schedule() {}, markVrmActivity() {}, isModalDimActive: () => false, signals: { clearDialogue() {} } });
  layout.bindLayout({ close() {} });
  return { layout, S, win, frames, events, step() { const pending = [...frames.values()]; frames.clear(); for (const fn of pending) fn(); } };
}

test("hidden companion invalidations coalesce and read dock geometry before resize writes", () => {
  const h = layoutHarness();
  for (let i = 0; i < 8; i++) h.layout.invalidated();
  assert.equal(h.events.length, 0, "observer callbacks perform no geometry reads");
  assert.equal(h.frames.size, 1);
  h.step();
  assert.equal(h.events.filter(e => e === "slot-read").length, 0, "hidden slot defers slot measurement until revealed");
  h.step();
  assert.equal(h.events.filter(e => e === "slot-read").length, 1, "post-reveal verify-slot measures slot once");
  while (h.frames.size) h.step();
  const before = h.S.vrmHeight;
  h.events.length = 0;
  h.win.innerHeight += 20;
  for (let i = 0; i < 8; i++) h.layout.invalidated();
  h.step();
  assert.equal(h.events.filter(e => e === "slot-read").length, 1);
  assert.ok(h.events.indexOf("slot-read") < h.events.indexOf("write:--companion-slot"));
  assert.ok(h.S.vrmHeight > before);
  assert.equal(h.S.bodyBox.y + h.S.bodyBox.height, 934, "resize preserves the slot bottom");
  h.layout.invalidated();
  const stale = [...h.frames.values()][0];
  h.S.cancel.abort(); h.layout.dispose();
  h.events.length = 0;
  stale();
  assert.equal(h.events.length, 0, "a disposed callback reads nothing even if delivered late");
});

test("stage layout skips closed messenger geometry and phases open popup repositioning", () => {
  const h = layoutHarness();
  let opened = false, phased = 0;
  h.win.WsCompanionMessenger = {
    isOpen: () => opened,
    reposition() { assert.fail("stage writes must not synchronously measure messenger geometry"); },
    repositionPhased() { phased++; }
  };
  h.layout.layout();
  while (h.frames.size) h.step();
  assert.equal(phased, 0, "closed messenger schedules no anchor reads");
  opened = true;
  h.layout.layout();
  h.step();
  assert.equal(phased, 1, "open messenger anchor measurement uses the shared phase queue");
  h.layout.dispose();
});

test("VRM render crumbs separate update and draw costs while normal ticks emit nothing", async () => {
  let now = 0, updateCost = 0, drawCost = 0;
  const crumbs = [];
  const doc = { createElement: tag => makeFakeElement(tag, doc), documentElement: { dataset: {}, getAttribute: () => null } };
  const { C } = loadCompanion({ document: doc, performance: { now: () => now },
    WsJank: { stage: (...args) => crumbs.push(args), begin() { assert.fail("normal tick must not allocate a span token"); } },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new ArrayBuffer(4) })
  });
  const fake = makeFakeVrmRuntime();
  const render = fake.runtime.THREE.WebGLRenderer.prototype.render;
  fake.runtime.THREE.WebGLRenderer.prototype.render = function (...args) { now += drawCost; return render.apply(this, args); };
  C.vrmRuntimeLoader = async () => fake.runtime;
  const rig = C.makeVrmRig({ id: "cost", rev: "r1", renderer: "vrm", modelFile: "a.vrm", manifest: {} });
  await rig.mount(makeFakeElement("div", doc), { width: 280, height: 240, dpr: 1.5 });
  assert.equal(rig.debugState().loaded, true);
  // The spring stepper calls each VRM subsystem directly. Charge the
  // humanoid update so this clock still measures the real render.vrm phase.
  fake.stats.lastVrm.humanoid.update = () => { now += updateCost; };
  const view = rig.view("stand", null, "idle", []);
  crumbs.length = 0;
  updateCost = 16;
  view.render(1, { x: 0, y: 0 }, null, {});
  assert.equal(crumbs.length, 0);
  updateCost = 17; drawCost = 19;
  view.render(1.05, { x: 0, y: 0 }, null, {});
  assert.deepEqual(crumbs.map(c => [c[1], c[3]]), [["render.vrm", 17], ["render.draw", 19]]);
  rig.dispose();
});
