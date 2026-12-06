const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

class Element {
  constructor(doc) {
    this.ownerDocument = doc; this.style = {}; this.dataset = {};
    this.children = []; this.attributes = {}; this.listeners = new Map();
    this.clientWidth = 640; this.clientHeight = 480;
  }
  addEventListener(type, fn, options) {
    const list = this.listeners.get(type) || [];
    list.push({ fn, capture: typeof options === "boolean" ? options : !!options?.capture });
    this.listeners.set(type, list);
  }
  removeEventListener(type, fn) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter(l => l.fn !== fn));
  }
  emit(type, event = {}, capture) {
    event = { type, preventDefault() {}, stopPropagation() {}, ...event };
    for (const l of [...(this.listeners.get(type) || [])]) if (capture === undefined || l.capture === capture) l.fn(event);
  }
  appendChild(el) { this.children.push(el); el.parent = this; return el; }
  setAttribute(k, v) { this.attributes[k] = String(v); }
  getAttribute(k) { return this.attributes[k]; }
  contains(el) { return el === this || this.children.some(c => c.contains(el)); }
  getBoundingClientRect() {
    return { left: +(this.style.left || "0").replace("px", ""), top: +(this.style.top || "0").replace("px", ""),
      width: +(this.style.width || "640").replace("px", ""), height: +(this.style.height || "480").replace("px", "") };
  }
  getRootNode() { return this.ownerDocument; }
  setPointerCapture(id) { this.captured = id; }
  releasePointerCapture() { this.captured = null; }
  remove() { if (this.parent) this.parent.children = this.parent.children.filter(e => e !== this); }
}

