const assert = require("node:assert/strict");
const path = require("node:path");
const test = require("node:test");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");
const { installDocumentFragments } = require("./testdata/document-fragments.cjs");

test("getCharacterBounds projects vrm.scene character meshes only (excluding scene props), caches within TTL, and updates on resize", async () => {
  const { pathToFileURL } = require("node:url");
  const rt = await import(pathToFileURL(path.join(__dirname, "assets", "companion-vrm-runtime.mjs")).href);
  const { THREE } = rt;

  const root = new THREE.Group();
  const head = new THREE.Object3D();
  head.name = "head";
  head.position.set(0, 1.45, 0);
  root.add(head);
  const chest = new THREE.Object3D();
  chest.name = "chest";
  chest.position.set(0, 1.18, 0);
  root.add(chest);
  const bodyMesh = new THREE.Mesh(new THREE.BoxGeometry(0.32, 0.56, 0.22), new THREE.MeshBasicMaterial());
  bodyMesh.position.set(0, 1.32, 0);
  root.add(bodyMesh);
  root.updateMatrixWorld(true);

  const presets = { neutral: {}, blink: {}, happy: {}, sad: {}, angry: {}, relaxed: {}, surprised: {} };
  const vrmObj = {
    meta: { metaVersion: "1" },
    scene: root,
    humanoid: { update() {}, getNormalizedBoneNode: name => (name === "head" ? head : name === "chest" ? chest : null) },
    expressionManager: {
      update() {},
      presetExpressionMap: presets,
      customExpressionMap: {},
      expressions: Object.keys(presets).map(expressionName => ({ expressionName })),
      setValue() {}
    },
    lookAt: { target: null, update() {} },
    update() { root.updateMatrixWorld(true); }
  };

  let capturedScene = null;
  class StubRenderer {
    constructor() { this.shadowMap = { enabled: true }; this.info = { render: { calls: 1, triangles: 12 } }; }
    setClearColor() {}
    setPixelRatio() {}
    setSize() {}
    render(sc) { capturedScene = sc; }
    dispose() {}
    forceContextLoss() {}
  }

  let nowMs = 100;
  let resolveFetch = null;
  const doc = { createElement: tag => makeFakeElement(tag, doc), addEventListener() {} };
  const { C } = loadCompanion({
    document: doc,
    performance: { now: () => nowMs },
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 1, addEventListener() {} },
    fetch: () => new Promise(resolve => {
      resolveFetch = () => resolve({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer });
    })
  });
  C.vrmRuntimeLoader = async () => ({
    THREE: { ...THREE, WebGLRenderer: StubRenderer },
    GLTFLoader: class {
      register() {}
      async parseAsync() { return { scene: vrmObj.scene, userData: { vrm: vrmObj } }; }
    },
    VRMLoaderPlugin: class {},
    VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({})
  });

  const rig = C.makeVrmRig({ id: "vrm-bbox", rev: "r1", renderer: "vrm", modelFile: "avatar.vrm", manifest: {}, expressionMap: {}, animations: {} });
  const mountPromise = rig.mount(makeFakeElement("div", doc), { width: 340, height: 240, dpr: 1 });
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.equal(rig.getCharacterBounds(), null, "before VRM loads, getCharacterBounds() returns null");

  resolveFetch();
  await mountPromise;

  // Add a huge wide prop directly to scene (outside vrm.scene) to prove props are excluded.
  const hugeProp = new THREE.Mesh(new THREE.BoxGeometry(10, 10, 0.2), new THREE.MeshBasicMaterial());
  hugeProp.position.set(0, 1.3, 0.1);
  capturedScene.add(hugeProp);
  capturedScene.updateMatrixWorld(true);

  const b1 = rig.getCharacterBounds();
  assert.ok(b1, "loaded VRM must produce projected character bounds");
  assert.ok(b1.x > 40 && b1.x + b1.width < 300, `character bounds must exclude wide scene props (got x=${b1.x}, w=${b1.width})`);
  assert.ok(b1.width > 20 && b1.height > 40);
  assert.deepEqual(rig.debugState().projectedBounds, b1);

  // Within TTL (120ms), cached bounds are returned even if mesh moves; after TTL, bounds recompute.
  bodyMesh.position.x = 0.25;
  nowMs += 40;
  const bCached = rig.getCharacterBounds();
  assert.deepEqual(bCached, b1, "bounds should stay cached within 120ms TTL");

  nowMs += 150;
  const bMoved = rig.getCharacterBounds();
  assert.ok(bMoved.x > b1.x + 15, `bounds should refresh after TTL (before=${b1.x}, after=${bMoved.x})`);

  // Resize invalidates cache immediately and updates bounds to new viewport width.
  rig.resize(240, 240, 1);
  const bResized = rig.getCharacterBounds();
  assert.ok(bResized && bResized.x + bResized.width <= 240, `resized bounds must fit 240px width (got ${JSON.stringify(bResized)})`);

  rig.dispose();
  assert.equal(rig.getCharacterBounds(), null);
});

