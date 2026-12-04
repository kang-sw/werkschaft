const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function makeFakeElement(tag, doc) {
  const el = {
    tagName: tag.toUpperCase(),
    className: "",
    id: "",
    title: "",
    textContent: "",
    value: "",
    type: "",
    rows: 1,
    scrollHeight: 28,
    scrollTop: 0,
    clientHeight: 300,
    disabled: false,
    hidden: false,
    open: false,
    tabIndex: 0,
    width: 0,
    height: 0,
    offsetWidth: 160,
    offsetHeight: 32,
    children: [],
    dataset: {},
    attrs: {},
    listeners: {},
    classList: {
      add(...names) {
        const cur = new Set(el.className.split(/\s+/).filter(Boolean));
        names.forEach(n => n && cur.add(n));
        el.className = [...cur].join(" ");
      },
      remove(...names) {
        const cur = new Set(el.className.split(/\s+/).filter(Boolean));
        names.forEach(n => cur.delete(n));
        el.className = [...cur].join(" ");
      },
      contains(n) { return el.className.split(/\s+/).includes(n); }
    },
    ownerDocument: doc,
    style: {
      setProperty(k, v) { this[k] = v; },
      getPropertyValue(k) { return this[k] || ""; },
      removeProperty(k) { delete this[k]; }
    },
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k.startsWith("data-")) {
        const key = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        this.dataset[key] = String(v);
      }
    },
    getAttribute(k) { return this.attrs[k] ?? null; },
    hasAttribute(k) { return Object.hasOwn(this.attrs, k); },
    removeAttribute(k) {
      delete this.attrs[k];
      if (k.startsWith("data-")) {
        const key = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        delete this.dataset[key];
      }
    },
    addEventListener(type, fn, opts) {
      (this.listeners[type] ||= []).push(fn);
      if (opts && opts.signal) {
        opts.signal.addEventListener("abort", () => {
          this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn);
        });
      }
    },
    dispatchEvent(event) {
      for (const fn of [...(this.listeners[event.type] || [])]) fn(event);
    },
    append(...items) { this.children.push(...items); },
    prepend(...items) { this.children.unshift(...items); },
    insertBefore(item) { this.children.push(item); },
    replaceChildren(...items) { this.children = [...items]; },
    remove() { this.removed = true; },
    setPointerCapture() {},
    getContext(kind) {
      if (kind !== "2d") return null;
      return {
        canvas: this,
        clearRect() {},
        drawImage() {},
        setTransform() {},
        save() {},
        restore() {},
        translate() {},
        rotate() {},
        beginPath() {},
        closePath() {},
        moveTo() {},
        lineTo() {},
        arc() {},
        ellipse() {},
        quadraticCurveTo() {},
        stroke() {},
        fill() {},
        fillText() {},
        measureText: txt => ({ width: String(txt || "").length * 7 }),
        getImageData: () => ({ data: [] })
      };
    },
    getBoundingClientRect() {
      return { left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 };
    },
    all() {
      return this.children.flatMap(child => [child, ...(child && typeof child.all === "function" ? child.all() : [])]);
    },
    contains(other) { return other === this || this.all().includes(other); },
    querySelector(sel) {
      if (sel.startsWith("#")) return this.all().find(n => n.id === sel.slice(1)) || null;
      if (sel.startsWith(".")) return this.all().find(n => (n.className || "").split(/\s+/).includes(sel.slice(1))) || null;
      return null;
    },
    querySelectorAll() { return []; },
    focus() { this.focused = true; }
  };
  return el;
}

function loadCompanionWithMessenger(globals = {}) {
  const win = {
    innerWidth: 1680,
    innerHeight: 960,
    devicePixelRatio: 2,
    addEventListener() {},
    ...(globals.window || {})
  };
  require("./testdata/appearance-bootstrap.cjs")(win);
  const context = vm.createContext({
    window: win,
    URLSearchParams,
    AbortController,
    setTimeout,
    clearTimeout,
    performance: { now: () => 0 },
    ...globals,
    window: win
  });
  // Keep globalThis aliases consistent with browser window.
  context.globalThis = context;
  for (const name of ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-avatar", "vrm", "messenger-host", "stage-signals", "stage-geometry", "stage-layout", "stage", "messenger-md", "messenger-control", "messenger"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8"), context);
  }
  return { C: context.window.WsCompanion, M: context.window.WsCompanionMessenger, context };
}

// Feeds a co-lead exprOverlay into a real VrmExpressionController and returns the settled expression values.
function settleOverlay(C, overlay, presets = ["neutral", "blink", "blinkLeft", "happy", "surprised", "relaxed"]) {
  const vals = new Map();
  const vrm = {
    meta: { metaVersion: "1" },
    expressionManager: {
      presetExpressionMap: Object.fromEntries(presets.map(p => [p, {}])),
      customExpressionMap: {},
      expressions: presets.map(expressionName => ({ expressionName })),
      setValue: (k, v) => vals.set(k, v)
    }
  };
  const ctrl = new C.VrmExpressionController();
  ctrl.attach(vrm);
  ctrl.setCoLeadOverlay(overlay);
  for (let i = 0; i < 40; i++) ctrl.update(0.05);
  return vals;
}

test("co-lead action overlays reach full 1.0 through VrmExpressionController", () => {
  const { C } = loadCompanionWithMessenger();
  const stepArgs = { dt: 0.05, elapsed: 1.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false };

  let co = C.createVrmCoLead({});
  co.triggerKnock({ nowMs: 1000, sleepy: false });
  let st = co.step(stepArgs);
  assert.equal(st.mode, "knock-startle");
  assert.equal(settleOverlay(C, st.exprOverlay).get("surprised"), 0);
  assert.equal(settleOverlay(C, st.exprOverlay).get("relaxed"), 0);
  for (let i = 1; i <= 20; i++) st = co.step({ ...stepArgs, elapsed: 1.05 + i * 0.05 });
  const smile = settleOverlay(C, st.exprOverlay);
  assert.equal(smile.get("relaxed"), 1);
  assert.equal(smile.get("happy"), 0);
  assert.equal(smile.get("surprised"), 0);
  assert.equal(smile.get("blink"), 0);
  const fallback = settleOverlay(C, st.exprOverlay, ["happy", "blink"]);
  assert.equal(fallback.get("happy"), 0.65);
  assert.equal(fallback.get("blink"), 0);

  co = C.createVrmCoLead({});
  co.setCoLeadBeat("sleepy");
  co.triggerKnock({ nowMs: 7000, sleepy: true });
  st = co.step(stepArgs);
  assert.equal(st.mode, "wakeup-jolt");
  assert.equal(settleOverlay(C, st.exprOverlay).get("surprised"), 1.0, "wakeup-jolt surprised");

  co = C.createVrmCoLead({});
  co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 0, phoneFaceDown: false });
  co.triggerGesture("phone_merong_facedown");
  st = co.step(stepArgs);
  assert.equal(st.mode, "phone-facedown-merong");
  const vals = settleOverlay(C, st.exprOverlay);
  assert.equal(vals.get("blinkLeft"), 1.0, "phone-facedown-merong wink");
  assert.ok(vals.get("happy") < 1.0, "merong smile stays subtle");
});

test("knock eye-smile uses the eye-only morph without overlapping blink or opening the mouth", () => {
  const { C } = loadCompanionWithMessenger();
  const face = { morphTargetDictionary: { Fcl_EYE_Joy: 0 }, morphTargetInfluences: [0] };
  const ctrl = new C.VrmExpressionController();
  const weights = new Map();
  ctrl.attach({
    scene: { traverse: visit => visit(face) },
    expressionManager: {
      expressions: ["happy", "relaxed", "blink", "surprised"].map(expressionName => ({ expressionName })),
      setValue: (name, weight) => weights.set(name, weight)
    }
  });

  ctrl.setCoLeadOverlay({ mode: "knock-startle", eyeSmile: 1, autoBlink: 1 });
  for (let i = 0; i < 40; i++) {
    ctrl.update(0.016);
    ctrl.applyEyeSmile();
  }
  assert.equal(face.morphTargetInfluences[0], 1);
  assert.ok(weights.get("relaxed") > 0 && weights.get("relaxed") <= 0.15);
  for (const key of ["blink", "happy", "surprised"]) assert.equal(weights.get(key), 0);

  ctrl.setCoLeadOverlay({ mode: "knock-startle", eyeSmile: NaN });
  ctrl.update(0.016);
  assert.ok([...weights.values()].every(Number.isFinite));
  assert.equal(face.morphTargetInfluences[0], 0, "an invalid eye-smile weight clears the previous morph");
  face.morphTargetInfluences[0] = 0.2;
  ctrl.applyEyeSmile();
  assert.equal(face.morphTargetInfluences[0], 0.2, "another expression can own the morph after the smile");
});