async function fixture() {
  const runtime = await import("./assets/companion-rig-studio-runtime.mjs");
  const { THREE, OrbitControls, TransformControls } = runtime;
  const doc = new Element(null);
  doc.ownerDocument = doc;
  doc.createElement = () => new Element(doc);
  doc.createElementNS = () => new Element(doc);
  doc.getElementById = () => ({ dataset: { labelTop: "Top", labelPerspective: "Perspective",
    labelFront: "Front", labelRight: "Right", labelActive: "Active pane" } });
  const canvas = new Element(doc), viewportEl = new Element(doc), svg = new Element(doc);
  const camera = new THREE.PerspectiveCamera(26, 4 / 3, .05, 30);
  camera.position.set(.2, 1.2, 2.5);
  const orbit = new OrbitControls(camera, canvas); orbit.target.set(.1, 1.1, .1); orbit.update();
  const C = { rigStudioPreview: { syncLegacyGizmoPositions() {} } };
  const context = vm.createContext({ window: { WsCompanion: C }, document: doc, performance: { now: () => 0 } });
  for (const name of ["pip", "stage-gizmos", "stage-quad"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-rig-studio-" + name + ".js"), "utf8"), context);
  }
  let quad, currentTc, renderRequests = 0;
  const gizmos = C.rigStudioStageGizmos.createController({
    getVrm: () => null, getProps: () => null, getRuntime: () => runtime, isPlaying: () => false,
    isInLoop: () => false, markActive() {}, requestRender() {}
  });
  quad = C.rigStudioQuad.createController({
    ...runtime, camera, orbit, canvas, viewportEl, overlaySvg: svg,
    gizmos, isInLoop: () => true, requestRender: () => renderRequests++,
    getFraming: () => ({ centerX: .3, headZ: .1, targetY: 1.2, bustSpan: .27, cameraZ: 2.2, fov: 26 })
  });
  class CountingTransform extends TransformControls { constructor(...a) { super(...a); currentTc = this; } }
  const scene = new THREE.Scene();
  gizmos.init({ THREE, TransformControls: CountingTransform, camera, canvas, scene, disposables: [],
    getOrbit: () => quad.orbit() });
  quad.resize(640, 480);
  const debug = () => JSON.parse(JSON.stringify(quad.debug()));
  const elements = () => viewportEl.children[0].children;
  const event = (id, pointerId = 1) => ({ target: elements().find(e => e.dataset.quadPane === id), pointerId, button: 0 });
  return { quad, gizmos, scene, camera, orbit, svg, doc, debug, elements, event,
    tc: () => currentTc, requests: () => renderRequests,
    dispose() { quad.dispose(); gizmos.dispose(); orbit.dispose(); } };
}
const near = (a, b) => { a.forEach((n, i) => assert.ok(Math.abs(n - b[i]) < 1e-8, JSON.stringify([a, b]))); };

test("real bundled controls: four pane geometry, fixed world axes, one transform owner and exact single restoration", async () => {
  const f = await fixture();
  try {
    const initial = JSON.parse(JSON.stringify(f.quad.state()));
    f.quad.setEnabled(true);
    const d = f.debug();
    assert.equal(d.active, "perspective");
    assert.deepEqual(d.panes.map(p => p.id), ["perspective", "front", "right", "top"]);
    for (const p of d.panes) assert.deepEqual([p.rect.w, p.rect.h], [320, 240]);
    assert.deepEqual(d.panes.map(p => p.rotate), [true, false, false, false]);
    for (const p of d.panes.filter(p => p.id !== "perspective")) {
      const dir = p.position.map((v, i) => v - p.target[i]), length = Math.hypot(...dir);
      near(dir.map(v => v / length), p.id === "top" ? [0, 1, 0] : p.id === "front" ? [0, 0, 1] : [1, 0, 0]);
      assert.deepEqual(p.up, p.id === "top" ? [0, 0, -1] : [0, 1, 0]);
    }
    const tc = f.tc();
    for (const id of ["front", "right", "top", "perspective"]) {
      const event = f.event(id);
      f.doc.emit("pointermove", event, true);
      assert.equal(f.debug().active, id);
      assert.equal(f.tc(), tc, "no duplicate TransformControls");
      assert.equal(tc.domElement, event.target);
      assert.equal(tc.camera, f.quad.orbit().object);
      assert.equal(event.target.getAttribute("aria-current"), "true");
      assert.match(event.target.getAttribute("aria-label"), /Active pane/);
    }
    f.quad.view({ preset: "face", target: [1, 2, 3], position: [1, 2, 5], region: [.3, .4, .2] });
    assert.equal(f.quad.state().preset, "face");
    f.quad.reset();
    f.quad.setEnabled(false);
    assert.deepEqual(JSON.parse(JSON.stringify(f.quad.state())), initial);
    assert.equal(tc.domElement.ownerDocument, f.doc);
    assert.equal(tc.camera, f.camera);
    assert.equal(f.orbit.enabled, true);
  } finally { f.dispose(); }
});

test("pointer capture locks pane and orbit for crossing drags; cancel releases binding", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true);
    f.doc.emit("pointerdown", f.event("front", 7), true);
    const startOrbit = f.quad.orbit();
    assert.equal(f.debug().locked, true);
    assert.equal(f.event("front").target.captured, 7);
    f.doc.emit("pointermove", f.event("right", 7), true);
    assert.equal(f.debug().active, "front");
    assert.equal(f.quad.orbit(), startOrbit);
    assert.equal(f.quad.setEnabled(false), true, "toggle cannot tear down an active gesture");
    f.doc.emit("pointerup", f.event("right", 8), false);
    assert.equal(f.debug().locked, true);
    f.doc.emit("pointercancel", f.event("front", 7), false);
    assert.equal(f.debug().locked, false);
    f.doc.emit("pointermove", f.event("right"), true);
    assert.equal(f.debug().active, "right");
    f.tc().dispatchEvent({ type: "dragging-changed", value: true });
    assert.equal(f.quad.orbit().enabled, false, "gizmo disables the active pane orbit");
    f.tc().dispatchEvent({ type: "dragging-changed", value: false });
    assert.equal(f.quad.orbit().enabled, true);
  } finally { f.dispose(); }
});

