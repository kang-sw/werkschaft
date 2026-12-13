const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");
const { installDocumentFragments } = require("./testdata/document-fragments.cjs");

test("seamless overlay: projected 3D laptop Box3 hit-zone, fallback region, dynamic --companion-slot resize lockstep, and document gaze pass-through", async () => {
  const rafs = new Map(); let rafId = 0;
  let nowPerf = 1000;
  let slotW = 280;
  let currentList = null;
  const docListeners = {};
  const winListeners = {};
  const storage = new Map();
  const doc = {
    hidden: false,
    body: null,
    documentElement: {
      dataset: { rid: "s1" },
      style: { setProperty() {}, removeProperty() {} },
      hasAttribute: () => false,
      getAttribute: () => "s1",
      addEventListener() {}
    },
    createElement: tag => makeFakeElement(tag, doc),
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    getElementById: id => id === "rail" ? railEl : (id === "rail-companion-slot" ? slotEl : null),
    querySelector: sel => sel === "#rail" || sel === ".rail" ? railEl : (sel === "#rail-companion-slot" ? slotEl : null),
    querySelectorAll: () => [],
    addEventListener(name, fn) { (docListeners[name] = docListeners[name] || []).push(fn); },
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
  slotEl.getBoundingClientRect = () => {
    if (slotEl.hidden) return { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 };
    const h = parseInt(railEl.style.getPropertyValue("--companion-slot"), 10) || 240;
    return { left: 0, top: 934 - h, right: slotW, bottom: 934, width: slotW, height: h };
  };
  railEl.append(slotEl);
  railEl.querySelector = sel => sel === "#rail-companion-slot" ? slotEl : sel === "#rlist" ? currentList : null;
  railEl.querySelectorAll = sel => sel.includes("#rail-companion-slot") ? [slotEl] : [];

  let laptopBounds = { x: 86, y: 150, width: 108, height: 68, viewportX: 86, viewportY: 844 };
  let laptopCb = null;
  let lastGaze = { x: 0, y: 0 };
  const messengerClicks = [];
  const fakeRig = {
    renderer: "vrm",
    mount() {},
    view(pose, gesture, expression) {
      return {
        pose, gesture, expression, props: [], handAnchor: [140, 140], articulatedDrag: false, seat: 1, bounds: [0, 0, 1, 1],
        render() { return null; }
      };
    },
    prop() { return { data: null, drawable: false, draw() {} }; },
    setGaze(g) { lastGaze = { x: g.x, y: g.y }; },
    setViewport() { return true; },
    setAnchorRect() { return true; },
    setRenderMode(m) { return m || "docked"; },
    getRenderMode() { return "docked"; },
    getRenderMetrics() { return { mode: "docked", overlayMode: true }; },
    getCoLeadState() { return { pendingLaptopSwap: false }; },
    getBreakoutState() { return { active: false }; },
    isClipOneShotActive() { return false; },
    getCharacterBounds() { return { x: 64, y: 18, width: 152, height: 210, viewportX: 64, viewportY: 712 }; },
    getLaptopBounds() { return laptopBounds ? { ...laptopBounds } : null; },
    isContextLost() { return false; },
    debugState() { return { loaded: true, contextLost: false, laptopBounds }; },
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
    localStorage: {
      getItem: k => storage.has(k) ? storage.get(k) : null,
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: k => storage.delete(k)
    },
    addEventListener(name, fn) { (winListeners[name] = winListeners[name] || []).push(fn); },
    removeEventListener() {},
    requestAnimationFrame(fn) { rafs.set(++rafId, fn); return rafId; },
    cancelAnimationFrame(id) { rafs.delete(id); },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    WsShell: { companionContext: () => ({ routeKind: "home", activity: "idle", sessionId: "s1", landmarks: {}, events: [] }) },
    WsCompanionMessenger: { mount() {}, toggle(el) { messengerClicks.push(el); return true; }, open() { messengerOpens++; return true; }, isOpen: () => false, dispose() {} },
    performance: { now: () => nowPerf }
  };
  let messengerOpens = 0;
  const readPosts = [];

  const { C, context } = loadCompanion({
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
    setTimeout: () => 1,
    clearTimeout: () => {},
    fetch: async (url, init) => {
      if (url === "/api/companion/brain/read") readPosts.push(JSON.parse(init.body));
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });
  installDocumentFragments(context);
  C.packLoader = onReady => ({
    load() {
      Promise.resolve().then(() => onReady({
        id: "vrm-seamless-test", rev: "r1", renderer: "vrm", modelFile: "a.vrm",
        manifest: { scenarios: [], timing: {} }, expressionMap: {}, animations: {}
      }, null));
    },
    dispose() {}
  });
  C.makeVrmRig = (_pack, opts) => { laptopCb = opts?.onLaptopBoundsChange || null; return fakeRig; };

  const windowCalls = { sync: 0, refresh: 0 };
  C.stageWindow = () => ({
    sync() { windowCalls.sync++; }, refresh() { windowCalls.refresh++; },
    wake() {}, dispose() {}
  });
  const stage = C.mount({ pack: "vrm-seamless-test", enabled: true }, { rail: railEl });
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  const step = dtMs => {
    const callbacks = [...rafs.values()]; rafs.clear();
    nowPerf += dtMs;
    callbacks.forEach(fn => fn(nowPerf));
  };
  // Mount layout runs through the shared scheduler: the first frame reads and
  // applies the slot geometry, the next applies the hit box it queued.
  step(16);
  step(16);

  const rootNode = doc.body.children[0];
  const laptopBtn = rootNode.all().find(el => el.className === "ws-companion-laptop-hit");
  const resizeGrip = rootNode.all().find(el => el.className === "ws-companion-resize");
  assert.ok(laptopBtn, "must render .ws-companion-laptop-hit button");
  assert.ok(resizeGrip, "must render .ws-companion-resize grip");
  assert.equal(laptopBtn.hidden, false);
  assert.equal(laptopBtn.dataset.source, "projected");
  assert.equal(laptopBtn.style.left, "82px", "projected laptop x padded by 4px");
  assert.equal(laptopBtn.style.width, "116px", "projected laptop width padded by 8px");

  // Clicking the projected laptop button opens Companion Messenger.
  laptopBtn.dispatchEvent({ type: "click", stopPropagation() {} });
  assert.equal(messengerClicks.length, 1);
  assert.equal(messengerClicks[0], laptopBtn);

  // Unread pop: hidden at zero, then seated 9px right of the projected laptop
  // hit-zone, vertically on the lid's upper half, never overlapping it.
  const hitBox = rootNode.all().find(el => el.className === "ws-companion-hit");
  const unreadPop = hitBox.children.find(el => el.className === "ws-companion-unread-pop");
  assert.ok(unreadPop && unreadPop.hidden, "the unread pop starts hidden");
  stage.brainUnread({ epoch: "e1", seq: 1, replyId: "brain-1", unread: 0 });
  assert.equal(unreadPop.hidden, true, "zero unread keeps it hidden");
  stage.brainUnread({ epoch: "e1", seq: 2, replyId: "brain-1", unread: 2 });
  const lapL = parseInt(laptopBtn.style.left, 10), lapW = parseInt(laptopBtn.style.width, 10);
  const lapT = parseInt(laptopBtn.style.top, 10), lapH = parseInt(laptopBtn.style.height, 10);
  const hitWpx = parseInt(hitBox.style.width, 10);
  assert.equal(unreadPop.hidden, false, "a Brain reply shows the pop");
  assert.equal(unreadPop.dataset.side, "right");
  assert.equal(unreadPop.style.left, (lapL + lapW + 9) + "px", "9px gap right of the laptop box");
  assert.equal(unreadPop.style.top, (lapT + Math.round(lapH * 0.42) - 13) + "px", "tail aimed at the lid's upper half");
  assert.ok(lapL + lapW + 9 + 40 <= hitWpx - 4, "the pop stays inside the slot");
  assert.equal(stage.debugState().unread, 2);

  // Clicking the pop opens the messenger and marks the Brain replies read.
  unreadPop.dispatchEvent({ type: "click", stopPropagation() {} });
  assert.equal(messengerOpens, 1, "the pop opens the messenger");
  assert.equal(unreadPop.hidden, true, "opening reads: the pop hides at once");
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.deepEqual(readPosts, [{ replyId: "brain-1" }], "the pop POSTs the RAM-only mark-read route");

  // Hiding the 3D laptop prop transitions cleanly to lower-center desk fallback.
  laptopBounds = null;
  laptopCb?.(null);
  assert.equal(laptopBtn.hidden, false);
  assert.equal(laptopBtn.dataset.source, "fallback");
  assert.ok(parseInt(laptopBtn.style.width, 10) >= 48);
  assert.ok(parseInt(laptopBtn.style.height, 10) >= 32);

  // Vertical resize handle drag updates --companion-slot (and therefore .rlist bottom padding) in lockstep.
  const initialSlotPx = parseInt(railEl.style.getPropertyValue("--companion-slot"), 10);
  assert.ok(initialSlotPx >= 152 && initialSlotPx <= 256, `initial --companion-slot=${initialSlotPx}`);
  resizeGrip.getBoundingClientRect = () => ({ left: 0, top: 0, width: 0, height: 0 }); // unlaid-out knob: no track jump
  resizeGrip.dispatchEvent({ type: "pointerdown", button: 0, pointerId: 1, clientX: 12, clientY: 900, preventDefault() {}, stopPropagation() {} });
  resizeGrip.dispatchEvent({ type: "pointermove", pointerId: 1, clientX: 12, clientY: 880, preventDefault() {}, stopPropagation() {} });
  resizeGrip.dispatchEvent({ type: "pointerup", pointerId: 1, clientX: 12, clientY: 880, preventDefault() {}, stopPropagation() {} });
  step(40);
  const resizedSlotPx = parseInt(railEl.style.getPropertyValue("--companion-slot"), 10);
  assert.equal(resizedSlotPx, initialSlotPx + 52, "vertical drag up by 20px moves the throttle: +20 * (360-152)/80 px of --companion-slot");
  assert.equal(stage.debugState().vrmHeight, resizedSlotPx);

  // Reset restores default VRM height and clears persisted vrmHeight.
  stage.resetSize();
  step(40);
  assert.equal(parseInt(railEl.style.getPropertyValue("--companion-slot"), 10), initialSlotPx);

  // Document pointermove updates gaze & slot hover even when target is an .rlist row behind the pass-through overlay.
  const fakeRow = makeFakeElement("div", doc);
  for (const fn of docListeners.pointermove || []) {
    fn({ target: fakeRow, clientX: 250, clientY: 780, pointerId: 2 });
  }
  step(40);
  assert.equal(rootNode.dataset.hover, "1", "pointer over slot rect sets data-hover=1 even when event.target is a passed-through .rlist row");
  assert.ok(lastGaze.x > 0, `expected positive rightward gaze from document pointermove, got ${lastGaze.x}`);

  // Rail hooks defer scene geometry and scroll rebinding until restoration is done.
  currentList = makeFakeElement("div", doc);
  currentList.removeEventListener = () => {};
  let restoredTop = 0, scrollReads = [];
  Object.defineProperty(currentList, "scrollTop", { get() { scrollReads.push(restoredTop); return restoredTop; } });
  const beforeSync = windowCalls.sync, beforeRefresh = windowCalls.refresh;
  stage.railSwapped(); stage.railSwapped();
  stage.railRowsChanged(); stage.railRowsChanged();
  assert.equal(windowCalls.sync, beforeSync);
  assert.equal(windowCalls.refresh, beforeRefresh);
  assert.equal(scrollReads.length, 0, "swap hook does not read pre-restore scroll geometry");
  restoredTop = 213;
  step(40); // write phase: one coalesced rebind and stage-window sync
  assert.equal(windowCalls.sync, beforeSync + 1);
  assert.equal(windowCalls.refresh, beforeRefresh + 1);
  step(40); // the rebind's scroll sample runs in the next frame's read phase
  assert.deepEqual(scrollReads, [213], "rebind samples the restored scroll position once");

  // Narrow viewport (< 1600px) hides companion and clears --companion-slot + data-companion-dock.
  win.innerWidth = 1280;
  for (const fn of winListeners.resize || []) fn();
  step(40);
  assert.equal(railEl.style.getPropertyValue("--companion-slot"), "", "hidden companion must clear --companion-slot so .rlist has zero wasted space");
  assert.equal(railEl.hasAttribute("data-companion-dock"), false);
  assert.equal(laptopBtn.hidden, true);

  stage.dispose();
});

test("vrm-props projectLaptopBounds projects 3D Box3 corners and returns null when hidden", async () => {
  const { pathToFileURL } = require("node:url");
  const rt = await import(pathToFileURL(path.join(__dirname, "assets", "companion-vrm-runtime.mjs")).href);
  const { THREE } = rt;
  const { C } = loadCompanion();
  assert.equal(typeof C.vrmCoLeadProps?.createCoLeadProps, "function");

  const scene = new THREE.Scene();
  const camera = new THREE.PerspectiveCamera(28, 280 / 240, 0.1, 20);
  camera.position.set(0, 1.32, 1.55);
  camera.lookAt(0, 1.24, 0);
  camera.updateMatrixWorld(true);
  camera.updateProjectionMatrix();

  const props = C.vrmCoLeadProps.createCoLeadProps({ THREE, scene, camera });
  props.buildPropIfNeeded();
  const lap = props.getLaptopObject();
  assert.ok(lap, "buildPropIfNeeded must construct 3D laptop group");
  lap.position.set(0, 1.12, 0.42);
  lap.scale.setScalar(0.32);
  lap.visible = true;
  scene.updateMatrixWorld(true);

  const b = props.projectLaptopBounds(camera, { left: 0, top: 700, width: 280, height: 240 }, { left: 0, top: 700, width: 280, height: 240 }, true);
  assert.ok(b && b.width > 30 && b.height > 15, `expected projected laptop box, got ${JSON.stringify(b)}`);
  assert.equal(b.viewportX, b.x);
  assert.equal(b.viewportY, 700 + b.y);
  lap.visible = false;
  assert.equal(props.projectLaptopBounds(camera, { left: 0, top: 700, width: 280, height: 240 }, { left: 0, top: 700, width: 280, height: 240 }, true), null, "hidden laptop must return null bounds");
  props.dispose();
});

test("Companion VRM aliasing fix: MToon screen outlines, alphaToCoverage, texture normalization, and tightened camera near/far", async () => {
  const { C } = loadCompanion();
  const THREE = { LinearMipmapLinearFilter: 1008 };

  const mkTex = (extra = {}) => ({
    isTexture: true,
    anisotropy: 1,
    minFilter: 1006,
    generateMipmaps: false,
    needsUpdate: false,
    ...extra
  });
  const sharedColorMap = mkTex({ anisotropy: 16 });
  const shadeMap = mkTex({ anisotropy: 1 });
  const compressedTex = mkTex({ isCompressedTexture: true, anisotropy: 1 });
  const dataTex = mkTex({ isDataTexture: true, anisotropy: 1 });

  const outlineMat = { isOutline: true, visible: true, transparent: false, alphaTest: 0.5, alphaToCoverage: false, map: sharedColorMap };
  const maskHairMat = { isOutline: false, visible: true, transparent: false, alphaTest: 0.5, alphaToCoverage: false, needsUpdate: false, map: sharedColorMap, shadeMultiplyTexture: shadeMap };
  const opaqueSkinMat = { isOutline: false, visible: true, transparent: false, alphaTest: 0, alphaToCoverage: false, needsUpdate: false, map: sharedColorMap, rimMultiplyTexture: compressedTex };
  const blendBlushMat = { isOutline: false, visible: true, transparent: true, alphaTest: 0.1, alphaToCoverage: false, needsUpdate: false, map: dataTex };

  const root = {
    children: [
      { isMesh: true, material: [maskHairMat, outlineMat] },
      { isMesh: true, material: [opaqueSkinMat, outlineMat] },
      { isMesh: true, material: blendBlushMat }
    ],
    traverse(fn) {
      fn(this);
      for (const c of this.children) fn(c);
    }
  };

  const webgl2Renderer = { capabilities: { isWebGL2: true, getMaxAnisotropy: () => 16 } };
  const stats = C.vrmAvatar.normalizeDockedVrmMaterials(THREE, root, webgl2Renderer);

  assert.equal(outlineMat.visible, true, "MToon outline remains visible");
  assert.equal(root.children[0].material.length, 2, "multi-material array keeps outline entry intact for VRMUtils.deepDispose");
  assert.equal(maskHairMat.visible, true);
  assert.equal(maskHairMat.alphaToCoverage, true, "non-transparent alphaTest>0 material must enable alphaToCoverage");
  assert.equal(maskHairMat.needsUpdate, true);
  assert.equal(opaqueSkinMat.alphaToCoverage, false, "opaque alphaTest==0 material must not enable alphaToCoverage");
  assert.equal(blendBlushMat.alphaToCoverage, false, "transparent material must not enable alphaToCoverage");
  assert.equal(outlineMat.alphaToCoverage, false, "outline material must not enable alphaToCoverage");

  assert.equal(sharedColorMap.anisotropy, 4, "anisotropy must be capped at 4");
  assert.equal(sharedColorMap.minFilter, THREE.LinearMipmapLinearFilter, "WebGL2 2D texture must use mipmapped linear filter");
  assert.equal(sharedColorMap.generateMipmaps, true);
  assert.equal(sharedColorMap.needsUpdate, true);
  assert.equal(shadeMap.anisotropy, 4);
  assert.equal(shadeMap.minFilter, THREE.LinearMipmapLinearFilter);
  assert.equal(compressedTex.anisotropy, 1, "compressed texture must be skipped");
  assert.equal(compressedTex.minFilter, 1006);
  assert.equal(dataTex.anisotropy, 4, "data texture anisotropy is normalized");
  assert.equal(dataTex.minFilter, 1006, "data texture minFilter must not be forced to mipmap");
  assert.deepEqual({ ...stats }, { outlinesNormalized: 1, alphaToCoverageEnabled: 1, texturesNormalized: 3 });

  // WebGL1 must not force mipmap filtering on potentially NPOT textures.
  const webgl1Tex = mkTex({ anisotropy: 1 });
  const webgl1Root = {
    traverse(fn) { fn({ isMesh: true, material: { visible: true, transparent: false, alphaTest: 0, map: webgl1Tex } }); }
  };
  C.vrmAvatar.normalizeDockedVrmMaterials(THREE, webgl1Root, { capabilities: { isWebGL2: false, getMaxAnisotropy: () => 2 } });
  assert.equal(webgl1Tex.anisotropy, 2, "anisotropy respects device maxAnisotropy < 4");
  assert.equal(webgl1Tex.minFilter, 1006, "WebGL1 must not force mipmaps");

  // Camera near/far defaults tightened for depth precision without clipping.
  assert.equal(C.vrmOverlayMath.CAMERA_NEAR, 0.35);
  assert.equal(C.vrmOverlayMath.CAMERA_FAR, 12);
  const f = C.vrmOverlayMath.computeAsymmetricFrustum(
    { left: 0, top: 694, width: 280, height: 240 },
    { left: 0, top: 694, width: 280, height: 240 }
  );
  assert.equal(f.near, 0.35);
  assert.equal(f.far, 12);
});

test("Companion VRM aliasing fix: slot-scoped MSAA supersampling lifecycle, fallback, headroom readPixels, and 1:1 fractional DPI alignment", async () => {
  const doc = {
    documentElement: { dataset: {}, getAttribute: () => null },
    createElement: tag => makeFakeElement(tag, doc),
    querySelector: () => null
  };
  const { C } = loadCompanion({
    document: doc,
    window: { innerWidth: 1535, innerHeight: 863, devicePixelRatio: 1 },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
  });

  const base = makeFakeVrmRuntime("1");
  const rtEvents = { created: [], resized: [], disposed: [], geoDisposed: 0, matDisposed: 0, renderCalls: [], readPixelsTargets: [], boundTarget: null, cameraRef: null };
  let isWebGL2 = true;
  let maxSamples = 8;
  let hasColorFloat = true;

  class WebGLRenderTarget {
    constructor(w, h, opts = {}) {
      this.width = w;
      this.height = h;
      this.options = opts;
      this.samples = opts.samples || 0;
      this.texture = { isRenderTargetTexture: true, id: rtEvents.created.length + 1 };
      rtEvents.created.push({ w, h, opts });
    }
    setSize(w, h) {
      this.width = w;
      this.height = h;
      rtEvents.resized.push({ w, h });
    }
    dispose() { rtEvents.disposed.push({ w: this.width, h: this.height }); }
  }
  class OrthographicCamera {
    constructor(l, r, t, b, n, f) { this.isOrthographicCamera = true; this.l = l; this.r = r; this.t = t; this.b = b; this.n = n; this.f = f; }
  }
  class PlaneGeometry {
    constructor(w, h) { this.w = w; this.h = h; }
    dispose() { rtEvents.geoDisposed++; }
  }
  class ShaderMaterial {
    constructor(opts) { Object.assign(this, opts); rtEvents.quadMaterial = this; }
    dispose() { rtEvents.matDisposed++; }
  }
  class Mesh {
    constructor(geo, mat) { this.geometry = geo; this.material = mat; this.frustumCulled = true; }
  }
  class TrackedPerspectiveCamera extends base.runtime.THREE.PerspectiveCamera {
    constructor(fov, aspect, near, far) {
      super(fov, aspect, near, far);
      this.projectionMatrix = { makePerspective() {} };
      this.projectionMatrixInverse = { copy() { return { invert() {} }; } };
      rtEvents.cameraRef = this;
    }
  }
  class WebGL2Renderer {
    constructor(opts = {}) {
      this.canvas = opts.canvas;
      this.shadowMap = { enabled: true };
      this.dpr = 1;
      this.w = 0;
      this.h = 0;
      this.capabilities = {
        get isWebGL2() { return isWebGL2; },
        get maxSamples() { return maxSamples; },
        maxTextureSize: 4096,
        maxRenderbufferSize: 4096,
        getMaxAnisotropy: () => 8
      };
      this.extensions = { has: name => (name === "EXT_color_buffer_float" ? hasColorFloat : false) };
      this.info = {
        autoReset: true,
        render: { calls: 0, triangles: 0 },
        reset() { this.render.calls = 0; this.render.triangles = 0; }
      };
    }
    setClearColor() {}
    setPixelRatio(r) { this.dpr = r; }
    getPixelRatio() { return this.dpr; }
    setSize(w, h) {
      this.w = w;
      this.h = h;
      if (this.canvas) {
        this.canvas.width = Math.floor(w * this.dpr);
        this.canvas.height = Math.floor(h * this.dpr);
      }
    }
    setScissorTest() {}
    setScissor() {}
    setViewport() {}
    clear() {}
    setRenderTarget(rt) { rtEvents.boundTarget = rt; }
    getRenderTarget() { return rtEvents.boundTarget; }
    getContext() {
      return {
        RGBA: 6408,
        UNSIGNED_BYTE: 5121,
        readPixels: (_x, _y, w, h, _f, _t, buf) => {
          rtEvents.readPixelsTargets.push(rtEvents.boundTarget);
          // Populate an opaque row near 12% from top (bottom-up GL coords).
          const row = Math.floor(h * 0.88);
          for (let i = 0; i < Math.min(8, w); i++) buf[(row * w + i) * 4 + 3] = 255;
        }
      };
    }
    render(scene, cam) {
      if (this.info.autoReset) this.info.reset();
      const isQuad = !!(cam && cam.isOrthographicCamera);
      this.info.render.calls += isQuad ? 1 : 9;
      this.info.render.triangles += isQuad ? 2 : 6200;
      rtEvents.renderCalls.push({ target: rtEvents.boundTarget, isQuad });
    }
    dispose() {}
    forceContextLoss() {}
  }

  const outlineMat = { isOutline: true, visible: true };
  const mainMat = { isOutline: false, visible: true, transparent: false, alphaTest: 0.5, alphaToCoverage: false };
  class OutlinedGLTFLoader extends base.runtime.GLTFLoader {
    async parseAsync() {
      const gltf = await super.parseAsync();
      gltf.userData.vrm.scene.add({ isMesh: true, material: [mainMat, outlineMat], traverse(fn) { fn(this); } });
      return gltf;
    }
  }

  C.vrmRuntimeLoader = async () => ({
    ...base.runtime,
    GLTFLoader: OutlinedGLTFLoader,
    THREE: {
      ...base.runtime.THREE,
      PerspectiveCamera: TrackedPerspectiveCamera,
      WebGLRenderer: WebGL2Renderer,
      WebGLRenderTarget,
      OrthographicCamera,
      PlaneGeometry,
      ShaderMaterial,
      Mesh,
      LinearFilter: 1006,
      LinearMipmapLinearFilter: 1008,
      HalfFloatType: 1016,
      UnsignedByteType: 1009,
      NoBlending: 0
    }
  });

  const rig = C.makeVrmRig({ id: "vrm-ss", rev: "r1", renderer: "vrm", modelFile: "a.vrm", manifest: {}, expressionMap: {}, animations: {} });
  const container = makeFakeElement("div", doc);
  await rig.mount(container, {
    width: 280, height: 240, dpr: 1,
    viewport: { width: 1680, height: 960, dpr: 1 },
    anchorRect: { left: 0, top: 694, width: 280, height: 240 }
  });

  // 1. Camera near/far tightened + MToon outline hidden during parseVrmBuffer.
  assert.equal(rtEvents.cameraRef.near, 0.35);
  assert.equal(rtEvents.cameraRef.far, 12);
  assert.equal(outlineMat.visible, true);
  assert.equal(mainMat.alphaToCoverage, true);
  assert.equal(rig.debugState().materialStats.outlinesNormalized, 1);
  assert.equal(rig.debugState().materialStats.alphaToCoverageEnabled, 1);

  // 2. dpr=1 docked mode creates slot-scoped 2x MSAA RT (560x480, never 1680x960) and runs 2-pass blit.
  assert.equal(rtEvents.created.length, 1);
  assert.equal(rtEvents.created[0].w, 560);
  assert.equal(rtEvents.created[0].h, 480);
  assert.equal(rtEvents.created[0].opts.samples, 4);
  assert.equal(rtEvents.created[0].opts.type, 1016, "uses HalfFloatType when EXT_color_buffer_float is available");
  assert.equal(rtEvents.created[0].opts.resolveDepthBuffer, false);
  assert.equal(rtEvents.created[0].opts.storeMultisampledDepthBuffer, false);
  assert.equal(rtEvents.renderCalls.length, 2);
  assert.ok(rtEvents.renderCalls[0].target !== null && !rtEvents.renderCalls[0].isQuad, "Pass 1 renders scene into RT");
  assert.ok(rtEvents.renderCalls[1].target === null && rtEvents.renderCalls[1].isQuad, "Pass 2 downsamples quad to default framebuffer");
  assert.equal(rtEvents.boundTarget, null, "default framebuffer stays bound after render");

  // renderer.info preserves scene + blit totals instead of clobbering to 1/2.
  const dbg = rig.debugState();
  assert.equal(dbg.drawCalls, 10);
  assert.equal(dbg.triangles, 6202);
  assert.equal(dbg.renderMetrics.supersample.active, true);
  assert.equal(dbg.renderMetrics.supersample.width, 560);
  assert.equal(dbg.renderMetrics.supersample.height, 480);
  assert.equal(dbg.renderMetrics.supersample.samples, 4);

  // Shader contract: un-premultiplies linear RGBA before sRGB OETF and re-premultiplies.
  assert.match(C.vrmViewport.SS_BLIT_FRAG, /c\.rgb \/ a/);
  assert.match(C.vrmViewport.SS_BLIT_FRAG, /linearToSrgb/);
  assert.match(C.vrmViewport.SS_BLIT_FRAG, /straightSrgb \* a/);

  // 3. Steady frames reuse RT with zero allocations, and calibrateHeadroom reads default framebuffer (null).
  const target = rtEvents.renderCalls[0].target, material = rtEvents.quadMaterial;
  const view = rig.view("stand", null, "idle", []);
  const resizeCount = rig.getRenderMetrics().viewportResizeCount;
  rig.setViewport(1680, 960, 1);
  rig.resize(280, 240, 1);
  for (let i = 1; i <= 7; i++) view.render(i * 0.05, { x: 0, y: 0 }, null, {});
  assert.equal(rtEvents.created.length, 1);
  assert.equal(rtEvents.resized.length, 0);
  assert.equal(rig.getRenderMetrics().viewportResizeCount, resizeCount);
  assert.equal(rtEvents.renderCalls.at(-2).target, target);
  assert.equal(rtEvents.quadMaterial, material, "unchanged resize reuses the blit material");
  assert.ok(rtEvents.readPixelsTargets.length >= 1, "calibrateHeadroom ran gl.readPixels");
  assert.equal(rtEvents.readPixelsTargets[0], null, "calibrateHeadroom must read from resolved default framebuffer");

  // 4. Slot resize updates RT in place via setSize without recreating.
  rig.setAnchorRect({ left: 0, top: 654, width: 320, height: 260 });
  view.render(0.5, { x: 0, y: 0 }, null, {});
  assert.equal(rtEvents.created.length, 1);
  assert.equal(rtEvents.resized.length, 1);
  assert.deepEqual(rtEvents.resized[0], { w: 640, h: 520 });

  // 5. Bleed/roam modes fall back cleanly to single-pass direct rendering.
  const callsBeforeBleed = rtEvents.renderCalls.length;
  rig.setRenderMode("bleed");
  view.render(0.6, { x: 0, y: 0 }, null, {});
  assert.equal(rtEvents.renderCalls.length - callsBeforeBleed, 1, "bleed uses single direct pass");
  assert.equal(rtEvents.renderCalls.at(-1).target, null);
  assert.equal(rig.getRenderMetrics().supersample.active, false);

  // Returning to docked resumes supersampling cleanly.
  const callsBeforeDocked = rtEvents.renderCalls.length;
  rig.setRenderMode("docked");
  view.render(0.7, { x: 0, y: 0 }, null, {});
  assert.equal(rtEvents.renderCalls.length - callsBeforeDocked, 2);
  assert.equal(rig.getRenderMetrics().supersample.active, true);

  // 6. Fractional Windows 125% DPI aligns canvas CSS size & slot coordinates 1:1 to physical pixel grid.
  rig.setViewport(1535, 863, 1.25);
  rig.setAnchorRect({ left: 10.2, top: 600.3, width: 280.4, height: 240.2 });
  // floor(1535 * 1.25) = 1918 -> 1918 / 1.25 = 1534.4px; floor(863 * 1.25) = 1078 -> 1078 / 1.25 = 862.4px.
  assert.equal(container.style.getPropertyValue("--vrm-canvas-w"), "1534.4px");
  assert.equal(container.style.getPropertyValue("--vrm-canvas-h"), "862.4px");
  const slotL = parseFloat(container.style.getPropertyValue("--vrm-slot-left"));
  const slotT = parseFloat(container.style.getPropertyValue("--vrm-slot-top"));
  const slotW = parseFloat(container.style.getPropertyValue("--vrm-slot-width"));
  const slotH = parseFloat(container.style.getPropertyValue("--vrm-slot-height"));
  for (const [label, v] of [["left", slotL], ["top", slotT], ["width", slotW], ["height", slotH]]) {
    assert.ok(Math.abs(v * 1.25 - Math.round(v * 1.25)) < 1e-9, `slot ${label}=${v} must align to 1.25 DPR pixel grid`);
  }

  // 7. Raising DPR to >= 1.5 disables supersampling and disposes the GPU render target.
  rig.setViewport(1680, 960, 1.5);
  view.render(0.8, { x: 0, y: 0 }, null, {});
  assert.equal(rig.getRenderMetrics().supersample.active, false);
  assert.equal(rtEvents.disposed.length, 1);
  assert.equal(rtEvents.geoDisposed, 1);
  assert.equal(rtEvents.matDisposed, 1);

  // 8. Dropping back to dpr=1 without EXT_color_buffer_float falls back to UnsignedByteType,
  //    and rig.dispose() cleans up all supersample resources with zero leaks.
  hasColorFloat = false;
  rig.setViewport(1680, 960, 1);
  view.render(0.9, { x: 0, y: 0 }, null, {});
  assert.equal(rtEvents.created.length, 2);
  assert.equal(rtEvents.created[1].opts.type, 1009, "falls back to UnsignedByteType without EXT_color_buffer_float");

  // WebGL1 fallback skips supersampling cleanly.
  isWebGL2 = false;
  const callsBeforeGl1 = rtEvents.renderCalls.length;
  view.render(1.0, { x: 0, y: 0 }, null, {});
  assert.equal(rtEvents.renderCalls.length - callsBeforeGl1, 1);
  assert.equal(rig.getRenderMetrics().supersample.active, false);

  rig.dispose();
  assert.equal(rtEvents.disposed.length, 2);
  assert.equal(rtEvents.geoDisposed, 2);
  assert.equal(rtEvents.matDisposed, 2);

  // 9. CSS check: docked canvas wrap removes chained drop-shadow filter and uses --vrm-canvas-w/h.
  const css = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion.css"), "utf8");
  const dockWrapRule = css.match(/\.ws-companion\[data-dock="rail-slot"\]\s+\.ws-companion-vrm-canvas-wrap\s*\{[^}]*\}/);
  assert.ok(dockWrapRule, "docked rail-slot canvas-wrap rule present");
  assert.doesNotMatch(dockWrapRule[0], /drop-shadow|filter\s*:/, "docked rail-slot canvas-wrap must not apply drop-shadow filter");
  assert.match(css, /width:\s*var\(--vrm-canvas-w,\s*100vw\)/);
  assert.match(css, /height:\s*var\(--vrm-canvas-h,\s*100vh\)/);
});

test("scene lighting survives renderer recreation, redraws idle overlays once, and skips paused (hidden) rigs", async () => {
  const doc = { createElement: tag => makeFakeElement(tag, doc), addEventListener() {} };
  const frames = new Map();
  let frameId = 0;
  const fake = makeFakeVrmRuntime("1");
  const { C } = loadCompanion({
    document: doc,
    window: { innerWidth: 1200, innerHeight: 800, devicePixelRatio: 1, addEventListener() {} },
    requestAnimationFrame: fn => { frames.set(++frameId, fn); return frameId; },
    cancelAnimationFrame: id => frames.delete(id),
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
  });
  C.vrmRuntimeLoader = async () => fake.runtime;
  const rig = C.makeVrmRig({
    id: "scene-lighting", rev: "r1", renderer: "vrm", modelFile: "avatar.vrm",
    manifest: {}, expressionMap: {}, animations: {}
  });
  const snapshot = {
    key: { color: 0xffccaa, intensity: 1.4, pos: [1, 2, 3] },
    fill: { color: 0xccddff, intensity: 0.5, pos: [-1, 2, 2] },
    rim: { color: 0xaaccff, intensity: 0.8, pos: [0, 2, -2] },
    hemi: { sky: 0xaabbcc, ground: 0x334455, intensity: 1.2 }
  };
  rig.setSceneLighting(snapshot);
  const container = makeFakeElement("div", doc);
  await rig.mount(container, { width: 240, height: 280, dpr: 1 });
  assert.equal(rig.debugState().studio.sceneOverride, true);
  assert.equal(rig.debugState().studio.keyIntensity, 1.4);
  snapshot.key.intensity = 0.6;
  rig.setSceneLighting(snapshot);
  rig.setSceneLighting(snapshot);
  assert.equal(frames.size, 1, "lighting redraw requests coalesce");
  const renders = fake.stats.renders;
  for (const [id, fn] of frames) { frames.delete(id); fn(); }
  assert.equal(fake.stats.renders, renders + 1, "an idle visible scene redraw does not need an animation tick");
  // The stage pauses the rig only while its overlay is hidden; a hidden rig
  // queues no redraw and the next visible frame renders the kept override.
  rig.pause();
  snapshot.key.intensity = 0.8;
  rig.setSceneLighting(snapshot);
  assert.equal(frames.size, 0, "a paused (hidden) rig queues no lighting redraw");
  assert.equal(rig.debugState().studio.keyIntensity, 0.8, "the override still applies while paused");
  const canvas = container.all().find(el => el.className === "ws-companion-vrm-canvas");
  canvas.dispatchEvent({ type: "webglcontextlost", preventDefault() {} });
  canvas.dispatchEvent({ type: "webglcontextrestored" });
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(rig.debugState().studio.sceneOverride, true);
  assert.equal(rig.debugState().studio.keyIntensity, 0.8);
  rig.resume();
  rig.setSceneLighting(null);
  assert.equal(rig.debugState().studio.sceneOverride, false);
  assert.equal(frames.size, 1);
  rig.dispose();
  assert.equal(frames.size, 0, "dispose cancels the pending lighting redraw");
});

test("fractional zoom chrome clamp uses the fixed root and status bar top", () => {
  const { C } = loadCompanion();
  for (const dpr of [.75, .9, 1.1, 1.25, 1.5, 1.75]) {
    const bottom = 934.4;
    const container = { ownerDocument: { documentElement: {clientWidth:1680,clientHeight:960},
      querySelector: sel => sel === ".shell-bottom" ? {getBoundingClientRect: () => ({top:bottom,height:25.6})} : null } };
    const bounds=C.vrmOverlayMath.readChromeBounds(container,true,{width:1681,height:961},280,240);
    assert.equal(bounds.vh,960);
    const rect=C.vrmOverlayMath.clampRectToChrome({left:0,top:700,width:280,height:300},bounds);
    assert.equal(rect.top+rect.height,bottom);
    const slotB=Math.ceil(bottom*dpr)/dpr;
    assert.ok(slotB>=bottom && slotB-bottom<1/dpr);
  }
});