test("VRM rail dock disables dragging, zeroes vertical lift/hop, survives rail DOM swaps, and renders FX inside viewport bounds", async () => {
  let now = 0, rafId = 0, timerId = 0;
  // Keyed frame queue: the stage loop and the shared layout scheduler each own a frame.
  const rafs = new Map();
  const timers = new Map();
  let mutationCb = null;
  const storage = new Map();
  const docListeners = {};
  const doc = {
    hidden: false,
    documentElement: {
      dataset: { rid: "s1" },
      classList: { contains: () => false },
      hasAttribute: () => true,
      addEventListener() {}
    },
    body: null,
    getElementById: id => id === "rail" ? railEl : null,
    createElement: tag => makeFakeElement(tag, doc),
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    addEventListener: (type, fn) => { (docListeners[type] ||= []).push(fn); }
  };
  doc.body = makeFakeElement("body", doc);
  let slotEl = makeFakeElement("div", doc);
  slotEl.id = "rail-companion-slot";
  slotEl.hidden = true;
  slotEl.getBoundingClientRect = () => slotEl.hidden
    ? { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }
    : { left: 12, top: 610, right: 352, bottom: 850, width: 340, height: 240 };
  const railEl = makeFakeElement("aside", doc);
  railEl.id = "rail";
  railEl.getBoundingClientRect = () => ({ left: 12, top: 12, right: 352, bottom: 948, width: 340, height: 936 });
  railEl.querySelector = sel => sel === "#rail-companion-slot" ? slotEl : null;
  railEl.querySelectorAll = sel => sel.includes("#rail-companion-slot") ? [slotEl] : [];

  const fakeThree = makeFakeVrmRuntime("1");
  const { C, context } = loadCompanion({
    document: doc,
    getComputedStyle: () => ({ visibility: "visible", display: "flex" }),
    window: {
      innerWidth: 1680,
      innerHeight: 960,
      devicePixelRatio: 1,
      matchMedia: q => ({ matches: q.includes("1600"), addEventListener() {} }),
      localStorage: {
        getItem: k => storage.has(k) ? storage.get(k) : null,
        setItem: (k, v) => storage.set(k, String(v)),
        removeItem: k => storage.delete(k)
      },
      addEventListener() {},
      WsShell: { companionContext: (routeKind = "home") => ({ routeKind, activity: "idle", landmarks: {}, events: [], rightColActive: false, drawerOpen: false }) },
      wsCompanionModalRows: []
    },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class {
      constructor(cb) { this.cb = cb; }
      observe(target) { if (target === railEl) mutationCb = this.cb; }
      disconnect() {}
    },
    setTimeout: (fn, ms) => { timers.set(++timerId, { fn, at: now + ms }); return timerId; },
    clearTimeout: id => timers.delete(id),
    performance: { now: () => now },
    wsT: k => k,
    requestAnimationFrame: fn => { rafs.set(++rafId, fn); return rafId; },
    cancelAnimationFrame: id => { rafs.delete(id); },
    fetch: async url => {
      if (url.includes("/api/companion/packs?")) {
        return { ok: true, json: async () => ({ resolvedAuto: { packId: "vrm1" }, packs: [{ id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }] }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, json: async () => ({ packs: [{ id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }] }) };
      }
      if (url.includes("/vrm1/pack.json")) {
        return { ok: true, json: async () => ({ schema: "ws-companion-vrm/v1", id: "vrm1", model: "a.vrm" }) };
      }
      return { ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer };
    }
  });
  installDocumentFragments(context);
  C.quickMenu = () => ({ rebuild() {}, measure() {}, place() {}, close() {} });
  C.vrmRuntimeLoader = async () => fakeThree.runtime;

  const stage = C.mount({ pack: "vrm1", preset: "" }, () => {});
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  const step = (dt = 40) => {
    now += dt;
    for (const [id, t] of [...timers]) if (t.at <= now) { timers.delete(id); t.fn(); }
    const batch = [...rafs.values()]; rafs.clear();
    for (const fn of batch) fn(now);
  };
  // The hidden slot is unhidden by the first layout write; its measured rect is
  // read by the next scheduled frame (one-frame read/write phase latency).
  for (let i = 0; i < 3; i++) step();

  const rootNode = doc.body.children[0];
  const hitEl = rootNode.all().find(el => el.className === "ws-companion-hit");
  const charEl = rootNode.all().find(el => el.className === "ws-companion-character");
  const startPos = { ...stage.debugState().position };

  // Attempting to drag the rail-docked VRM must NOT detach it from its rail slot.
  charEl.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 1, clientX: 180, clientY: 720 });
  charEl.dispatchEvent({ type: "pointermove", pointerId: 1, clientX: 600, clientY: 400 });
  charEl.dispatchEvent({ type: "pointerup", pointerId: 1, clientX: 600, clientY: 400 });
  step(40);
  assert.equal(stage.debugState().position.x, startPos.x, "rail-docked VRM must not drag horizontally");
  assert.equal(stage.debugState().position.y, startPos.y, "rail-docked VRM must not drag vertically");

  // Trigger hop-bounce scenario (e.g. celebrate) -> VRM must have ZERO vertical lift/hop.
  const parseY = tf => {
    const m = /translate3d\([^,]+,\s*([-\d.]+)px/.exec(tf || "");
    return m ? Number(m[1]) : NaN;
  };
  const baseY = parseY(hitEl.style.transform);
  assert.equal(stage.command({ sessionId: "s1", scenario: "celebrate", fx: "alert", ttl_ms: 3000 }), true);
  for (let i = 0; i < 15; i++) {
    step(40);
    const curY = parseY(hitEl.style.transform);
    assert.ok(Math.abs(curY - baseY) < 0.01, `VRM must not hop vertically during celebrate (baseY=${baseY}, curY=${curY})`);
  }

  // FX badge must be visible and inside viewport bounds (in document.body, outside rail clip).
  const fxEl = rootNode.all().find(el => el.className === "ws-companion-fx");
  assert.ok(fxEl && !fxEl.hidden, "FX badge should be visible");
  const fxY = parseY(fxEl.style.transform);
  assert.ok(fxY >= 8 && fxY < 960 - 8, `FX badge Y (${fxY}) escaped viewport bounds`);

  // Simulate #r-rail innerHTML swap replacing #rail-companion-slot with a fresh hidden node:
  // WebGL context survives (still 1 renderer) and the new slot is immediately synced visible.
  const nextSlot = makeFakeElement("div", doc);
  nextSlot.id = "rail-companion-slot";
  nextSlot.hidden = true;
  nextSlot.getBoundingClientRect = () => nextSlot.hidden
    ? { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }
    : { left: 12, top: 620, right: 352, bottom: 860, width: 340, height: 240 };
  slotEl = nextSlot;
  mutationCb?.();
  for (let i = 0; i < 3; i++) step(40);
  assert.equal(nextSlot.hidden, false, "new #rail-companion-slot after rail swap must become visible");
  assert.equal(stage.debugState().home.y, 860, "stage must re-anchor to swapped slot rect");
  assert.equal(fakeThree.stats.renderersCreated, 1, "rail swap must never recreate WebGL context");

  stage.dispose();
});