test("four scissor passes restore active transform camera and reassert capture-mutated renderer state", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true); f.quad.resize(801, 501);
    f.doc.emit("pointermove", f.event("top"), true);
    const calls = [];
    const renderer = Object.fromEntries(["setScissorTest", "setViewport", "setScissor", "render"].map(name =>
      [name, (...a) => calls.push([name, ...a])]));
    f.quad.render(renderer, f.scene);
    assert.deepEqual(calls.filter(c => c[0] === "setViewport").map(c => c.slice(1)), [
      [0, 251, 400, 250], [400, 251, 401, 250], [0, 0, 400, 251], [400, 0, 401, 251]
    ]);
    assert.deepEqual(calls.filter(c => c[0] === "setScissor").map(c => c.slice(1)),
      calls.filter(c => c[0] === "setViewport").map(c => c.slice(1)));
    assert.deepEqual(f.debug().panes.map(p => [p.id, p.rect.x, p.rect.y]), [
      ["perspective", 0, 0], ["front", 400, 0], ["right", 0, 250], ["top", 400, 250]
    ]);
    assert.equal(calls.filter(c => c[0] === "render").length, 4);
    assert.equal(f.tc().camera, f.quad.orbit().object);
    calls.length = 0;
    renderer.setScissorTest(false); renderer.setViewport(99, 99, 99, 99);
    calls.length = 0;
    f.quad.render(renderer, f.scene);
    assert.deepEqual(calls[0], ["setScissorTest", true]);
    assert.equal(calls.filter(c => c[0] === "setScissor").length, 4);
    f.quad.setEnabled(false); calls.length = 0;
    f.quad.render(renderer, f.scene);
    assert.deepEqual(calls[0], ["setScissorTest", false]);
    assert.deepEqual(calls[1], ["setViewport", 0, 0, 801, 501]);
  } finally { f.dispose(); }
});

test("preset regions fit orthographic axes, focus targets all panes, pivot shares target; model reset refreshes saved pose", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true);
    f.quad.view({ preset: "full", target: [0, 1, 0], position: [0, 1, 4], region: [2, 3, .5] });
    const fitted = f.debug();
    for (const p of fitted.panes) assert.deepEqual(p.target, [0, 1, 0]);
    const [, front, right, top] = fitted.panes;
    assert.equal(front.span, 3 * 1.18);
    assert.equal(right.span, 3 * 1.18);
    assert.equal(top.span, 3 * 1.18);
    f.doc.emit("pointermove", f.event("right"), true);
    f.quad.pivot([1, 2, 3]); f.quad.tick(200);
    const pivoted = f.debug();
    assert.deepEqual(pivoted.panes[2].target, [1, 2, 3]);
    near(pivoted.panes[0].target, [1, 2, 3]);
    f.quad.pivot([2, 3, 4], "focus"); f.quad.tick(200);
    // OrbitControls.update normalizes/rescales target via clampLength even with
    // unbounded target radii; [2, 3, 4] can differ by ~2e-16 afterward.
    // Focus is a numerical position contract; single-camera restoration stays exact.
    for (const p of f.debug().panes) {
      assert.equal(p.target.length, 3);
      p.target.forEach((n, i) => assert.ok(Math.abs(n - [2, 3, 4][i]) < 1e-12,
        p.id + " focus target: " + JSON.stringify(p.target)));
    }
    f.quad.reset(true);
    const reset = f.debug();
    for (const p of reset.panes) assert.deepEqual(p.target, reset.panes[0].target);
    f.quad.setEnabled(false);
    assert.equal(f.quad.state().preset, "reset");
    assert.notDeepEqual(JSON.parse(JSON.stringify(f.quad.state().target)), [.1, 1.1, .1]);
    assert.equal(f.quad.busy(), false);
  } finally { f.dispose(); }
});

test("orthographic preset fit keeps the whole region visible when the toolbar reserve shifts the shared target", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true);
    // Full preset, bounds Y=[0,2], width 1.7, depth .6, aspect 4/3, toolbar inset .25.
    const target = [0, 1.393333, 0], regionCenter = [0, 1, 0], region = [1.7, 2, .6];
    f.quad.view({ preset: "full", target, position: [0, target[1], 6], region, regionCenter });
    const corners = [];
    for (const x of [-1, 1]) for (const y of [-1, 1]) for (const z of [-1, 1]) {
      corners.push([x, y, z].map((s, i) => regionCenter[i] + s * region[i] / 2));
    }
    for (const p of f.debug().panes.filter(p => p.orthographic)) {
      assert.deepEqual(p.target, target, p.id + " keeps the shared target");
      // Screen axes per pane: Top x/-z, Front x/y, Right -z/y (resize frustum).
      const [h, v] = p.id === "top" ? [0, 2] : p.id === "right" ? [2, 1] : [0, 1];
      const halfV = p.span / 2 / p.zoom, halfH = halfV * p.rect.w / p.rect.h;
      for (const c of corners) {
        assert.ok(Math.abs(c[v] - p.target[v]) <= halfV + 1e-9, `${p.id} clips ${JSON.stringify(c)} vertically (half ${halfV})`);
        assert.ok(Math.abs(c[h] - p.target[h]) <= halfH + 1e-9, `${p.id} clips ${JSON.stringify(c)} horizontally (half ${halfH})`);
      }
    }
  } finally { f.dispose(); }
});

