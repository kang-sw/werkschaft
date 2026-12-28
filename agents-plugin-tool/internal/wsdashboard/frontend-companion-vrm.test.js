const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { loadCompanion, makeFakeElement, makeFakeVrmRuntime } = require("./testdata/companion-vrm-test-support.cjs");
const { installDocumentFragments } = require("./testdata/document-fragments.cjs");

test("packs catalog branches on renderer === vrm without 2D decode and fetchPackAsset retries 409 once", async () => {
  let bitmapCalls = 0;
  const fetched = [];
  const { C } = loadCompanion({
    createImageBitmap: async () => { bitmapCalls++; return { width: 64, height: 64, close() {} }; },
    fetch: async url => {
      fetched.push(url);
      if (url === "/api/companion/packs") {
        return {
          ok: true,
          json: async () => ({
            packs: [
              { id: "vrm-sample", rev: "rev2", renderer: "vrm", schema: "ws-companion-vrm/v1" },
              { id: "default", rev: "d1", renderer: "2d", schema: "ws-companion/v1" }
            ]
          })
        };
      }
      if (url === "/api/companion/packs/vrm-sample/pack.json?rev=rev2") {
        return {
          ok: true,
          json: async () => ({
            schema: "ws-companion-vrm/v1",
            id: "vrm-sample",
            model: "avatar.vrm",
            expressionMap: { happy: { preset: "happy", weight: 0.85 } },
            animations: { wave: "wave.vrma", bad: "../escape.vrma" }
          })
        };
      }
      if (url === "/api/companion/packs/vrm-sample/assets/avatar.vrm?rev=rev1") {
        return {
          ok: false,
          status: 409,
          headers: { get: h => h === "X-Companion-Current-Rev" ? "rev2" : null }
        };
      }
      if (url === "/api/companion/packs/vrm-sample/assets/avatar.vrm?rev=rev2") {
        return { ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer };
      }
      throw new Error("unexpected fetch: " + url);
    }
  });

  const loaded = await new Promise((resolve, reject) => {
    C.packLoader((pack, shared) => resolve({ pack, shared }), () => reject(new Error("pack failed")))
      .load("vrm-sample", { routeKind: "home" });
  });

  assert.equal(bitmapCalls, 0, "VRM pack must never invoke 2D createImageBitmap");
  assert.equal(loaded.shared ?? null, null, "VRM pack skips default 2D shared-pack decode");
  assert.equal(loaded.pack.renderer, "vrm");
  assert.equal(loaded.pack.modelFile, "avatar.vrm");
  assert.deepEqual({ ...loaded.pack.animations }, { wave: "wave.vrma" });
  assert.equal(loaded.pack.expressionMap.happy.weight, 0.85);
  assert.ok(!fetched.some(u => u.includes("/default/pack.json")), "must not fetch default 2D pack for VRM");

  // Simulate stale rev -> 409 -> catalog re-read -> single retry with rev2.
  const stalePack = { ...loaded.pack, rev: "rev1" };
  const asset = await C.fetchPackAsset(stalePack, "avatar.vrm");
  assert.equal(asset.rev, "rev2");
  assert.equal(stalePack.rev, "rev2");
  assert.equal(asset.buffer.byteLength, 4);
});

test("all 12 built-in scenarios resolve cleanly against the VRM adapter without unknown IDs or throws", () => {
  const { C, context } = loadCompanion();
  const scenarios = context.window.WsCompanionBuiltins.scenarios;
  const ids = Object.keys(scenarios);
  assert.ok(ids.length >= 12, "expected at least 12 built-in scenarios");

  const rig = C.makeVrmRig({ id: "vrm-test", rev: "r1", renderer: "vrm", modelFile: "m.vrm", manifest: {}, expressionMap: {}, animations: {} });
  const validExpressions = new Set(Object.keys(C.vrmVocabulary().expressions));

  for (const id of ids) {
    const def = scenarios[id];
    const beats = Array.isArray(def.steps) && def.steps.length ? def.steps : [def];
    for (const beat of beats) {
      const resolved = C.resolveVrmScenario(id, beat);
      assert.ok(resolved.mode === "full" || resolved.mode === "expression",
        `ground-zero scenario ${id} must resolve cleanly (got ${resolved.mode})`);
      assert.equal(resolved.pose, "stand", `ground-zero scenario ${id} must stay on stand pose`);
      assert.equal(resolved.prop, null, `ground-zero scenario ${id} must drop 3D props`);
      assert.equal(resolved.stage, "stay", `ground-zero scenario ${id} must disable vertical hop/bounce stage effects`);
      assert.ok(validExpressions.has(resolved.expression), `scenario ${id} resolved to unknown expression ${resolved.expression}`);
      const propId = typeof beat.prop === "string" ? beat.prop : beat.prop?.id;
      const view = rig.view(beat.pose || "stand", beat.gesture || null, beat.expression || "idle", propId ? [propId] : []);
      assert.ok(validExpressions.has(view.expression));
      assert.doesNotThrow(() => view.render(0.5, { x: 0.2, y: -0.1 }, null, { progress: 0.5, beat }));
    }
  }
  rig.dispose();
});