test("Phase 1 overlay: modular contracts, pixel-continuous asymmetric frustum, zero-resize anchor updates, shrink-clear, and raycastAt", async () => {
  const { C } = loadCompanion();
  assert.equal(typeof C.vrmDizzyFx?.drawDizzyFx, "function", "vrm-fx module exported");
  assert.equal(typeof C.vrmOverlayMath?.computeAsymmetricFrustum, "function", "vrmOverlayMath exported");
  assert.equal(typeof C.vrmCoLeadProps?.createCoLeadProps, "function", "vrm-props module exported");
  assert.equal(typeof C.vrmCoLeadPose?.computeCoLeadTargets, "function", "vrm-pose module exported");
  assert.equal(typeof C.createVrmCoLead, "function", "vrm-colead module exported");
  assert.equal(typeof C.vrmCoLeadMath?.computeCoLeadTargets, "function", "vrmCoLeadMath preserved");

  // 1. Pixel-continuity theorem: a 3D view-space point projects to the exact same viewport pixel
  //    whether rendered in docked, bleed, or full-viewport roam frustums.
  const anchor = { left: 0, top: 694, width: 280, height: 240 };
  const rects = [
    anchor,
    { left: 0, top: 646, width: 328, height: 288 },
    { left: 0, top: 36, width: 1680, height: 898 }
  ];
  const vx = 0.08, vy = -0.05, vz = -1.85;
  const projectedPixels = rects.map(r => {
    const f = C.vrmOverlayMath.computeAsymmetricFrustum(anchor, r, 0.08, 25, 26);
    const ndcX = (2 * f.near * vx / (-vz) - (f.right + f.left)) / (f.right - f.left);
    const ndcY = (2 * f.near * vy / (-vz) - (f.top + f.bottom)) / (f.top - f.bottom);
    return {
      x: r.left + (ndcX * 0.5 + 0.5) * r.width,
      y: r.top + (-ndcY * 0.5 + 0.5) * r.height
    };
  });
  for (let i = 1; i < projectedPixels.length; i++) {
    assert.ok(Math.abs(projectedPixels[i].x - projectedPixels[0].x) < 1e-9, `pixel X drifted for rect ${i}`);
    assert.ok(Math.abs(projectedPixels[i].y - projectedPixels[0].y) < 1e-9, `pixel Y drifted for rect ${i}`);
  }

  // 2. Zero-resize backing store + 3-mode scissor + shrink-clear (exact prevR y-flip & clear-before-render order) + lazy FX canvas + .shell-bottom clamp + raycastAt.
  let setSizeCalls = 0;
  const glOps = [];
  const fakeThree = makeFakeVrmRuntime("1");
  const OrigRenderer = fakeThree.runtime.THREE.WebGLRenderer;
  fakeThree.runtime.THREE.WebGLRenderer = class extends OrigRenderer {
    setSize(w, h, updateStyle) { setSizeCalls++; super.setSize(w, h, updateStyle); }
    setScissorTest(flag) { this._scissorTest = !!flag; }
    setScissor(x, y, w, h) { this._lastScissor = { x, y, w, h }; glOps.push({ op: "scissor", x, y, w, h }); }
    setViewport(x, y, w, h) { this._lastViewport = { x, y, w, h }; }
    clear() { glOps.push({ op: "clear", test: !!this._scissorTest, scissor: this._lastScissor ? { ...this._lastScissor } : null }); }
    render(scene, camera) {
      glOps.push({ op: "render", test: !!this._scissorTest, scissor: this._lastScissor ? { ...this._lastScissor } : null });
      return super.render(scene, camera);
    }
  };
  fakeThree.runtime.THREE.Vector2 = class { constructor(x = 0, y = 0) { this.x = x; this.y = y; } set(x, y) { this.x = x; this.y = y; return this; } };
  fakeThree.runtime.THREE.Raycaster = class {
    setFromCamera(ndc) { this._ndc = { x: ndc.x, y: ndc.y }; }
    intersectObject() {
      return Math.abs(this._ndc.x) < 0.35 && Math.abs(this._ndc.y) < 0.35
        ? [{ distance: 1.5, object: { name: "body" } }]
        : [];
    }
  };
  const OrigCam = fakeThree.runtime.THREE.PerspectiveCamera;
  fakeThree.runtime.THREE.PerspectiveCamera = class extends OrigCam {
    constructor(fov, aspect, near, far) {
      super(fov, aspect, near, far);
      this.projectionMatrix = { makePerspective(l, r, t, b, n, f) { this.frustum = { l, r, t, b, n, f }; return this; } };
      this.projectionMatrixInverse = { copy() { return this; }, invert() { return this; } };
    }
  };

  const botBar = { getBoundingClientRect: () => ({ left: 0, top: 934, width: 1680, height: 26 }) };
  const topBar = { getBoundingClientRect: () => ({ left: 0, top: 0, width: 1680, height: 36 }) };
  const doc = {
    documentElement: { dataset: { rid: "s1" }, getAttribute: () => "s1" },
    createElement: tag => makeFakeElement(tag, doc),
    querySelector: sel => sel === ".shell-bottom" ? botBar : (sel.includes(".shell-top") ? topBar : null),
    addEventListener() {}
  };
  const { C: C2 } = loadCompanion({
    document: doc,
    window: { innerWidth: 1680, innerHeight: 960, devicePixelRatio: 2, addEventListener() {} },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
  });
  C2.vrmRuntimeLoader = async () => fakeThree.runtime;

  const container = makeFakeElement("div", doc);
  const rig = C2.makeVrmRig({ id: "vrm-overlay-1", rev: "r1", renderer: "vrm", modelFile: "a.vrm", manifest: {}, expressionMap: {}, animations: {} });
  await rig.mount(container, {
    width: 280, height: 240, dpr: 2,
    viewport: { width: 1680, height: 960, dpr: 2 },
    anchorRect: { left: 0, top: 694, width: 280, height: 240 }
  });
  const initialSetSize = setSizeCalls;
  assert.equal(rig.getRenderMetrics().viewportResizeCount, 1);

  // Overlay 2D FX canvas stays lazily unallocated (0x0) while idle/hidden.
  const fxCanvas = container.all().find(el => el.className === "ws-companion-vrm-fx");
  assert.ok(fxCanvas);
  assert.equal(fxCanvas.hidden, true);
  assert.equal(fxCanvas.width, 0, "hidden overlay 2D FX canvas must remain 0x0 until an FX plays");
  assert.equal(fxCanvas.height, 0);

  // Rail width drags (220px -> 360px -> 280px) must trigger ZERO renderer.setSize calls!
  for (const w of [220, 360, 280]) {
    rig.setAnchorRect({ left: 0, top: 694, width: w, height: 240 });
    rig.view("stand", null, "idle", []).render(0.05, { x: 0, y: 0 }, null, {});
  }
  assert.equal(setSizeCalls, initialSetSize, "rail width drags must never reallocate WebGL backing store");
  assert.equal(rig.getRenderMetrics().viewportResizeCount, 1);
  assert.ok(rig.getRenderMetrics().anchorUpdateCount >= 3);

  // docked -> bleed (clamped above .shell-bottom at 934px) -> roam -> docked (verify exact shrink-clear prevR + clear-before-render order!).
  rig.setRenderMode("bleed");
  rig.setBleedPadding({ top: 48, right: 48, bottom: 48, left: 24 });
  rig.view("stand", null, "idle", []).render(0.10, { x: 0, y: 0 }, null, {});
  const bleedMetrics = rig.getRenderMetrics();
  assert.equal(bleedMetrics.mode, "bleed");
  assert.equal(rig.getRenderMode(), "bleed");
  assert.equal(container.dataset.renderMode, "bleed");
  assert.ok(bleedMetrics.scissorRect.top + bleedMetrics.scissorRect.height <= 960 - 26,
    `bleed scissor bottom must clamp above .shell-bottom: ${JSON.stringify(bleedMetrics.scissorRect)}`);
  assert.equal(bleedMetrics.scissorRect.width, 280 + 48);
  assert.equal(rig.getBreakoutState().active, true);

  rig.setRenderMode("roam");
  rig.view("stand", null, "idle", []).render(0.15, { x: 0, y: 0 }, null, {});
  const roamRect = rig.getRenderMetrics().scissorRect;
  assert.equal(rig.getRenderMetrics().mode, "roam");
  assert.ok(roamRect.top + roamRect.height <= 934);

  const shrinkBefore = rig.getRenderMetrics().shrinkClearCount;
  glOps.length = 0;
  rig.setRenderMode("docked");
  rig.view("stand", null, "idle", []).render(0.20, { x: 0, y: 0 }, null, {});
  const dockedMetrics = rig.getRenderMetrics();
  assert.equal(dockedMetrics.mode, "docked");
  assert.equal(container.dataset.renderMode, "docked");
  assert.ok(dockedMetrics.shrinkClearCount > shrinkBefore, "shrinking from roam back to docked must clear prevR");
  assert.equal(rig.getBreakoutState().active, false);

  // Assert exact GL ordering & y-flipped coordinates: clear(prevR) strictly BEFORE render(dockedR).
  const clearIdx = glOps.findIndex(op => op.op === "clear");
  const renderIdx = glOps.findIndex(op => op.op === "render");
  assert.ok(clearIdx >= 0 && renderIdx > clearIdx, `shrink-clear must issue clear before render: ${JSON.stringify(glOps)}`);
  const expectedPrevY = 960 - (roamRect.top + roamRect.height);
  assert.equal(glOps[clearIdx].test, true, "shrink-clear must keep scissorTest enabled");
  assert.deepEqual(glOps[clearIdx].scissor, {
    x: roamRect.left, y: expectedPrevY, w: roamRect.width, h: roamRect.height
  }, "shrink-clear must clear the exact previous scissor rect with flipped WebGL y");
  const dockedRect = dockedMetrics.scissorRect;
  const expectedDockedY = 960 - (dockedRect.top + dockedRect.height);
  assert.deepEqual(glOps[renderIdx].scissor, {
    x: dockedRect.left, y: expectedDockedY, w: dockedRect.width, h: dockedRect.height
  }, "post-clear render must use the new docked scissor rect with flipped WebGL y");

  // Also verify explicit bleed -> docked shrink-clear coordinates and order.
  rig.setRenderMode("bleed");
  rig.view("stand", null, "idle", []).render(0.25, { x: 0, y: 0 }, null, {});
  const bleedPrev = rig.getRenderMetrics().scissorRect;
  glOps.length = 0;
  rig.setRenderMode("docked");
  rig.view("stand", null, "idle", []).render(0.30, { x: 0, y: 0 }, null, {});
  const bClearIdx = glOps.findIndex(op => op.op === "clear");
  const bRenderIdx = glOps.findIndex(op => op.op === "render");
  assert.ok(bClearIdx >= 0 && bRenderIdx > bClearIdx, "bleed -> docked must clear before render");
  assert.deepEqual(glOps[bClearIdx].scissor, {
    x: bleedPrev.left, y: 960 - (bleedPrev.top + bleedPrev.height), w: bleedPrev.width, h: bleedPrev.height
  }, "bleed -> docked shrink-clear must clear the exact bleed scissor rect");

  // raycastAt hits character center, misses edge, and reports outside beyond active scissor.
  const centerRay = rig.raycastAt(140, 694 + 120);
  assert.equal(centerRay.hit, true);
  assert.equal(centerRay.area, "character");
  const edgeRay = rig.raycastAt(10, 694 + 10);
  assert.equal(edgeRay.hit, false);
  assert.equal(edgeRay.area, "messenger");
  const outsideRay = rig.raycastAt(900, 200);
  assert.equal(outsideRay.hit, false);
  assert.equal(outsideRay.area, "outside");

  rig.dispose();
});