test("orthographic wheel zoom normalizes shared span and settles the demand render gate; overlays clip per pane", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true);
    const event = f.event("front");
    f.doc.emit("wheel", event, true);
    event.target.emit("wheel", { deltaY: -100, deltaMode: 0, clientX: 200, clientY: 300 });
    assert.equal(f.debug().panes[1].zoom, 1);
    for (let i = 0; i < 200 && f.quad.busy(); i++) f.quad.tick(i * 16);
    assert.equal(f.quad.busy(), false);
    f.quad.drawOverlay("dark", f.camera.position.clone(), [{ slot: "hand_l", space: "world", from: [0, 1, 0], to: [.1, 1, 0] }]);
    assert.equal(f.svg.children.length, 4);
    for (const svg of f.svg.children) {
      assert.equal(svg.style.overflow, "hidden");
      assert.equal(svg.getAttribute("width"), "320");
      assert.equal(svg.getAttribute("height"), "240");
    }
  } finally { f.dispose(); }
});

test("bidirectional shared targets and spans survive damping, uneven resize, reset and focus", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true); f.quad.resize(801, 503);
    const check = () => {
      const ps = f.debug().panes, o = f.quad.perspective();
      const span = 2 * o.camera.position.distanceTo(o.orbit.target) *
        Math.tan(o.camera.fov * Math.PI / 360) / o.camera.zoom;
      for (const p of ps.filter(p => p.orthographic)) {
        near(p.target, ps[0].target); near([p.span / p.zoom], [span]);
        assert.equal(p.zoom, 1);
      }
      return span;
    };
    const perspective = f.quad.perspective();
    perspective.camera.fov = 39; perspective.camera.zoom = 1.3;
    perspective.orbit.target.set(.4, .8, -.2);
    perspective.camera.position.set(1, 2, 4);
    perspective.orbit.update(); check();
    const previous = check();
    const event = f.event("top");
    f.doc.emit("wheel", event, true);
    event.target.emit("wheel", { deltaY: -100, deltaMode: 0, clientX: 200, clientY: 100 });
    assert.ok(check() < previous);
    f.doc.emit("pointermove", f.event("front"), true);
    const front = f.quad.orbit();
    front.dispatchEvent({ type: "start" });
    front.dispatchEvent({ type: "end" });
    front.target.set(2, 3, 4); front.object.position.addScalar(.1); front.update();
    check();
    for (let i = 0; i < 200; i++) { f.quad.tick(i * 16); check(); }
    for (const zoom of [1e30, 1e-30, NaN]) {
      front.object.zoom = zoom; front.dispatchEvent({ type: "change" });
      check();
      const distance = perspective.camera.position.distanceTo(perspective.orbit.target);
      assert.ok(distance >= .45 - 1e-8 && distance <= 25 + 1e-8);
    }
    f.quad.resize(903, 601); check();
    f.quad.reset(); check();
    f.quad.pivot([1, 2, 3], "focus"); f.quad.tick(200); check();
    f.quad.view({ position: [1, 2, 6], target: [1, 2, 3] }); check();
  } finally { f.dispose(); }
});