test("VrmExpressionController covers all 7 expressions, VRM 0.x fallbacks, expressionMap overrides, and R_y(pi) conjugation", () => {
  const { C } = loadCompanion();

  // R_y(pi) conjugation negates x and z, preserves y (and w for quaternions).
  assert.deepEqual([...C.vrmMath.conjugateVrm0Euler(0.5, 0.3, -1.2, false)], [0.5, 0.3, -1.2]);
  assert.deepEqual([...C.vrmMath.conjugateVrm0Euler(0.5, 0.3, -1.2, true)], [-0.5, 0.3, 1.2]);
  const q = { x: 0.2, y: 0.3, z: -0.4, w: 0.8, set(x, y, z, w) { this.x = x; this.y = y; this.z = z; this.w = w; } };
  C.vrmMath.conjugateVrm0Quat(q, true);
  assert.deepEqual([q.x, q.y, q.z, q.w], [-0.2, 0.3, 0.4, 0.8]);

  function makeMgr(presets, customs = []) {
    const vals = new Map();
    return {
      vals,
      vrm: {
        meta: { metaVersion: "0" },
        expressionManager: {
          presetExpressionMap: Object.fromEntries(presets.map(p => [p, {}])),
          customExpressionMap: Object.fromEntries(customs.map(c => [c, {}])),
          expressions: [...presets, ...customs].map(expressionName => ({ expressionName })),
          setValue: (k, v) => vals.set(k, v)
        }
      }
    };
  }

  // VRM 0.x with oh fallback (no surprised / Surprised / Fcl_ALL_Surprised).
  const m0 = makeMgr(["neutral", "blink", "fun", "angry", "sorrow", "joy", "oh"]);
  const c0 = new C.VrmExpressionController();
  c0.attach(m0.vrm);
  assert.equal(c0.surprisedStrategy, "fallback:oh+blink0");
  const settle = (ctrl, state) => { ctrl.setState(state); for (let i = 0; i < 40; i++) ctrl.update(0.05); };

  settle(c0, "oo");
  assert.ok(m0.vals.get("oh") > 0.58 && m0.vals.get("blink") === 0, "oo falls back to oh(0.60)+blink(0)");
  settle(c0, "happy");
  assert.equal(m0.vals.get("joy"), 1.0, "happy maps to joy on VRM 0.x");
  settle(c0, "cry");
  assert.ok(m0.vals.get("sorrow") === 1.0 &&m0.vals.get("blink") > 0.2, "cry maps to sorrow+blink on VRM 0.x");
  settle(c0, "idle_doze");
  assert.ok(m0.vals.get("blink") > 0.98 && m0.vals.get("fun") > 0.38, "idle_doze maps to blink+fun on VRM 0.x");
  settle(c0, "focused");
  assert.ok(m0.vals.get("neutral") > 0.8 && m0.vals.get("blink") > 0.14 && m0.vals.get("angry") > 0.09);
  settle(c0, "half_lid");
  assert.ok(m0.vals.get("blink") > 0.48 && m0.vals.get("fun") > 0.19);

  // VRM 0.x custom Fcl_ALL_Surprised + expressionMap overrides (custom and 1.0->0.x preset alias).
  const mCustom = makeMgr(["neutral", "blink", "joy", "sorrow"], ["Fcl_ALL_Surprised", "BigSmile"]);
  const cCustom = new C.VrmExpressionController({
    happy: { custom: "BigSmile", weight: 0.75 },
    cry: { preset: "sad", weight: 0.8 }
  });
  cCustom.attach(mCustom.vrm);
  assert.equal(cCustom.surprisedStrategy, "custom:Fcl_ALL_Surprised");
  settle(cCustom, "oo");
  assert.equal(mCustom.vals.get("Fcl_ALL_Surprised"), 1.0);
  settle(cCustom, "happy");
  assert.ok(Math.abs(mCustom.vals.get("BigSmile") - 0.75) < 0.01);
  settle(cCustom, "cry");
  assert.ok(Math.abs(mCustom.vals.get("sorrow") - 0.8) < 0.01, "preset alias 'sad' resolves to VRM 0.x 'sorrow'");

  // Primary emotional presets peak at full 1.0; subtle caps stay below it.
  const m1 = makeMgr(["neutral", "blink", "blinkLeft", "happy", "sad", "angry", "relaxed", "surprised"]);
  m1.vrm.meta.metaVersion = "1";
  const c1 = new C.VrmExpressionController();
  c1.attach(m1.vrm);
  settle(c1, "happy");
  assert.equal(m1.vals.get("happy"), 1.0, "happy peaks at 1.0");
  settle(c1, "cry");
  assert.equal(m1.vals.get("sad"), 1.0, "cry sad peaks at 1.0");
  settle(c1, "oo");
  assert.equal(m1.vals.get("surprised"), 1.0, "oo surprised peaks at 1.0");
  settle(c1, "startled");
  assert.equal(m1.vals.get("surprised"), 1.0, "startled surprised peaks at 1.0");
  settle(c1, "wink");
  assert.equal(m1.vals.get("blinkLeft"), 1.0, "wink eye peaks at 1.0");
  assert.ok(m1.vals.get("happy") < 1.0, "wink smile side-channel stays subtle");
  settle(c1, "merong");
  assert.equal(m1.vals.get("blinkLeft"), 1.0, "merong eye peaks at 1.0");
  assert.ok(m1.vals.get("happy") < 1.0, "merong smile side-channel stays subtle");
  settle(c1, "annoyed");
  assert.ok(m1.vals.get("angry") < 1.0, "annoyed stays a mild cap");
  settle(c1, "half_lid");
  assert.ok(m1.vals.get("blink") < 1.0 && m1.vals.get("relaxed") < 1.0, "half_lid stays subtle");
  settle(c1, "idle_doze");
  assert.ok(m1.vals.get("relaxed") < 1.0, "drowsy relaxed cap stays subtle");
});

