const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const test = require("node:test");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const flush = () => new Promise(resolve => setImmediate(resolve));
const asset = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const PINNED = ["scene-front", "menu-slot", "menu-full"];

// ---------------------------------------------------------------------------
// Stage window placement
// ---------------------------------------------------------------------------

function windowFixture({ mount } = {}) {
  let windowMode = "bottom", preset = "off";
  const mounts = [];
  const doc = { createElement: tag => element(tag) };
  function element(tag) {
    return {
      tag, ownerDocument: doc, children: [], dataset: {}, attrs: {}, clientWidth: 240, clientHeight: 280,
      style: { getPropertyValue: () => "280px" },
      setAttribute(name, value) { this.attrs[name] = value; },
      get parentNode() { return this.parent || null; },
      append(child) { child.remove(); this.children.push(child); child.parent = this; },
      remove() {
        if (this.parent) this.parent.children.splice(this.parent.children.indexOf(this), 1);
        this.parent = null;
      },
      replaceWith(next) {
        const parent = this.parent, index = parent.children.indexOf(this);
        this.parent = null; next.parent = parent; parent.children[index] = next;
      },
      getContext: () => ({ createLinearGradient: () => ({ addColorStop() {} }), fillRect() {} })
    };
  }
  const rail = element("rail"), panel = element("panel"), list = element("list");
  panel.append(list);
  rail.dataset.companionDock = "rail-slot";
  rail.querySelector = () => list;
  list.closest = selector => selector === ".rail-session-panel" ? panel : null;
  let bay = null;
  // Each handle call records where the bay hung at that moment.
  const makeHandle = () => ({
    binds: [], options: [], disposed: 0,
    bind(target) { this.binds.push(target); },
    setPreset() {},
    setOptions(o) { this.options.push({ ...o, parentAtCall: bay?.parent }); },
    dispose() { this.disposed++; },
    debugState() { return {}; }
  });
  async function defaultMount(args, options) {
    bay = args.bay;
    const handle = makeHandle();
    mounts.push({ args, options, handle });
    return mount ? mount(args, options, handle) : handle;
  }
  const C = {
    stageWindowImport: async url => url === "legacy" || url === "engine" ? { mount: defaultMount } : {},
    vrmExprInternals: { loadVrmRuntime: async () => ({ THREE: {} }) }
  };
  vm.runInNewContext(asset("dashboard-companion-stage-window.js"), {
    window: { WsCompanion: C, wsCompanionStageWindow: "legacy", wsCompanionSceneModules: { engine: "engine", colosseum: "colosseum", moraine: "moraine" } },
    MutationObserver: class { observe() {} disconnect() {} }
  });
  const stage = C.stageWindow(rail, () => preset, () => false, () => {}, { windowMode: () => windowMode });
  const find = () => [...list.children, ...panel.children].find(child => child.className === "rail-companion-window");
  return {
    stage, rail, panel, list, mounts,
    mode(next) { windowMode = next; stage.sync(); },
    select(next) { preset = next; stage.sync(); },
    get bay() { return find(); },
    get canvas() { return find()?.children.find(child => child.tag === "canvas"); },
    get scrim() { return find()?.children.find(child => child.className === "ws-companion-window-scrim"); }
  };
}

test("bottom keeps the bay in #rlist; pinned modes hang it off the panel with a scrim", async () => {
  const f = windowFixture();
  f.select("colosseum"); await flush();
  const bay = f.bay, canvas = f.canvas, handle = f.mounts[0].handle;
  assert.equal(f.mounts[0].options.mode, "bottom");
  assert.equal(bay.parent, f.list);
  assert.equal(f.list.dataset.companionWindow, "");
  assert.equal(f.scrim, undefined, "bottom renders no scrim");
  let scrim = null;
  for (const mode of PINNED) {
    f.mode(mode);
    assert.equal(f.bay, bay, mode + " reuses the bay node");
    assert.equal(bay.parent, f.panel, mode + " bay hangs off the session panel");
    assert.equal(f.list.dataset.companionWindow, undefined, mode + " drops the #rlist marker");
    assert.equal(f.scrim.attrs["aria-hidden"], "true");
    if (scrim) assert.equal(f.scrim, scrim, "the scrim survives pinned-to-pinned switches");
    scrim = f.scrim;
    assert.equal(f.canvas, canvas, mode + " keeps the live canvas");
    const call = handle.options.at(-1);
    assert.equal(call.mode, mode);
    assert.equal(call.parentAtCall, f.panel, "setOptions runs after the move");
  }
  f.mode("bottom");
  assert.equal(bay.parent, f.list);
  assert.equal(f.list.dataset.companionWindow, "");
  assert.equal(f.scrim, undefined);
  assert.equal(f.canvas, canvas);
  assert.equal(handle.options.at(-1).mode, "bottom");
  assert.equal(handle.options.at(-1).parentAtCall, f.list);
  const calls = handle.options.length;
  f.mode("bottom");
  assert.equal(handle.options.length, calls, "an unchanged mode sends nothing");
  assert.equal(f.stage.debugState().canvasSwaps, 0);
  assert.equal(handle.disposed, 0);
  assert.deepEqual(handle.binds, [f.list], "the stage binds #rlist once, in every mode");
  f.stage.dispose();
  assert.equal(bay.parent, null);
});