test("passive synced controls dispatch no changes; damping handoff preserves the shared pose", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true);
    const controls = new Map(), counts = new Map();
    for (const id of ["perspective", "front", "right", "top"]) {
      f.doc.emit("pointermove", f.event(id), true);
      const o = f.quad.orbit(), original = o.dispatchEvent;
      controls.set(id, o); counts.set(id, 0);
      o.dispatchEvent = function(event) {
        if (event.type === "change") counts.set(id, counts.get(id) + 1);
        return original.call(this, event);
      };
    }
    for (const id of ["perspective", "top", "front", "perspective"]) {
      f.doc.emit("pointermove", f.event(id), true);
      const o = controls.get(id), before = f.debug().panes;
      o.dispatchEvent({ type: "start" });
      f.debug().panes.forEach((p, i) => {
        near(p.target, before[i].target); near(p.position, before[i].position);
      });
      for (const key of counts.keys()) counts.set(key, 0);
      o._pan(45, 20); o.update();
      o.dispatchEvent({ type: "end" });
      const firstTarget = f.debug().panes[0].target;
      for (let frame = 0; frame < 8; frame++) f.quad.tick(frame * 16);
      assert.ok(counts.get(id) > 1, id + " continues damping");
      assert.notDeepEqual(f.debug().panes[0].target, firstTarget);
      for (const [other, count] of counts) {
        if (other !== id) assert.equal(count, 0, other + " passive change dispatches");
      }
      const target = f.debug().panes[0].target;
      for (const p of f.debug().panes) near(p.target, target);
    }
    // Once the new driver stops, the old controls cannot resume their velocity.
    for (let frame = 0; frame < 300; frame++) f.quad.tick(frame * 16);
    assert.equal(f.quad.busy(), false);
    const settled = f.debug();
    for (let frame = 0; frame < 8; frame++) f.quad.tick(5000 + frame * 16);
    assert.deepEqual(f.debug(), settled);
    for (const key of counts.keys()) counts.set(key, 0);
    f.quad.pivot([2, 3, 4], "focus");
    for (let frame = 0; frame < 12; frame++) f.quad.tick(frame * 16);
    for (const [id, count] of counts) {
      if (id !== "perspective") assert.equal(count, 0, id + " passive pivot dispatches");
    }
  } finally { f.dispose(); }
});

test("focus pivot supersedes Top residual pan before the next tick", async () => {
  const f = await fixture();
  try {
    f.quad.setEnabled(true);
    f.doc.emit("pointermove", f.event("top"), true);
    const top = f.quad.orbit();
    top.dispatchEvent({ type: "start" });
    top._pan(45, 20); top.update();
    top.dispatchEvent({ type: "end" });
    f.quad.tick(16);
    assert.equal(f.quad.busy(), true);
    assert.ok(top._panOffset.lengthSq() > 0, "real residual pan remains");
    const before = f.debug().panes;
    const target = [1, 2, 3];
    f.quad.pivot(target, "focus");
    f.debug().panes.forEach((p, i) => {
      near(p.position, before[i].position); near(p.target, before[i].target);
    });
    const changes = [];
    for (const id of ["top", "front", "right"]) {
      f.doc.emit("pointermove", f.event(id), true);
      const o = f.quad.orbit(), original = o.dispatchEvent;
      o.dispatchEvent = function(event) {
        if (event.type === "change") changes.push(id);
        return original.call(this, event);
      };
    }
    for (const now of [32, 64, 96, 128, 160, 192, 224]) f.quad.tick(now);
    for (const p of f.debug().panes) near(p.target, target);
    assert.deepEqual(changes, [], "no passive sibling dispatches during focus ease");
    assert.equal(f.quad.busy(), false);
    assert.equal(top._panOffset.lengthSq(), 0);
  } finally { f.dispose(); }
});

test("capture snapshots reflect live orbit, pan and zoom without changing panes", async () => {
  const f = await fixture();
  try {
    assert.equal(f.quad.getCaptureCameras(), null);
    f.quad.setEnabled(true);
    const p = f.quad.perspective();
    p.camera.position.set(4, 3, 6); p.orbit.target.set(.8, 1.4, -.3);
    p.camera.zoom = 1.7; p.camera.lookAt(p.orbit.target);
    p.orbit.dispatchEvent({ type: "change" });
    const before = f.debug(), snapshots = f.quad.getCaptureCameras();
    assert.deepEqual(Object.keys(snapshots), ["perspective", "front", "right", "top"]);
    const rendered = [];
    f.quad.render({ setScissorTest() {}, setViewport() {}, setScissor() {},
      render(_scene, camera) { rendered.push(camera); } }, f.scene);
    for (const [i, key] of Object.keys(snapshots).entries()) {
      const live = rendered[i], copy = snapshots[key];
      assert.notEqual(copy, live);
      assert.deepEqual(copy.position.toArray(), live.position.toArray());
      assert.deepEqual(copy.quaternion.toArray(), live.quaternion.toArray());
      assert.deepEqual(copy.up.toArray(), live.up.toArray());
      for (const field of ["fov", "top", "bottom", "left", "right", "zoom", "near", "far"])
        assert.equal(copy[field], live[field]);
      copy.position.set(99, 99, 99); copy.zoom = 42;
    }
    assert.deepEqual(f.debug(), before);
    f.quad.setEnabled(false);
    assert.equal(f.quad.getCaptureCameras(), null);
  } finally { f.dispose(); }
});