test("Step 4 Phase 1: cosmetic glass knock transitions (awake glance, 3+ rapid annoyed_tap, sleepy wakeup_jolt)", () => {
  const { C } = loadCompanionWithMessenger();
  const co = C.createVrmCoLead({});

  // 1. Single knock while awake -> knock_startle.
  const k1 = co.triggerKnock({ nowMs: 1000, sleepy: false });
  assert.equal(k1.kind, "knock_startle");
  assert.equal(k1.wokeFromSleepy, false);
  const st1 = co.step({ dt: 0.05, elapsed: 1.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(st1.mode, "knock-startle");
  assert.equal(st1.actionFxKind, "");
  assert.equal(st1.exprOverlay.eyeSmile, 0);
  assert.equal(st1.exprOverlay.surprised, undefined);

  // 2. Two more rapid knocks within 4s window -> 3rd triggers playful annoyed_tap.
  const k2 = co.triggerKnock({ nowMs: 1400, sleepy: false });
  assert.equal(k2.kind, "knock_startle");
  const k3 = co.triggerKnock({ nowMs: 1800, sleepy: false });
  assert.equal(k3.kind, "annoyed_tap");
  assert.equal(k3.wokeFromSleepy, false);
  const st3 = co.step({ dt: 0.05, elapsed: 1.85, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(st3.mode, "annoyed-tap");
  assert.equal(st3.actionFxKind, "annoyed-tap");
  assert.ok(st3.exprOverlay && st3.exprOverlay.angry > 0.5);

  // 3. Sleepy knock -> crisp wakeup_jolt & clears sleepy weight.
  co.setCoLeadBeat("sleepy");
  const kSleep = co.triggerKnock({ nowMs: 7000, sleepy: true });
  assert.equal(kSleep.kind, "wakeup_jolt");
  assert.equal(kSleep.wokeFromSleepy, true);
  assert.equal(co.getCoLeadState().overrideBeat, "auto", "wakeup knock must exit sleepy beat");
  const stWake = co.step({ dt: 0.05, elapsed: 7.05, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(stWake.mode, "wakeup-jolt");
  assert.equal(stWake.actionFxKind, "wakeup-jolt");
  assert.ok(stWake.exprOverlay && stWake.exprOverlay.surprised === 1.0);

  // The awake knock uses the DOM ripple alone.
  let fills = 0, strokes = 0, texts = 0;
  const fakeCtx = {
    save() {}, restore() {}, translate() {}, rotate() {}, beginPath() {}, closePath() {},
    moveTo() {}, lineTo() {}, arc() {}, quadraticCurveTo() {},
    fill() { fills++; },
    stroke() { strokes++; },
    fillText() { texts++; },
    measureText: txt => ({ width: String(txt || "").length * 7 })
  };
  const viewport = { width: 340, height: 240, headX: 170, headY: 96, headRadius: 42, crownY: 42, alpha: 1, time: 0.5 };
  C.vrmDizzyFx.drawActionFx(fakeCtx, { ...viewport, kind: "knock-startle" });
  assert.equal(fills + strokes + texts, 0);
  for (const kind of ["wakeup-jolt", "annoyed-tap", "phone-buzz", "phone-facedown-merong"]) {
    const before = fills + strokes + texts;
    C.vrmDizzyFx.drawActionFx(fakeCtx, { ...viewport, kind });
    assert.ok(fills + strokes + texts > before, `drawActionFx(${kind}) must draw visible vector & badge FX`);
  }
  co.dispose();
});

test("Step 4 Phase 1: 3D desk smartphone posture choreography (buzz -> pickup -> typing -> normal putdown & facedown_merong)", () => {
  const { C } = loadCompanionWithMessenger();
  const co = C.createVrmCoLead({});

  // Initial desk state.
  assert.equal(co.getCoLeadState().phonePose, "desk");
  assert.equal(co.getCoLeadState().phoneFaceDown, false);

  // 1. Incoming user message -> phone_buzz.
  co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 1, phoneFaceDown: false });
  let t = 0.05;
  let out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(out.phonePose, "buzz");
  assert.equal(out.actionFxKind, "phone-buzz");
  assert.ok(co.getCoLeadState().phoneScreenGlow > 0.25, "buzzing phone screen must brighten");

  // 2. Companion picks up phone -> phone_active / held posture.
  co.setPhoneState({ state: "phone_active", posture: "phone", unreadAgent: 0, phoneFaceDown: false });
  for (let i = 0; i < 16; i++) {
    t += 0.05;
    out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(out.phonePose, "held");
  assert.equal(out.phoneFaceDown, false);
  // Phase 2 palm grip: elbow stays tucked at the side while the forearm folds up
  // and twists so the palm (phone screen) faces the face at upper-chest height.
  assert.ok(out.boneTargets.leftUpperArm[1] > 0.4, `phone-side upper arm should swing the elbow in (got y=${out.boneTargets.leftUpperArm[1]})`);
  assert.ok(out.boneTargets.leftLowerArm[1] < -1.6, `phone-side forearm should fold up toward the chest (got y=${out.boneTargets.leftLowerArm[1]})`);
  assert.ok(out.boneTargets.leftLowerArm[0] > 0.9, `phone-side forearm should twist the palm toward the face (got x=${out.boneTargets.leftLowerArm[0]})`);

  // 3. Normal putdown -> returns smoothly to desk face-up.
  co.setPhoneState({ state: "laptop_ambient", posture: "laptop", unreadAgent: 0, phoneFaceDown: false });
  for (let i = 0; i < 24; i++) {
    t += 0.05;
    out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(out.phonePose, "desk");
  assert.equal(out.phoneFaceDown, false);

  // 4. Cheeky facedown_merong putdown -> wink/merong overlay + phoneFaceDown persisted!
  co.triggerGesture("phone_merong_facedown");
  t += 0.05;
  out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  assert.equal(out.mode, "phone-facedown-merong");
  assert.equal(out.actionFxKind, "phone-facedown-merong");
  assert.ok(out.exprOverlay && out.exprOverlay.wink === 1.0 && out.exprOverlay.merong > 0.8);
  for (let i = 0; i < 40; i++) {
    t += 0.05;
    out = co.step({ dt: 0.05, elapsed: t, expression: "idle", rawPose: "stand", gazeX: 0, gazeY: 0, hover: false });
  }
  assert.equal(out.phoneFaceDown, true, "facedown_merong must leave smartphone face-down on desk");
  assert.equal(out.phonePose, "facedown");
  co.dispose();
});

test("Step 4 Phase 1: a VRM body click knocks and toggles the messenger; unread rides the laptop pop and narrow entry", async () => {
  let now = 0, raf = null, rafId = 0;
  const docListeners = {}, winListeners = {};
  const doc = {
    hidden: false,
    documentElement: { dataset: { rid: "s1" }, classList: { contains: () => false }, hasAttribute: () => true },
    body: null,
    getElementById: id => id === "rail" ? railEl : null,
    createElement: tag => makeFakeElement(tag, doc),
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    addEventListener: (type, fn) => { (docListeners[type] ||= []).push(fn); }
  };
  doc.body = makeFakeElement("body", doc);
  const slotEl = makeFakeElement("div", doc);
  slotEl.id = "rail-companion-slot";
  slotEl.hidden = true;
  slotEl.getBoundingClientRect = () => slotEl.hidden
    ? { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }
    : { left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 };
  const railEl = makeFakeElement("aside", doc);
  railEl.id = "rail";
  railEl.getBoundingClientRect = () => ({ left: 12, top: 12, right: 352, bottom: 960, width: 340, height: 948 });
  railEl.querySelector = sel => sel === "#rail-companion-slot" ? slotEl : null;
  railEl.querySelectorAll = sel => sel.includes("#rail-companion-slot") ? [slotEl] : [];

  const knockCalls = [];
  const knockPosts = [];
  const phoneCalls = [];
  const { C, M } = loadCompanionWithMessenger({
    document: doc,
    getComputedStyle: () => ({ visibility: "visible", display: "flex" }),
    window: {
      innerWidth: 1680,
      innerHeight: 960,
      devicePixelRatio: 2,
      matchMedia: () => ({ matches: true, addEventListener() {} }),
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      addEventListener: (type, fn) => { (winListeners[type] ||= []).push(fn); },
      WsShell: { companionContext: () => ({ routeKind: "home", activity: "idle", landmarks: {}, events: [], rightColActive: false, drawerOpen: false }) },
      wsCompanionModalRows: []
    },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    performance: { now: () => now },
    wsT: k => k,
    requestAnimationFrame: fn => { raf = fn; return ++rafId; },
    cancelAnimationFrame: () => { raf = null; },
    fetch: async (url, opts) => {
      if (url === "/api/companion/knock") {
        knockPosts.push(JSON.parse(opts.body));
        return { ok: true, status: 200, json: async () => ({ ok: true }) };
      }
      if (url.startsWith("/api/companion/packs?")) {
        return { ok: true, json: async () => ({ resolvedAuto: { packId: "vrm1" }, packs: [{ id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }] }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, json: async () => ({ packs: [{ id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }] }) };
      }
      if (url.includes("/vrm1/pack.json")) {
        return { ok: true, json: async () => ({ schema: "ws-companion-vrm/v1", id: "vrm1", model: "a.vrm" }) };
      }
      if (url === "/api/companion/phone/thread" || url === "/api/companion/phone/mark-read") {
        return { ok: true, json: async () => ({ seq: 1, state: "laptop_ambient", posture: "laptop", messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [] }) };
      }
      return { ok: true, json: async () => ({}) };
    }
  });

  C.quickMenu = () => ({ rebuild() {}, measure() {}, place() {}, close() {} });
  C.makeVrmAdapter = () => {
    const viewObj = {
      pose: "stand", gesture: null, expression: "idle", props: [],
      handAnchor: [120, 170], articulatedDrag: false, seat: 1, bounds: [0, 0, 1, 1],
      render() {}
    };
    return {
      renderer: "vrm", width: 340, height: 240,
      mount() { return Promise.resolve(); },
      view() { return viewObj; },
      prop() { return { data: null, drawable: false, draw() {} }; },
      setGaze() {}, resize() {}, pause() {}, resume() {},
      setPreset() {}, setWardrobe() {}, wardrobe() { return null; },
      getCharacterBounds() { return { x: 90, y: 30, width: 160, height: 200 }; },
      getCoLeadState() { return { mode: "typing", sleepyWeight: 0 }; },
      triggerKnock(opts) { knockCalls.push(opts); return { kind: "knock_startle", count: knockCalls.length, wokeFromSleepy: false }; },
      setPhoneState(snap) { phoneCalls.push(snap); },
      dispose() {}
    };
  };

  const stage = C.mount({ pack: "vrm1", preset: "" }, () => {}, () => {});
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  if (raf) { now += 40; raf(now); }

  const companionRoot = doc.body.children.find(el => el.className === "ws-companion");
  assert.ok(companionRoot, "companion stage root mounted in document.body");
  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  assert.ok(popup, "messenger popup mounted directly under document.body");
  const characterBtn = companionRoot.all().find(el => el.className === "ws-companion-character");
  const dockEl = companionRoot.children.find(el => el.className === "ws-companion-dock");
  // The dock carries no unread badge any more; the laptop-side pop does.
  assert.equal(dockEl?.children.some(el => el.className === "ws-companion-unread"), false, "the dock badge is gone");
  const unreadPop = companionRoot.all().find(el => el.className === "ws-companion-unread-pop");
  const unreadNum = unreadPop?.all().find(el => el.className === "ws-companion-unread-pop-num");
  // The messenger entry is its own body child (dashboard-companion-messenger-host.js).
  const narrowBtn = doc.body.all().find(el => el.id === "companion-narrow-entry");
  const knockLayer = companionRoot.all().find(el => el.className === "ws-companion-knock-fx");
  assert.ok(characterBtn && dockEl && unreadPop && unreadNum && narrowBtn && knockLayer);
  assert.equal(companionRoot.all().some(el => el.id === "companion-chat-btn"), false, "the dock chat button is gone");
  assert.equal(characterBtn.getAttribute("aria-haspopup"), "dialog");
  assert.equal(characterBtn.getAttribute("aria-controls"), "companion-messenger");
  assert.equal(characterBtn.getAttribute("aria-expanded"), "false");

  // A body click knocks the glass AND opens the messenger.
  assert.equal(M.isOpen(), false);
  characterBtn.dispatchEvent({ type: "click", clientX: 180, clientY: 820 });
  assert.equal(knockCalls.length, 1, "body click must trigger the cosmetic knock");
  assert.equal(knockPosts.length, 1, "body click must POST /api/companion/knock");
  assert.equal(M.isOpen(), true, "body click must open the messenger");
  assert.equal(characterBtn.getAttribute("aria-expanded"), "true");
  assert.equal(narrowBtn.getAttribute("aria-expanded"), "true");
  assert.ok(knockLayer.all().some(el => el.className.includes("ws-knock-ring")), "knock must spawn glass ripple rings");
  assert.ok(knockLayer.all().some(el => el.className === "ws-knock-word"), "knock must spawn soundless cue label");

  // The closing click knocks too.
  characterBtn.dispatchEvent({ type: "click", clientX: 180, clientY: 820 });
  assert.equal(knockCalls.length, 2, "closing body click must knock as well");
  assert.equal(knockPosts.length, 2);
  assert.equal(M.isOpen(), false, "second body click closes the messenger");
  assert.equal(characterBtn.getAttribute("aria-expanded"), "false");

  // Without a Brain unread event (legacy daemon) the phone snapshot's
  // unreadClient feeds the laptop pop and the narrow entry badge.
  stage.phoneState({ seq: 2, state: "laptop_ambient", posture: "laptop", unreadClient: 3, unreadAgent: 0 });
  assert.equal(unreadNum.textContent, "3");
  assert.equal(characterBtn.dataset.unread, "1");
  const narrowBadge = narrowBtn.all().find(el => el.className === "ws-companion-unread");
  assert.equal(narrowBadge.hidden, false);
  assert.equal(narrowBadge.textContent, "3");
  assert.equal(narrowBtn.dataset.unread, "1");
  assert.equal(phoneCalls.length, 1);
  stage.phoneState({ seq: 3, state: "laptop_ambient", posture: "laptop", unreadClient: 0, unreadAgent: 0 });
  assert.equal(unreadPop.hidden, true);
  assert.equal(narrowBadge.hidden, true);
  assert.equal(characterBtn.dataset.unread, "0");

  // Clearing the pack at runtime drops the docked body; the entry then takes
  // the rail slot it stood down from (clearRailDock refreshed it while the
  // dock still read rail-slot).
  const entryBox = doc.body.all().find(el => el.className === "ws-companion-entry");
  assert.equal(entryBox.dataset.place, "hidden", "a docked VRM body is the trigger, so the entry stands down");
  stage.apply({ pack: "", preset: "" });
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  assert.equal(companionRoot.dataset.dock, "hidden", "the empty pack docks no body");
  assert.equal(entryBox.dataset.place, "rail", "the entry rides the rail slot once the body is gone");
  assert.ok(slotEl.children.includes(entryBox), "the entry moved into #rail-companion-slot");
  assert.equal(slotEl.hidden, false);

  stage.dispose();
});

test("Step 4 Phase 1: messenger popup anchoring, Variant D rail widths, viewport clamping, pin/Escape, and send flow", async () => {
  const { M } = loadCompanionWithMessenger();

  // 1. Standard left-rail dock at 1680x960 (340px wide rail).
  const r1 = M.computePopupRect(
    { left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 },
    { width: 1680, height: 960 },
    { width: 360, height: 540 }
  );
  assert.equal(r1.left, 364, "popup should anchor 12px right of rail slot");
  assert.equal(r1.width, 360);
  assert.equal(r1.height, 540);
  assert.equal(r1.top, 408, "popup bottom aligns cleanly 12px above viewport bottom");
  assert.equal(r1.caretSide, "left");

  // 2. Variant D resized narrow rail (220px) and wide rail (360px) never overlap rail or clip viewport.
  for (const railW of [220, 280, 360]) {
    const r = M.computePopupRect(
      { left: 0, top: 720, right: railW, bottom: 960, width: railW, height: 240 },
      { width: 1680, height: 960 },
      { width: 360, height: 540 }
    );
    assert.ok(r.left >= railW + 12, `railW=${railW}: popup must sit right of rail without overlapping`);
    assert.ok(r.left + r.width <= 1680 - 12, `railW=${railW}: popup must stay inside viewport right edge`);
    assert.ok(r.top >= 12 && r.top + r.height <= 960 - 12, `railW=${railW}: popup must stay inside viewport height`);
  }

  // 3. Right-side anchor flips caret to "right" and stays inside viewport.
  const rRight = M.computePopupRect(
    { left: 1320, top: 700, right: 1660, bottom: 940, width: 340, height: 240 },
    { width: 1680, height: 960 },
    { width: 360, height: 540 }
  );
  assert.equal(rRight.caretSide, "right");
  assert.equal(rRight.left, 1320 - 12 - 360);

  // 4. Tiny viewport clamps popup dimensions without negative coordinates.
  const rTiny = M.computePopupRect(
    { left: 0, top: 300, right: 200, bottom: 480, width: 200, height: 180 },
    { width: 400, height: 420 },
    { width: 360, height: 540 }
  );
  assert.ok(rTiny.left >= 12 && rTiny.top >= 12);
  assert.ok(rTiny.width <= 376 && rTiny.height <= 396);

  // 5. Controller mount/open/send/pin/Esc/Tier-1 flow.
  const docListeners = {};
  const doc = {
    body: null,
    createElement: tag => makeFakeElement(tag, doc),
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    addEventListener(type, fn, opts) {
      (docListeners[type] ||= []).push(fn);
      if (opts && opts.signal) {
        opts.signal.addEventListener("abort", () => {
          docListeners[type] = (docListeners[type] || []).filter(f => f !== fn);
        });
      }
    }
  };
  doc.body = makeFakeElement("body", doc);

  const sentBodies = [];
  let resetCalls = 0;
  let settingsOpens = 0;
  M.mount({
    document: doc,
    getAnchorRect: () => ({ left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 }),
    openSettings: () => { settingsOpens++; },
    fetch: async (url, init) => {
      if (url === "/api/companion/phone/thread") {
        return {
          ok: true,
          json: async () => ({
            seq: 1,
            state: "laptop_ambient",
            posture: "laptop",
            messages: [
              { id: "m1", sender: "companion", text: "Ready on laptop!", tone: "laugh", createdAt: Date.now() }
            ],
            unreadClient: 0,
            unreadAgent: 0,
            tier1Summary: ["Checked build status on develop"],
            rotationMeta: { turns: 3, maxTurns: 20, summaryCap: 10 }
          })
        };
      }
      if (url === "/api/companion/phone/send") {
        const body = JSON.parse(init.body);
        sentBodies.push(body);
        return {
          ok: true,
          json: async () => ({
            message: { id: "m2", sender: "user", text: body.text, createdAt: Date.now() },
            snapshot: {
              seq: 2,
              state: "laptop_ambient",
              posture: "laptop",
              messages: [
                { id: "m1", sender: "companion", text: "Ready on laptop!", tone: "laugh", createdAt: Date.now() },
                { id: "m2", sender: "user", text: body.text, createdAt: Date.now() }
              ],
              unreadClient: 0,
              unreadAgent: 1,
              tier1Summary: ["Checked build status on develop"],
              rotationMeta: { turns: 3, maxTurns: 20, summaryCap: 10 }
            }
          })
        };
      }
      if (url === "/api/companion/phone/reset-summary") {
        resetCalls++;
        return {
          ok: true,
          json: async () => ({
            seq: 3, state: "laptop_ambient", posture: "laptop",
            messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [],
            rotationMeta: { turns: 0, maxTurns: 20, summaryCap: 10 }
          })
        };
      }
      return { ok: true, json: async () => ({}) };
    }
  });

  M.open();
  await new Promise(r => setImmediate(r));
  assert.equal(M.isOpen(), true);
  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  assert.ok(popup && !popup.classList.contains("is-closed"));

  // Send message with Enter.
  const input = popup.all().find(el => el.className === "ws-cm-input");
  input.value = "Check tests please";
  input.dispatchEvent({ type: "input" });
  input.dispatchEvent({ type: "keydown", key: "Enter", shiftKey: false, isComposing: false, preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.deepEqual(sentBodies, [{ text: "Check tests please" }]);
  assert.equal(input.value, "");

  // Toggle Tier-1 summary drawer and click reset.
  const tier1Btn = popup.all().find(el => el.dataset?.action === "toggle-tier1");
  const tier1Strip = popup.all().find(el => el.className === "ws-cm-tier1-strip");
  const tier1Reset = popup.all().find(el => el.className === "ws-cm-tier1-reset");
  assert.equal(tier1Strip.hidden, true);
  tier1Btn.dispatchEvent({ type: "click" });
  assert.equal(tier1Strip.hidden, false);
  tier1Reset.dispatchEvent({ type: "click" });
  await new Promise(r => setImmediate(r));
  assert.equal(resetCalls, 1);

  // Pin prevents Escape dismissal; unpinning allows Escape dismissal.
  const pinBtn = popup.all().find(el => el.dataset?.action === "toggle-pin");
  pinBtn.dispatchEvent({ type: "click" });
  assert.equal(M.isPinned(), true);
  for (const fn of docListeners.keydown || []) fn({ key: "Escape", preventDefault() {} });
  assert.equal(M.isOpen(), true, "Escape must not close pinned messenger");

  // Settings jump triggers callback without closing while pinned.
  const settingsBtn = popup.all().find(el => el.dataset?.action === "open-settings");
  settingsBtn.dispatchEvent({ type: "click" });
  assert.equal(settingsOpens, 1);
  assert.equal(M.isOpen(), true);

  pinBtn.dispatchEvent({ type: "click" });
  assert.equal(M.isPinned(), false);
  for (const fn of docListeners.keydown || []) fn({ key: "Escape", preventDefault() {} });
  assert.equal(M.isOpen(), false, "Escape must close unpinned messenger");

  // Unavailable state renders dedicated status dot + subtitle and recovers on clean snapshot.
  M.open();
  await new Promise(r => setImmediate(r));
  M.applySnapshot({
    seq: 4, state: "laptop_ambient", posture: "laptop", unavailable: true,
    messages: [], unreadClient: 0, unreadAgent: 1, tier1Summary: []
  });
  const dot = popup.all().find(el => el.className === "ws-cm-status-dot");
  const subtitle = popup.all().find(el => el.className === "ws-cm-subtitle");
  assert.equal(dot.dataset.state, "unavailable", "unavailable snapshot must set dot data-state=unavailable");
  assert.ok(subtitle.textContent.toLowerCase().includes("unavailable"), `expected unavailable subtitle, got ${subtitle.textContent}`);
  M.applySnapshot({
    seq: 5, state: "laptop_ambient", posture: "laptop", unavailable: false,
    messages: [], unreadClient: 0, unreadAgent: 1, tier1Summary: []
  });
  assert.equal(dot.dataset.state, "buzz", "clearing unavailable with unread agent message must show buzz");
  M.applySnapshot({
    seq: 6, state: "laptop_ambient", posture: "laptop", unavailable: false,
    messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: []
  });
  assert.equal(dot.dataset.state, "laptop", "clearing unavailable with no unread messages must restore laptop dot state");

  // Phase 2: pendingApproval renders pause status echo + approval status dot,
  // and clears cleanly when omitted from a subsequent snapshot (Go omitempty).
  M.applySnapshot({
    seq: 7, state: "laptop_work", posture: "laptop", unavailable: false,
    pendingApproval: {
      requestId: "req-42",
      tool: "config.tune",
      summary: "config.tune (key=workflow.lang, scope=global)",
      createdAt: Date.now()
    },
    messages: [{ id: "m1", sender: "companion", text: "On it!", createdAt: Date.now() }],
    unreadClient: 0, unreadAgent: 0, tier1Summary: []
  });
  assert.equal(dot.dataset.state, "approval", "pendingApproval must set dot data-state=approval");
  assert.ok(subtitle.textContent.toLowerCase().includes("approval"), `expected approval subtitle, got ${subtitle.textContent}`);
  const pauseEcho = popup.all().find(el => el.className === "ws-cm-pause-echo");
  assert.ok(pauseEcho, "pendingApproval must render .ws-cm-pause-echo status card in thread");
  assert.equal(pauseEcho.getAttribute("role"), "status");
  assert.equal(pauseEcho.getAttribute("data-request-id"), "req-42");
  const pauseTool = pauseEcho.all().find(el => el.className === "ws-cm-pause-tool");
  const pauseSummary = pauseEcho.all().find(el => el.className === "ws-cm-pause-summary");
  assert.equal(pauseTool?.textContent, "config.tune");
  assert.equal(pauseSummary?.textContent, "config.tune (key=workflow.lang, scope=global)");

  // Subsequent snapshot omitting pendingApproval (Go omitempty) must remove the echo and restore laptop_work dot state.
  M.applySnapshot({
    seq: 8, state: "laptop_work", posture: "laptop", unavailable: false,
    messages: [{ id: "m1", sender: "companion", text: "On it!", createdAt: Date.now() }],
    unreadClient: 0, unreadAgent: 0, tier1Summary: []
  });
  assert.equal(popup.all().find(el => el.className === "ws-cm-pause-echo"), undefined, "omitted pendingApproval must remove .ws-cm-pause-echo");
  assert.equal(dot.dataset.state, "work", "clearing pendingApproval during laptop_work must restore work dot state");

  M.dispose();
});

// ---------------------------------------------------------------------------
// Composer (WsInput) + bubble Markdown rendering
// ---------------------------------------------------------------------------

function textOf(node) {
  if (!node) return "";
  if (node.nodeType === 3) return node.textContent;
  const own = node.children && node.children.length ? "" : (node.textContent || "");
  return own + (node.children || []).map(textOf).join("");
}

function makeMessengerHarness({ globals = {}, window: winExtra = {}, fetchImpl, realWsInput = false, handlesBrain = false } = {}) {
  const counts = {};
  const docListeners = {};
  const doc = {
    body: null,
    createElement: tag => {
      counts[tag] = (counts[tag] || 0) + 1;
      const el = makeFakeElement(tag, doc);
      // Bubbles must never reach innerHTML.
      Object.defineProperty(el, "innerHTML", { set() { throw new Error("innerHTML is forbidden in messenger rendering"); }, get() { return ""; } });
      return el;
    },
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    createTextNode: s => ({ nodeType: 3, textContent: String(s) }),
    addEventListener(type, fn) { (docListeners[type] ||= []).push(fn); }
  };
  doc.body = makeFakeElement("body", doc);
  const { M, context } = loadCompanionWithMessenger({
    document: doc,
    Event: class { constructor(type, init) { this.type = type; Object.assign(this, init); } },
    ...globals,
    window: winExtra
  });
  if (realWsInput) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "ws-input.js"), "utf8"), context, { filename: "ws-input.js" });
  }
  const fetchLog = [];
  const baseFetch = fetchImpl || (async () => ({ ok: true, json: async () => ({}) }));
  M.mount({
    document: doc,
    getAnchorRect: () => ({ left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 }),
    fetch: async (url, init) => {
      fetchLog.push({ url, init });
      // A daemon without the Brain route answers 404: the legacy /phone/*
      // routes run only then. Tests that script the Brain route say so.
      if (url === "/api/companion/brain" && !handlesBrain) return { ok: false, status: 404, json: async () => ({}) };
      return baseFetch(url, init);
    }
  });
  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  return { M, context, doc, popup, counts, fetchLog, win: context.window };
}

function snapshotWith(messages, extra = {}) {
  return { seq: 1, state: "laptop_ambient", posture: "laptop", messages, unreadClient: 0, unreadAgent: 0, tier1Summary: [], ...extra };
}

test("Messenger bubbles render Markdown + badges XSS-safely (DOM only, never innerHTML)", () => {
  const { M, popup } = makeMessengerHarness({ window: {} });
  const hostile = [
    "<img src=x onerror=alert(1)> and <script>alert(2)</script>",
    "**bold** *it* ~~gone~~ `inline <b>code</b>`",
    "[evil](javascript:alert(3)) [good](https://example.com/a?b=1) https://example.org/x.",
    "ping @alice and mail@example.com then <mailbox id=\"id:abcdef123456\" dir=\"/tmp/proj\" label=\"Lead\"/>",
    "# Title\n\n- one\n- [x] two\n\n> quoted\n\n```js\n<b>raw</b>\n```"
  ];
  M.applySnapshot(snapshotWith(hostile.map((text, i) => ({ id: "h" + i, sender: i % 2 ? "companion" : "user", text, createdAt: 1 }))));
  const all = popup.all();
  const tags = all.map(el => el.tagName);
  assert.ok(!tags.includes("IMG"), "<img> text must stay inert");
  assert.ok(!tags.includes("SCRIPT"), "<script> text must stay inert");
  assert.ok(!tags.includes("B"), "<b> inside code/fence must stay literal");
  const bubbles = all.filter(el => el.className === "ws-cm-bubble ws-cm-md");
  assert.equal(bubbles.length, 5);
  assert.ok(textOf(bubbles[0]).includes("<img src=x onerror=alert(1)>"), "raw <img> text preserved literally");
  assert.ok(textOf(bubbles[0]).includes("<script>alert(2)</script>"), "raw <script> text preserved literally");

  const b1 = bubbles[1];
  assert.equal(b1.all().find(el => el.tagName === "STRONG")?.children.map(textOf).join(""), "bold");
  assert.ok(b1.all().some(el => el.tagName === "EM"));
  assert.ok(b1.all().some(el => el.tagName === "DEL"));
  assert.equal(b1.all().find(el => el.className === "ws-cm-md-code")?.textContent, "inline <b>code</b>");

  M.applySnapshot(snapshotWith([
    { id: "range", sender: "companion", text: "10~20분 and 100%~119%", createdAt: 1 },
    { id: "strike", sender: "companion", text: "~~old~~", createdAt: 2 },
  ], { seq: 2 }));
  const rangeBubbles = popup.all().filter(el => el.className === "ws-cm-bubble ws-cm-md");
  assert.equal(rangeBubbles.length, 2);
  assert.equal(rangeBubbles[0].all().filter(el => el.tagName === "DEL").length, 0);
  assert.equal(textOf(rangeBubbles[0]), "10~20분 and 100%~119%");
  assert.equal(rangeBubbles[1].all().filter(el => el.tagName === "DEL").length, 1);

  const links = bubbles[2].all().filter(el => el.tagName === "A");
  assert.deepEqual(links.map(a => a.getAttribute("href")), ["https://example.com/a?b=1", "https://example.org/x"]);
  assert.ok(links.every(a => a.getAttribute("rel") === "noopener noreferrer" && a.getAttribute("target") === "_blank"));
  assert.ok(textOf(bubbles[2]).includes("evil"), "javascript: link keeps only its label text");
  assert.ok(!bubbles[2].all().some(el => String(el.getAttribute?.("href") || "").startsWith("javascript")));

  const badges = bubbles[3].all().filter(el => (el.className || "").startsWith("ws-cm-badge"));
  const mention = badges.find(el => el.className.includes("mention"));
  const mailbox = badges.find(el => el.className.includes("mailbox"));
  assert.equal(mention?.textContent, "@alice", "@mention renders a badge");
  assert.equal(badges.filter(el => el.className.includes("mention")).length, 1, "email address is not a mention");
  assert.equal(mailbox?.textContent, "Lead", "<mailbox/> tag renders a labelled badge");
  assert.ok(mailbox.title.includes("id:abcdef123456"));

  const b4 = bubbles[4];
  assert.ok(b4.all().some(el => el.className?.startsWith("ws-cm-md-h")));
  assert.equal(b4.all().filter(el => el.tagName === "LI").length, 2);
  assert.ok(b4.all().some(el => el.tagName === "BLOCKQUOTE"));
  assert.equal(b4.all().find(el => el.tagName === "PRE")?.children[0].textContent, "<b>raw</b>");
  M.dispose();
});

test("Messenger bubble badges use WsCapsules mailbox label/tooltip when available", () => {
  const { M, popup } = makeMessengerHarness({
    window: {
      WsCapsules: {
        parseMailboxTag: (s, at) => /^<mailbox /.test(s.slice(at)) ? { end: s.indexOf("/>", at) + 2, tag: { id: "id:zz", label: "L" } } : null,
        formatMailboxLabel: tag => "fmt:" + tag.label,
        formatMailboxTooltip: tag => "tip:" + tag.id
      }
    }
  });
  M.applySnapshot(snapshotWith([{ id: "a", sender: "companion", text: "see <mailbox id=\"id:zz\" label=\"L\"/> ok", createdAt: 1 }]));
  const badge = popup.all().find(el => (el.className || "").includes("ws-cm-badge mailbox"));
  assert.equal(badge.textContent, "fmt:L");
  assert.equal(badge.title, "tip:id:zz");
  M.dispose();
});

test("Messenger thread patches by key: state-only snapshots re-use bubble nodes and never re-parse Markdown", () => {
  const { M, popup, counts } = makeMessengerHarness();
  const msgs = Array.from({ length: 50 }, (_, i) => ({ id: "m" + i, sender: i % 3 ? "companion" : "user", text: "msg **" + i + "**", createdAt: 1000 + i }));
  M.applySnapshot(snapshotWith(msgs));
  const thread = popup.all().find(el => el.className === "ws-cm-thread");
  const rowsBefore = [...thread.children];
  assert.equal(rowsBefore.length, 50);
  const strongBefore = counts.strong || 0;
  const timeBefore = counts.time || 0;
  assert.ok(strongBefore >= 50, "each message parsed its Markdown once (plus the header name)");

  // Typing/state-only snapshot: same messages, different state.
  M.applySnapshot(snapshotWith(msgs, { seq: 2, state: "phone_active" }));
  assert.deepEqual(thread.children, rowsBefore, "unchanged rows must be the very same nodes");
  assert.equal((counts.strong || 0) - strongBefore, 0, "no Markdown is re-parsed");
  assert.equal((counts.time || 0) - timeBefore, 0, "no row is re-created");

  // One appended message builds exactly one new row; one edited message rebuilds only itself.
  const grown = [...msgs, { id: "m50", sender: "user", text: "new", createdAt: 2000 }];
  M.applySnapshot(snapshotWith(grown, { seq: 3 }));
  assert.equal(thread.children.length, 51);
  assert.deepEqual(thread.children.slice(0, 50), rowsBefore);
  const edited = grown.map(m => (m.id === "m10" ? { ...m, text: "edited" } : m));
  M.applySnapshot(snapshotWith(edited, { seq: 4 }));
  assert.notEqual(thread.children[10], rowsBefore[10]);
  assert.equal(thread.children.filter((row, i) => i !== 10 && row === (i < 50 ? rowsBefore[i] : row)).length, 50);
  M.dispose();
});

test("Messenger send applies server {message, thread}, falls back to snapshot, Enter sends and Shift+Enter does not (plain textarea fallback)", async () => {
  const thread = snapshotWith([{ id: "s1", sender: "user", text: "hello **there**", createdAt: 5 }], { seq: 9 });
  let reply = { message: { id: "s1" }, thread };
  const { M, popup, fetchLog } = makeMessengerHarness({
    fetchImpl: async url => (url === "/api/companion/phone/send" ? { ok: true, json: async () => reply } : { ok: true, json: async () => ({}) })
  });
  const input = popup.all().find(el => el.className === "ws-cm-input");
  const sendBtn = popup.all().find(el => el.className === "ws-cm-send-btn");
  const sends = () => fetchLog.filter(f => f.url === "/api/companion/phone/send");
  assert.equal(sendBtn.disabled, true);

  input.value = "hello **there**";
  input.dispatchEvent({ type: "input" });
  assert.equal(sendBtn.disabled, false);
  let prevented = false;
  input.dispatchEvent({ type: "keydown", key: "Enter", shiftKey: true, isComposing: false, preventDefault() { prevented = true; } });
  await new Promise(r => setImmediate(r));
  assert.equal(sends().length, 0, "Shift+Enter must not send");
  assert.equal(prevented, false);
  input.dispatchEvent({ type: "keydown", key: "Enter", shiftKey: false, isComposing: true, preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(sends().length, 0, "IME composition Enter must not send");
  input.dispatchEvent({ type: "keydown", key: "Enter", shiftKey: false, isComposing: false, preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(sends().length, 1);
  assert.equal(input.value, "", "composer clears after send");
  assert.equal(input.focused, true, "composer re-focused after send");
  assert.equal(M.getState().snapshot.seq, 9, "data.thread must be applied");
  assert.ok(popup.all().some(el => el.tagName === "STRONG" && textOf(el) === "there"), "thread rendered with Markdown");

  // Legacy shape: {message, snapshot}.
  reply = { message: { id: "s2" }, snapshot: snapshotWith([], { seq: 12 }) };
  input.value = "again";
  input.dispatchEvent({ type: "input" });
  input.dispatchEvent({ type: "keydown", key: "Enter", shiftKey: false, isComposing: false, preventDefault() {} });
  await new Promise(r => setImmediate(r));
  assert.equal(M.getState().snapshot.seq, 12, "data.snapshot fallback must still apply");
  M.dispose();
});

test("Messenger composer attaches WsInput (markdown/capsules/list continuation/auto-grow) and follows its keymap + submit contract", async () => {
  const attached = [];
  let destroyed = 0;
  const WsInput = {
    attach(target, o) {
      const api = { field: target, setValues: [], setValue(v) { target.value = v; api.setValues.push(v); }, destroy() { destroyed++; } };
      attached.push({ target, o, api });
      return api;
    }
  };
  const { M, popup, fetchLog } = makeMessengerHarness({
    window: { WsInput },
    fetchImpl: async () => ({ ok: true, json: async () => ({ thread: snapshotWith([], { seq: 2 }) }) })
  });
  assert.equal(attached.length, 1);
  const { target, o, api } = attached[0];
  assert.equal(target.className, "ws-cm-input", "WsInput attaches to the composer textarea");
  assert.equal(target.tagName, "TEXTAREA");
  assert.deepEqual(
    { markdown: o.features.markdown, capsules: o.features.capsules, listContinuation: o.features.listContinuation, autoGrow: o.features.autoGrow },
    { markdown: true, capsules: true, listContinuation: true, autoGrow: true }
  );
  assert.equal(o.features.mentions || o.features.topics || o.features.slash, false, "no file/topic/slash popups without providers");
  assert.equal(target.listeners.keydown, undefined, "WsInput owns keydown; messenger adds no competing handler");

  const sendBtn = popup.all().find(el => el.className === "ws-cm-send-btn");
  assert.equal(o.keymap(), "enter-send");
  assert.equal(sendBtn.title, "Send message");

  // A multiline draft keeps Enter-send (Shift+Enter is the newline key).
  target.value = "line one\nline two";
  o.onChange("line one\nline two", api);
  assert.equal(o.keymap(), "enter-send");
  assert.equal(sendBtn.title, "Send message");
  assert.equal(sendBtn.disabled, false);

  o.onSubmit(api, {});
  await new Promise(r => setImmediate(r));
  assert.equal(fetchLog.filter(f => f.url === "/api/companion/phone/send").length, 1);
  assert.deepEqual(JSON.parse(fetchLog.find(f => f.url === "/api/companion/phone/send").init.body), { text: "line one\nline two" });
  assert.deepEqual(api.setValues, [""], "composer cleared through WsInput.setValue");
  assert.equal(o.keymap(), "enter-send");

  M.dispose();
  assert.equal(destroyed, 1, "dispose destroys the WsInput instance");
});

test("Messenger composer with the real WsInput: Enter/Shift+Enter/IME, list continuation, and WsMdEditor wired to the capsule editor", async () => {
  const mdAttach = [];
  const editorEl = makeFakeElement("div", null);
  const WsCapsules = { attach() { return { editor: editorEl }; } };
  const WsMdEditor = {
    attach(el, o) { mdAttach.push({ el, o }); return { schedule() {}, reconcile() {}, clear() {}, detach() {} }; }
  };
  const { M: M2, popup: popup2, fetchLog: sent } = makeMessengerHarness({
    realWsInput: true,
    window: { WsCapsules, WsMdEditor },
    fetchImpl: async () => ({ ok: true, json: async () => ({ thread: snapshotWith([], { seq: 4 }) }) })
  });
  const input = popup2.all().find(el => el.className === "ws-cm-input");
  assert.ok(input.wsInput, "real WsInput instance is attached to the composer textarea");
  assert.equal(mdAttach.length, 1, "WsMdEditor is attached once");
  assert.equal(mdAttach[0].el, editorEl, "WsMdEditor binds to the capsule editor");
  assert.equal(mdAttach[0].o.isComposing(), false);
  assert.equal(mdAttach[0].o.getMentions().length, 0);

  const key = (k, extra = {}) => {
    let prevented = false;
    input.dispatchEvent({ type: "keydown", key: k, code: k, shiftKey: false, ctrlKey: false, metaKey: false, altKey: false, isComposing: false, keyCode: 13, preventDefault() { prevented = true; this.defaultPrevented = true; }, ...extra });
    return prevented;
  };
  const setValue = v => { input.value = v; input.selectionStart = input.selectionEnd = v.length; input.dispatchEvent({ type: "input" }); };

  setValue("hi there");
  assert.equal(key("Enter", { shiftKey: true }), false, "Shift+Enter leaves the newline to the editor");
  await new Promise(r => setImmediate(r));
  assert.equal(sent.filter(f => f.url === "/api/companion/phone/send").length, 0, "Shift+Enter does not send");
  assert.equal(key("Enter", { isComposing: true, keyCode: 229 }), false);
  await new Promise(r => setImmediate(r));
  assert.equal(sent.filter(f => f.url === "/api/companion/phone/send").length, 0, "IME composition Enter does not send");
  assert.equal(key("Enter"), true, "plain Enter submits");
  await new Promise(r => setImmediate(r));
  assert.equal(sent.filter(f => f.url === "/api/companion/phone/send").length, 1);
  assert.equal(input.value, "");

  // listContinuation on Shift+Enter inside a markdown list.
  setValue("- item");
  assert.equal(key("Enter", { shiftKey: true }), true, "list continuation takes over Shift+Enter");
  assert.equal(input.value, "- item\n- ");
  M2.dispose();
});

test("Stage VRM body click: silhouette knocks and toggles once, keyboard/Escape use the body, stale-hover press routes, overlays/scrim/controls/touch never hold body-hit, drag >6px ignored, null bounds toggles, body-hit, focus pill and wheel forwarding without layout reads", async () => {
  let now = 0, raf = null, rafId = 0, fdim = false;
  const docListeners = {};
  const moCallbacks = [], rootListeners = {};
  const doc = {
    hidden: false,
    documentElement: { dataset: { rid: "s1" }, classList: { contains: () => false }, hasAttribute: name => name === "data-fdim" ? fdim : true,
      addEventListener(type, fn) { (rootListeners[type] ||= []).push(fn); } },
    body: null,
    getElementById: id => id === "rail" ? railEl : null,
    createElement: tag => makeFakeElement(tag, doc),
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    addEventListener(type, fn, opts) {
      (docListeners[type] ||= []).push(fn);
      if (opts && opts.signal) {
        opts.signal.addEventListener("abort", () => {
          docListeners[type] = (docListeners[type] || []).filter(f => f !== fn);
        });
      }
    }
  };
  doc.body = makeFakeElement("body", doc);
  const slotEl = makeFakeElement("div", doc);
  slotEl.id = "rail-companion-slot";
  slotEl.hidden = true;
  slotEl.getBoundingClientRect = () => slotEl.hidden
    ? { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 }
    : { left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 };
  const railEl = makeFakeElement("aside", doc);
  railEl.id = "rail";
  railEl.getBoundingClientRect = () => ({ left: 12, top: 12, right: 352, bottom: 960, width: 340, height: 948 });
  railEl.querySelector = sel => sel === "#rail-companion-slot" ? slotEl : null;
  railEl.querySelectorAll = sel => sel.includes("#rail-companion-slot") ? [slotEl] : [];
  doc.body.append(railEl);

  let currentBounds = { x: 90, y: 30, width: 160, height: 200 };
  const knockCalls = [];
  const knockFetches = [];
  // The ko table for the body's toggle label; every other key echoes.
  const koT = k => ({ "js.companion.messenger.body_open": "메신저 열기", "js.companion.messenger.body_close": "메신저 닫기" })[k] || k;
  const { C, M } = loadCompanionWithMessenger({
    document: doc,
    getComputedStyle: () => ({ visibility: "visible", display: "flex" }),
    window: {
      wsT: koT,
      innerWidth: 1680,
      innerHeight: 960,
      devicePixelRatio: 2,
      matchMedia: () => ({ matches: true, addEventListener() {} }),
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      addEventListener() {},
      WsShell: { companionContext: () => ({ routeKind: "home", activity: "idle", landmarks: {}, events: [], rightColActive: false, drawerOpen: false }) },
      wsCompanionModalRows: []
    },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { constructor(cb) { moCallbacks.push(cb); } observe() {} disconnect() {} },
    performance: { now: () => now },
    wsT: koT,
    requestAnimationFrame: fn => { raf = fn; return ++rafId; },
    cancelAnimationFrame: () => { raf = null; },
    fetch: async (url, opts) => {
      if (url === "/api/companion/knock") {
        knockFetches.push({ url, opts });
        return { ok: true, json: async () => ({ ok: true, woken: 0 }) };
      }
      if (url.startsWith("/api/companion/packs?")) {
        return { ok: true, json: async () => ({ resolvedAuto: { packId: "vrm1" }, packs: [{ id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }] }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, json: async () => ({ packs: [{ id: "vrm1", rev: "rv1", renderer: "vrm", schema: "ws-companion-vrm/v1" }] }) };
      }
      if (url.includes("/vrm1/pack.json")) {
        return { ok: true, json: async () => ({ schema: "ws-companion-vrm/v1", id: "vrm1", model: "a.vrm" }) };
      }
      return { ok: true, json: async () => ({ seq: 1, state: "laptop_ambient", posture: "laptop", messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [] }) };
    }
  });

  C.quickMenu = () => ({ rebuild() {}, measure() {}, place() {}, close() {} });
  C.makeVrmAdapter = () => {
    const viewObj = {
      pose: "stand", gesture: null, expression: "idle", props: [],
      handAnchor: [120, 170], articulatedDrag: false, seat: 1, bounds: [0, 0, 1, 1],
      render() {}
    };
    return {
      renderer: "vrm", width: 340, height: 240,
      mount() { return Promise.resolve(); },
      view() { return viewObj; },
      prop() { return { data: null, drawable: false, draw() {} }; },
      setGaze() {}, resize() {}, pause() {}, resume() {},
      setPreset() {}, setWardrobe() {}, wardrobe() { return null; },
      getCharacterBounds() { return currentBounds; },
      getCoLeadState() { return { mode: "typing", sleepyWeight: 0 }; },
      triggerKnock(opts) { knockCalls.push(opts); return { kind: "knock_startle", count: knockCalls.length, wokeFromSleepy: false }; },
      setPhoneState() {},
      dispose() {}
    };
  };

  const stage = C.mount({ pack: "vrm1", preset: "" }, () => {}, () => {});
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  if (raf) { now += 40; raf(now); }

  const companionRoot = doc.body.children.find(el => el.className === "ws-companion");
  const hitEl = companionRoot.all().find(el => el.className === "ws-companion-hit");
  const characterBtn = companionRoot.all().find(el => el.className === "ws-companion-character");
  // The messenger entry is its own body child (dashboard-companion-messenger-host.js).
  const narrowBtn = doc.body.all().find(el => el.id === "companion-narrow-entry");
  const rowEl = makeFakeElement("div", doc);
  rowEl.className = "row";
  railEl.append(rowEl);

  const dispatchDoc = event => {
    for (const fn of [...(docListeners[event.type] || [])]) fn(event);
  };
  const clickAt = (target, x, y, dx = 0, dy = 0, button = 0) => {
    const pd = { type: "pointerdown", pointerId: 1, button, target, clientX: x, clientY: y };
    target.dispatchEvent(pd);
    dispatchDoc(pd);
    if (dx || dy) {
      const pm = { type: "pointermove", pointerId: 1, target, clientX: x + dx, clientY: y + dy };
      target.dispatchEvent(pm);
      dispatchDoc(pm);
    }
    const pu = { type: "pointerup", pointerId: 1, button, target, clientX: x + dx, clientY: y + dy };
    target.dispatchEvent(pu);
    dispatchDoc(pu);
    target.dispatchEvent({ type: "click", button, target, clientX: x + dx, clientY: y + dy, stopPropagation() {} });
  };

  // Track open/close transitions via the body's aria-expanded so double-toggles are caught.
  let openCalls = 0, closeCalls = 0;
  const origSetAttr = characterBtn.setAttribute.bind(characterBtn);
  characterBtn.setAttribute = (k, v) => {
    if (k === "aria-expanded") {
      if (v === "true") openCalls++;
      else if (v === "false") closeCalls++;
    }
    return origSetAttr(k, v);
  };

  // The body's label names its toggle: the data-tip hover pill and aria-label
  // read "메신저 열기" while closed and "메신저 닫기" while open; no native title
  // doubles the pill.
  const bodyLabel = () => [characterBtn.dataset.tip, characterBtn.getAttribute("aria-label"), characterBtn.getAttribute("aria-expanded")];
  assert.equal(characterBtn.title, "", "the body carries no native title tooltip");
  assert.deepEqual(bodyLabel(), ["메신저 열기", "메신저 열기", "false"], "closed: the body offers to open the messenger");

  // (a) A click that reaches the body off the silhouette (pointer drift) toggles without knocking.
  assert.equal(M.isOpen(), false);
  clickAt(characterBtn, 40, 760); // local (28, 40) -> outside [90..250, 30..230]
  assert.equal(M.isOpen(), true, "off-silhouette body click must open messenger");
  assert.equal(openCalls, 1);
  assert.equal(closeCalls, 0);
  assert.equal(knockCalls.length, 0, "off-silhouette body click must NOT knock");
  assert.deepEqual(bodyLabel(), ["메신저 닫기", "메신저 닫기", "true"], "open: the body offers to close the messenger");

  // (b) Again closes once (never closes on pointerdown then reopens on click).
  clickAt(characterBtn, 320, 780); // local (308, 60) -> outside bbox
  assert.equal(M.isOpen(), false, "second off-silhouette click must close messenger");
  assert.equal(openCalls, 1);
  assert.equal(closeCalls, 1);
  assert.equal(knockCalls.length, 0);
  assert.deepEqual(bodyLabel(), ["메신저 열기", "메신저 열기", "false"], "closed again: the label swaps back");

  // (c) A silhouette click knocks, POSTs /api/companion/knock (D10), AND opens the messenger.
  clickAt(characterBtn, 180, 820); // local (168, 100) -> inside bbox
  assert.equal(M.isOpen(), true, "silhouette click must open messenger");
  assert.equal(openCalls, 2);
  assert.equal(knockCalls.length, 1, "silhouette click must knock");
  assert.equal(knockFetches.length, 1, "glass knock must fire POST /api/companion/knock");
  assert.equal(knockFetches[0].opts.method, "POST");
  assert.equal(knockFetches[0].opts.credentials, "same-origin");
  assert.deepEqual(JSON.parse(knockFetches[0].opts.body), { kind: "knock_startle", count: 1 });

  // (c2) The closing silhouette click knocks too and toggles exactly once:
  // the body's own pointerdown must not close first and let the click reopen.
  clickAt(characterBtn, 180, 820);
  assert.equal(M.isOpen(), false, "second silhouette click must close messenger");
  assert.equal(openCalls, 2);
  assert.equal(closeCalls, 2);
  assert.equal(knockCalls.length, 2, "closing silhouette click must knock");
  assert.equal(knockFetches.length, 2);

  // (d) Pointer drag > 6px outside bbox does NOT toggle messenger.
  clickAt(characterBtn, 40, 760, 12, 0);
  assert.equal(M.isOpen(), false, "drag > 6px outside bbox must NOT toggle messenger");
  assert.equal(openCalls, 2);

  // Small jitter <= 6px still counts as a toggle click.
  clickAt(characterBtn, 40, 760, 3, 4); // hypot = 5 <= 6
  assert.equal(M.isOpen(), true, "click with <= 6px jitter must still toggle open");
  assert.equal(openCalls, 3);

  // Non-primary button does not toggle.
  clickAt(characterBtn, 40, 760, 0, 0, 2);
  assert.equal(M.isOpen(), true, "secondary button must not toggle messenger");

  // (e) Keyboard activation (Enter/Space: detail 0, no coordinates) toggles and knocks.
  const knocksBeforeKeys = knockCalls.length;
  characterBtn.dispatchEvent({ type: "click", detail: 0, clientX: 0, clientY: 0, stopPropagation() {} });
  assert.equal(M.isOpen(), false, "keyboard activation must close the messenger");
  assert.equal(closeCalls, 3);
  assert.equal(knockCalls.length, knocksBeforeKeys + 1, "keyboard activation must knock");
  characterBtn.dispatchEvent({ type: "click", detail: 0, stopPropagation() {} });
  assert.equal(M.isOpen(), true, "keyboard activation must open the messenger");
  assert.equal(openCalls, 4);
  assert.equal(knockCalls.length, knocksBeforeKeys + 2);
  // Escape closes and returns focus to the docked body (the trigger).
  characterBtn.focused = false;
  dispatchDoc({ type: "keydown", key: "Escape", defaultPrevented: false, preventDefault() {} });
  assert.equal(M.isOpen(), false, "Escape closes the messenger");
  assert.equal(characterBtn.focused, true, "Escape refocuses the docked body");
  assert.equal(narrowBtn.focused, undefined, "the hidden narrow entry is not the docked trigger");

  // (e2) A silhouette press that still targets a rail row (stale hover or a
  // touch tap): pointerdown sets data-body-hit, the outside-close ignores it,
  // and the release's click (body or the row) routes to the body once.
  clickAt(characterBtn, 180, 820);
  assert.equal(M.isOpen(), true);
  const openBefore = openCalls, closeBefore = closeCalls, knocksBefore = knockCalls.length;
  dispatchDoc({ type: "pointermove", pointerId: 2, target: rowEl, clientX: 40, clientY: 760 });
  assert.equal(companionRoot.dataset.bodyHit, "0", "hovering beside the silhouette clears data-body-hit");
  dispatchDoc({ type: "pointerdown", pointerId: 2, button: 0, target: rowEl, clientX: 182, clientY: 821 });
  assert.equal(companionRoot.dataset.bodyHit, "1", "a silhouette press refreshes data-body-hit");
  assert.equal(M.isOpen(), true, "a silhouette press must not trigger the outside-close");
  let stopped = 0, rowPrevented = 0;
  const routedClick = (target, x, y, detail) => dispatchDoc({ type: "click", button: 0, detail, target, clientX: x, clientY: y,
    stopPropagation() { stopped++; }, preventDefault() { rowPrevented++; } });
  routedClick(doc.body, 182, 821);
  assert.equal(M.isOpen(), false, "the body-targeted click toggles the messenger closed");
  assert.equal(stopped, 1);
  assert.equal(rowPrevented, 1);
  assert.equal(openCalls, openBefore);
  assert.equal(closeCalls, closeBefore + 1, "exactly one toggle");
  assert.equal(knockCalls.length, knocksBefore + 1, "the routed click knocks");
  // A touch tap's click stays on the row: it routes to the body once and the
  // row's default action is suppressed.
  dispatchDoc({ type: "pointerdown", pointerId: 4, button: 0, target: rowEl, clientX: 182, clientY: 821 });
  routedClick(rowEl, 182, 821);
  assert.equal(M.isOpen(), true, "a row-targeted tap on the silhouette toggles the messenger open");
  assert.equal(stopped, 2);
  assert.equal(rowPrevented, 2, "the row's default action is suppressed");
  assert.equal(openCalls, openBefore + 1, "exactly one toggle");
  assert.equal(knockCalls.length, knocksBefore + 2, "the routed tap knocks");
  routedClick(rowEl, 182, 821);
  assert.equal(stopped, 2, "a click without a fresh silhouette press is never claimed");
  dispatchDoc({ type: "pointerdown", pointerId: 5, button: 0, target: rowEl, clientX: 182, clientY: 821 });
  routedClick(rowEl, 182, 821);
  assert.equal(M.isOpen(), false);
  assert.equal(stopped, 3);
  // A press beside the silhouette on a row never routes: the row keeps its click.
  dispatchDoc({ type: "pointerdown", pointerId: 3, button: 0, target: rowEl, clientX: 40, clientY: 760 });
  assert.equal(companionRoot.dataset.bodyHit, "0");
  routedClick(doc.body, 40, 760);
  routedClick(rowEl, 40, 760);
  assert.equal(stopped, 3, "a click beside the silhouette is never claimed");
  assert.equal(rowPrevented, 3);
  assert.equal(M.isOpen(), false);
  assert.equal(knockCalls.length, knocksBefore + 3);

  // (e3) Foreground layers keep their clicks: a popover or menu inside the
  // rail and a settings dialog over it never let the silhouette claim a press,
  // and that press stays a real outside-close.
  const overlayAt = (parent, own) => {
    const el = makeFakeElement("div", doc);
    if (own.startsWith(".")) el.className = own.slice(1); else el.id = own.slice(1);
    el.closest = list => list.split(/\s*,\s*/).includes(own) ? el : null;
    parent.append(el);
    return el;
  };
  const rpop = overlayAt(railEl, ".rpop");
  const rpopBtn = makeFakeElement("button", doc);
  rpopBtn.closest = list => rpop.closest(list);
  rpop.append(rpopBtn);
  for (const target of [rpop, rpopBtn, overlayAt(railEl, "#gmenu"), overlayAt(doc.body, "#workflow-settings")]) {
    clickAt(characterBtn, 180, 820);
    assert.equal(M.isOpen(), true);
    assert.equal(companionRoot.dataset.bodyHit, "1");
    const knocks = knockCalls.length;
    dispatchDoc({ type: "pointermove", pointerId: 6, target, clientX: 182, clientY: 821 });
    assert.equal(companionRoot.dataset.bodyHit, "0", "a foreground layer over the silhouette drops data-body-hit");
    dispatchDoc({ type: "pointerdown", pointerId: 6, button: 0, target, clientX: 182, clientY: 821 });
    assert.equal(companionRoot.dataset.bodyHit, "0");
    assert.equal(M.isOpen(), false, "a press on a foreground layer is an outside-close");
    routedClick(target, 182, 821);
    assert.equal(stopped, 3, "a foreground layer's click is never claimed");
    assert.equal(knockCalls.length, knocks, "nor knocks");
  }
  // The modal scrim (data-fdim) drops a raised body-hit and its armed press at
  // once, and behind it the silhouette claims nothing.
  dispatchDoc({ type: "pointerdown", pointerId: 7, button: 0, target: rowEl, clientX: 182, clientY: 821 });
  assert.equal(companionRoot.dataset.bodyHit, "1");
  fdim = true;
  moCallbacks.forEach(cb => cb([]));
  assert.equal(companionRoot.dataset.bodyHit, "0", "data-fdim clears data-body-hit");
  fdim = false;
  moCallbacks.forEach(cb => cb([]));
  routedClick(rowEl, 182, 821);
  assert.equal(stopped, 3, "the scrim disarms a pending silhouette press");
  fdim = true;
  dispatchDoc({ type: "pointermove", pointerId: 7, target: rowEl, clientX: 182, clientY: 821 });
  dispatchDoc({ type: "pointerdown", pointerId: 7, button: 0, target: rowEl, clientX: 182, clientY: 821 });
  assert.equal(companionRoot.dataset.bodyHit, "0", "no body-hit behind the scrim");
  routedClick(rowEl, 182, 821);
  routedClick(doc.body, 182, 821);
  assert.equal(stopped, 3, "behind the scrim the silhouette claims nothing");
  assert.equal(M.isOpen(), false);
  fdim = false;
  moCallbacks.forEach(cb => cb([]));

  // (e4) Companion controls over the silhouette own their hover: the laptop
  // hit-zone, gear, dock, grip and menu drop data-body-hit so the body's pill
  // never doubles their tooltip.
  for (const cls of ["ws-companion-laptop-hit", "ws-companion-gear", "ws-companion-dock", "ws-companion-resize", "ws-companion-menu"]) {
    const el = companionRoot.all().find(node => node.classList.contains(cls));
    assert.ok(el, cls);
    dispatchDoc({ type: "pointermove", pointerId: 8, target: rowEl, clientX: 182, clientY: 821 });
    assert.equal(companionRoot.dataset.bodyHit, "1");
    dispatchDoc({ type: "pointermove", pointerId: 8, target: el, clientX: 182, clientY: 821 });
    assert.equal(companionRoot.dataset.bodyHit, "0", cls + " over the silhouette clears data-body-hit");
  }
  dispatchDoc({ type: "pointermove", pointerId: 8, target: characterBtn, clientX: 182, clientY: 821 });
  assert.equal(companionRoot.dataset.bodyHit, "1", "the body itself keeps data-body-hit");

  // (e5) A touch has no hover to leave: lifting clears data-body-hit so a later
  // swipe scrolls the rail, and the tap's click still routes exactly once.
  const touch = (type, id, target = rowEl) => dispatchDoc({ type, pointerId: id, pointerType: "touch", button: 0, target, clientX: 182, clientY: 821 });
  // A lift leaves every element (pointerout, then pointerleave up to <html>)
  // before its click; neither may disarm the tap.
  const leave = (pointerType, target) => {
    if (target !== rowEl) companionRoot.dispatchEvent({ type: "pointerout", pointerType, target, relatedTarget: null, clientX: 182, clientY: 821 });
    for (const fn of rootListeners.pointerleave || []) fn({ type: "pointerleave", pointerType, clientX: 182, clientY: 821 });
  };
  const knocksTouch = knockCalls.length;
  touch("pointerdown", 9);
  assert.equal(companionRoot.dataset.bodyHit, "1");
  touch("pointerup", 9);
  assert.equal(companionRoot.dataset.bodyHit, "0", "a touch lift clears data-body-hit");
  leave("touch", rowEl);
  routedClick(rowEl, 182, 821);
  assert.equal(M.isOpen(), true, "the lifted tap's click still toggles the messenger");
  assert.equal(stopped, 4);
  assert.equal(knockCalls.length, knocksTouch + 1);
  touch("pointerdown", 10);
  assert.equal(M.isOpen(), true, "a silhouette touch is not an outside-close");
  touch("pointercancel", 10);
  assert.equal(companionRoot.dataset.bodyHit, "0", "a cancelled touch clears data-body-hit");
  routedClick(rowEl, 182, 821);
  assert.equal(stopped, 4, "a cancelled touch's stray click is never claimed");
  const mouse = type => dispatchDoc({ type, pointerId: 11, pointerType: "mouse", button: 0, target: rowEl, clientX: 182, clientY: 821 });
  mouse("pointerdown");
  mouse("pointerup");
  assert.equal(companionRoot.dataset.bodyHit, "1", "a mouse release keeps the hover");
  routedClick(doc.body, 182, 821);
  assert.equal(M.isOpen(), false);
  assert.equal(stopped, 5);
  assert.equal(knockCalls.length, knocksTouch + 2);
  // A tap that starts on the body itself (a hover was still up) is armed too:
  // its lift drops the hover, so the click may land on the row beneath.
  touch("pointerdown", 12, characterBtn);
  touch("pointerup", 12, characterBtn);
  leave("touch", characterBtn);
  routedClick(rowEl, 182, 821);
  assert.equal(M.isOpen(), true, "a body-started tap whose click lands on the row still toggles");
  assert.equal(stopped, 6);
  assert.equal(knockCalls.length, knocksTouch + 3);
  // A mouse leaving the page disarms its press.
  mouse("pointerdown");
  leave("mouse", rowEl);
  routedClick(doc.body, 182, 821);
  assert.equal(stopped, 6, "a mouse press disarmed by leaving the page is never claimed");
  mouse("pointerdown");
  routedClick(doc.body, 182, 821);
  assert.equal(M.isOpen(), false);
  assert.equal(stopped, 7);
  // Chrome's touch adjustment snaps a tap's click onto a nearby rail
  // control's center (here .rgit, >6px off the press): judged at its press,
  // the tap still routes once and the control's own click stays off.
  const knocksAdjusted = knockCalls.length;
  for (const [cx, cy, open] of [[176, 829, true], [188, 813, false]]) {
    touch("pointerdown", 13);
    touch("pointerup", 13);
    leave("touch", rowEl);
    const prevented = rowPrevented;
    routedClick(rowEl, cx, cy);
    assert.equal(M.isOpen(), open, `a touch-adjusted click at ${cx},${cy} still toggles the messenger`);
    assert.equal(rowPrevented, prevented + 1, "the adjusted target's default action is suppressed");
  }
  assert.equal(stopped, 9, "each touch-adjusted tap routes exactly once");
  assert.equal(knockCalls.length, knocksAdjusted + 2, "each touch-adjusted tap knocks");
  // A mouse release that far from its press is a drag: the row keeps its click.
  mouse("pointerdown");
  routedClick(doc.body, 176, 829);
  assert.equal(stopped, 9, "a mouse release >6px from its press is never claimed");
  assert.equal(M.isOpen(), false);
  assert.equal(knockCalls.length, knocksAdjusted + 2);
  const tap = (type, id, x, y) => dispatchDoc({ type, pointerId: id, pointerType: "touch", button: 0, target: rowEl, clientX: x, clientY: y });
  // A press just inside the silhouette's left edge whose click is snapped
  // 12px out past that edge: the hit test and the knock FX use the press.
  const [, edgeX] = /translate3d\(([-\d.]+)px/.exec(hitEl.style.transform).map(Number);
  const pressX = edgeX + 90 + 4;
  const hitRect = hitEl.getBoundingClientRect;
  hitEl.getBoundingClientRect = () => ({ left: edgeX, top: 0, right: edgeX + 340, bottom: 960, width: 340, height: 960 });
  tap("pointerdown", 14, pressX, 821);
  tap("pointerup", 14, pressX, 821);
  routedClick(rowEl, pressX - 12, 821);
  hitEl.getBoundingClientRect = hitRect;
  assert.equal(M.isOpen(), true, "a click snapped off the silhouette still toggles from its press");
  assert.equal(stopped, 10);
  assert.equal(knockCalls.length, knocksAdjusted + 3);
  const fxLayer = companionRoot.all().find(el => el.className === "ws-companion-knock-fx");
  const ring = fxLayer.all().filter(el => el.className === "ws-knock-ring").pop();
  assert.equal(ring.style.left, "94px", "the knock FX lands at the press, not the snapped click");
  assert.equal(ring.style.top, "821px");
  // The press's own pointer dragging >6px inside the silhouette is a drag,
  // whether seen on pointermove or only on pointerup; another pointer's move
  // never disarms it.
  for (const moves of [[["pointermove", 15, 182, 821], ["pointermove", 15, 190, 815]], [["pointerup", 15, 190, 815]]]) {
    tap("pointerdown", 15, 182, 821);
    for (const [type, id, x, y] of moves) tap(type, id, x, y);
    tap("pointerup", 15, 190, 815);
    routedClick(rowEl, 190, 815);
    assert.equal(stopped, 10, "a touch dragged >6px inside the silhouette is never claimed");
  }
  tap("pointerdown", 16, 182, 821);
  tap("pointermove", 99, 190, 815);
  tap("pointermove", 16, 182, 821);
  tap("pointerup", 16, 182, 821);
  routedClick(rowEl, 182, 821);
  assert.equal(stopped, 11, "another pointer's move leaves the press armed");
  assert.equal(M.isOpen(), false);
  // A lifted press never claims a keyboard activation (detail 0) of the row,
  // nor a click that comes late or farther than touch adjustment reaches.
  tap("pointerdown", 17, 182, 821);
  tap("pointerup", 17, 182, 821);
  const keyPrevented = rowPrevented;
  routedClick(rowEl, 0, 0, 0);
  assert.equal(stopped, 11, "a keyboard click on the row is never hijacked");
  assert.equal(rowPrevented, keyPrevented, "the row keeps its keyboard activation");
  routedClick(rowEl, 182, 821);
  assert.equal(stopped, 11, "the keyboard click drops the stale press");
  tap("pointerdown", 18, 182, 821);
  tap("pointerup", 18, 182, 821);
  now += 601;
  routedClick(rowEl, 182, 821);
  assert.equal(stopped, 11, "a click >600ms after the lift is never claimed");
  tap("pointerdown", 19, 182, 821);
  tap("pointerup", 19, 182, 821);
  routedClick(rowEl, 182, 870);
  assert.equal(stopped, 11, "a click >48px from the press is never claimed");
  tap("pointerdown", 20, 182, 821);
  dispatchDoc({ type: "contextmenu", target: rowEl });
  tap("pointerup", 20, 182, 821);
  routedClick(rowEl, 182, 821);
  assert.equal(stopped, 11, "a long-press context menu disarms the press");
  assert.equal(M.isOpen(), false);
  assert.equal(knockCalls.length, knocksAdjusted + 4);

  // (f) VRM loading / absent (null bounds): stage click outside HUD buttons toggles messenger gracefully.
  currentBounds = null;
  assert.equal(stage.debugState().projectedBounds, null);
  const knocksBeforeNull = knockCalls.length;
  clickAt(characterBtn, 180, 820);
  assert.equal(M.isOpen(), true, "stage click when character bounds are null must toggle open");
  clickAt(characterBtn, 180, 820);
  assert.equal(M.isOpen(), false, "stage click when character bounds are null must toggle closed");
  assert.equal(knockCalls.length, knocksBeforeNull, "null bounds never knock");

  // (g) pointermove updates hit.dataset.area without calling getBoundingClientRect().
  currentBounds = { x: 90, y: 30, width: 160, height: 200 };
  let rectReads = 0;
  hitEl.getBoundingClientRect = () => { rectReads++; return { left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 }; };
  characterBtn.dispatchEvent({ type: "pointermove", target: characterBtn, clientX: 40, clientY: 760 });
  assert.equal(hitEl.dataset.area, "messenger");
  characterBtn.dispatchEvent({ type: "pointermove", target: characterBtn, clientX: 180, clientY: 820 });
  assert.equal(hitEl.dataset.area, "character");
  assert.equal(rectReads, 0, "pointermove hit-test must use cached bodyBox without DOM getBoundingClientRect reads");

  // (h) data-body-hit is written only when it flips, from cached geometry only.
  let bodyHitWrites = 0, bodyHitValue = companionRoot.dataset.bodyHit;
  Object.defineProperty(companionRoot.dataset, "bodyHit", {
    configurable: true, enumerable: true,
    get() { return bodyHitValue; },
    set(v) { bodyHitWrites++; bodyHitValue = v; }
  });
  const move = (x, y) => dispatchDoc({ type: "pointermove", pointerId: 1, target: rowEl, clientX: x, clientY: y });
  // Viewport terms anchor the hover pill above the head and win over the
  // hit-local box (offset 10px here so the precedence shows).
  currentBounds = { x: 90, y: 30, width: 160, height: 200, viewportX: 112, viewportY: 760 };
  const tipWrites = [];
  const setStyleProp = characterBtn.style.setProperty;
  characterBtn.style.setProperty = function (k, v) {
    if (k.startsWith("--companion-tip-")) tipWrites.push(k + "=" + v);
    return setStyleProp.call(this, k, v);
  };
  move(40, 760);
  const baseWrites = bodyHitWrites;
  move(42, 762);
  move(44, 764);
  assert.equal(bodyHitWrites, baseWrites, "no write while the flag is unchanged off the silhouette");
  assert.deepEqual(tipWrites, [], "no pill anchor off the silhouette");
  move(180, 820);
  assert.equal(companionRoot.dataset.bodyHit, "1");
  move(182, 822);
  move(184, 824);
  assert.equal(bodyHitWrites, baseWrites + 1, "one write on entering the silhouette");
  assert.equal(hitEl.dataset.area, "character", "a pointer over the silhouette marks the hit area even through a row");
  const [, hitX, hitY] = /translate3d\(([-\d.]+)px,\s*([-\d.]+)px/.exec(hitEl.style.transform).map(Number);
  assert.deepEqual(tipWrites, ["--companion-tip-x=" + Math.round(112 + 80 - hitX) + "px", "--companion-tip-y=" + Math.round(760 - hitY) + "px"],
    "entering the silhouette anchors the pill at the head's top center, hit-local, once");
  move(600, 400); // far outside the slot
  assert.equal(companionRoot.dataset.bodyHit, "0");
  assert.equal(bodyHitWrites, baseWrites + 2);
  move(180, 820);
  assert.equal(tipWrites.length, 2, "re-entering with an unchanged anchor writes nothing");
  companionRoot.dispatchEvent({ type: "pointerout", target: characterBtn, relatedTarget: rowEl, clientX: 180, clientY: 820 });
  assert.equal(companionRoot.dataset.bodyHit, "0", "pointerout to the rail clears data-body-hit");
  // Keyboard focus (Tab, or Escape's return) seats the pill too; without
  // viewport coordinates the hit-local box anchors it.
  currentBounds = { x: 60, y: 44, width: 160, height: 200 };
  characterBtn.dispatchEvent({ type: "focus", target: characterBtn });
  assert.deepEqual(tipWrites.slice(2), ["--companion-tip-x=140px", "--companion-tip-y=44px"], "focus anchors the pill over the head");
  assert.equal(rectReads, 0, "body-hit tracking never reads layout");

  // (i) The captured silhouette forwards the wheel to the rail list instead of swallowing it.
  const scrolls = [];
  const listEl = makeFakeElement("div", doc);
  listEl.id = "rlist";
  listEl.clientHeight = 500;
  listEl.scrollBy = (x, y) => scrolls.push([x, y]);
  railEl.querySelector = sel => sel === "#rail-companion-slot" ? slotEl : (sel === "#rlist" ? listEl : null);
  let prevented = 0;
  characterBtn.dispatchEvent({ type: "wheel", deltaX: 0, deltaY: 120, deltaMode: 0, preventDefault() { prevented++; } });
  characterBtn.dispatchEvent({ type: "wheel", deltaX: 0, deltaY: 3, deltaMode: 1, preventDefault() { prevented++; } });
  assert.deepEqual(scrolls, [[0, 120], [0, 48]], "pixel and line deltas scroll #rlist");
  assert.equal(prevented, 2);

  stage.dispose();
});

test("Messenger drops a stale snapshot from the same daemon epoch and accepts a restarted daemon's", () => {
  const { M } = makeMessengerHarness({ window: {} });
  const msg = { id: "cm-1", sender: "user", text: "hi", createdAt: 1 };
  M.applySnapshot(snapshotWith([msg], { epoch: 100, seq: 5 }));
  M.applySnapshot(snapshotWith([], { epoch: 100, seq: 3 }));
  assert.equal(M.getState().snapshot.seq, 5, "an older seq in the same epoch must be dropped");
  assert.equal(M.getState().snapshot.messages.length, 1);
  M.applySnapshot(snapshotWith([], { epoch: 200, seq: 1 }));
  assert.equal(M.getState().snapshot.seq, 1, "a new daemon epoch restarts seq");
  M.dispose();
});

test("Phase 2: Messenger mounts compact Brain iframe, pauses on close, syncs theme, reloads on handoff, bridges origin-checked user-send, pops out, and retries fallback", async () => {
  const winListeners = {};
  const openedUrls = [];
  const reflexSends = [];
  const postedToFrame = [];
  let hideFrameCalls = 0;
  let brainStep = 0;

  const doc = {
    documentElement: { getAttribute: k => (k === "data-theme" ? "dark" : null) },
    body: null,
    createElement(tag) {
      const el = makeFakeElement(tag, doc);
      if (tag === "iframe") {
        el.contentWindow = {
          wsHideFrame() { hideFrameCalls++; },
          postMessage(payload, targetOrigin) { postedToFrame.push({ payload, targetOrigin }); }
        };
      }
      return el;
    },
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    createTextNode: s => ({ nodeType: 3, textContent: String(s) }),
    addEventListener() {}
  };
  doc.body = makeFakeElement("body", doc);

  const { M, context } = loadCompanionWithMessenger({
    document: doc,
    window: {
      location: { origin: "http://127.0.0.1:41234" },
      open(url, target, features) { openedUrls.push({ url, target, features }); },
      addEventListener(type, fn, opts) {
        (winListeners[type] ||= []).push(fn);
        if (opts && opts.signal) {
          opts.signal.addEventListener("abort", () => {
            winListeners[type] = (winListeners[type] || []).filter(f => f !== fn);
          });
        }
      }
    }
  });
  context.window.WsCompanion.reflex = { onUserSend: data => reflexSends.push(data) };

  M.mount({
    document: doc,
    getAnchorRect: () => ({ left: 12, top: 720, right: 352, bottom: 960, width: 340, height: 240 }),
    fetch: async url => {
      if (url === "/api/companion/brain") {
        brainStep++;
        if (brainStep === 1) {
          return { ok: false, status: 503, json: async () => ({ ready: false, error: "Brain warming up" }) };
        }
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ready: true,
            replyId: "brain-rid-1",
            harness: "agy",
            model: "gemini-pro",
            personaName: "Mika"
          })
        };
      }
      return { ok: true, status: 200, json: async () => ({ seq: 1, state: "laptop_ambient", posture: "laptop", messages: [], unreadClient: 0, unreadAgent: 0, tier1Summary: [] }) };
    }
  });

  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  const fallback = popup.all().find(el => el.className === "ws-cm-brain-fallback");
  const retryBtn = popup.all().find(el => el.dataset?.action === "retry-brain");
  const popoutBtn = popup.all().find(el => el.dataset?.action === "open-full-tab");
  const brainWrap = popup.all().find(el => el.className === "ws-cm-brain-wrap");
  const nameEl = popup.all().find(el => el.className === "ws-cm-name");
  const subtitleEl = popup.all().find(el => el.className === "ws-cm-subtitle");

  // 1. First open hits ready:false fallback banner.
  M.open();
  await new Promise(r => setImmediate(r));
  assert.equal(popup.dataset.mode, "legacy");
  assert.equal(fallback.hidden, false, "fallback status must show when brain is not ready");
  assert.equal(brainWrap.hidden, true);
  assert.equal(popoutBtn.hidden, true);

  // 2. Clicking retry fetches /api/companion/brain again and mounts compact iframe.
  retryBtn.dispatchEvent({ type: "click" });
  await new Promise(r => setImmediate(r));
  assert.equal(popup.dataset.mode, "brain");
  assert.equal(fallback.hidden, true);
  assert.equal(brainWrap.hidden, false);
  assert.equal(popoutBtn.hidden, false);
  assert.equal(nameEl.textContent, "Mika");
  assert.equal(subtitleEl.textContent, "agy · gemini-pro");
  const frame = brainWrap.children[0];
  assert.ok(frame && frame.tagName === "IFRAME" && frame.className === "ws-cm-frame");
  assert.equal(frame.getAttribute("src"), "/s/brain-rid-1?frame=1&compact=1");

  // Fire iframe load -> syncs theme + shown:true.
  postedToFrame.length = 0;
  frame.dispatchEvent({ type: "load" });
  assert.ok(postedToFrame.some(m => m.payload.wsShell === "theme" && m.payload.theme === "dark" && m.targetOrigin === "http://127.0.0.1:41234"));
  assert.ok(postedToFrame.some(m => m.payload.wsShell === "shown" && m.payload.shown === true));

  // 3. Theme sync pushes wsShell:theme to the compact iframe.
  postedToFrame.length = 0;
  M.syncTheme("light");
  assert.deepEqual(JSON.parse(JSON.stringify(postedToFrame)), [{ payload: { wsShell: "theme", theme: "light" }, targetOrigin: "http://127.0.0.1:41234" }]);

  // 4. Handoff notification updates iframe src cleanly to the new Brain replyId.
  M.onBrainChanged({ kind: "handoff", replyId: "brain-rid-2" });
  assert.equal(frame.getAttribute("src"), "/s/brain-rid-2?frame=1&compact=1");

  // 5. Origin-checked user-send postMessage bridge: rejects foreign origin / foreign source, forwards valid frame message.
  const dispatchMsg = ev => { for (const fn of winListeners.message || []) fn(ev); };
  dispatchMsg({ origin: "https://evil.example", source: frame.contentWindow, data: { wsCompanionCompact: "user-send", rid: "brain-rid-2" } });
  dispatchMsg({ origin: "http://127.0.0.1:41234", source: {}, data: { wsCompanionCompact: "user-send", rid: "brain-rid-2" } });
  assert.equal(reflexSends.length, 0, "foreign origin or wrong source must be ignored");
  dispatchMsg({ origin: "http://127.0.0.1:41234", source: frame.contentWindow, data: { wsCompanionCompact: "user-send", rid: "brain-rid-2" } });
  assert.equal(reflexSends.length, 1);
  assert.equal(reflexSends[0].rid, "brain-rid-2");

  // 6. Pop-out button opens full session tab with noopener.
  popoutBtn.dispatchEvent({ type: "click" });
  assert.deepEqual(JSON.parse(JSON.stringify(openedUrls)), [{ url: "/s/brain-rid-2", target: "_blank", features: "noopener" }]);

  // 7. Closing messenger calls wsHideFrame() and posts wsShell:shown false to pause SSE/WS.
  postedToFrame.length = 0;
  M.close();
  assert.equal(hideFrameCalls, 1, "close must invoke synchronous wsHideFrame()");
  assert.ok(postedToFrame.some(m => m.payload.wsShell === "shown" && m.payload.shown === false));

  M.dispose();
});

test("Messenger preserves Brain-mode header subtitle and keeps legacy typing indicator hidden on companion-phone SSE updates", async () => {
  let brainReady = true;
  const { M, popup } = makeMessengerHarness({
    handlesBrain: true,
    fetchImpl: async url => {
      if (url === "/api/companion/brain") {
        if (brainReady) {
          return {
            ok: true,
            status: 200,
            json: async () => ({
              ready: true,
              replyId: "brain-rid-9",
              harness: "codex",
              model: "gpt-5.4",
              personaName: "Mika"
            })
          };
        }
        return { ok: false, status: 404, json: async () => ({ ready: false }) };
      }
      return { ok: true, status: 200, json: async () => snapshotWith([], { seq: 1 }) };
    }
  });

  const subtitleEl = popup.all().find(el => el.className === "ws-cm-subtitle");
  const typingEl = popup.all().find(el => el.className === "ws-cm-typing");
  const threadEl = popup.all().find(el => el.className === "ws-cm-thread");
  const composerEl = popup.all().find(el => el.className === "ws-cm-composer");

  M.open();
  await new Promise(r => setImmediate(r));
  assert.equal(popup.dataset.mode, "brain");
  assert.equal(subtitleEl.textContent, "codex · gpt-5.4");
  assert.equal(typingEl.hidden, true);
  assert.equal(threadEl.hidden, true);
  assert.equal(composerEl.hidden, true);

  // Incoming companion-phone SSE updates with phone_active, unavailable,
  // pendingApproval, or laptop_work must NEVER clobber Brain's header subtitle
  // or unhide typingEl.
  for (const snap of [
    snapshotWith([], { seq: 2, state: "phone_active", posture: "phone", unreadAgent: 1 }),
    snapshotWith([], { seq: 3, state: "laptop_ambient", posture: "laptop", unavailable: true, unreadAgent: 1 }),
    snapshotWith([], {
      seq: 4, state: "laptop_work", posture: "laptop",
      pendingApproval: { requestId: "req-9", tool: "config.tune", summary: "s", createdAt: 1 }
    }),
    snapshotWith([], { seq: 5, state: "laptop_work", posture: "laptop" })
  ]) {
    M.applySnapshot(snap);
    assert.equal(popup.dataset.mode, "brain");
    assert.equal(subtitleEl.textContent, "codex · gpt-5.4", "Brain header subtitle must not be clobbered by companion-phone SSE");
    assert.equal(typingEl.hidden, true, "legacy typing indicator must stay hidden in Brain mode");
    assert.equal(threadEl.hidden, true);
    assert.equal(composerEl.hidden, true);
  }

  // Falling back from Brain to legacy mode restores legacy subtitle and typing state.
  brainReady = false;
  M.open();
  await new Promise(r => setImmediate(r));
  assert.equal(popup.dataset.mode, "legacy");
  assert.notEqual(subtitleEl.textContent, "codex · gpt-5.4");
  assert.equal(typingEl.hidden, false);

  M.dispose();
});

const unreadSnap = (seq, extra = {}) => snapshotWith([], { seq, unreadClient: 2, ...extra });
const phoneCalls = fetchLog => fetchLog.filter(f => f.url.startsWith("/api/companion/phone/")).map(f => f.url);
const settle = async () => { for (let i = 0; i < 3; i++) await new Promise(r => setImmediate(r)); };

for (const [name, brainRes] of [
  ["503 ready:false", async () => ({ ok: false, status: 503, json: async () => ({ ready: false, error: "Brain warming up" }) })],
  ["503 non-JSON body", async () => ({ ok: false, status: 503, json: async () => { throw new Error("not json"); } })],
  ["401", async () => ({ ok: false, status: 401, json: async () => ({}) })],
  ["403", async () => ({ ok: false, status: 403, json: async () => ({}) })],
  ["network error", async () => { throw new TypeError("Failed to fetch"); }]
]) {
  test(`Messenger never calls the loopback-only /phone/* routes and hides the legacy composer on a Brain ${name}`, async () => {
    const { M, popup, fetchLog } = makeMessengerHarness({
      handlesBrain: true,
      fetchImpl: async url => (url === "/api/companion/brain" ? brainRes() : { ok: true, json: async () => unreadSnap(9) })
    });
    const thread = popup.all().find(el => el.className === "ws-cm-thread");
    const composer = popup.all().find(el => el.className === "ws-cm-composer");
    const fallback = popup.all().find(el => el.className === "ws-cm-brain-fallback");

    M.open();
    await settle();
    assert.equal(popup.dataset.mode, "legacy");
    assert.equal(fallback.hidden, false, "the retry panel shows");
    assert.equal(thread.hidden, true, "the legacy thread stays hidden");
    assert.equal(composer.hidden, true, "the legacy composer stays hidden");
    // A snapshot with unread messages (SSE) must not mark them read either.
    M.applySnapshot(unreadSnap(2));
    await settle();
    assert.deepEqual(phoneCalls(fetchLog), [], "no /api/companion/phone/* call");
    assert.equal(thread.hidden, true);
    assert.equal(composer.hidden, true);
    M.dispose();
  });
}

test("Messenger keeps the legacy thread and mark-read only for a daemon without the Brain route (404)", async () => {
  const { M, popup, fetchLog } = makeMessengerHarness({
    handlesBrain: true,
    fetchImpl: async url => {
      if (url === "/api/companion/brain") return { ok: false, status: 404, json: async () => ({}) };
      if (url === "/api/companion/phone/thread") return { ok: true, json: async () => unreadSnap(1) };
      return { ok: true, json: async () => unreadSnap(2, { unreadClient: 0 }) };
    }
  });
  const thread = popup.all().find(el => el.className === "ws-cm-thread");
  const composer = popup.all().find(el => el.className === "ws-cm-composer");
  const fallback = popup.all().find(el => el.className === "ws-cm-brain-fallback");

  M.open();
  await settle();
  assert.equal(popup.dataset.mode, "legacy");
  assert.equal(fallback.hidden, true, "no error panel for a legacy daemon");
  assert.equal(thread.hidden, false);
  assert.equal(composer.hidden, false);
  assert.deepEqual(phoneCalls(fetchLog), ["/api/companion/phone/thread", "/api/companion/phone/mark-read"]);
  M.applySnapshot(unreadSnap(3));
  await settle();
  assert.equal(phoneCalls(fetchLog).filter(u => u.endsWith("/mark-read")).length, 2, "a later unread snapshot is marked read");
  M.dispose();
});

test("Messenger does not mark read from applySnapshot while the Brain is active", async () => {
  const { M, popup, fetchLog } = makeMessengerHarness({
    handlesBrain: true,
    fetchImpl: async url => (url === "/api/companion/brain"
      ? { ok: true, status: 200, json: async () => ({ ready: true, replyId: "brain-rid-3", harness: "codex", model: "m" }) }
      : { ok: true, json: async () => unreadSnap(9) })
  });
  M.open();
  await settle();
  assert.equal(popup.dataset.mode, "brain");
  M.applySnapshot(unreadSnap(2));
  await settle();
  assert.deepEqual(phoneCalls(fetchLog), []);
  M.dispose();
});

test("Messenger exposes a refused Brain (401/403) so companion write reports stop", async () => {
  const { M } = makeMessengerHarness({
    handlesBrain: true,
    fetchImpl: async () => ({ ok: false, status: 403, json: async () => ({}) })
  });
  assert.equal(M.isBrainDenied(), false);
  M.open();
  await settle();
  assert.equal(M.isBrainDenied(), true);
  M.dispose();
});

test("floating messenger popup uses canonical matte dark elevation", () => {
  const css = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-messenger.css"), "utf8");
  assert.match(css, /\.ws-cm-popup\s*\{[^}]*box-shadow:\s*var\(--ws-cm-elev\)/);
  const rim = css.match(/\.ws-cm-popup::after\s*\{([^}]*)\}/);
  assert.ok(rim, "rim pseudo-element exists");
  assert.match(rim[1], /pointer-events:\s*none/);
  assert.match(rim[1], /exclude/);
  assert.doesNotMatch(css, /backdrop-filter/);
  assert.doesNotMatch(css, /90px 12px|primary\) 75%/);
  assert.match(css, /--ws-cm-elev: var\(--wb-shadow-hi\)/);
  assert.match(css, /:root\[data-theme="dark"\] \.ws-cm-popup::after \{ display: none; \}/);
});

test("Messenger bubbles parse inline $...$ and display $$...$$ math with Pandoc currency boundaries and DOM-only XSS safety", () => {
  const { M, popup } = makeMessengerHarness({ window: {} });
  const samples = [
    "Energy $E = mc^2$ and product $a_1 * b_2$ plus `$x$` and \\$y$",
    "Prices: $5, $100, $5 and $10, ($5) and ($10), cost $50.",
    "Before\n$$F = ma$$\n$$\n\\int_0^1 x^2 \\, dx\n$$\n```\n$$not math$$\n```",
    "XSS $<img src=x onerror=alert(1)>$"
  ];
  M.applySnapshot(snapshotWith(samples.map((text, i) => ({ id: "math-" + i, sender: "companion", text, createdAt: 10 + i }))));
  const bubbles = popup.all().filter(el => el.className === "ws-cm-bubble ws-cm-md");
  assert.equal(bubbles.length, 4);

  // 1. Inline math parses before emphasis and preserves code spans and escaped \$.
  const inlineSpans = bubbles[0].all().filter(el => el.className === "ws-math ws-math-inline");
  assert.deepEqual(inlineSpans.map(el => el.textContent), ["E = mc^2", "a_1 * b_2"]);
  assert.ok(inlineSpans.every(el => el.tagName === "SPAN" && el.getAttribute("data-ws-math") === "inline"));
  assert.equal(bubbles[0].all().filter(el => el.tagName === "EM").length, 0, "* and _ inside $...$ must not become emphasis");
  assert.equal(bubbles[0].all().find(el => el.className === "ws-cm-md-code")?.textContent, "$x$");
  assert.ok(textOf(bubbles[0]).includes("$y$"), "escaped \\$ must stay literal text");

  // 2. Pandoc currency non-false-positives stay literal text with zero math nodes.
  assert.equal(bubbles[1].all().filter(el => (el.className || "").includes("ws-math")).length, 0);
  assert.equal(textOf(bubbles[1]), "Prices: $5, $100, $5 and $10, ($5) and ($10), cost $50.");

  // 3. Single-line and multi-line $$...$$ blocks interrupt paragraphs while fenced code stays literal.
  const blockDivs = bubbles[2].all().filter(el => el.className === "ws-math ws-math-block");
  assert.deepEqual(blockDivs.map(el => el.textContent), ["F = ma", "\\int_0^1 x^2 \\, dx"]);
  assert.ok(blockDivs.every(el => el.tagName === "DIV" && el.getAttribute("data-ws-math") === "block"));
  assert.equal(bubbles[2].all().find(el => el.tagName === "P")?.children.map(textOf).join(""), "Before");
  assert.equal(bubbles[2].all().find(el => el.tagName === "PRE")?.children[0].textContent, "$$not math$$");

  // 4. HTML inside math stays inert textContent (never innerHTML).
  const xssMath = bubbles[3].all().filter(el => el.className === "ws-math ws-math-inline");
  assert.equal(xssMath.length, 1);
  assert.equal(xssMath[0].textContent, "<img src=x onerror=alert(1)>");
  assert.equal(bubbles[3].all().filter(el => el.tagName === "IMG").length, 0);
  M.dispose();
});

test("Messenger lazily loads KaTeX once only when unrendered .ws-math exists, retries on error, and reuses loaded WsMath", () => {
  let wbMathCalls = 0;
  const renderedRoots = [];
  const { M, doc, win } = makeMessengerHarness({
    window: {
      wbKatexFile: "/s/wb-katex-test123.js",
      wbMath() { wbMathCalls++; }
    }
  });
  doc.head = makeFakeElement("head", doc);

  // 1. Math-free message: zero script fetch and zero wbMath calls.
  M.applySnapshot(snapshotWith([{ id: "plain", sender: "companion", text: "Just $5 and plain text.", createdAt: 1 }], { seq: 1 }));
  assert.equal(doc.head.children.length, 0, "math-free message must not fetch KaTeX");
  assert.equal(wbMathCalls, 0);

  // 2. First math message appends one <script>; second while loading appends no duplicate.
  M.applySnapshot(snapshotWith([
    { id: "plain", sender: "companion", text: "Just $5 and plain text.", createdAt: 1 },
    { id: "m1", sender: "companion", text: "Euler $e^{i\\pi} + 1 = 0$", createdAt: 2 }
  ], { seq: 2 }));
  assert.equal(doc.head.children.length, 1);
  const s1 = doc.head.children[0];
  assert.equal(s1.tagName, "SCRIPT");
  assert.equal(s1.src, "/s/wb-katex-test123.js");

  M.applySnapshot(snapshotWith([
    { id: "plain", sender: "companion", text: "Just $5 and plain text.", createdAt: 1 },
    { id: "m1", sender: "companion", text: "Euler $e^{i\\pi} + 1 = 0$", createdAt: 2 },
    { id: "m2", sender: "companion", text: "$$a^2 + b^2 = c^2$$", createdAt: 3 }
  ], { seq: 3 }));
  assert.equal(doc.head.children.length, 1, "concurrent math bubble must not append a duplicate script");

  // 3. Failed script load resets loading state and removes the failed tag so a later bubble retries.
  s1.onerror();
  assert.equal(s1.removed, true);
  M.applySnapshot(snapshotWith([
    { id: "m3", sender: "companion", text: "$x + y$", createdAt: 4 }
  ], { seq: 4 }));
  assert.equal(doc.head.children.length, 2, "retry after onerror appends a new script");
  const s2 = doc.head.children[1];
  s2.onload();
  assert.equal(wbMathCalls, 1, "onload invokes wbMath()");

  // 4. Once window.katex + WsMath are present, new math bubbles render directly without fetching.
  win.katex = { renderToString: () => "<math></math>" };
  win.WsMath = { render(root) { renderedRoots.push(root); } };
  M.applySnapshot(snapshotWith([
    { id: "m3", sender: "companion", text: "$x + y$", createdAt: 4 },
    { id: "m4", sender: "companion", text: "$\\alpha + \\beta$", createdAt: 5 }
  ], { seq: 5 }));
  assert.equal(doc.head.children.length, 2, "already-loaded katex must not append another script");
  assert.equal(renderedRoots.length, 1, "loaded WsMath.render runs on the new math bubble");
  M.dispose();
});

test("Messenger theme optional nodes render with Decision (2125) single sent check and stay hidden by default CSS", () => {
  const { M, popup } = makeMessengerHarness({ window: {} });
  const day1 = new Date(2026, 11, 3, 14, 10).getTime();
  const day2 = new Date(2026, 11, 4, 9, 15).getTime();
  M.applySnapshot(snapshotWith([
    { id: "m1", sender: "companion", text: "Hello from companion", createdAt: day1 },
    { id: "m2", sender: "user", text: "Reply from user", createdAt: day1 + 60000 },
    { id: "m3", sender: "user", text: "Follow-up on next day", createdAt: day2 }
  ]));

  // Header channel-hash mark and composer Send label exist.
  const hash = popup.all().find(el => el.className === "ws-cm-channel-hash");
  assert.equal(hash?.textContent, "#");
  const sendLbl = popup.all().find(el => el.className === "ws-cm-send-lbl");
  assert.equal(sendLbl?.textContent, "Send");

  // Thread keeps one direct child per message; date dividers live inside the first row of each day.
  const thread = popup.all().find(el => el.className === "ws-cm-thread");
  assert.equal(thread.children.length, 3);
  const dividers = popup.all().filter(el => el.className === "ws-cm-date-divider");
  assert.equal(dividers.length, 2, "date divider renders at each day boundary");
  assert.ok(thread.children[0].classList.contains("has-date-divider"));
  assert.ok(!thread.children[1].classList.contains("has-date-divider"));
  assert.ok(thread.children[2].classList.contains("has-date-divider"));

  // User avatar, sender row + inline header timestamp, and in-bubble vs outside meta slots exist.
  const userRow = thread.children[1];
  const aiRow = thread.children[0];
  assert.ok(userRow.all().some(el => el.className === "ws-cm-msg-av user-av" && el.textContent === "U"));
  assert.ok(aiRow.all().some(el => el.className === "ws-cm-sender-row"));
  assert.ok(userRow.all().some(el => el.className === "ws-cm-sender-row"));
  assert.ok(aiRow.all().some(el => el.className === "ws-cm-inline-time" && el.textContent.length > 0));
  assert.ok(userRow.all().some(el => el.className === "ws-cm-inline-time" && el.textContent.length > 0));
  assert.ok(aiRow.all().some(el => el.className === "ws-cm-out-meta"));
  assert.ok(userRow.all().some(el => el.className === "ws-cm-out-meta"));
  assert.ok(aiRow.all().some(el => el.className === "ws-cm-inbubble-meta"));
  assert.ok(userRow.all().some(el => el.className === "ws-cm-inbubble-meta"));

  // Decision (2125): exactly ONE optional sent check on user rows, zero on AI rows, zero read labels, zero double checks.
  const userChecks = userRow.all().filter(el => (el.getAttribute?.("class") || "").includes("ws-cm-sent-check"));
  assert.equal(userChecks.length, 1, "user row has exactly one sent check SVG");
  assert.equal(userChecks[0].children.length, 1, "single check path only, never double check");
  const aiChecks = aiRow.all().filter(el => (el.getAttribute?.("class") || "").includes("ws-cm-sent-check"));
  assert.equal(aiChecks.length, 0, "AI row has no sent check");
  assert.equal(popup.all().some(el => (el.className || "").includes("ws-cm-read") || (el.className || "").includes("dblcheck")), false);

  // Base CSS hides every new optional node by default, and theme files stay scoped with zero default rules.
  const baseCss = fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-messenger.css"), "utf8");
  for (const sel of [".ws-cm-channel-hash", ".ws-cm-date-divider", ".ws-cm-msg-av.user-av", ".ws-cm-inline-time", ".ws-cm-inbubble-meta", ".ws-cm-sent-check", ".ws-cm-send-lbl"]) {
    assert.ok(baseCss.includes(sel), "base CSS hides " + sel);
  }
  const stripComments = s => s.replace(/\/\*[\s\S]*?\*\//g, "");
  const popupThemesCss = stripComments(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-messenger-themes.css"), "utf8"));
  const compactThemesCss = stripComments(fs.readFileSync(path.join(__dirname, "assets", "dashboard-compact-themes.css"), "utf8"));
  assert.doesNotMatch(popupThemesCss, /data-cm-theme="default"/, "no default rules in popup themes CSS");
  assert.doesNotMatch(compactThemesCss, /data-cm-theme="default"/, "no default rules in compact themes CSS");
  assert.doesNotMatch(popupThemesCss, /:root\[data-cm-theme/, "no bare :root[data-cm-theme] in popup themes CSS");
  assert.doesNotMatch(compactThemesCss, /:root\[data-cm-theme/, "no bare :root[data-cm-theme] in compact themes CSS");
  assert.doesNotMatch(popupThemesCss, /\.ws-cm-md\b/, "popup themes CSS never touches .ws-cm-md inner structure");
  assert.doesNotMatch(popupThemesCss, /url\(\s*['"]?https?:/i, "no external URLs in popup themes CSS");
  assert.doesNotMatch(compactThemesCss, /url\(\s*['"]?https?:/i, "no external URLs in compact themes CSS");
  assert.match(popupThemesCss, /data:image\/svg\+xml/, "forest tile uses inline SVG data URI");
  assert.match(compactThemesCss, /data:image\/svg\+xml/, "compact forest tile uses inline SVG data URI");

  M.dispose();
});

test("Messenger popup normalizes data-cm-theme at mount and live syncs cmTheme to Brain iframe via postMessage", async () => {
  const posted = [];
  const doc = {
    documentElement: { getAttribute: k => (k === "data-theme" ? "dark" : null) },
    body: null,
    createElement: tag => {
      const el = makeFakeElement(tag, doc);
      if (tag === "iframe") {
        el.contentWindow = { postMessage: (payload, targetOrigin) => posted.push({ payload, targetOrigin }) };
      }
      return el;
    },
    createElementNS: (_ns, tag) => makeFakeElement(tag, doc),
    createTextNode: s => ({ nodeType: 3, textContent: String(s) }),
    addEventListener() {}
  };
  doc.body = makeFakeElement("body", doc);

  const { M } = loadCompanionWithMessenger({
    document: doc,
    window: {
      location: { origin: "http://127.0.0.1:41234" },
      wsCompanionConfig: { level: "messenger", messengerTheme: "unknown-preset" }
    }
  });
  M.mount({
    document: doc,
    fetch: async url => url === "/api/companion/brain"
      ? { ok: true, status: 200, json: async () => ({ ready: true, replyId: "brain-theme-1", harness: "codex", model: "m" }) }
      : { ok: true, status: 200, json: async () => snapshotWith([]) }
  });

  const popup = doc.body.children.find(el => el.id === "companion-messenger");
  assert.equal(popup.getAttribute("data-cm-theme"), "default", "unknown initial messengerTheme normalizes to default");

  M.open();
  await settle();
  const frame = popup.all().find(el => el.tagName === "IFRAME");
  assert.ok(frame, "Brain iframe mounted");

  // Load triggers appearance message carrying both fontMessenger and normalized cmTheme.
  posted.length = 0;
  frame.dispatchEvent({ type: "load" });
  const initApp = posted.find(m => m.payload.wsShell === "appearance");
  assert.ok(initApp, "load sends wsShell:appearance");
  assert.equal(initApp.payload.cmTheme, "default");
  assert.equal(typeof initApp.payload.fontMessenger, "string");

  // Live theme switches normalize valid vs invalid ids and forward to Brain without changing iframe src.
  const srcBefore = frame.getAttribute("src");
  for (const [input, want] of [
    ["butter", "butter"],
    ["skyline", "skyline"],
    ["channel", "channel"],
    ["mint", "mint"],
    ["forest", "forest"],
    ["default", "default"],
    ["bogus", "default"],
    ["", "default"],
    [null, "default"]
  ]) {
    posted.length = 0;
    M.syncMessengerTheme(input);
    assert.equal(popup.getAttribute("data-cm-theme"), want, `popup data-cm-theme for ${String(input)}`);
    const msg = posted.find(m => m.payload.wsShell === "appearance");
    assert.ok(msg, `appearance postMessage sent for ${String(input)}`);
    assert.equal(msg.payload.cmTheme, want, `Brain cmTheme normalized for ${String(input)}`);
  }
  assert.equal(frame.getAttribute("src"), srcBefore, "live switch never reloads Brain iframe");
  M.dispose();
});

test("Shell bridge appearance receiver validates cmTheme in compact frame only and never mutates non-compact frames", () => {
  const src = fs.readFileSync(path.join(__dirname, "assets", "dashboard-shell-bridge.js"), "utf8");
  const start = src.lastIndexOf('window.addEventListener("message", function (e) {');
  const end = src.indexOf('    if (typeof compact === "undefined" || !compact) {', start);
  assert.ok(start > 0 && end > start, "locate shell-bridge message listener");
  const snippet = src.slice(start, end);

  const runBridge = compact => {
    const attrs = {};
    const props = {};
    const root = {
      setAttribute(k, v) { attrs[k] = String(v); },
      getAttribute(k) { return attrs[k] ?? null; },
      removeAttribute(k) { delete attrs[k]; },
      style: {
        setProperty(k, v) { props[k] = String(v); },
        removeProperty(k) { delete props[k]; }
      }
    };
    const parent = { marker: "parent" };
    let onMessage = null;
    const win = {
      parent,
      WsShell: { message: d => (d && typeof d === "object" && typeof d.wsShell === "string" ? d : null) },
      WsAppearanceFonts: { sanitize: v => (typeof v === "string" ? v.trim() : "") },
      addEventListener(type, fn) { if (type === "message") onMessage = fn; }
    };
    const ctx = vm.createContext({
      window: win,
      location: { origin: "http://127.0.0.1:41234" },
      root,
      compact
    });
    vm.runInContext(snippet, ctx);
    assert.equal(typeof onMessage, "function");
    return {
      send: (data, { origin = "http://127.0.0.1:41234", source = parent } = {}) => onMessage({ origin, source, data }),
      attrs,
      props
    };
  };

  // Compact frame applies validated cmTheme and fontMessenger.
  const c = runBridge(true);
  for (const [raw, want] of [
    ["butter", "butter"], ["skyline", "skyline"], ["channel", "channel"],
    ["mint", "mint"], ["forest", "forest"], ["default", "default"],
    ["invalid-theme", "default"], ["", "default"], [42, "default"]
  ]) {
    c.send({ wsShell: "appearance", fontMessenger: "Georgia", cmTheme: raw });
    assert.equal(c.attrs["data-cm-theme"], want, `compact cmTheme for ${String(raw)}`);
    assert.equal(c.props["--ws-font-messenger"], "Georgia");
  }
  // Foreign origin or non-parent source is ignored.
  c.send({ wsShell: "appearance", cmTheme: "forest" }, { origin: "https://evil.example" });
  assert.equal(c.attrs["data-cm-theme"], "default", "foreign origin ignored");
  c.send({ wsShell: "appearance", cmTheme: "forest" }, { source: {} });
  assert.equal(c.attrs["data-cm-theme"], "default", "non-parent source ignored");
  // Font-only appearance message leaves data-cm-theme unchanged.
  c.send({ wsShell: "appearance", cmTheme: "skyline" });
  c.send({ wsShell: "appearance", fontMessenger: "Courier New" });
  assert.equal(c.attrs["data-cm-theme"], "skyline", "font-only message preserves data-cm-theme");
  assert.equal(c.props["--ws-font-messenger"], "Courier New");

  // Non-compact session frame ignores wsShell:appearance entirely.
  const nc = runBridge(false);
  nc.send({ wsShell: "appearance", fontMessenger: "Georgia", cmTheme: "forest" });
  assert.equal(nc.attrs["data-cm-theme"], undefined, "non-compact frame never receives data-cm-theme");
  assert.equal(nc.props["--ws-font-messenger"], undefined, "non-compact frame never receives --ws-font-messenger");
});

test('messenger resize coalesces refit, measures after preparation, and drops callbacks after dispose', () => {
  const listeners = {}, reads = [], writes = [], calls = [];
  let notifyResize;
  const h = makeMessengerHarness({ window: {
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    wsReadPhase(fn) { reads.push(fn); }, wsWritePhase(fn) { writes.push(fn); },
    WsCompanionMessengerResize: { attach(_popup, options) {
      notifyResize = options.onResize;
      return { refit() { calls.push('refit'); notifyResize(); }, size: () => ({ width: 360, height: 540 }), destroy() {} };
    } }
  } });
  let probes = 0;
  // Replace the placement input only; the real controller still computes
  // and applies its popup rectangle through production read/write phases.
  h.M.mount({ document: h.doc, getAnchorRect() { probes++; calls.push('read'); return { left: 0, right: 300, top: 300, bottom: 600 }; }, fetch: async () => ({ ok: false, status: 404 }) });
  calls.length = 0; probes = 0;
  const resize = listeners.resize.at(-1);
  assert.equal(resize.name, 'messengerResizeInvalidated');
  resize(); resize(); resize();
  assert.equal(writes.length, 1);
  assert.deepEqual(calls, [], 'resize event does no layout or DOM work');
  writes.shift()();
  assert.deepEqual(calls, ['refit'], 'onResize from refit does not duplicate placement');
  assert.equal(reads.length, 1);
  reads.shift()();
  assert.equal(probes, 1);
  assert.equal(writes.length, 1);
  writes.shift()();
  resize(); h.M.dispose();
  while (writes.length) writes.shift()();
  assert.equal(reads.length, 0, 'retired resize preparation schedules no geometry');
});


test('ready Brain Escape closes only the unpinned messenger and validates origin and source', async () => {
  const listeners = {};
  const h = makeMessengerHarness({ window: {
    location: { origin: 'http://fixture.test' },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); }
  } });
  const button = makeFakeElement('button', h.doc);
  h.M.mount({ document: h.doc, getChatButton: () => button,
    fetch: async () => ({ ok: true, json: async () => ({ ready: true, replyId: 'brain' }) }) });
  h.M.open();
  await new Promise(resolve => setImmediate(resolve));
  const popup = h.doc.body.children.findLast(el => el.id === 'companion-messenger');
  const frame = popup.all().find(el => el.tagName === 'IFRAME');
  assert.ok(frame, 'ready Brain owns the focused child frame');
  frame.contentWindow = { postMessage() {} };
  const key = extra => { for (const fn of listeners.message) fn({ source: frame.contentWindow,
    origin: 'http://fixture.test', data: { wsShell: 'key', key: 'esc' }, ...extra }); };
  key({ origin: 'http://foreign.test' }); key({ source: {} });
  assert.equal(h.M.isOpen(), true, 'untrusted key messages do not close the messenger');
  const pin = popup.all().find(el => el.dataset?.action === 'toggle-pin');
  pin.dispatchEvent({ type: 'click' }); key();
  assert.equal(h.M.isOpen(), true, 'pinned floating messenger stays open');
  pin.dispatchEvent({ type: 'click' }); key();
  assert.equal(h.M.isOpen(), false);
  assert.equal(button.focused, true, 'Escape returns focus to the narrow entry');
  h.M.dispose();
});


test('phased popup placement coalesces and cannot overwrite a newer synchronous placement', () => {
  const reads = [], writes = [];
  const h = makeMessengerHarness({ window: {
    wsReadPhase(fn) { reads.push(fn); }, wsWritePhase(fn) { writes.push(fn); }
  } });
  let left = 20, probes = 0;
  h.M.mount({ document: h.doc, placePopup() { probes++; return { left, top: 30, width: 300, height: 400 }; },
    fetch: async () => ({ ok: false, status: 404 }) });
  probes = 0;
  h.M.repositionPhased(); h.M.repositionPhased();
  assert.equal(reads.length, 1);
  assert.equal(probes, 0);
  reads.shift()();
  assert.equal(probes, 1);
  left = 80; h.M.reposition();
  writes.shift()();
  const popup = h.doc.body.children.findLast(el => el.id === 'companion-messenger');
  assert.equal(popup.style.left, '80px', 'queued old snapshot cannot overwrite a newer placement');
  h.M.repositionPhased(); h.M.dispose();
  reads.shift()();
  assert.equal(writes.length, 0, 'retired placement does not publish');
});


test('compact Brain key relay forwards only unhandled Escape with no child modal', () => {
  const source = fs.readFileSync(path.join(__dirname, 'assets/dashboard-shell-bridge.js'), 'utf8');
  const helper = source.match(/^  function shFrameEscape\(e\) \{[\s\S]*?^  \}/m)?.[0];
  assert.ok(helper);
  assert.ok(source.includes('if (typeof compact !== "undefined" && compact) doc.addEventListener("keydown", shFrameEscape);'));
  const messages = []; let modal = null;
  const ctx = { doc: { querySelector: () => modal }, shPost: (kind, data) => messages.push([kind, data.key]) };
  vm.createContext(ctx); vm.runInContext(helper, ctx);
  const key = extra => ctx.shFrameEscape({ key: 'Escape', defaultPrevented: false, isComposing: false, keyCode: 27, ...extra });
  key({ defaultPrevented: true }); key({ isComposing: true }); key({ keyCode: 229 }); key({ key: 'Enter' });
  modal = {}; key();
  assert.deepEqual(messages, []);
  modal = null; key();
  assert.deepEqual(messages, [['key', 'esc']]);
});


test('queued compact shown and focus messages cannot revive a closed messenger', () => {
  const source = fs.readFileSync(path.join(__dirname, 'assets/dashboard-shell-bridge.js'), 'utf8');
  const helper = source.match(/^  function shCompactHostClosed\(\) \{[\s\S]*?^  \}/m)?.[0];
  assert.ok(helper);
  const shown = source.slice(source.indexOf('      if (m.wsShell === "shown") {'), source.indexOf('      } else if (m.wsShell === "companion-gate")'));
  const focus = source.slice(source.indexOf('      } else if (m.wsShell === "companion-focus") {'), source.indexOf('      } else if (m.wsShell === "search")'));
  const calls = [];
  let open = true;
  const ctx = { compact: true, window: { parent: { WsCompanionMessenger: { isOpen: () => open } } },
    m: { wsShell: 'shown', shown: true }, shHidden: false, ctext: { focus() { calls.push('focus'); } },
    hideFrameNow() { ctx.shHidden = true; calls.push('hide'); },
    syncPageVisibility() {}, shUnstage() {}, showRegions() { calls.push('show'); }, pauseDocFrames() {},
    mountFramesPaced() {}, boardRevealSchedule() {}, tickTimes() {}, entryJumpRunPending() {},
    doc: {}, shTrackerRev: null, queue() {}, shPost() {} };
  vm.createContext(ctx); vm.runInContext(helper, ctx);
  const receiveShown = 'function receiveShown() {' + shown + '}}';
  const receiveFocus = 'function receiveFocus() {' + focus.replace('      } else if', '      if') + '}}';
  vm.runInContext(receiveShown + receiveFocus, ctx);
  ctx.m.wsShell = "shown"; ctx.receiveShown(); ctx.m.wsShell = "companion-focus"; ctx.receiveFocus();
  assert.deepEqual(calls, ['show', 'focus']);
  calls.length = 0; open = false;
  ctx.m.wsShell = "shown"; ctx.receiveShown(); ctx.m.wsShell = "companion-focus"; ctx.receiveFocus();
  assert.deepEqual(calls, ['hide'], 'queued open messages leave the closed Brain hidden and never steal trigger focus');
  ctx.compact = false;
  assert.equal(ctx.shCompactHostClosed(), false, 'ordinary session frames keep their shell visibility contract');
  ctx.compact = true; delete ctx.window.parent.WsCompanionMessenger;
  assert.equal(ctx.shCompactHostClosed(), false, 'standalone compact frames need no messenger host');
});