test("legacy mounts receive the window mode and take mode-only updates", async () => {
  const f = windowFixture();
  f.mode("menu-slot");
  f.select("ocean"); await flush();
  const mounted = f.mounts[0];
  assert.equal(mounted.args.mode, "menu-slot");
  assert.equal(f.bay.parent, f.panel);
  f.mode("scene-front");
  assert.deepEqual(mounted.handle.options.map(({ parentAtCall, ...o }) => o), [{ mode: "scene-front" }]);
  f.mode("bottom");
  assert.equal(f.bay.parent, f.list);
  assert.equal(f.stage.debugState().canvasSwaps, 0);
  f.stage.dispose();
});

test("a mode switch during an async mount is reconciled before binding", async () => {
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  const f = windowFixture({ mount: () => gate });
  f.select("moraine"); await flush();
  const mounted = f.mounts[0];
  assert.equal(mounted.options.mode, "bottom");
  f.mode("menu-full");
  assert.equal(f.bay.parent, f.panel);
  release(mounted.handle); await flush();
  assert.equal(mounted.handle.options.at(-1).mode, "menu-full");
  assert.deepEqual(mounted.handle.binds, [f.list]);
  f.stage.dispose();
});

test("a missing session panel leaves the bay in #rlist", async () => {
  const f = windowFixture();
  f.list.closest = () => null;
  f.mode("menu-full");
  f.select("ocean"); await flush();
  assert.equal(f.bay.parent, f.list);
  assert.equal(f.list.dataset.companionWindow, "");
  assert.equal(f.mounts[0].args.mode, "bottom");
  f.stage.dispose();
});

// ---------------------------------------------------------------------------
// Resize controls and the scenic bay
// ---------------------------------------------------------------------------