test("Phase 1 stage: 4px splitter trim, 60fps breakout tier -> 30/6fps docked drop, roam hit-box tracking, and roam raycastAt click path", async () => {
  let raf = null;
  let pendingTimer = null;
  let nowPerf = 1000;
  let slotW = 280;
  const winListeners = {};
  const doc = {
    hidden: false,
    body: null,
    documentElement: {
      dataset: { rid: "s1" },
      style: { setProperty() {}, removeProperty() {} },
      hasAttribute: () => false,
      getAttribute: () => "s1"
    },
    createElement: tag => makeFakeElement(tag, doc),
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    getElementById: id => id === "rail" ? railEl : (id === "rail-companion-slot" ? slotEl : null),
    querySelector: sel => sel === "#rail" || sel === ".rail" ? railEl : (sel === "#rail-companion-slot" ? slotEl : null),
    querySelectorAll: () => [],
    addEventListener() {},
    removeEventListener() {}
  };
  doc.body = makeFakeElement("body", doc);

  const railEl = makeFakeElement("aside", doc);
  railEl.id = "rail";
  railEl.className = "rail";
  railEl.getBoundingClientRect = () => ({ left: 0, top: 36, right: slotW, bottom: 934, width: slotW, height: 898 });
  const slotEl = makeFakeElement("div", doc);
  slotEl.id = "rail-companion-slot";
  slotEl.className = "rail-companion-slot";
  slotEl.hidden = true;
  slotEl.getBoundingClientRect = () => slotEl.hidden
    ? { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }
    : { left: 0, top: 694, right: slotW, bottom: 934, width: slotW, height: 240 };
  railEl.append(slotEl);
  railEl.querySelector = sel => sel === "#rail-companion-slot" ? slotEl : null;
  railEl.querySelectorAll = sel => sel.includes("#rail-companion-slot") ? [slotEl] : [];

  let renderMode = "docked";
  let renders = 0;
  let setViewportCalls = 0;
  let anchorUpdates = 0;
  let knockCalls = 0;

  let messengerToggles = 0;
  const raycastCalls = [];
  let raycastNextHit = true;
  let roamBounds = { x: 420, y: -394, width: 156, height: 228, viewportX: 420, viewportY: 300 };

  const fakeRig = {
    renderer: "vrm",
    mount() {},
    view(pose, gesture, expression) {
      return {
        pose, gesture, expression, props: [], handAnchor: [140, 140], articulatedDrag: false, seat: 1, bounds: [0, 0, 1, 1],
        render() { renders++; return null; }
      };
    },
    prop() { return { data: null, drawable: false, draw() {} }; },
    setGaze() {},
    setViewport() { setViewportCalls++; return true; },
    setAnchorRect() { anchorUpdates++; return true; },
    setRenderMode(m) { renderMode = m === "bleed" || m === "roam" ? m : "docked"; return renderMode; },
    getRenderMode() { return renderMode; },
    getRenderMetrics() { return { mode: renderMode, overlayMode: true }; },
    getCoLeadState() { return null; },
    getBreakoutState() { return { active: renderMode !== "docked" }; },
    isClipOneShotActive() { return false; },
    getCharacterBounds() {
      return renderMode === "roam"
        ? { ...roamBounds }
        : { x: 70, y: 20, width: 140, height: 200, viewportX: 70, viewportY: 714 };
    },
    raycastAt(x, y) {
      raycastCalls.push({ x, y });
      return { hit: raycastNextHit, area: raycastNextHit ? "character" : "messenger", clientX: x, clientY: y };
    },
    isContextLost() { return false; },
    debugState() { return { loaded: true, contextLost: false }; },
    pause() {},
    resume() {},
    dispose() {}
  };

  const win = {
    innerWidth: 1680,
    innerHeight: 960,
    devicePixelRatio: 2,
    location: { search: "" },
    matchMedia: q => ({ matches: q.includes("1600"), addEventListener() {}, removeEventListener() {} }),
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    addEventListener(name, fn) { (winListeners[name] = winListeners[name] || []).push(fn); },
    removeEventListener() {},
    requestAnimationFrame(fn) { const previous = raf; raf = previous ? stamp => { previous(stamp); fn(stamp); } : fn; return 1; },
    cancelAnimationFrame() { raf = null; },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    WsShell: { companionContext: () => ({ routeKind: "home", activity: "idle", sessionId: "s1", landmarks: {}, events: [] }) },
    WsCompanionMessenger: { mount() {}, toggle() { messengerToggles++; return true; }, isOpen: () => false, dispose() {} },
    performance: { now: () => nowPerf }
  };

  const { C } = loadCompanion({
    document: doc,
    window: win,
    getComputedStyle: () => ({ visibility: "visible", display: "flex" }),
    ResizeObserver: win.ResizeObserver,
    MutationObserver: win.MutationObserver,
    OffscreenCanvas: class {
      constructor(w, h) { this.width = w; this.height = h; }
      getContext() { return { canvas: this, clearRect() {}, drawImage() {}, save() {}, restore() {}, getImageData: () => ({ data: [] }) }; }
    },
    wsT: k => k,
    performance: { now: () => nowPerf },
    requestAnimationFrame: win.requestAnimationFrame,
    cancelAnimationFrame: win.cancelAnimationFrame,
    setTimeout: (fn, ms) => { pendingTimer = { fn, ms }; return 1; },
    clearTimeout: () => { pendingTimer = null; },
    fetch: async () => ({ ok: true, status: 200, json: async () => ({}) })
  });
  const classify = C.vrmActuators.classifyKnock;
  C.vrmActuators.classifyKnock = opts => { knockCalls++; return classify(opts); };

  C.packLoader = onReady => ({
    load() {
      Promise.resolve().then(() => onReady({
        id: "vrm-stage-p1", rev: "r1", renderer: "vrm", modelFile: "a.vrm",
        manifest: { scenarios: [], timing: {} }, expressionMap: {}, animations: {}
      }, null));
    },
    dispose() {}
  });
  C.makeVrmRig = () => fakeRig;
  let sceneExtra;
  const sceneSyncs = [], lightingCalls = [];
  fakeRig.setSceneLighting = snapshot => lightingCalls.push(snapshot);
  C.stageWindow = (_rail, _scene, _isIdle, _activity, extra) => {
    sceneExtra = extra;
    return { sync() { sceneSyncs.push([extra.tod(), extra.quality()]); }, wake() {}, dispose() {} };
  };
  const stage = C.mount({
    pack: "vrm-stage-p1", enabled: true, stageScene: "colosseum", stageSceneTod: "day", stageSceneQuality: "low"
  }, { rail: railEl });
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));

  assert.equal(sceneExtra.tod(), "day");
  assert.equal(sceneExtra.quality(), "low");
  const sceneSnapshot = { key: { intensity: 1.2 } };
  sceneExtra.setLighting(sceneSnapshot);
  assert.equal(lightingCalls.at(-1), sceneSnapshot, "lighting forwards to the renderer handle, not the pack");
  const step = dtMs => {
    nowPerf += dtMs;
    // Allow a timer to hand off one frame; the render guard also handles early callbacks.
    if (pendingTimer) {
      const timer = pendingTimer;
      pendingTimer = null;
      timer.fn();
    }
    const fn = raf;
    raf = null;
    if (fn) fn(nowPerf);
  };
  step(16);

  const rootNode = doc.body.children[0];
  const hitEl = rootNode.all().find(el => el.className === "ws-companion-hit");
  const dockEl = rootNode.children.find(el => el.className === "ws-companion-dock");
  const gripEl = rootNode.children.find(el => el.className === "ws-companion-resize");
  const laptopHitEl = hitEl?.children.find(el => el.className === "ws-companion-laptop-hit");
  const unreadEl = hitEl?.children.find(el => el.className === "ws-companion-unread-pop");
  const gearEl = dockEl?.children.find(el => el.className === "ws-companion-gear");
  const charBtn = rootNode.all().find(el => el.className === "ws-companion-character");
  assert.ok(hitEl && charBtn && dockEl && gripEl && laptopHitEl && unreadEl && gearEl);
  const ariaOf = name => Number(gripEl.attrs?.[name] ?? gripEl.getAttribute?.(name));
  assert.ok(ariaOf("aria-valuemin") <= ariaOf("aria-valuenow") && ariaOf("aria-valuenow") <= ariaOf("aria-valuemax"),
    "resize grip exposes a complete aria slider range");
  assert.equal(ariaOf("aria-valuemin"), 152);
  assert.equal(dockEl.children.some(el => el.className === "ws-companion-unread"), false, "no dock unread badge");
  assert.equal(rootNode.all().some(c => c.id === "companion-chat-btn"), false, "no dock chat button");
  assert.equal(hitEl.children.some(c => c.className === "ws-companion-unread" || c.className === "ws-companion-gear" || c.className === "ws-companion-resize"),
    false, "docked controls and resize grip must not be children of .ws-companion-hit");
  assert.equal(dockEl.hidden, false);
  assert.equal(gripEl.hidden, false);
  assert.equal(rootNode.style.getPropertyValue("--companion-slot-left"), "0px");
  assert.equal(rootNode.style.getPropertyValue("--companion-slot-width"), "276px");

  // (a) 4px splitter trim on docked hit box + zero setViewport across rail width drags.
  assert.equal(hitEl.style.width, "276px", "docked .ws-companion-hit must trim 4px for .rail-splitter (280 - 4)");
  const vpCallsBefore = setViewportCalls;
  slotW = 360;
  for (const fn of winListeners.resize || []) fn();
  step(40);
  assert.equal(hitEl.style.width, "356px", "resized rail slot 360px must keep 4px splitter trim (356px)");
  slotW = 280;
  for (const fn of winListeners.resize || []) fn();
  step(40);
  assert.equal(hitEl.style.width, "276px");
  assert.equal(setViewportCalls, vpCallsBefore, "rail width drags must call setAnchorRect, never setViewport");
  assert.ok(anchorUpdates >= 2);

  // (b) Breakout 60fps tier in bleed/roam -> drops back to 30fps active docked and 6fps idle docked.
  stage.setVrmRenderMode("bleed");
  step(16);
  assert.equal(stage.debugState().vrmBreakoutActive, true);
  assert.equal(stage.debugState().vrmTargetFps, 60);
  const rendersAtBleedStart = renders;
  // Advance 5 frames at 16.7ms (60fps): every frame should render (not throttled to 30fps).
  for (let i = 0; i < 5; i++) step(16.7);
  assert.equal(renders - rendersAtBleedStart, 5, "bleed mode must render at 60fps (every 16.7ms frame)");

  // Switch to roam: still 60fps, and (c) hit-box tracks roam viewport character bounds
  // while the static dock (unread badge, .ws-companion-gear) and .ws-companion-resize stay pinned to the rail slot.
  stage.setVrmRenderMode("roam");
  step(16.7);
  assert.equal(stage.debugState().vrmTargetFps, 60);
  assert.equal(hitEl.style.width, "156px", "roam hit width must track character bounds width");
  assert.equal(hitEl.style.height, "228px", "roam hit height must track character bounds height");
  assert.ok(hitEl.style.transform.includes("translate3d(420px,300px,0)"),
    `roam hit transform must track viewportX/viewportY, got ${hitEl.style.transform}`);
  assert.equal(dockEl.style.transform || "", "", "static .ws-companion-dock must never receive hit breakout transform");
  assert.equal(gripEl.style.transform || "", "", "static .ws-companion-resize must never receive hit breakout transform");
  assert.equal(rootNode.style.getPropertyValue("--companion-slot-left"), "0px");
  assert.equal(rootNode.style.getPropertyValue("--companion-slot-width"), "276px");

  // (d) Roam click path invokes rig.raycastAt: a body hit knocks and toggles the messenger, a miss does nothing.
  raycastNextHit = true;
  charBtn.dispatchEvent({ type: "click", button: 0, clientX: 480, clientY: 390 });
  assert.equal(raycastCalls.length, 1);
  assert.deepEqual(raycastCalls[0], { x: 480, y: 390 });
  assert.equal(knockCalls, 1, "roam raycast hit must trigger knock");
  assert.equal(messengerToggles, 1, "roam raycast hit is a body click: it toggles the messenger once");

  raycastNextHit = false;
  charBtn.dispatchEvent({ type: "click", button: 0, clientX: 425, clientY: 305 });
  assert.equal(raycastCalls.length, 2);
  assert.equal(knockCalls, 1, "roam raycast miss must not trigger knock");
  assert.equal(messengerToggles, 1, "roam raycast miss must not toggle the messenger");

  // Return to docked -> drops immediately to 30fps active, then 6fps idle after 90s.
  stage.setVrmRenderMode("docked");
  step(16.7);
  assert.equal(stage.debugState().vrmBreakoutActive, false);
  assert.equal(stage.debugState().vrmTargetFps, 30, "returning to docked must drop targetFps to 30fps active");
  assert.equal(hitEl.style.width, "276px", "returning to docked must restore 4px-trimmed slot hit width");
  assert.equal(raf, null, "active docked loop waits on its timer");
  assert.ok(pendingTimer && pendingTimer.ms > 0 && pendingTimer.ms <= 34);
  const dockedActiveRenders = renders;
  step(16); // throttled by 30fps (33.3ms - 5.5ms slack = 27.8ms)
  assert.equal(renders, dockedActiveRenders, "docked 30fps tier must throttle a 16ms frame");
  step(34);
  assert.equal(renders, dockedActiveRenders + 1, "docked 30fps tier must render after 34ms");

  // After > 90000ms idle with no activity, drops to 6fps idle tier (uses idleTimer instead of 60Hz rAF).
  step(90500);
  assert.equal(stage.debugState().vrmIdleMode, true);
  assert.equal(stage.debugState().vrmTargetFps, 6, "idle docked VRM must drop to 6fps tier");
  assert.equal(raf, null, "6fps idle tier must sleep on setTimeout instead of spinning 60Hz rAF");
  assert.ok(pendingTimer && pendingTimer.ms >= 120 && pendingTimer.ms <= 200,
    `6fps idle timer delay should be ~167ms, got ${pendingTimer?.ms}`);
  const idleRenders = renders;
  const fireTimer = pendingTimer.fn;
  pendingTimer = null;
  fireTimer();
  step(40); // throttled if fired too early (< 162.7ms)
  assert.equal(renders, idleRenders, "6fps idle tier must throttle a 40ms frame");
  const fireTimer2 = pendingTimer.fn;
  pendingTimer = null;
  fireTimer2();
  step(170);
  assert.equal(renders, idleRenders + 1, "6fps idle tier must render after ~170ms");

  stage.apply({
    pack: "vrm-stage-p1", enabled: true, stageScene: "colosseum", stageSceneTod: "blue", stageSceneQuality: "high"
  });
  assert.deepEqual(sceneSyncs.at(-1), ["blue", "high"], "config apply pushes time and quality through sync");
  stage.dispose();
  assert.equal(pendingTimer, null, "dispose cancels the pending pacing timer");
  assert.equal(raf, null, "dispose cancels the pending animation frame");
});