test("stage drives both a fake adapter and makeVrmRig through rail-docking, narrow hide/pause, context-loss, and disposal", async () => {
  async function runStageScenario(useFakeAdapter) {
    let now = 0, rafId = 0, hidden = false, homeRail = false;
    // Keyed frame queue shared by the stage loop and the per-document layout
    // scheduler; `stageLoop()` reports whether the stage's own animate frame is queued.
    const rafs = new Map();
    const requestFrame = fn => { rafs.set(++rafId, fn); return rafId; };
    const cancelFrame = id => { rafs.delete(id); };
    const stageLoop = () => [...rafs.values()].some(fn => fn.name === "animate");
    let vpW = 1680, vpH = 960;
    const storage = new Map();
    const docListeners = {}, winListeners = {};
    const doc = {
      get hidden() { return hidden; },
      // data-home-rail is Home's docked rail, off until the scenario routes Home.
      documentElement: { dataset: { rid: "s1" }, classList: { contains: () => false }, hasAttribute: name => name === "data-home-rail" ? homeRail : true },
      body: null,
      getElementById: id => id === "rail" ? railEl : null,
      createElement: tag => makeFakeElement(tag, doc),
      createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
      addEventListener: (type, fn) => { (docListeners[type] ||= []).push(fn); }
    };
    doc.body = makeFakeElement("body", doc);
    const slotEl = makeFakeElement("div", doc);
    slotEl.id = "rail-companion-slot";
    slotEl.className = "rail-companion-slot";
    slotEl.hidden = true;
    let slotW = 340, unregOpen = false;
    slotEl.getBoundingClientRect = () => slotEl.hidden
      ? { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }
      : { left: 12, top: vpH - 240, right: 12 + slotW, bottom: vpH, width: slotW, height: 240 };
    const unregEl = makeFakeElement("details", doc);
    const railEl = makeFakeElement("aside", doc);
    railEl.id = "rail";
    railEl.getBoundingClientRect = () => ({ left: 12, top: 12, right: 12 + slotW, bottom: vpH, width: slotW, height: vpH - 12 });
    railEl.querySelector = sel => {
      if (sel === "#rail-companion-slot") return slotEl;
      if (sel === "details.rws-unreg[open]") return unregOpen ? unregEl : null;
      return null;
    };
    railEl.querySelectorAll = sel => sel.includes("#rail-companion-slot") ? [slotEl] : [];

    let activePackMode = "vrm";
    let vrmAssetFetches = 0;
    const fakeThree = makeFakeVrmRuntime("1");
    const fakeAdapterCalls = [];
    const fakeAdapterDisposes = [];

    const { C, context } = loadCompanion({
      document: doc,
      getComputedStyle: () => ({ visibility: "visible", display: "flex" }),
      window: {
        get innerWidth() { return vpW; },
        get innerHeight() { return vpH; },
        devicePixelRatio: 2,
        matchMedia: q => ({
          get matches() { return q.includes("1600") ? vpW >= 1600 : false; },
          addEventListener(type, fn) { (winListeners["mq:" + type] ||= []).push(fn); }
        }),
        localStorage: {
          getItem: k => storage.has(k) ? storage.get(k) : null,
          setItem: (k, v) => storage.set(k, String(v)),
          removeItem: k => storage.delete(k)
        },
        addEventListener: (type, fn) => { (winListeners[type] ||= []).push(fn); },
        WsShell: { companionContext: (routeKind = "home") => ({ routeKind, activity: "idle", landmarks: {}, events: [], rightColActive: false, drawerOpen: false }) },
        wsCompanionModalRows: [],
        requestAnimationFrame: requestFrame,
        cancelAnimationFrame: cancelFrame,
        performance: { now: () => now }
      },
      OffscreenCanvas: class {
        constructor(w, h) { this.width = w; this.height = h; }
        getContext() { return { canvas: this, clearRect() {}, drawImage() {}, save() {}, restore() {}, getImageData: () => ({ data: [] }) }; }
      },
      ResizeObserver: class { observe() {} disconnect() {} },
      MutationObserver: class { observe() {} disconnect() {} },
      performance: { now: () => now },
      wsT: k => k,
      requestAnimationFrame: requestFrame,
      cancelAnimationFrame: cancelFrame,
      fetch: async url => {
        if (url.startsWith("/api/companion/packs?")) {
          return { ok: true, json: async () => ({ resolvedAuto: { packId: activePackMode === "vrm" ? "vrm1" : "" }, packs: [
            { id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }
          ] }) };
        }
        if (url === "/api/companion/packs") {
          return { ok: true, json: async () => ({ packs: [
            { id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }
          ] }) };
        }
        if (url.includes("/vrm1/pack.json")) {
          return { ok: true, json: async () => ({ schema: "ws-companion-vrm/v1", id: "vrm1", model: "a.vrm" }) };
        }
        if (url.includes("/vrm1/assets/a.vrm")) {
          vrmAssetFetches++;
          return { ok: true, status: 200, arrayBuffer: async () => new Uint8Array([7, 8, 9]).buffer };
        }
        return { ok: true, blob: async () => url };
      },
      createImageBitmap: async () => ({ width: 128, height: 128, close() {} })
    });

    installDocumentFragments(context);
    let menuOptions;
    C.quickMenu = (...args) => { menuOptions = args[4]; return { rebuild() {}, measure() {}, place() {}, close() {} }; };
    C.vrmRuntimeLoader = async () => fakeThree.runtime;

    if (useFakeAdapter) {
      C.makeVrmAdapter = () => {
        const viewObj = {
          pose: "stand", gesture: null, expression: "idle", props: [],
          handAnchor: [120, 170], articulatedDrag: false, seat: 1, bounds: [0, 0, 1, 1],
          render() { fakeAdapterCalls.push("render"); }
        };
        return {
          renderer: "vrm", width: 240, height: 280,
          mount() { fakeAdapterCalls.push("mount"); return Promise.resolve(); },
          view(pose, gesture, expr) { fakeAdapterCalls.push(`view:${pose}:${expr}`); viewObj.pose = pose; viewObj.expression = expr; return viewObj; },
          prop() { fakeAdapterCalls.push("prop"); return { data: null, drawable: false, draw() {} }; },
          setGaze() { fakeAdapterCalls.push("setGaze"); },
          resize() { fakeAdapterCalls.push("resize"); },
          pause() { fakeAdapterCalls.push("pause"); },
          resume() { fakeAdapterCalls.push("resume"); },
          setPreset() {}, setWardrobe() {}, wardrobe() { return null; },
          dispose() { fakeAdapterCalls.push("dispose"); fakeAdapterDisposes.push(true); }
        };
      };
    }

    let resolveReady;
    let ready = new Promise(resolve => { resolveReady = resolve; });
    if (!useFakeAdapter) {
      const makeRig = C.makeVrmRig;
      C.makeVrmRig = (pack, opts) => makeRig(pack, { ...opts, onReady() { opts.onReady?.(); resolveReady(); } });
    }
    const stage = C.mount({ pack: "auto", preset: "" }, () => {});
    assert.equal(menuOptions.getActiveVrmPackId(), "");
    for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));

    if (!useFakeAdapter) await ready;

    const step = (dt = 40) => {
      now += dt;
      const batch = [...rafs.values()];
      rafs.clear();
      for (const fn of batch) fn(now);
    };
    // A shown slot's measured rect is read by the next scheduled frame.
    for (let i = 0; i < 3; i++) step();
    const initial = stage.debugState();
    assert.equal(initial.renderer, "vrm");
    assert.equal(menuOptions.getActiveVrmPackId(), "vrm1", "auto must resolve to the loaded concrete pack");
    assert.equal(initial.dock, "rail-slot");
    assert.equal(initial.vrmRailVisible, true);
    assert.equal(initial.hidden, false);
    assert.equal(slotEl.hidden, false);
    assert.equal(railEl.dataset.companionDock, "rail-slot");
    assert.equal(initial.size, 340);
    assert.equal(initial.vrmHeight, 240);
    assert.equal(initial.home.x, 182);
    assert.equal(initial.home.y, 960);
    assert.equal(initial.avoiding, false);

    // Expanding details.rws-unreg must NOT shrink --companion-slot or shift home.y.
    const slotVarBefore = railEl.style.getPropertyValue("--companion-slot");
    unregOpen = true;
    for (const fn of winListeners.resize || []) fn();
    step();
    assert.equal(railEl.style.getPropertyValue("--companion-slot"), slotVarBefore, "--companion-slot must remain invariant when details.rws-unreg opens");
    assert.equal(stage.debugState().home.y, 960);
    assert.equal(stage.debugState().vrmHeight, 240);
    unregOpen = false;

    // Rail resizing resizes the VRM slot.
    slotW = 360;
    for (const fn of winListeners.resize || []) fn();
    step();
    assert.equal(stage.debugState().size, 360);
    slotW = 340;
    for (const fn of winListeners.resize || []) fn();
    step();
    assert.equal(stage.debugState().size, 340);

    // Right-column hover does NOT slide the rail-docked VRM.
    stage.context({
      routeKind: "session", activity: "idle", sessionId: "s1", events: [],
      rightColActive: true, drawerOpen: false,
      landmarks: { "right-col": { x: 1250, y: 0, width: 350, height: 960 } }
    }, { left: 356, top: 0, width: 1324, height: 960 });
    step();
    assert.equal(stage.debugState().avoiding, false);
    assert.equal(stage.debugState().home.x, 182);

    // Narrow viewport (< 1600px) hides VRM, hides rail slot, and pauses WebGL rendering cleanly.
    vpW = 1440;
    vpH = 900;
    for (const fn of winListeners.resize || []) fn();
    step();
    assert.equal(stage.debugState().vrmRailVisible, false);
    assert.equal(stage.debugState().hidden, true);
    assert.equal(stage.debugState().dock, "hidden");
    assert.equal(slotEl.hidden, true);
    assert.equal(railEl.dataset.companionDock, undefined);
    assert.equal(stageLoop(), false, "narrow viewport must pause rAF loop");
    const rendersWhileNarrow = fakeThree.stats.renders;
    step();
    assert.equal(fakeThree.stats.renders, rendersWhileNarrow, "narrow viewport must render 0 frames");

    // Home docks the rail open at every width (data-home-rail), so below 1600px
    // the VRM stands in the rail slot there, and steps down again off Home.
    homeRail = true;
    for (const fn of winListeners.resize || []) fn();
    step();
    assert.equal(stage.debugState().vrmRailVisible, true, "Home's docked rail holds the VRM below 1600px");
    assert.equal(stage.debugState().dock, "rail-slot");
    assert.equal(slotEl.hidden, false);
    assert.equal(railEl.dataset.companionDock, "rail-slot");
    assert.equal(stageLoop(), true, "the docked VRM renders on Home");
    step();
    homeRail = false;
    for (const fn of winListeners.resize || []) fn();
    step();
    assert.equal(stage.debugState().vrmRailVisible, false);
    assert.equal(slotEl.hidden, true);
    assert.equal(stageLoop(), false, "leaving Home below 1600px pauses it again");

    // Widening back to >= 1600px resumes VRM in the left rail slot seamlessly.
    vpW = 1680;
    vpH = 960;
    for (const fn of winListeners.resize || []) fn();
    step();
    assert.equal(stage.debugState().vrmRailVisible, true);
    assert.equal(stage.debugState().hidden, false);
    assert.equal(stage.debugState().dock, "rail-slot");
    assert.equal(slotEl.hidden, false);
    assert.equal(stageLoop(), true, "widening to >= 1600px must resume rAF loop");
    step();

    // Directed VRM expression command succeeds using VRM vocabulary.
    assert.equal(stage.command({ sessionId: "s1", expression: "happy", ttl_ms: 2000 }), true);
    step();

    // Hidden visibility pauses adapter and cancels rAF; visible resumes.
    hidden = true;
    for (const fn of docListeners.visibilitychange || []) fn();
    assert.equal(stageLoop(), false, "hidden document must cancel rAF");
    hidden = false;
    for (const fn of docListeners.visibilitychange || []) fn();
    step();

    // Real VRM adapter: verify WebGL context loss & restore does NOT refetch .vrm from network.
    if (!useFakeAdapter) {
      assert.equal(vrmAssetFetches, 1);
      const rootNode = doc.body.children[0];
      const vrmCanvas = rootNode.all().find(el => el.className === "ws-companion-vrm-canvas");
      assert.ok(vrmCanvas, "VRM WebGL canvas must be mounted inside separate container");
      let prevented = false;
      vrmCanvas.dispatchEvent({ type: "webglcontextlost", preventDefault() { prevented = true; } });
      assert.equal(prevented, true);
      assert.equal(stage.debugState().vrm.contextLost, true);
      assert.equal(stageLoop(), false, "contextLost must pause the stage rAF loop");
      const rendersBefore = fakeThree.stats.renders;
      step();
      assert.equal(fakeThree.stats.renders, rendersBefore, "contextLost must not render");
      ready = new Promise(resolve => { resolveReady = resolve; });
      vrmCanvas.dispatchEvent({ type: "webglcontextrestored" });
      await ready;
      assert.equal(stage.debugState().vrm.contextLost, false);
      assert.equal(stageLoop(), true, "context restore must resume the stage rAF loop");
      assert.equal(fakeThree.stats.contextLossForced, 0, "context restore must not call forceContextLoss on restored canvas");
      assert.equal(vrmAssetFetches, 1, "context restore must reuse cached ArrayBuffer with 0 network refetches");
      assert.ok(fakeThree.stats.renders > rendersBefore, "context restore must resume rendering");
    }

    // Switching VRM -> empty-state (no active VRM pack) disposes WebGL resources and preserves ws.companion.vrmHeight.
    storage.set("ws.companion.vrmHeight", "260");
    activePackMode = "none";
    stage.apply({ pack: "", preset: "" });
    for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
    assert.equal(stage.debugState().renderer, "none");
    assert.equal(menuOptions.getActiveVrmPackId(), "", "cleared stage cannot deeplink a stale pack");
    assert.equal(slotEl.hidden, true);
    assert.equal(storage.get("ws.companion.vrmHeight"), "260", "switching VRM -> empty-state preserves user's VRM height preference");

    if (useFakeAdapter) {
      for (const expected of ["mount", "view:stand:idle", "prop", "setGaze", "resize", "pause", "resume", "dispose"]) {
        assert.ok(fakeAdapterCalls.includes(expected), `fake adapter missing expected call ${expected}`);
      }
      assert.equal(fakeAdapterDisposes.length, 1);
    } else {
      assert.ok(fakeThree.stats.renderersDisposed >= 1, "switching VRM -> empty-state must call renderer.dispose()");
      assert.ok(fakeThree.stats.contextLossForced >= 1, "switching VRM -> empty-state must call forceContextLoss()");
      assert.ok(fakeThree.stats.deepDisposed >= 1, "switching VRM -> empty-state must deepDispose VRM scene");
    }

    stage.dispose();
  }

  await runStageScenario(true);
  await runStageScenario(false);
});