function layoutContext() {
  const data = new Map();
  const storage = { getItem: key => data.get(key) ?? null, setItem: (key, value) => data.set(key, value), removeItem: key => data.delete(key) };
  const base = vm.createContext({ window: {}, URLSearchParams, AbortController });
  for (const name of ["builtins", "scenes", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-actuators", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), base);
  }
  const C = base.window.WsCompanion;
  let raf = null;
  const observers = [];
  const context = vm.createContext({
    requestAnimationFrame: fn => { raf = fn; return 1; }, cancelAnimationFrame: () => { raf = null; },
    MutationObserver: class { constructor(fn) { this.fn = fn; observers.push(this); } observe(target) { this.target = target; } disconnect() { this.target = null; } },
    window: { WsCompanion: C, localStorage: storage }
  });
  for (const name of ["stage-signals", "stage-geometry", "stage-layout", "stage-bay"]) {
    vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  }
  return { C, data, observers, win: context.window, frame() { const fn = raf; raf = null; fn?.(); } };
}

function grip(name) {
  const listeners = {}, attrs = {};
  return {
    name, listeners, attrs, hidden: true,
    addEventListener(type, fn) { listeners[type] = fn; },
    setAttribute(key, value) { attrs[key] = value; },
    setPointerCapture() {}, releasePointerCapture() {}
  };
}
const pointer = (id, y) => ({ pointerId: id, clientX: 0, clientY: y, button: 0, preventDefault() {} });

test("resizeControl drives several grips through active(el) and stays single-grip compatible", () => {
  const { C, data, frame } = layoutContext();
  const a = grip("a"), b = grip("b");
  let size = 200, which = "b";
  const asked = [];
  const control = C.resizeControl([a, null, b], {}, () => size, () => { size = control.value(200, 1600, 900); }, {
    key: "test.size", min: 100, max: 400, verticalOnly: true,
    active: el => { asked.push(el.name); return el.name === which; }
  });
  control.value(200, 1600, 900);
  assert.equal(b.attrs["aria-valuenow"], "200");
  assert.equal(a.attrs["aria-valuenow"], undefined, "an inactive grip keeps the other control's values");
  a.listeners.pointerdown(pointer(1, 100));
  assert.equal(control.isActive(), false, "the inactive grip ignores pointerdown");
  b.listeners.pointerdown(pointer(2, 100));
  b.listeners.pointermove(pointer(2, 60)); frame();
  assert.equal(size, 240);
  a.listeners.pointerup(pointer(2, 60));
  assert.equal(control.isActive(), true, "only the grip that started the drag ends it");
  b.listeners.pointerup(pointer(2, 60));
  assert.equal(data.get("test.size"), "240");
  assert.ok(asked.includes("a") && asked.includes("b"));
  which = "a";
  a.listeners.keydown({ key: "ArrowUp", preventDefault() {} });
  assert.equal(data.get("test.size"), "244");
  const single = grip("single");
  const legacy = C.resizeControl(single, {}, () => 220, () => {});
  assert.equal(legacy.value(220, 1600, 900), 220);
  assert.equal(single.attrs["aria-valuenow"], "220");
});

function bayFixture(mode, saved) {
  const ctx = layoutContext();
  if (saved !== undefined) ctx.data.set("ws.companion.sceneBayHeight", saved);
  const styles = () => {
    const values = new Map(), writes = [];
    return { values, writes, getPropertyValue: key => values.get(key) ?? "", setProperty(key, value) { writes.push(value); values.set(key, value); } };
  };
  const rail = { dataset: {}, style: styles() };
  if (mode) rail.dataset.companionWindowMode = mode;
  const S = { rail, node: { dataset: {}, style: styles() }, grip: grip("grip"), crown: grip("crown"), options: {} };
  S.crown.hidden = true;
  let changes = 0;
  const bay = ctx.C.stageBay.create(S, { docked: () => true, changed: () => { changes++; } });
  return { ...ctx, S, bay, rail, get changes() { return changes; } };
}

test("scene bay height defaults, clamps to its range and the panel, and persists its key", () => {
  const f = bayFixture("scene-front");
  f.bay.layout({ height: 900 });
  assert.equal(f.S.sceneBay, 320);
  assert.equal(f.rail.style.values.get("--companion-scene-bay"), "320px");
  assert.equal(f.S.node.style.values.get("--companion-scene-bay"), "320px");
  f.bay.layout({ height: 900 });
  assert.equal(f.rail.style.writes.length, 1, "an unchanged height writes nothing");
  f.bay.layout({ height: 250 });
  assert.equal(f.S.sceneBay, 250, "capped to the panel height");
  f.bay.layout({ height: 900 });
  f.S.grip.listeners.pointerdown(pointer(3, 500));
  f.S.grip.listeners.pointermove(pointer(3, -500)); f.frame();
  f.S.grip.listeners.pointerup(pointer(3, -500));
  assert.equal(f.data.get("ws.companion.sceneBayHeight"), "480");
  f.S.grip.listeners.keydown({ key: "Home", preventDefault() {} });
  assert.equal(f.data.get("ws.companion.sceneBayHeight"), "184");
  assert.equal(f.data.has("ws.companion.vrmHeight"), false, "the bay never writes the character height");
  const restored = bayFixture("menu-slot", "400");
  restored.bay.layout({ height: 900 });
  assert.equal(restored.S.sceneBay, 400);
  for (const bad of ["9999", "100", "tall"]) {
    const ignored = bayFixture("menu-slot", bad);
    ignored.bay.layout({ height: 900 });
    assert.equal(ignored.S.sceneBay, 320, "an out-of-range saved height " + bad + " falls back to the default");
  }
});

test("bay layout consumes an early scrollbar snapshot without reading after stage writes", () => {
  const f = bayFixture("menu-slot");
  let reads = 0, allowRead = true;
  const list = {
    get offsetWidth() { assert.ok(allowRead, "late offsetWidth read"); reads++; return 280; },
    get clientWidth() { assert.ok(allowRead, "late clientWidth read"); reads++; return 272; }
  };
  f.rail.querySelector = selector => selector === "#rlist" ? list : null;
  const snapshot = f.bay.measure();
  assert.equal(snapshot, "8px");
  assert.equal(reads, 2);
  allowRead = false;
  f.bay.layout({ height: 900 }, snapshot);
  assert.equal(reads, 2);
  assert.equal(f.rail.style.values.get("--companion-list-scrollbar"), "8px");
});

test("the card rail's classic scrollbar width feeds the right gutter in the menu modes only", () => {
  const f = bayFixture("menu-slot");
  const list = { offsetWidth: 280, clientWidth: 272 };
  f.rail.querySelector = selector => (selector === "#rlist" ? list : null);
  f.rail.style.removeProperty = key => { f.rail.style.writes.push("-" + key); f.rail.style.values.delete(key); };
  f.bay.layout({ height: 900 });
  assert.equal(f.rail.style.values.get("--companion-list-scrollbar"), "8px");
  const writes = f.rail.style.writes.length;
  f.bay.layout({ height: 900 });
  assert.equal(f.rail.style.writes.length, writes, "an unchanged width writes nothing");
  list.clientWidth = 280; // overlay or hidden scrollbar
  f.bay.layout({ height: 900 });
  assert.equal(f.rail.style.values.get("--companion-list-scrollbar"), "0px");
  f.rail.dataset.companionWindowMode = "scene-front";
  f.bay.layout({ height: 900 });
  assert.equal(f.rail.style.values.has("--companion-list-scrollbar"), false, "scene-front drops the variable");
});

test("the grip drives the bay in scene-front and menu-slot only; the crown shows in pinned modes", () => {
  const f = bayFixture("bottom");
  f.bay.show(true);
  f.bay.layout({ height: 900 });
  assert.equal(f.S.node.dataset.windowMode, "bottom");
  assert.equal(f.S.crown.hidden, true, "bottom hides the crown");
  assert.equal(f.bay.drivesVrm(f.S.grip), true);
  assert.equal(f.bay.drivesVrm(f.S.crown), false);
  f.S.grip.listeners.pointerdown(pointer(4, 100));
  assert.equal(f.bay.resizing(), false, "bottom: the grip leaves the bay alone");
  f.S.grip.listeners.pointercancel?.(pointer(4, 100));
  for (const mode of PINNED) {
    f.rail.dataset.companionWindowMode = mode;
    f.observers[0].fn();
    assert.equal(f.S.node.dataset.windowMode, mode);
    assert.equal(f.S.crown.hidden, false, mode + " shows the crown");
    assert.equal(f.bay.drivesVrm(f.S.crown), true);
    assert.equal(f.bay.drivesVrm(f.S.grip), false);
    f.S.grip.listeners.pointerdown(pointer(5, 100));
    assert.equal(f.bay.resizing(), mode !== "menu-full", mode + " grip drives the bay");
    f.S.grip.listeners.pointercancel(pointer(5, 100));
  }
  assert.ok(f.changes >= PINNED.length, "mode changes re-run layout");
  f.bay.show(false);
  assert.equal(f.S.crown.hidden, true, "a hidden overlay hides the crown");
  delete f.rail.dataset.companionWindowMode;
  f.observers[0].fn();
  assert.equal(f.S.node.dataset.windowMode, undefined);
});

// Direct coverage of the bay's knob helpers: gripNear (proximity reveal),
// setKnob (--v throttle position) and labelGrip (per-mode aria-label).
function knobFixture(mode) {
  const ctx = layoutContext();
  const docListeners = {}, frames = [];
  const doc = {
    addEventListener(type, fn) { docListeners[type] = fn; },
    defaultView: { requestAnimationFrame: fn => { frames.push(fn); return frames.length; } }
  };
  const styled = (name, rect) => {
    const el = grip(name);
    el.style = { props: {}, setProperty(k, v) { this.props[k] = v; } };
    el.getBoundingClientRect = () => rect;
    el.setAttribute = (k, v) => { el.attrs[k] = v; };
    return el;
  };
  const rail = { dataset: {}, style: { getPropertyValue: () => "", setProperty() {}, removeProperty() {} } };
  if (mode) rail.dataset.companionWindowMode = mode;
  const S = {
    rail, doc, node: { dataset: {}, style: { getPropertyValue: () => "", setProperty() {} } }, options: {},
    grip: styled("grip", { left: 100, right: 120, top: 100, bottom: 180, width: 20, height: 80 }),
    crown: styled("crown", { left: 400, right: 420, top: 100, bottom: 180, width: 20, height: 80 })
  };
  S.grip.hidden = false; S.crown.hidden = false;
  const bay = ctx.C.stageBay.create(S, { docked: () => true, changed() {} });
  const move = (x, y) => { docListeners.pointermove({ clientX: x, clientY: y }); frames.shift()(); };
  return { ...ctx, S, bay, rail, docListeners, frames, move };
}

test("gripNear reveals the throttle pod within 64px of a visible knob and hides it past that", () => {
  const f = knobFixture("bottom");
  f.move(100 - 64, 140);
  assert.equal(f.S.node.dataset.throttleNear, "1", "the 64px margin is inclusive");
  f.move(100 - 65, 140);
  assert.equal(f.S.node.dataset.throttleNear, undefined, "just outside the margin hides it");
  f.move(420 + 30, 100 - 30);
  assert.equal(f.S.node.dataset.throttleNear, "1", "the crown reveals it too");
  f.S.crown.hidden = true;
  f.move(420 + 30, 100 - 30);
  assert.equal(f.S.node.dataset.throttleNear, undefined, "a hidden crown never reveals the pod");
  f.move(110, 140);
  assert.equal(f.S.node.dataset.throttleNear, "1");
  f.docListeners.mouseout({ relatedTarget: null });
  f.frames.shift()();
  assert.equal(f.S.node.dataset.throttleNear, undefined, "leaving the window clears the pointer");
  f.S.grip.getBoundingClientRect = () => ({ left: 100, right: 100, top: 100, bottom: 180, width: 0, height: 80 });
  f.move(100, 140);
  assert.equal(f.S.node.dataset.throttleNear, undefined, "a zero-size rect is not a target");
  f.S.doc.defaultView.requestAnimationFrame(() => {});
  f.docListeners.pointermove({ clientX: 0, clientY: 0 });
  f.docListeners.pointermove({ clientX: 1, clientY: 1 });
  assert.equal(f.frames.length, 2, "pointer moves coalesce into one scheduled frame");
});

test("setKnob writes a clamped 0..1 --v only when it changes", () => {
  const f = knobFixture("scene-front");
  f.bay.layout({ height: 900 });
  assert.equal(f.S.grip.style.props["--v"], "0.459", "320 of 184..480 on the bay track");
  f.S.vrmHeight = 360;
  f.bay.layout({ height: 900 });
  assert.equal(f.S.crown.style.props["--v"], "1.000", "crown at its max");
  f.S.vrmHeight = 100;
  f.bay.layout({ height: 900 });
  assert.equal(f.S.crown.style.props["--v"], "0.000", "below the minimum clamps to 0");
  let writes = 0;
  const original = f.S.crown.style.setProperty.bind(f.S.crown.style);
  f.S.crown.style.setProperty = (k, v) => { writes++; original(k, v); };
  f.bay.layout({ height: 900 });
  assert.equal(writes, 0, "an unchanged position writes nothing");
  f.rail.dataset.companionWindowMode = "bottom";
  f.observers[0].fn();
  f.S.vrmHeight = 256;
  f.bay.layout({ height: 900 });
  assert.equal(f.S.grip.style.props["--v"], "0.500", "bottom drives the grip from the character height");
});

test("labelGrip names the grip for the bay in scene-front and menu-slot, else for the character", () => {
  const f = knobFixture("bottom");
  f.win.wsT = key => "t:" + key;
  const label = () => f.S.grip.attrs["aria-label"];
  const switchTo = mode => { f.rail.dataset.companionWindowMode = mode; f.observers[0].fn(); };
  switchTo("scene-front");
  assert.equal(label(), "t:js.companion.resize_bay");
  switchTo("menu-slot");
  assert.equal(label(), "t:js.companion.resize_bay");
  switchTo("menu-full");
  assert.equal(label(), "t:js.companion.resize");
  switchTo("scene-front");
  delete f.rail.dataset.companionWindowMode; f.observers[0].fn();
  assert.equal(label(), "t:js.companion.resize", "back to bottom restores the character label");
  f.win.wsT = undefined;
  switchTo("scene-front");
  assert.equal(label(), "t:js.companion.resize", "without wsT the label is left alone");
});

// ---------------------------------------------------------------------------
// Stylesheet contract
// ---------------------------------------------------------------------------

test("window-mode CSS scopes every rule to a pinned mode and hides the right handles", () => {
  const css = asset("dashboard-companion-window-modes.css").replace(/\/\*[\s\S]*?\*\//g, "");
  const blocks = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(m => ({ selector: m[1].trim(), body: m[2] }));
  assert.ok(blocks.length > 10);
  for (const { selector } of blocks) {
    for (const part of selector.split(/,(?![^(]*\))/)) {
      const scoped = /data-companion-window-mode="(scene-front|menu-slot|menu-full)"/.test(part) ||
        /data-window-mode="(scene-front|menu-slot|menu-full)"/.test(part) ||
        /^\.ws-companion-(window-scrim|crown-resize)\b/.test(part.trim()) ||
        /^:root\[data-shell\]\[data-fdim\] \.ws-companion-crown-resize$/.test(part.trim()) ||
        /ws-companion-(crown-)?resize/.test(part); // throttle knobs exist in every mode
      assert.ok(scoped, "unscoped selector: " + part.trim());
      if (!/ws-companion-(crown-)?resize/.test(part)) assert.doesNotMatch(part, /data-companion-window-mode="bottom"|data-window-mode="bottom"/);
    }
  }
  const rule = selector => blocks.find(b => b.selector === selector)?.body || "";
  assert.match(rule('.ws-companion[data-window-mode="menu-full"] .ws-companion-resize'), /display:\s*none/);
  assert.match(rule(".ws-companion-crown-resize"), /display:\s*none/);
  const shown = blocks.find(b => /\.ws-companion-crown-resize:not\(\[hidden\]\)/.test(b.selector));
  assert.doesNotMatch(shown.selector, /"bottom"/);
  assert.match(shown.body, /display:\s*block/);
  assert.doesNotMatch(css, /backdrop-filter/, "no live backdrop blur over the animated WebGL scene");
  assert.match(css, /color-mix\(in srgb, var\(--wb-card\) 82%, transparent\)/, "blur-free translucent card tint");
  assert.match(css, /contain:\s*layout style paint/);
  assert.match(css, /padding-right:\s*max\(0px, calc\(var\(--gutter, 8px\) - var\(--companion-list-scrollbar, 0px\)\)\)/);
  assert.match(rule('.rail[data-companion-dock="rail-slot"][data-companion-window-mode="menu-full"] .rail-session-panel > .rhd'), /background:\s*var\(--wb-card\)/);
  const knob = blocks.find(b => b.selector === ".ws-companion .ws-companion-resize,\n.ws-companion .ws-companion-crown-resize");
  assert.match(knob?.body || "", /opacity:\s*0;\s*pointer-events:\s*none/, "throttle knobs are hidden and click-through at rest");
  const near = blocks.find(b => /\[data-throttle-near\] \.ws-companion-resize/.test(b.selector));
  assert.match(near?.body || "", /opacity:\s*1;\s*pointer-events:\s*auto/, "proximity reveals the knobs");
  assert.doesNotMatch(css, /ws-companion-resize\s*\{[^}]*height:\s*8px/, "no floating horizontal bar remains");
  assert.doesNotMatch(css, /rgb\(28 30 35/, "frosted cards use theme tokens");
  assert.doesNotMatch(css, /@keyframes|animation:/, "no new motion");
});

test("hidden character preserves scenic grips and keeps crowns hidden through mode changes", () => {
  const f = bayFixture("bottom");
  // Run the production visibility function with the real bay controller.
  const source = readAssetSource("wsdashboard", "dashboard-companion-stage-layout.js");
  const body = source.match(/function setOverlayVisible\(visible\) \{([\s\S]*?)\n    \}/)[1];
  Object.assign(f.S, { characterHidden: true, stageOverlay: {}, hit: {}, dock: {} });
  const sync = vm.runInNewContext("(visible) => {" + body + "}", { S: f.S, bay: f.bay, setBodyHit() {} });
  for (const mode of ["bottom", "scene-front", "menu-slot", "menu-full", "bottom", "menu-slot"]) {
    f.rail.dataset.companionWindowMode = mode;
    sync(true);
    assert.equal(f.bay.drivesVrm(f.S.grip), mode === "bottom", mode);
    assert.equal(f.S.grip.hidden, mode === "bottom", mode + " grip visibility follows its target");
    assert.equal(f.S.crown.hidden, true, mode + " crown stays hidden");
    f.bay.show(true);
    assert.equal(f.S.crown.hidden, true, mode + " direct show respects hidden character");
    sync(false);
    assert.equal(f.S.grip.hidden, true);
    f.S.characterHidden = false;
    sync(true);
    assert.equal(f.S.grip.hidden, false);
    assert.equal(f.S.crown.hidden, mode === "bottom", mode + " restore recovers crown");
    f.S.characterHidden = true;
  }
});