test("companion settings section renders clean empty-state when companion_pack is empty and never renders 2D wardrobe controls", async () => {
  const doc = {
    documentElement: { hasAttribute: () => true },
    createElement: tag => makeFakeElement(tag, doc),
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    querySelector: () => null,
    addEventListener() {}
  };
  const win = { innerWidth: 1200, innerHeight: 800, addEventListener() {} };
  let catalogPacks = { resolvedAuto: { packId: "" }, packs: [] };
  const ctx = vm.createContext({
    window: win, document: doc, URL, URLSearchParams,
    Option: class { constructor(text, value, _ds, sel) { this.tagName = "OPTION"; this.textContent = text; this.value = value; this.selected = sel; } },
    fetch: async url => {
      if (url === "/api/companion/packs") return { ok: true, status: 200, json: async () => catalogPacks };
      return { ok: true, status: 200, json: async () => ({}) };
    }
  });
  for (const file of [
    "dashboard-companion-scenes.js", "dashboard-settings-companion.js",
    "dashboard-vrm-discovery.js",
    "dashboard-settings-companion-packs.js",
    "dashboard-settings-companion-sources.js",
    "dashboard-settings-companion-soul.js",
    "dashboard-settings-companion-memory-queue.js"
  ]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", file), "utf8"), ctx);
  }

  const catalog = JSON.parse(fs.readFileSync(path.join(__dirname, "assets", "dashboard-settings-catalog.json"), "utf8"));
  const specs = new Map(catalog.map(s => [s.key, s]));
  let activePack = "";
  const makeEntries = () => catalog
    .filter(s => s.section === "companion" && (!s.surface || s.surface === "settings"))
    .map(s => ({
      key: s.key,
      value: s.key === "dashboard.companion_pack" ? activePack : (s.key === "dashboard.companion_enabled" ? true : (s.key === "dashboard.companion_director" ? "rules" : "")),
      default: "",
      editable: true
    }));

  const el = (tag, cls, text) => {
    const node = makeFakeElement(tag, doc);
    if (cls) node.className = cls;
    if (text !== undefined && text !== "") node.textContent = String(text);
    if (tag === "select") node.add = opt => node.children.push(opt);
    return node;
  };
  const append = (parent, ...kids) => { parent.append(...kids.filter(Boolean)); return parent; };
  const button = (cls, text, onClick) => {
    const btn = el("button", cls, text);
    if (onClick) btn.addEventListener("click", onClick);
    return btn;
  };
  const renderOpts = () => ({
    section: "companion_avatars",
    entries: makeEntries(),
    scope: "global",
    filter: "all",
    searchTerm: "",
    tr: k => k,
    el, append, button,
    svgIcon: () => el("svg"),
    specFor: k => specs.get(k),
    selected: e => e.value,
    editable: () => true,
    matches: () => true,
    renderRow: e => { const r = el("article", "krow"); r.dataset.configKey = e.key; return r; },
    renderKeyProvenance: () => ({ node: el("span"), drawer: null }),
    submitConfig: async (e, _a, v) => { if (e.key === "dashboard.companion_pack") activePack = v; return true; },
    rerender() {},
    notifyPacksChanged() {},
    notifyStageAction() {}
  });

  // Empty catalog (companion_pack == ""): shows clean empty-state card and VRM upload dropzone, zero 2D wardrobe controls.
  win.WsSettingsCompanion.render(renderOpts());
  await new Promise(r => setImmediate(r));
  const emptyPanel = win.WsSettingsCompanion.render(renderOpts());
  assert.ok(emptyPanel.all().some(n => n.dataset && n.dataset.companionEmptyState === "1"),
    "empty catalog must render clean data-companion-empty-state guidance");
  assert.ok(emptyPanel.all().some(n => n.dataset && n.dataset.companionVrmDropzone === "1"),
    "empty catalog must keep VRM upload dropzone accessible");
  assert.equal(emptyPanel.all().some(n => n.dataset && n.dataset.companionWardrobeGrid === "1"), false,
    "2D wardrobe grid must never render");
  assert.equal(emptyPanel.all().some(n => n.dataset && n.dataset.companionWardrobeVrmNote === "1"), false,
    "2D wardrobe note must never render");
});

test("VRM adapter recovers from webglcontextlost during initial .vrm fetch and gates Phase 2 .vrma playback", async () => {
  const doc = {
    createElement: tag => makeFakeElement(tag, doc),
    addEventListener() {}
  };
  let resolveFetch = null, fetchEntered;
  const fetching = new Promise(resolve => { fetchEntered = resolve; });
  let resolveReady;
  const ready = new Promise(resolve => { resolveReady = resolve; });
  let fetchCalls = [];
  const fakeThree = makeFakeVrmRuntime("1");
  const { C } = loadCompanion({
    document: doc,
    window: { innerWidth: 1200, innerHeight: 800, devicePixelRatio: 1, addEventListener() {} },
    fetch: url => {
      fetchCalls.push(url);
      return new Promise(resolve => {
        fetchEntered();
        resolveFetch = () => resolve({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer });
      });
    }
  });
  C.vrmRuntimeLoader = async () => fakeThree.runtime;

  let lostCount = 0, restoredCount = 0, readyCount = 0;
  const pack = {
    id: "vrm-midload", rev: "r1", renderer: "vrm", modelFile: "avatar.vrm",
    manifest: {}, expressionMap: {}, animations: { wave: "wave.vrma" }
  };
  const rig = C.makeVrmRig(pack, {
    onContextLost: () => { lostCount++; },
    onContextRestored: () => { restoredCount++; },
    onReady: () => { readyCount++; resolveReady(); }
  });
  const container = makeFakeElement("div", doc);
  const mountPromise = rig.mount(container, { width: 240, height: 280, dpr: 1 });
  await fetching;
  assert.equal(fetchCalls.length, 1, "initial .vrm fetch should be in flight");

  // Lose and restore WebGL context BEFORE the .vrm fetch completes.
  const canvas = container.all().find(el => el.className === "ws-companion-vrm-canvas");
  const overlay = container.all().find(el => el.className === "ws-companion-vrm-overlay");
  canvas.dispatchEvent({ type: "webglcontextlost", preventDefault() {} });
  assert.equal(lostCount, 1);
  assert.equal(rig.isContextLost(), true);
  assert.equal(overlay.hidden, false);

  canvas.dispatchEvent({ type: "webglcontextrestored" });
  assert.equal(restoredCount, 1);
  assert.equal(rig.isContextLost(), false);
  assert.equal(overlay.hidden, true);

  resolveFetch();
  await mountPromise;
  await ready;

  assert.equal(rig.debugState().loaded, true, "rig must finish loading after mid-fetch context restore");
  assert.equal(rig.debugState().modelFetchCount, 1, "in-flight fetch must be reused without refetching");
  assert.equal(readyCount, 1, "single parse should fire onReady once without duplicate mounts");
  assert.ok(fakeThree.stats.renders >= 1);

  // stand does not fetch wave.vrma.
  const vStand = rig.view("stand", null, "idle", []);
  vStand.render(0.5, { x: 0, y: 0 }, null, {});
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.equal(fetchCalls.some(u => u.includes("wave.vrma")), false);
  rig.dispose();
});

test("THREE.Box3 bust framing includes tall hair/ears with headroom, and gesture registry extension seam works", async () => {
  const { pathToFileURL } = require("node:url");
  const rt = await import(pathToFileURL(path.join(__dirname, "assets", "companion-vrm-runtime.mjs")).href);
  const { THREE } = rt;

  // Build a minimal real-Three.js VRM scene with tall hair/ears extending +0.48m above head bone.
  function makeTallHairVrm(metaVersion) {
    const root = new THREE.Group();
    const is0 = metaVersion === "0";
    if (is0) root.rotation.y = Math.PI;
    const bones = new Map();
    const addBone = (name, parent, x, y, z) => {
      const n = new THREE.Object3D();
      n.name = name;
      n.position.set(x, y, z);
      parent.add(n);
      bones.set(name, n);
      return n;
    };
    const hips = addBone("hips", root, 0, 0.88, 0);
    const spine = addBone("spine", hips, 0, 0.10, 0);
    const chest = addBone("chest", spine, 0, 0.14, 0);
    const upperChest = addBone("upperChest", chest, 0, 0.10, 0);
    const neck = addBone("neck", upperChest, 0, 0.10, 0);
    const head = addBone("head", neck, 0, 0.08, 0); // world y = 1.40
    const lSign = is0 ? -1 : 1;
    addBone("leftShoulder", upperChest, lSign * 0.06, 0.04, 0);
    const lU = addBone("leftUpperArm", upperChest, lSign * 0.16, 0.04, 0);
    const lL = addBone("leftLowerArm", lU, lSign * 0.22, 0, 0);
    addBone("leftHand", lL, lSign * 0.20, 0, 0);
    addBone("rightShoulder", upperChest, -lSign * 0.06, 0.04, 0);
    const rU = addBone("rightUpperArm", upperChest, -lSign * 0.16, 0.04, 0);
    const rL = addBone("rightLowerArm", rU, -lSign * 0.22, 0, 0);
    addBone("rightHand", rL, -lSign * 0.20, 0, 0);

    // Tall hair / ornament mesh peaking at head.y + 0.48 = 1.88m.
    const hairGeo = new THREE.BoxGeometry(0.26, 0.48, 0.24);
    const hairMesh = new THREE.Mesh(hairGeo, new THREE.MeshBasicMaterial());
    hairMesh.position.set(0, 0.24, 0); // top at +0.48 above head bone
    head.add(hairMesh);
    root.updateMatrixWorld(true);

    const vals = new Map();
    const presets = { neutral: {}, blink: {}, happy: {}, sad: {}, angry: {}, relaxed: {}, surprised: {} };
    return {
      meta: { metaVersion },
      scene: root,
      bones,
      humanoid: { update() {}, getNormalizedBoneNode: name => bones.get(name) || null },
      expressionManager: {
        update() {},
        presetExpressionMap: presets,
        customExpressionMap: {},
        expressions: Object.keys(presets).map(expressionName => ({ expressionName })),
        setValue: (k, v) => vals.set(k, v)
      },
      lookAt: { target: null, update() {} },
      update() { root.updateMatrixWorld(true); }
    };
  }

  let capturedCamera = null;
  class StubRenderer {
    constructor() { this.shadowMap = { enabled: true }; this.info = { render: { calls: 1, triangles: 12 } }; }
    setClearColor() {}
    setPixelRatio() {}
    setSize() {}
    render(_scene, cam) { capturedCamera = cam; }
    dispose() {}
    forceContextLoss() {}
  }

  const vrm1 = makeTallHairVrm("1");
  const stubRuntime = {
    THREE: { ...THREE, WebGLRenderer: StubRenderer },
    GLTFLoader: class {
      register() {}
      async parseAsync() { return { scene: vrm1.scene, userData: { vrm: vrm1 } }; }
    },
    VRMLoaderPlugin: class {},
    VRMAnimationLoaderPlugin: class {},
    VRMUtils: { removeUnnecessaryVertices() {}, combineSkeletons() {}, rotateVRM0() {}, deepDispose() {} },
    createVRMAnimationClip: () => ({})
  };

  const doc = { createElement: tag => makeFakeElement(tag, doc), addEventListener() {} };
  const { C } = loadCompanion({
    document: doc,
    window: { innerWidth: 1200, innerHeight: 800, devicePixelRatio: 1, addEventListener() {} },
    fetch: async () => ({ ok: true, status: 200, arrayBuffer: async () => new Uint8Array([1, 2, 3, 4]).buffer })
  });
  C.vrmRuntimeLoader = async () => stubRuntime;

  const pack = { id: "vrm-tall", rev: "r1", renderer: "vrm", modelFile: "avatar.vrm", manifest: {}, expressionMap: {}, animations: {} };
  const rig = C.makeVrmRig(pack);
  await rig.mount(makeFakeElement("div", doc), { width: 240, height: 280, dpr: 1 });

  const st = rig.debugState();
  assert.equal(st.framing.usedBox3, true, "autoFrameBust must use THREE.Box3 on posed meshes");
  assert.ok(st.framing.topY >= 1.87, `expected topY >= 1.87 to include tall hair (got ${st.framing.topY})`);
  assert.ok(capturedCamera, "camera must be used in render");
  capturedCamera.updateMatrixWorld(true);

  // Project the front-most top vertex of the tall hair into NDC and verify comfortable headroom.
  const hairTopFront = new THREE.Vector3(0, 1.88, 0.12).project(capturedCamera);
  assert.ok(hairTopFront.y < 0.85, `tall hair top projected too close to/past top edge (ndcY=${hairTopFront.y.toFixed(3)})`);
  assert.ok(hairTopFront.y > 0.25, `tall hair top projected too low (ndcY=${hairTopFront.y.toFixed(3)})`);

  // Verify relaxed lowered-arm stand pose (never T-pose).
  assert.ok(vrm1.bones.get("leftUpperArm").rotation.z < -1.1, "leftUpperArm must be lowered naturally");
  assert.ok(vrm1.bones.get("rightUpperArm").rotation.z > 1.1, "rightUpperArm must be lowered naturally");

  // Verify clean gesture extension seam: registerVrmGesture -> resolve -> update -> unregister.
  let gestureCalls = 0;
  assert.equal(C.registerVrmGesture("custom_nod", ctx => {
    gestureCalls++;
    ctx.setBoneEuler("head", 0.22, 0, 0);
  }), true);
  assert.ok(Object.hasOwn(C.vrmVocabulary(pack).gestures, "custom_nod"));
  const res = C.resolveVrmScenario("test", { pose: "stand", gesture: "custom_nod", expression: "happy" }, pack);
  assert.equal(res.mode, "full");
  assert.equal(res.gesture, "custom_nod");
  const v = rig.view("stand", "custom_nod", "happy", []);
  v.render(0.5, { x: 0, y: 0 }, null, { progress: 0.5 });
  assert.equal(gestureCalls, 1, "registered custom VRM gesture handler must be invoked on render");
  assert.equal(C.unregisterVrmGesture("custom_nod"), true);
  assert.equal(Object.hasOwn(C.vrmVocabulary(pack).gestures, "custom_nod"), false);

  rig.dispose();
});
