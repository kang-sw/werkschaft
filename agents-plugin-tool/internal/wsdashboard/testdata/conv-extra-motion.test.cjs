const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { installDocumentFragments } = require("./document-fragments.cjs");
const { readAssetSource } = require("./asset-source.cjs");

const assetsDir = path.resolve(__dirname, "../assets");
const adapterOnlySource = readAssetSource("wsdashboard", "dashboard-conv-motion.js");
const motionSource = fs.readFileSync(path.join(assetsDir, "generated", "conv-motion-classic.mjs"), "utf8") + "\n" +
  adapterOnlySource;
const streamSource = readAssetSource("wsdashboard", "dashboard-stream.js");
const dashboardSource = ["dashboard.js", "dashboard-layout-answers.js"].map(f => fs.readFileSync(path.join(assetsDir, f), "utf8")).join("");

function makeCanvasCtx(log) {
  const grad = { addColorStop() {} };
  return {
    setTransform() {},
    clearRect(x, y, w, h) { log.clears++; },
    save() {},
    restore() {},
    translate() {},
    rotate() {},
    scale() {},
    beginPath() {},
    closePath() {},
    moveTo() {},
    lineTo() {},
    arc(x, y, r) { log.arcs.push({ x, y, r }); },
    ellipse() {},
    rect() {},
    fill() { log.fills++; },
    stroke() { log.strokes++; },
    fillText(text, x, y) { log.texts.push({ text, x, y }); },
    measureText(text) { return { width: String(text || "").length * 7 }; },
    createRadialGradient() { return grad; },
    createLinearGradient() { return grad; }
  };
}

function events(listeners) {
  return {
    addEventListener(ev, fn) { (listeners[ev] ||= []).push(fn); },
    removeEventListener(ev, fn) {
      if (listeners[ev]) listeners[ev] = listeners[ev].filter(f => f !== fn);
    },
    dispatchEvent(ev) { listeners[ev.type]?.slice().forEach(fn => fn(ev)); }
  };
}

function makeFakeElement(tag, opts = {}) {
  const attrs = { ...opts.attrs };
  const classes = new Set(opts.classes || []);
  const listeners = Object.create(null);
  const children = [], props = new Map();
  const el = {
    tagName: tag.toUpperCase(),
    id: opts.id || "",
    get className() { return Array.from(classes).join(" "); },
    set className(v) {
      classes.clear();
      String(v || "").split(/\s+/).forEach(c => { if (c) classes.add(c); });
    },
    textContent: opts.textContent || "",
    title: "",
    hidden: !!opts.hidden,
    parentNode: null,
    ownerDocument: opts.ownerDocument || null,
    innerHTML: "",
    children,
    get firstChild() { return children[0] || null; },
    get nextSibling() {
      const p = el.parentNode;
      if (!p) return null;
      return p.children[p.children.indexOf(el) + 1] || null;
    },
    style: {
      setProperty(k, v) { props.set(String(k), String(v)); },
      removeProperty(k) { props.delete(String(k)); },
      getPropertyValue(k) { return props.get(String(k)) ?? ""; }
    },
    get isConnected() { for (let n = el; n; n = n.parentNode) if (n._connRoot) return true; return false; },
    _rect: opts.rect || { left: 0, top: 0, width: 100, height: 24, right: 100, bottom: 24 },
    _ctxLog: { clears: 0, fills: 0, strokes: 0, arcs: [], texts: [] },
    classList: {
      add(...cs) { cs.forEach(c => classes.add(c)); },
      remove(...cs) { cs.forEach(c => classes.delete(c)); },
      contains(c) { return classes.has(c); },
      toggle(c, on) { if (on === undefined) on = !classes.has(c); if (on) classes.add(c); else classes.delete(c); return on; }
    },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return Object.hasOwn(attrs, k) ? attrs[k] : null; },
    hasAttribute(k) { return Object.hasOwn(attrs, k); },
    removeAttribute(k) { delete attrs[k]; },
    appendChild(child) {
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = el;
      children.push(child);
      return child;
    },
    insertBefore(child, ref) {
      if (child.parentNode) child.parentNode.removeChild(child);
      const idx = ref ? children.indexOf(ref) : -1;
      if (idx < 0) children.push(child);
      else children.splice(idx, 0, child);
      child.parentNode = el;
      return child;
    },
    removeChild(child) {
      const idx = children.indexOf(child);
      if (idx >= 0) children.splice(idx, 1);
      child.parentNode = null;
      return child;
    },
    get attributes() { return Object.keys(attrs).map(name => ({ name, value: attrs[name] })); },
    replaceWith(next) {
      const parent = el.parentNode;
      if (!parent) return;
      parent.children[parent.children.indexOf(el)] = next;
      next.parentNode = parent;
      el.parentNode = null;
    },
    ...events(listeners),
    listenerCount() { return Object.values(listeners).reduce((n, a) => n + a.length, 0); },
    getBoundingClientRect() {
      const r = el._rect;
      return { left: r.left, top: r.top, width: r.width, height: r.height, right: r.left + r.width, bottom: r.top + r.height };
    },
    getContext() {
      if (!el._ctx) el._ctx = makeCanvasCtx(el._ctxLog);
      return el._ctx;
    },
    matches(sel) {
      if (sel.includes("summary.au-row")) return (el.tagName === "SUMMARY" && classes.has("au-row")) || classes.has("au-do-head");
      return false;
    },
    closest(sel) {
      if (sel === "[data-motion-mute]" && attrs["data-motion-mute"]) return el;
      if (sel === ".au-do-child" && classes.has("au-do-child")) return el;
      if (sel === ".au-do-child[data-do-id]" && classes.has("au-do-child") && Object.hasOwn(attrs, "data-do-id")) return el;
      return el.parentNode && el.parentNode.closest ? el.parentNode.closest(sel) : null;
    },
    querySelector(sel) { return el.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const res = [];
      function matches(node) {
        if (sel === ".clive") return node.classList.contains("clive");
        if (sel === ".activity" || sel === ".clive .activity") return node.classList.contains("activity");
        if (sel === ".spin") return node.classList.contains("spin");
        if (sel === "[data-motion-mute]") return node.hasAttribute("data-motion-mute");
        if (sel === "[data-conv-turn] .turn-tok" || sel === "[data-conv-turn-tokens]") return node.classList.contains("turn-tok");
        if (sel === ".au-do-head[data-do-group]") return node.classList.contains("au-do-head") && node.hasAttribute("data-do-group");
        if (sel === '.au-do-child[data-do-id] summary.au-row[data-sumi="spawn"]') {
          return node.tagName === "SUMMARY" && node.classList.contains("au-row") && node.getAttribute("data-sumi") === "spawn" && !!node.closest(".au-do-child[data-do-id]");
        }
        if (sel === "summary.au-row[data-call]") return node.tagName === "SUMMARY" && node.classList.contains("au-row") && node.hasAttribute("data-call");
        if (/^\.(d-wsdp-(chips|rowchip|robots)|row-content|au-tool|au-pv)$/.test(sel)) return node.classList.contains(sel.slice(1));
        if (sel === "pre.au-call-input") return node.tagName === "PRE" && node.classList.contains("au-call-input");
        if (sel.includes("summary.au-row")) return (node.tagName === "SUMMARY" && node.classList.contains("au-row")) || node.classList.contains("au-do-head");
        if (sel === ".au-tok:not(:empty)") return node.classList.contains("au-tok") && !!node.textContent;
        if (sel === "[data-conv-turn-summary]") return node.hasAttribute("data-conv-turn-summary");
        return false;
      }
      function walk(node) {
        for (const ch of node.children) {
          el.onVisit?.(ch);
          if (matches(ch)) res.push(ch);
          walk(ch);
        }
      }
      walk(el);
      return res;
    }
  };
  return el;
}

function createHarness(opts = {}) {
  const docListeners = Object.create(null);
  const winListeners = Object.create(null);
  const storageMap = new Map(Object.entries(opts.initialStorage || {}));
  let rafSeq = 0;
  const rafStats = { requests: 0 };
  const rafQueue = new Map();
  let nowMs = 100000;
  let perfMs = 1000;

  const root = makeFakeElement("html", { attrs: { "data-theme": opts.theme || "dark" } });
  const grid = makeFakeElement("main", { id: "grid", classes: ["dgrid", "live"], attrs: { "data-layout": "auto", "data-tab": "convo", "data-ctab": "convo" }, rect: { left: 0, top: 0, width: 520, height: 320 } });
  const convo = makeFakeElement("section", { id: "convo", classes: ["convo"], rect: { left: 0, top: 0, width: 520, height: 320 } });
  const convlive = makeFakeElement("div", { id: "r-convlive" });
  const entriesEl = makeFakeElement("div", { id: "r-entries" });
  convo.appendChild(entriesEl);
  convo.appendChild(convlive);
  grid.appendChild(convo);

  const gmenuBtnOn = makeFakeElement("button", { attrs: { "data-extra-motion": "on", "aria-pressed": "true" } });
  const gmenuBtnOff = makeFakeElement("button", { attrs: { "data-extra-motion": "off", "aria-pressed": "false" } });

  const doc = {
    hidden: !!opts.hidden,
    documentElement: root,
    body: makeFakeElement("body"),
    createElement(tag) {
      const el = makeFakeElement(tag, tag === "canvas" ? { rect: { left: 0, top: 0, width: 520, height: 320 }, ownerDocument: doc } : { ownerDocument: doc });
      if (tag === "canvas" && opts.worker) workerCanvas(el);
      return el;
    },
    getElementById(id) {
      if (id === "convo") return convo;
      if (id === "grid") return grid;
      if (id === "r-convlive") return convlive;
      return null;
    },
    ...events(docListeners),
    contains(node) {
      for (let n = node; n; n = n.parentNode) if (n === doc || n._connRoot) return true;
      return false;
    }
  };
  root._connRoot = true;
  grid._connRoot = true;
  doc.body._connRoot = true;

  function workerCanvas(el) {
    el.ownerDocument = doc;
    el._getContextCalls = 0;
    el._rectReads = 0;
    Object.setPrototypeOf(el, win.HTMLCanvasElement.prototype);
    const getContext = el.getContext;
    el.getContext = id => {
      if (el._transferred) throw new Error("InvalidStateError: transferred canvas");
      el._getContextCalls++;
      return getContext(id);
    };
    const rect = el.getBoundingClientRect;
    el.getBoundingClientRect = () => { el._rectReads++; return rect(); };
  }

  let reducedMatches = !!opts.reducedMotion;
  const mqlListeners = [];
  const mql = {
    get matches() { return reducedMatches; },
    addEventListener(ev, fn) { if (ev === "change") mqlListeners.push(fn); },
    removeEventListener(ev, fn) {
      const idx = mqlListeners.indexOf(fn);
      if (idx >= 0) mqlListeners.splice(idx, 1);
    },
    setMatches(v) {
      reducedMatches = !!v;
      mqlListeners.slice().forEach(fn => fn({ matches: reducedMatches }));
    }
  };

  const win = {
    devicePixelRatio: 2,
    performance: { now: () => perfMs },
    localStorage: {
      getItem: k => (storageMap.has(k) ? storageMap.get(k) : null),
      setItem: (k, v) => { storageMap.set(k, String(v)); },
      removeItem: k => { storageMap.delete(k); }
    },
    matchMedia(q) {
      if (q.includes("prefers-reduced-motion")) return mql;
      return { matches: (opts.theme || "dark") === "dark", addEventListener() {}, removeEventListener() {} };
    },
    requestAnimationFrame(cb) {
      rafStats.requests++;
      const id = ++rafSeq;
      rafQueue.set(id, cb);
      return id;
    },
    cancelAnimationFrame(id) {
      rafQueue.delete(id);
    },
    ...events(winListeners)
  };

  const workers = [];
  const phaseQueue = [];
  if (opts.worker) {
    win.OffscreenCanvas = class {};
    win.HTMLCanvasElement = class {
      transferControlToOffscreen() {
        if (this._transferred || this._ctx) throw new Error("InvalidStateError");
        this._transferred = true;
        return new win.OffscreenCanvas();
      }
    };
    win.Blob = class { constructor(parts, o) { this.parts = parts; this.type = o && o.type; } };
    win.URL = { createObjectURL: () => "blob:fake/conv-motion", revokeObjectURL() {} };
    win.Worker = class {
      constructor(url, o) { this.url = url; this.options = o; this.posted = []; this.onmessage = null; this.onerror = null; this.terminated = false; workers.push(this); }
      postMessage(message, transfer) { this.posted.push({ message, transfer: transfer || [] }); }
      terminate() { this.terminated = true; }
      emit(data) { if (this.onmessage) this.onmessage({ data }); }
      fail(message) { if (this.onerror) this.onerror({ message, preventDefault() {} }); }
    };
    function schedule(phase, fn, { owner, key }) {
      const job = { phase, fn, owner, key };
      phaseQueue.push(job);
      return {
        queued: true,
        cancel() {
          const index = phaseQueue.indexOf(job);
          if (index >= 0) phaseQueue.splice(index, 1);
        }
      };
    }
    win.wsReadPhase = (fn, job) => schedule("read", fn, job);
    win.wsWritePhase = (fn, job) => schedule("write", fn, job);
  }
  function flushPhases() {
    let ran = 0;
    while (phaseQueue.length) { phaseQueue.shift().fn(); ran++; }
    return ran;
  }

  class CustomEventPolyfill {
    constructor(type, init) { this.type = type; this.detail = init && init.detail; }
  }

  let extraMotionState = opts.initialExtraMotion !== undefined ? !!opts.initialExtraMotion : true;
  function setExtraMotionMock(v, user) {
    extraMotionState = !(v === false || v === "off" || v === "0" || v === "false");
    const attr = extraMotionState ? "on" : "off";
    root.setAttribute("data-extra-motion", attr);
    gmenuBtnOn.setAttribute("aria-pressed", String(attr === "on"));
    gmenuBtnOff.setAttribute("aria-pressed", String(attr === "off"));
    if (user) win.localStorage.setItem("ws.dashboard.extraMotion", attr);
    doc.dispatchEvent(new CustomEventPolyfill("ws-extra-motion", { detail: { enabled: extraMotionState } }));
  }

  const resetHooks = [], bootHooks = [], timers = new Map();
  let timerSeq = 0, observed = 0;
  const frameDeadlines = new Map();
  if (opts.manualTimers) win.ResizeObserver = class {
    observe() { observed++; }
    disconnect() { observed--; }
  };
  const clearTimer = id => {
    if (timers.has(id)) { timers.delete(id); frameDeadlines.delete(id); }
    else clearTimeout(id);
  };
  const timerStats = { arms: 0, delays: [] };
  const fakeSetTimeout = (fn, ms) => {
    timerStats.arms++;
    timerStats.delays.push(ms);
    if (opts.manualTimers || (ms > 60 && ms <= 1000 / 15)) {
      const id = --timerSeq;
      timers.set(id, { fn, due: nowMs + ms });
      if (ms > 60 && ms <= 1000 / 15) frameDeadlines.set(id, perfMs + ms);
      return id;
    }
    return setTimeout(fn, ms);
  };
  class FakeDate extends Date {
    static now() { return nowMs; }
  }

  const sandbox = {
    window: win,
    document: doc,
    doc,
    root,
    convo,
    grid,
    extraMotion: extraMotionState,
    shHidden: false,
    setExtraMotion: setExtraMotionMock,
    wsT: k => ({ "js.motion.off": "모션 끄기", "js.motion.off.title": "Extra Motion 끄기" }[k] || k),
    CustomEvent: CustomEventPolyfill,
    setTimeout: fakeSetTimeout,
    clearTimeout: clearTimer,
    onSessionReset: fn => resetHooks.push(fn),
    onSessionBoot: fn => bootHooks.push(fn),
    Math: opts.manualTimers ? Object.assign(Object.create(Math), { random: () => 0.5 }) : Math,
    Date: FakeDate,
    parseInt,
    String,
    Object,
    Array,
    Number,
    console
  };
  win.window = win;
  if (opts.worker) {
    win.document = doc;
    vm.runInNewContext(fs.readFileSync(path.join(assetsDir, "../../wswhiteboard/assets/activity-lease.js"), "utf8"), sandbox);
  }
  vm.runInNewContext(fs.readFileSync(path.join(assetsDir, "hold-confirm.js"), "utf8"), sandbox);
  const engineListenerBaseline = [...Object.values(docListeners), ...Object.values(winListeners), mqlListeners].reduce((n, a) => n + a.length, 0);
  Object.assign(sandbox, opts.motionGlobals);
  vm.runInNewContext(opts.noCore ? adapterOnlySource : motionSource, sandbox);

  if (opts.stream) {
    sandbox.q = () => [];
    vm.runInNewContext(streamSource.match(/\n  var sseOn = [\s\S]*?\n  function connected\(on\) \{[\s\S]*?\n  \}\n/)[0], sandbox);
  }

  const overlay = grid.children.find(c => c.className === "d-conv-motion-overlay");
  assert.ok(overlay, "overlay wrapper mounted on swap-stable #grid host");
  assert.equal(overlay.getAttribute("aria-hidden"), "true");
  assert.equal(overlay.hidden, true);
  const canvas = overlay.children.find(c => c.tagName === "CANVAS");
  assert.ok(canvas, "canvas mounted inside .d-conv-motion-overlay");
  canvas._rect = { left: 0, top: 0, width: 520, height: 320 };

  function setLiveDOM({ phase = "idle", hosted = false, tool = "", done = 0, failed = 0, turn = "100", turnTokens = 0, estimated = false, activityAt = nowMs, hasActivity = phase !== "idle", spinTop = 122 }) {
    convlive.children.length = 0;
    const clive = makeFakeElement("div", {
      classes: ["conv", "clive"],
      attrs: {
        "data-phase": phase,
        "data-done": String(done),
        "data-failed": String(failed),
        "data-turn": String(turn),
        "data-turn-tokens": String(estimated ? 0 : turnTokens),
        "data-activity-at": String(activityAt)
      }
    });
    if (hosted) clive.setAttribute("data-live-hosted", "1");
    if (tool) clive.setAttribute("data-tool", tool);

    if (hasActivity) {
      const act = makeFakeElement("div", { classes: ["activity"], rect: { left: 14, top: spinTop - 2, width: 260, height: 22 } });
      const spin = makeFakeElement("span", { classes: ["spin"], rect: { left: 16, top: spinTop, width: 24, height: 18 } });
      act.appendChild(spin);
      clive.appendChild(act);
    }
    convlive.appendChild(clive);
    sandbox.convMotionSync();
    return clive;
  }

  function stepRaf(frames = 1, dtMs = 16) {
    for (let i = 0; i < frames; i++) {
      perfMs += dtMs;
      for (const [id, due] of frameDeadlines) {
        if (due > perfMs) continue;
        const fn = timers.get(id)?.fn;
        frameDeadlines.delete(id);
        timers.delete(id);
        if (fn) fn();
      }
      const entries = Array.from(rafQueue.entries());
      rafQueue.clear();
      for (const [, cb] of entries) cb(perfMs);
    }
  }

  return {
    WsConvMotion: sandbox.WsConvMotion,
    get engine() { return sandbox.WsConvMotion.getInstance(); },
    reset() { resetHooks.forEach(fn => fn()); },
    boot() { bootHooks.forEach(fn => fn()); },
    timers,
    connected: sandbox.connected,
    advanceTimers(ms) {
      nowMs += ms;
      for (const [id, { fn, due }] of timers) {
        if (due > nowMs) continue;
        clearTimer(id);
        fn();
      }
    },
    flushTimers() { const pending = [...timers.values()]; timers.clear(); frameDeadlines.clear(); pending.forEach(({ fn }) => fn()); },
    listenerCount() { return [...Object.values(docListeners), ...Object.values(winListeners), mqlListeners].reduce((n, a) => n + a.length, 0) - engineListenerBaseline + convo.listenerCount(); },
    observedCount: () => observed,
    doc,
    win,
    root,
    grid,
    convo,
    convlive,
    canvas,
    mql,
    rafQueue,
    rafStats,
    storageMap,
    gmenuBtnOn,
    gmenuBtnOff,
    setExtraMotion: setExtraMotionMock,
    setLiveDOM,
    entriesEl,
    addHistoricalTurn(top = 14) {
      const sum = makeFakeElement("summary", { classes: ["conv-row", "d-turn-sum"], attrs: { "data-conv-turn": "1" } });
      const tok = makeFakeElement("span", { classes: ["turn-tok"], attrs: { "data-conv-turn-tokens": "" }, textContent: "+1.2k tok", rect: { left: 300, top, width: 60, height: 20 } });
      const log = { adds: [], rectReads: 0 };
      const add = tok.classList.add;
      tok.classList.add = (...cs) => { log.adds.push(...cs); add(...cs); };
      const rect = tok.getBoundingClientRect;
      tok.getBoundingClientRect = () => { log.rectReads++; return rect(); };
      sum.appendChild(tok);
      entriesEl.appendChild(sum);
      return { sum, tok, log };
    },
    addToolRow(call, label = "+120") {
      const row = makeFakeElement("summary", { classes: ["au-row"], attrs: { "data-call": call }, rect: { left: 20, top: 200, width: 400, height: 22 } });
      const tok = makeFakeElement("span", { classes: ["au-tok"], textContent: label, rect: { left: 340, top: 202, width: 40, height: 18 } });
      row.appendChild(tok);
      entriesEl.appendChild(row);
      sandbox.convMotionSync("entries", [row]);
      return { row, tok };
    },
    convMotionSync: sandbox.convMotionSync,
    timerStats,
    workers,
    phaseQueue,
    flushPhases,
    stepRaf,
    now: () => nowMs,
    advanceNow(ms) { nowMs += ms; }
  };
}

test("classifyTool maps all 5 tool families and falls back unknown tools to file", t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  const { classifyTool } = h.WsConvMotion;

  const families = {
    exec: ["ws/exec.shell", "ws/exec.run", "mcp_ws_exec_shell", "run_command", "bash"],
    tickets: ["ws/tickets.query", "ws/tickets.move", "ws/whiteboard.write", "ws/todo.add", "ws/agenda.set", "ws/playbook.render"],
    agent: ["ws/agent.spawn", "ws/mailbox.send", "mcp_ws_agent_list", "swarm"],
    git: ["ws/git.commit", "ws/git.diff", "ws/worktree.acquire", "ws/rationale.query"],
    file: ["read_file", "edit_file", "grep_search", "custom_unknown_tool", ""]
  };
  for (const [kind, tools] of Object.entries(families)) {
    for (const tool of tools) assert.equal(classifyTool(tool), kind, tool);
  }
  h.engine.destroy();
});

test("state machine transitions idle -> thinking -> pop-in -> sway -> counter-only anchor ring -> 0 rAF", t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  assert.equal(h.rafQueue.size, 0, "idle starts at 0 rAF");
  assert.equal(h.engine.getState().canvasHidden, true);

  h.setLiveDOM({ phase: "thinking", done: 1, turn: "t1", turnTokens: 1000 });
  assert.equal(h.engine.getState().runnerMode, "thinking");
  assert.equal(h.engine.getState().catId, "thinking");
  assert.equal(h.rafQueue.size, 1, "thinking schedules 1 rAF");
  assert.equal(h.engine.getState().canvasHidden, false);
  h.stepRaf(5, 34);

  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "t1", turnTokens: 1000 });
  assert.equal(h.engine.getState().runnerMode, "sway");
  assert.equal(h.engine.getState().catId, "exec");
  h.stepRaf(10, 16);

  h.setLiveDOM({ phase: "tool", tool: "ws/git.diff", done: 2, turn: "t1", turnTokens: 1340 });
  assert.equal(h.engine.getState().impacts, 1, "single local ring");
  assert.equal(h.engine.getState().catId, "git", "next tool category active");
  let sawPopup = false;
  for (let i = 0; i < 40; i++) {
    h.stepRaf(1, 16);
    if (h.engine.getState().popups.length) sawPopup = true;
  }
  assert.equal(sawPopup, false, "no +m popup for counter-only pulses");
  assert.equal(h.engine.getState().impacts, 0, "ring is short-lived (<0.64s)");

  h.setLiveDOM({ phase: "idle", done: 2, failed: 1, turn: "t1", turnTokens: 1520 });
  assert.equal(h.engine.getState().runnerMode, "idle");
  assert.equal(h.engine.getState().impacts, 0, "no ring without a visible anchor");
  h.stepRaf(120, 25);
  assert.equal(h.rafQueue.size, 0, "rAF cancels back to 0");
  assert.equal(h.engine.getState().canvasHidden, true, "canvas hides on idle");
});

test("counter-only deltas emit at most one local ring, only when the anchor is visible", t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "d1" });
  h.stepRaf(4, 16);

  h.setLiveDOM({ phase: "tool", tool: "ws/git.diff", done: 3, failed: 2, turn: "d1" });
  assert.equal(h.engine.getState().impacts, 1);
  const st = h.engine.getState();
  assert.equal(st.anchorX, 28);
  assert.equal(st.anchorY, 131);
  assert.equal(st.popups.length, 0);
  h.canvas._ctxLog.arcs.length = 0;
  h.stepRaf(1, 16);
  assert.ok(h.canvas._ctxLog.arcs.some(a => a.x === 28 && a.y === 131 && a.r > 4), "ring drawn at the spinner anchor");
  h.stepRaf(40, 16);
  assert.equal(h.engine.getState().impacts, 0);

  h.setLiveDOM({ phase: "tool", tool: "ws/git.diff", done: 4, failed: 2, turn: "d1", spinTop: 900 });
  assert.equal(h.engine.getState().impacts, 0, "offscreen anchor never fires");
  h.setLiveDOM({ phase: "idle", done: 5, failed: 2, turn: "d1" });
  assert.equal(h.engine.getState().impacts, 0, "hidden anchor never fires");
});

test("turnless snapshots stop being suppressed after the turn goes idle", t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", turn: "" });
  h.stepRaf(3, 16);
  h.addToolRow("call-n1");
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "" });
  assert.equal(h.engine.getState().impacts, 0, "covered by the arrival within the turn");
  h.setLiveDOM({ phase: "idle", done: 1, turn: "" });
  h.stepRaf(60, 16);
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "" });
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 2, turn: "" });
  assert.equal(h.engine.getState().impacts, 1, "next turnless turn pulses again");
});

test("counter-only pulse respects reduced motion and the animation gate", t => {
  const h = createHarness({ reducedMotion: true });
  t.after(() => h.engine.destroy());
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "r1" });
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 2, failed: 1, turn: "r1" });
  assert.equal(h.engine.getState().impacts, 0);
  assert.equal(h.rafQueue.size, 0);
});

test("per-call arrivals still flash the tool row's own .au-tok and nothing else", t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  const hist = h.addHistoricalTurn();
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", turn: "a1" });
  h.stepRaf(2, 16);
  const { tok } = h.addToolRow("call-1", "+120");
  assert.deepEqual(Array.from(h.engine.getState().arrivals), ["tool"]);
  let flashed = false;
  for (let i = 0; i < 120 && !flashed; i++) {
    h.stepRaf(1, 16);
    flashed = tok.classList.contains("d-motion-tok-flash");
  }
  assert.equal(flashed, true, "arrival lands on the row's own .au-tok");
  h.stepRaf(160, 16);
  assert.equal(tok.classList.contains("d-motion-tok-flash"), false, "flash is retired with the arrival");
  assert.deepEqual(hist.log.adds, [], "historical turn footer is never touched");
});

test("counter deltas never chase or mutate historical [data-conv-turn] .turn-tok rows", t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  const hist = h.addHistoricalTurn(-500);
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "b1", turnTokens: 100 });
  h.stepRaf(3, 16);
  h.setLiveDOM({ phase: "tool", tool: "ws/git.diff", done: 2, turn: "b1", turnTokens: 300 });
  h.setLiveDOM({ phase: "tool", tool: "ws/git.diff", done: 3, failed: 1, turn: "b1", turnTokens: 500 });
  h.stepRaf(80, 16);
  assert.deepEqual(hist.log.adds, [], "no flash/shake classes on historical footers");
  assert.equal(hist.log.rectReads, 0, "historical footer geometry is never measured");
  assert.equal(hist.tok.classList.contains("d-motion-tok-flash"), false);
  const st = h.engine.getState();
  assert.equal("flights" in st, false, "legacy flights are retired");
  assert.equal("targetX" in st, false);
});

for (const minimal of [false, true]) test(`per-call rows suppress success pulses, minimal=${minimal}`, t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  const turn = { phase: "tool", tool: "ws/exec.shell", turn: "c1" };
  h.setLiveDOM(turn);
  h.stepRaf(3, 16);
  if (minimal) {
    const row = makeFakeElement("summary", { classes: ["au-row"], attrs: { "data-call": "c1" } });
    delete row.matches;
    h.engine.syncEntries([h.entriesEl.appendChild(row)], true);
  } else h.addToolRow("call-c1");
  assert.equal(h.engine.getState().arrivals.length, 1);
  h.setLiveDOM({ ...turn, done: 1 });
  assert.equal(h.engine.getState().impacts, 0, "ok delta covered by the arrival");
  h.setLiveDOM({ ...turn, done: 1, failed: 1 });
  assert.equal(h.engine.getState().impacts, 1);

  h.stepRaf(60, 16);
  h.setLiveDOM({ phase: "thinking", turn: "c2" });
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "c2" });
  assert.equal(h.engine.getState().impacts, 1, "counter-only turn pulses once");
});

test("0 rAF enforced on 1s hold-to-mute (plain click and early release never mute), Settings OFF, visibilitychange hidden, prefers-reduced-motion, and stale busy state", async t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());
  const clive = h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "t4", turnTokens: 400 });
  assert.equal(h.rafQueue.size, 1);
  const act = clive.querySelector(".activity");
  const muteBtn = act.querySelector("[data-motion-mute]");
  assert.ok(muteBtn, "inline hover mute button injected inside .activity");
  assert.equal(act.getAttribute("data-motion-active"), "1");
  assert.ok(h.win.WsHoldConfirm, "hold-confirm.js loaded into the harness sandbox");

  h.doc.dispatchEvent({ type: "click", target: muteBtn, preventDefault() {}, stopPropagation() {} });
  assert.equal(h.rafQueue.size, 1, "plain click must not cancel rAF");
  assert.equal(h.engine.getState().enabled, true, "plain click must not disable Extra Motion");
  assert.equal(h.storageMap.has("ws.dashboard.extraMotion"), false, "plain click must not persist off");

  h.doc.dispatchEvent({ type: "pointerdown", target: muteBtn, button: 0, isPrimary: true, pointerId: 7, clientX: 50, clientY: 12, preventDefault() {}, stopPropagation() {} });
  assert.ok(muteBtn.classList.contains("d-hold-active"), "pointerdown arms the 1s hold bar");
  await new Promise(r => setTimeout(r, 60));
  h.win.dispatchEvent({ type: "pointerup", pointerId: 7, clientX: 50, clientY: 12, preventDefault() {}, stopPropagation() {} });
  assert.equal(h.rafQueue.size, 1, "early release (<1000ms) must not cancel rAF");
  assert.equal(h.engine.getState().enabled, true, "early release must not disable Extra Motion");
  assert.equal(muteBtn.classList.contains("d-hold-active"), false, "early release clears hold visuals");

  h.doc.dispatchEvent({ type: "pointerdown", target: muteBtn, button: 0, isPrimary: true, pointerId: 8, clientX: 50, clientY: 12, preventDefault() {}, stopPropagation() {} });
  await new Promise(r => setTimeout(r, 1100));
  assert.equal(muteBtn.getAttribute("data-hold-state"), "ready", "full 1000ms hold arms ready state");
  h.win.dispatchEvent({ type: "pointerup", pointerId: 8, clientX: 50, clientY: 12, preventDefault() {}, stopPropagation() {} });
  assert.equal(h.rafQueue.size, 0, "1s hold + release cancels rAF to 0");
  assert.equal(h.engine.getState().canvasHidden, true);
  assert.equal(h.storageMap.get("ws.dashboard.extraMotion"), "off");
  assert.equal(h.gmenuBtnOff.getAttribute("aria-pressed"), "true");
  assert.equal(h.gmenuBtnOn.getAttribute("aria-pressed"), "false");
  assert.equal(act.getAttribute("data-motion-fallback"), "1");

  h.setExtraMotion("on", true);
  assert.equal(h.rafQueue.size, 1, "re-enabling via Settings resumes active tool motion");
  h.setExtraMotion("off", true);
  assert.equal(h.rafQueue.size, 0, "Settings OFF cancels rAF to 0");

  h.setExtraMotion("on", true);
  assert.equal(h.rafQueue.size, 1);
  h.doc.hidden = true;
  h.doc.dispatchEvent({ type: "visibilitychange" });
  assert.equal(h.rafQueue.size, 0, "document.hidden cancels rAF to 0");
  h.doc.hidden = false;
  h.doc.dispatchEvent({ type: "visibilitychange" });
  assert.equal(h.rafQueue.size, 1, "returning visible resumes active motion");

  h.mql.setMatches(true);
  assert.equal(h.rafQueue.size, 0, "prefers-reduced-motion forces 0 rAF");
  assert.equal(act.getAttribute("data-motion-fallback"), "1");
  h.mql.setMatches(false);
  assert.equal(h.rafQueue.size, 1);
  h.engine.destroy();

  const h2 = createHarness();
  const staleEng = h2.WsConvMotion.createEngine({
    doc: h2.doc, win: h2.win, root: h2.root, convo: h2.convo, grid: h2.grid, convlive: h2.convlive, canvas: h2.canvas,
    staleMs: 35
  });
  h2.engine.destroy();
  staleEng.observe({ phase: "thinking", done: 0, failed: 0, turn: "t5", activityAt: h2.now(), hasActivity: true });
  assert.equal(staleEng.getState().rafActive, true);
  await new Promise(r => setTimeout(r, 70));
  assert.equal(staleEng.getState().stale, true, "busy state marked stale after timeout");
  assert.equal(staleEng.getState().rafActive, false, "stale busy state drops rAF to 0");
  assert.equal(h2.rafQueue.size, 0);
  staleEng.destroy();
});

test("legacy ws.dashboard.layout of tabs or split loads as auto and is never written", () => {
  for (const staleVal of ["tabs", "split"]) {
    const writes = [];
    const store = new Map([["ws.dashboard.layout", staleVal]]);
    const gridAttrs = {};
    const bodyAttrs = {};
    const rootAttrs = {};
    const doc = {
      hidden: false,
      documentElement: {
        hasAttribute: k => Object.prototype.hasOwnProperty.call(rootAttrs, k),
        getAttribute: k => rootAttrs[k] || null,
        setAttribute: (k, v) => { rootAttrs[k] = String(v); },
        toggleAttribute: (k, on) => { if (on) rootAttrs[k] = ""; else delete rootAttrs[k]; }
      },
      body: { setAttribute: (k, v) => { bodyAttrs[k] = String(v); } },
      querySelectorAll: () => [],
      querySelector: () => null,
      addEventListener() {},
      dispatchEvent() {}
    };
    const grid = { setAttribute: (k, v) => { gridAttrs[k] = String(v); }, getAttribute: k => gridAttrs[k] || null };
    const fnMatch = dashboardSource.match(/function setLayout\([\s\S]*?\n  \}/);
    const parseMatch = dashboardSource.match(/var EXTRA_MOTION_KEY = [\s\S]*?root\.setAttribute\("data-extra-motion",[^\n]+/);
    assert.ok(fnMatch, "setLayout exists in dashboard.js");
    assert.ok(parseMatch, "EXTRA_MOTION_KEY early init exists in dashboard.js");

    const sandbox = {
      doc,
      root: doc.documentElement,
      grid,
      live: false,
      worktree: "",
      cardBoard: null,
      layoutMode: "auto",
      load: k => (store.has(k) ? store.get(k) : null),
      save: (k, v) => { writes.push([k, v]); store.set(k, v); },
      q: () => []
    };
    vm.runInNewContext(parseMatch[0] + "\n" + fnMatch[0] + "\nsetLayout(load('ws.dashboard.layout'));", sandbox);
    assert.equal(sandbox.layoutMode, "auto", `stale ${staleVal} must resolve to auto`);
    assert.equal(gridAttrs["data-layout"], "auto");
    assert.equal(bodyAttrs["data-dashboard-layout"], "auto");
    assert.equal(rootAttrs["data-extra-motion"], "on", "Extra Motion defaults to on");
    assert.equal(writes.some(([k]) => k === "ws.dashboard.layout"), false, "ws.dashboard.layout must never be written");
  }
});

test("overlay wrapper syncs visibility, observes convoEl via ResizeObserver, and cleans up on destroy", () => {
  let observed = [];
  let disconnected = 0;
  let lastCallback = null;
  class FakeResizeObserver {
    constructor(cb) { lastCallback = cb; }
    observe(el) { observed.push(el); }
    disconnect() { disconnected++; }
  }
  const h = createHarness();
  h.win.ResizeObserver = FakeResizeObserver;
  const overlay = h.grid.children.find(c => c.className === "d-conv-motion-overlay");
  assert.ok(overlay, "overlay exists on #grid");
  assert.equal(overlay.hidden, true, "overlay hidden while idle");

  h.setLiveDOM({ phase: "tool", tool: "Read", done: 1, turn: "ro1" });
  assert.equal(overlay.hidden, false, "overlay visible while active");
  assert.equal(h.canvas.hidden, false, "canvas visible while active");
  assert.equal(observed.length, 1, "ResizeObserver attached to #convo when active");
  assert.equal(observed[0], h.convo);

  const spinEl = h.convlive.querySelector(".spin");
  spinEl._rect = { left: 16, top: 80, width: 24, height: 18 };
  lastCallback();
  h.stepRaf(2, 16);
  assert.equal(h.engine.getState().anchorY, 89, "ResizeObserver invalidates cached geometry for next frame");

  h.setLiveDOM({ phase: "idle", done: 1, turn: "ro1" });
  h.stepRaf(120, 20);
  assert.equal(overlay.hidden, true, "overlay hidden when idle");
  assert.equal(h.canvas.hidden, true, "canvas hidden when idle");
  assert.equal(disconnected, 1, "ResizeObserver disconnected on stopLoop");

  h.engine.destroy();
  assert.equal(h.grid.children.includes(overlay), false, "destroy removes overlay wrapper from #grid");
});

for (const phase of ["thinking", "tool"]) {
  test(`hosted ${phase} stays active until 90s after disconnect and resumes on open`, t => {
    const h = createHarness({ manualTimers: true, stream: true });
    t.after(() => h.WsConvMotion.unmount());
    h.connected(true);
    const snap = { phase, hosted: true, tool: "Read", activityAt: 1 };
    h.setLiveDOM(snap);
    const active = () => {
      assert.equal(h.engine.getState().stale, false);
      assert.equal(h.engine.getState().rafActive, true);
      assert.equal(h.convlive.querySelector(".activity").getAttribute("data-motion-active"), "1");
    };
    active();
    h.advanceTimers(300000);
    h.convMotionSync();
    h.setExtraMotion("off");
    h.setExtraMotion("on");
    active();
    assert.equal(h.timers.size, 0);

    h.connected(false);
    h.advanceTimers(40000);
    h.connected(false);
    h.convMotionSync();
    h.setLiveDOM({ ...snap, activityAt: h.now(), turnTokens: 5 });
    h.setExtraMotion("off");
    h.advanceTimers(10000);
    h.setExtraMotion("on");
    h.advanceTimers(39999);
    active();
    h.advanceTimers(1);
    assert.equal(h.engine.getState().stale, true);
    assert.equal(h.engine.getState().rafActive, false);
    assert.equal(h.convlive.querySelector(".activity").getAttribute("data-motion-fallback"), "1");
    h.setLiveDOM({ ...snap, activityAt: h.now() });
    h.setExtraMotion("off");
    h.setExtraMotion("on");
    assert.equal(h.engine.getState().stale, true);
    h.connected(true);
    active();

    h.connected(false);
    const [{ fn: expired }] = h.timers.values();
    h.connected(true);
    assert.equal(h.timers.size, 0);
    expired(); // A callback already queued when the stream recovered.
    h.advanceTimers(90000);
    active();
  });
}

test("hosted fallback covers startup and a drop while no conversation is mounted", t => {
  const h = createHarness({ manualTimers: true, stream: true });
  t.after(() => h.WsConvMotion.unmount());
  h.setLiveDOM({ hosted: true, phase: "thinking", activityAt: 1 });
  h.advanceTimers(89999);
  assert.equal(h.engine.getState().rafActive, true);
  h.advanceTimers(1);
  assert.equal(h.engine.getState().stale, true);
  h.connected(true);
  h.reset();
  h.connected(false);
  h.advanceTimers(60000);
  h.boot();
  h.advanceTimers(29999);
  assert.equal(h.engine.getState().rafActive, true);
  h.advanceTimers(1);
  assert.equal(h.engine.getState().stale, true);
});

test("stream changes leave file-backed age and non-running hosted phases alone", t => {
  const h = createHarness({ manualTimers: true, stream: true });
  t.after(() => h.WsConvMotion.unmount());
  h.connected(true);
  const snap = { phase: "tool", tool: "Read", activityAt: 1 };
  h.setLiveDOM(snap);
  assert.equal(h.engine.getState().stale, true);
  h.setLiveDOM({ ...snap, hosted: true });
  assert.equal(h.engine.getState().rafActive, true);
  h.setLiveDOM(snap);
  assert.equal(h.engine.getState().stale, true);
  h.setLiveDOM({ ...snap, activityAt: h.now() - 60000 });
  h.advanceTimers(15000);
  h.connected(false);
  h.connected(true);
  h.advanceTimers(14999);
  assert.equal(h.engine.getState().rafActive, true);
  h.advanceTimers(1);
  assert.equal(h.engine.getState().stale, true);
  h.setLiveDOM({ ...snap, hosted: true, phase: "replying" });
  assert.equal(h.engine.getState().stale, true);
  assert.equal(h.engine.getState().rafActive, false);
});

test("already-stale data-activity-at enters stale immediately with 0 rAF and 0 stale timer armed", t => {
  const h = createHarness();
  t.after(() => h.engine.destroy());

  h.advanceNow(200000);
  const oldActivityAt = h.now() - 120000;

  h.setLiveDOM({ phase: "thinking", turn: "s1", activityAt: oldActivityAt });
  assert.equal(h.engine.getState().stale, true, "already-stale thinking state must enter stale immediately");
  assert.equal(h.engine.getState().rafActive, false, "already-stale thinking state must not start rAF");
  assert.equal(h.rafQueue.size, 0, "0 rAF frames queued for already-stale thinking state");
  assert.equal(h.timerStats.arms, 0, "stale timer must not be armed when already stale");

  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, turn: "s1", activityAt: oldActivityAt + 1000 });
  assert.equal(h.engine.getState().stale, true, "already-stale tool state must stay stale");
  assert.equal(h.engine.getState().rafActive, false);
  assert.equal(h.rafQueue.size, 0);
  assert.equal(h.timerStats.arms, 0, "stale timer must remain unarmed for already-stale tool phase");

  h.setLiveDOM({ phase: "thinking", done: 1, turn: "s2", activityAt: h.now() - 60000 });
  assert.equal(h.engine.getState().stale, false, "partially aged activity is still fresh");
  assert.equal(h.engine.getState().rafActive, true);
  assert.equal(h.timerStats.arms, 1, "partially aged activity arms stale timer once");
  assert.equal(h.timerStats.delays[0], 30000, "stale timer delay matches remaining window");
});

test("unchanged DOM syncs after stale timeout do not re-arm the stale timer", async t => {
  const h = createHarness();
  h.engine.destroy();
  const eng = h.WsConvMotion.createEngine({
    doc: h.doc, win: h.win, root: h.root, convo: h.convo, grid: h.grid, convlive: h.convlive, canvas: h.canvas,
    staleMs: 30,
    now: () => h.now()
  });
  t.after(() => eng.destroy());

  const initialAt = h.now();
  eng.observe({ phase: "thinking", done: 0, failed: 0, turn: "s3", activityAt: initialAt, hasActivity: true });
  assert.equal(eng.getState().stale, false);
  assert.equal(eng.getState().rafActive, true);
  assert.equal(h.timerStats.arms, 1, "initial active observation arms stale timer once");

  await new Promise(r => setTimeout(r, 60));
  assert.equal(eng.getState().stale, true, "thinking state became stale after timeout");
  assert.equal(eng.getState().rafActive, false);
  assert.equal(h.rafQueue.size, 0);

  for (let i = 0; i < 4; i++) {
    eng.observe({ phase: "thinking", done: 0, failed: 0, turn: "s3", activityAt: initialAt, hasActivity: true });
  }
  assert.equal(h.timerStats.arms, 1, "unchanged thinking syncs must not re-arm stale timer");
  assert.equal(eng.getState().stale, true);
  assert.equal(eng.getState().rafActive, false);

  h.advanceNow(100);
  const toolAt = h.now();
  eng.observe({ phase: "tool", tool: "ws/git.diff", done: 1, failed: 0, turn: "s3", activityAt: toolAt, hasActivity: true });
  assert.equal(eng.getState().stale, false, "fresh tool update exits stale");
  assert.equal(eng.getState().rafActive, true);
  assert.equal(h.timerStats.arms, 2, "fresh tool update arms stale timer once");

  await new Promise(r => setTimeout(r, 60));
  assert.equal(eng.getState().stale, true, "tool state became stale after timeout");
  assert.equal(eng.getState().rafActive, false);
  for (let i = 0; i < 4; i++) {
    eng.observe({ phase: "tool", tool: "ws/git.diff", done: 1, failed: 0, turn: "s3", activityAt: toolAt, hasActivity: true });
  }
  assert.equal(h.timerStats.arms, 2, "unchanged tool syncs must not re-arm stale timer");
  assert.equal(eng.getState().stale, true);
  assert.equal(eng.getState().rafActive, false);
});

for (const from of ["thinking", "tool", "idle"]) {
  for (const to of ["idle", "thinking", "tool"]) {
    test(`warm swap ${from} -> ${to} destroys A and boots a fresh B baseline`, t => {
      const h = createHarness({ manualTimers: true });
      t.after(() => h.WsConvMotion.unmount());
      h.setLiveDOM({ phase: from, tool: "ws/exec.shell", done: 50, failed: 20,
        turn: "A", turnTokens: 50000, hasActivity: from !== "idle" });
      h.stepRaf(30, 34);
      h.setLiveDOM({ phase: from, tool: "ws/git.diff", done: 51, failed: 21,
        turn: "A", turnTokens: 51000, hasActivity: from !== "idle" });
      const old = h.engine;
      h.reset();
      assert.equal(h.engine, null);
      assert.equal(h.timers.size, 0, "stale and pulse timers cleared");
      assert.equal(h.rafQueue.size, 0);
      assert.equal(h.listenerCount(), 0, "scroll, resize, document and media listeners removed");
      assert.equal(h.observedCount(), 0);
      assert.equal(h.grid.children.filter(c => c.className === "d-conv-motion-overlay").length, 0);
      h.convMotionSync();
      h.doc.dispatchEvent({ type: "visibilitychange" });
      h.setExtraMotion("on", false);
      h.advanceNow(120000);
      h.flushTimers();
      assert.equal(h.engine, null, "no outgoing engine resurrected during delayed fetch");
      const b = { phase: to, tool: "ws/exec.shell", done: 100, failed: 40,
        turn: "", turnTokens: 100000, hasActivity: to !== "idle" };
      h.setLiveDOM(b);
      assert.equal(h.engine, null, "incoming DOM waits for boot");
      h.boot();
      assert.notEqual(h.engine, old);
      const state = h.engine.getState();
      assert.equal(state.runnerMode, to === "tool" ? "sway" : to);
      assert.equal(state.impacts, 0);
      assert.equal(state.popups.length, 0);
      assert.equal(h.rafQueue.size, to === "idle" ? 0 : 1);
      assert.equal(h.grid.children.filter(c => c.className === "d-conv-motion-overlay").length, 1);
      h.setLiveDOM(b);
      assert.equal(h.engine.getState().impacts, 0, "first SSE update has no cross-session deltas");
      assert.equal(h.engine.getState().stale, false);
      if (to === "idle") {
        h.flushTimers();
        assert.equal(h.engine.getState().canvasHidden, true);
        assert.equal(h.rafQueue.size, 0);
      }
      const fresh = createHarness({ manualTimers: true });
      t.after(() => fresh.WsConvMotion.unmount());
      fresh.advanceNow(120000);
      fresh.setLiveDOM({ phase: "idle", done: b.done, failed: b.failed, turn: b.turn });
      fresh.setLiveDOM(b);
      const canvas = h.grid.children.find(c => c.className === "d-conv-motion-overlay").children[0];
      canvas._ctxLog.arcs.length = fresh.canvas._ctxLog.arcs.length = 0;
      canvas._ctxLog.texts.length = fresh.canvas._ctxLog.texts.length = 0;
      h.stepRaf(1, 34);
      fresh.stepRaf(1, 34);
      assert.deepEqual(canvas._ctxLog.arcs, fresh.canvas._ctxLog.arcs);
      assert.deepEqual(canvas._ctxLog.texts, fresh.canvas._ctxLog.texts);
    });
  }
}

test("companion relay resets typing, timers and observers across warm swaps and keeps gate preference", () => {
  const resets = [], boots = [], timers = new Map(), frames = new Map(), signals = [], observers = [], microtasks = [];
  let seq = 0, phase = "thinking";
  const listeners = new Map(), messages = [];
  let leased = 0;
  class Observer {
    constructor() { this.active = false; observers.push(this); }
    observe() { this.active = true; }
    disconnect() { this.active = false; }
  }
  class Controller extends AbortController {
    constructor() { super(); signals.push(this.signal); }
  }
  const doc = {
    body: { classList: { contains: () => false } },
    documentElement: { dataset: {}, addEventListener() {} },
    querySelector(sel) {
      return sel === "#r-convlive .clive[data-phase]" ? { dataset: { phase } } : null;
    },
    addEventListener(type, fn, opt) {
      if (opt?.signal) listeners.set(type, { fn, signal: opt.signal });
      else leased++;
    },
    removeEventListener() { leased--; }
  };
  const ctx = vm.createContext({
    companionRelay: null, companionStreamReady: true, boardLatest: null, lead: { st: null },
    rid: "A", TL_ASK: "", doc, window: { addEventListener() {},
      WsShell: { companionContext: () => ({ landmarks: {} }) } },
    MutationObserver: Observer, ResizeObserver: Observer, AbortController: Controller,
    performance: { now: () => 100 }, pageHidden: () => false, showRegions() {},
    q: () => [], boardQ: () => [], entriesBox: () => null, region: () => null, $: () => null,
    onSessionReset: fn => resets.push(fn), onSessionBoot: fn => boots.push(fn),
    setTimeout(fn) { const id = ++seq; timers.set(id, fn); return id; },
    clearTimeout: id => timers.delete(id),
    requestAnimationFrame(fn) { const id = ++seq; frames.set(id, fn); return id; },
    cancelAnimationFrame: id => frames.delete(id),
    queueMicrotask: fn => microtasks.push(fn),
    shPost: (kind, payload) => messages.push({ kind, payload })
  });
  const flush = map => {
    while (microtasks.length) microtasks.shift()();
    const fns = [...map.values()]; map.clear(); fns.forEach(fn => fn());
  };
  installDocumentFragments(ctx);
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-relay.js"), ctx);
  ctx.companionRelayGate(true);
  flush(frames); flush(timers);
  listeners.get("input").fn({ target: { matches: () => true } });
  flush(timers);
  assert.equal(messages.at(-1).payload.activity, "typing_user");
  const old = ctx.companionRelay;
  resets.forEach(fn => fn());
  assert.equal(ctx.companionRelay, null);
  assert.equal(timers.size, 0);
  assert.equal(frames.size, 0);
  assert.ok(signals.every(signal => signal.aborted));
  assert.equal(leased, 0, "lease-managed geometry listeners detach on reset");
  assert.ok(observers.every(observer => !observer.active));
  ctx.companionRelayGate(true); // shell gate arriving during fragment fetch
  assert.equal(ctx.companionRelay, null);
  ctx.rid = "B";
  phase = "thinking";
  boots.forEach(fn => fn());
  assert.notEqual(ctx.companionRelay, old);
  flush(frames); flush(timers);
  assert.equal(messages.at(-1).payload.sessionId, "B");
  assert.equal(messages.at(-1).payload.activity, "thinking");
  assert.equal(messages.at(-1).payload.events.length, 0, "fresh baseline emits no A events");
  resets.forEach(fn => fn());
  ctx.companionRelayGate(false);
  boots.forEach(fn => fn());
  assert.equal(ctx.companionRelay, null, "disabled gate stays disabled on boot");
  assert.equal(timers.size, 0);
  assert.equal(frames.size, 0);
});

for (const phase of ["thinking", "tool"]) {
  test(phase + " sleeps between frames and DOM sync cannot bypass pacing", t => {
    const h = createHarness({ manualTimers: true });
    t.after(() => h.WsConvMotion.unmount());
    h.setLiveDOM({ phase, tool: "Read" });
    h.stepRaf(100, 16);
    const clears = h.canvas._ctxLog.clears;
    const requests = h.rafStats.requests;
    assert.equal(h.rafQueue.size, 0, "low-rate mode waits on a timer");
    for (let i = 0; i < 60; i++) {
      h.convMotionSync();
      h.stepRaf(1, 1000 / 60);
    }
    const draws = h.canvas._ctxLog.clears - clears;
    assert.ok(draws >= 10 && draws <= 16, "roughly 15 canvas frames per second: " + draws);
    assert.ok(h.rafStats.requests - requests <= 16, "no display-rate callback wakeups");
    assert.equal(h.rafQueue.size, 0);
    h.engine.setHidden(true);
    assert.equal(h.rafQueue.size, 0);
    const afterStop = h.canvas._ctxLog.clears;
    h.stepRaf(120, 16);
    assert.equal(h.canvas._ctxLog.clears, afterStop);
  });
}

test("teardown cancels the low-rate timer and queued animation frame", () => {
  const h = createHarness({ manualTimers: true });
  h.setLiveDOM({ phase: "thinking" });
  h.stepRaf(100, 16);
  assert.equal(h.rafQueue.size, 0);
  assert.ok(h.timers.size > 0);
  h.WsConvMotion.unmount();
  assert.equal(h.timers.size, 0);
  assert.equal(h.rafQueue.size, 0);
  h.stepRaf(120, 16);
  assert.equal(h.rafQueue.size, 0);
});

for (const gate of ["hidden", "disabled", "reduced", "stale"]) {
  test("low-rate timer is cancelled by " + gate, t => {
    const h = createHarness({ manualTimers: true });
    t.after(() => h.WsConvMotion.unmount());
    h.setLiveDOM({ phase: "thinking" });
    h.stepRaf(100, 16);
    if (gate === "hidden") h.engine.setHidden(true);
    if (gate === "disabled") h.engine.setEnabled(false);
    if (gate === "reduced") h.engine.setReducedMotion(true);
    if (gate === "stale") h.flushTimers();
    const requests = h.rafStats.requests;
    h.stepRaf(120, 16);
    assert.equal(h.rafStats.requests, requests);
    assert.equal(h.rafQueue.size, 0);
    assert.equal(h.canvas.hidden, true);
  });
}

test("teardown cancels a queued initial animation frame", () => {
  const h = createHarness({ manualTimers: true });
  h.setLiveDOM({ phase: "thinking" });
  assert.equal(h.rafQueue.size, 1);
  h.WsConvMotion.unmount();
  assert.equal(h.rafQueue.size, 0);
  assert.equal(h.timers.size, 0);
});

function workerMessages(w) { return w.posted.map(p => p.message); }
function motionCanvas(h) {
  const overlay = h.grid.children.find(c => c.className === "d-conv-motion-overlay");
  return overlay && overlay.children.find(c => c.tagName === "CANVAS");
}

test("worker mode: thinking and sway schedule no main-thread frames and read geometry only in the read phase", t => {
  const h = createHarness({ worker: true, manualTimers: true });
  t.after(() => h.WsConvMotion.unmount());
  assert.equal(h.engine.getState().engine, "worker");
  assert.equal(h.workers.length, 1);
  const w = h.workers[0];
  assert.equal(w.options.name, "conv-motion");
  const first = w.posted[0];
  assert.equal(first.message.msg.type, "canvas");
  assert.equal(first.transfer.length, 1);
  assert.equal(first.transfer[0], first.message.msg.canvas, "the canvas rides the transfer list");
  assert.equal(h.canvas._transferred, true);

  h.setLiveDOM({ phase: "thinking" });
  const types = workerMessages(w).map(m => m.msg.type);
  assert.ok(types.includes("runner") && types.includes("wake"), "runner and wake go to the worker");
  assert.equal(h.rafStats.requests, 0, "no main-thread frame for thinking");
  assert.ok(h.phaseQueue.length > 0, "geometry queued on the read phase");
  assert.ok(h.flushPhases() > 0);
  const geometry = workerMessages(w).filter(m => m.msg.type === "geometry");
  assert.ok(geometry.length > 0, "measured geometry is posted to the worker");
  assert.ok(workerMessages(w).some(m => m.msg.type === "size" && m.msg.width === 520), "canvas size posted");

  w.emit({ gen: 1, msg: { type: "loop", active: true, rate: "slow" } });
  assert.equal(h.engine.getState().canvasHidden, false);
  assert.equal(h.engine.getState().rafActive, true);
  h.flushPhases();
  const reads = h.canvas._rectReads, posted = w.posted.length, arms = h.timerStats.arms;
  h.stepRaf(60, 16);
  assert.equal(h.rafStats.requests, 0);
  assert.equal(h.canvas._rectReads, reads, "0 per-frame geometry reads");
  assert.equal(h.phaseQueue.length, 0, "no per-frame read-phase jobs");
  assert.equal(w.posted.length, posted, "no per-frame messages");
  assert.equal(h.timerStats.arms, arms, "no main-thread frame timers");

  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell" });
  assert.equal(h.engine.getState().runnerMode, "sway");
  h.flushPhases();
  w.emit({ gen: 1, msg: { type: "loop", active: true, rate: "slow" } });
  const swayReads = h.canvas._rectReads;
  h.stepRaf(60, 16);
  assert.equal(h.rafStats.requests, 0, "no main-thread frame for sway");
  assert.equal(h.canvas._rectReads, swayReads);
  assert.equal(h.canvas._getContextCalls, 0, "the main thread never takes the canvas context");

  h.WsConvMotion.unmount();
  assert.equal(JSON.stringify(workerMessages(w).at(-1)), JSON.stringify({ gen: 1, msg: { type: "dispose" } }));
  assert.equal(w.terminated, false);
});

test("worker mode: a remount transfers its new canvas to the same worker", t => {
  const h = createHarness({ worker: true, manualTimers: true });
  t.after(() => h.WsConvMotion.unmount());
  const w = h.workers[0];
  h.WsConvMotion.unmount();
  h.WsConvMotion.mount({});
  assert.equal(h.workers.length, 1, "one persistent worker per document");
  const canvases = w.posted.filter(p => p.message.msg.type === "canvas" && p.message.msg.canvas);
  assert.deepEqual(canvases.map(p => p.message.gen), [1, 2]);
  assert.equal(canvases[1].transfer.length, 1);
  assert.equal(h.engine.getState().engine, "worker");
  w.emit({ gen: 1, msg: { type: "loop", active: true, rate: "fast" } });
  assert.equal(h.engine.getState().rafActive, false);
  w.emit({ gen: 2, msg: { type: "loop", active: true, rate: "fast" } });
  assert.equal(h.engine.getState().rafActive, true);
});

test("worker mode: a runtime worker error continues locally on a fresh canvas", t => {
  const h = createHarness({ worker: true, manualTimers: true });
  t.after(() => h.WsConvMotion.unmount());
  h.setLiveDOM({ phase: "thinking" });
  h.flushPhases();
  const w = h.workers[0];
  w.emit({ gen: 1, msg: { type: "loop", active: true, rate: "slow" } });
  assert.equal(h.rafStats.requests, 0);

  w.fail("boom");
  assert.equal(w.terminated, true);
  assert.equal(h.engine.getState().engine, "local");
  const fresh = motionCanvas(h);
  assert.ok(fresh && fresh !== h.canvas, "a fresh element replaced the stranded canvas");
  assert.equal(fresh.getAttribute("aria-hidden"), "true", "the fresh element carries the canvas attributes");
  assert.equal(h.canvas._getContextCalls, 0);
  assert.equal(fresh._getContextCalls, 1, "the local engine draws into the fresh canvas");
  assert.equal(h.engine.getState().runnerMode, "thinking", "the runner state was replayed");
  assert.equal(h.rafQueue.size, 1, "the local loop continues on the main thread");
  assert.equal(h.engine.getState().canvasHidden, false);
  h.stepRaf(3, 34);
  assert.equal(h.engine.getState().rafActive || h.timers.size > 0, true);
});

function workerProbe(t, motionGlobals) {
  const h = createHarness({ worker: true, manualTimers: true, motionGlobals });
  t.after(() => h.WsConvMotion.unmount());
  assert.equal(h.engine.getState().engine, "worker");
  const w = h.workers[0];
  const reply = msg => w.emit({ gen: 1, msg });
  return {
    h, reply,
    loop: active => reply({ type: "loop", active, rate: active ? "slow" : "idle" }),
    messages: type => workerMessages(w).map(m => m.msg).filter(m => m.type === type),
    owner: () => h.win.wsActivityLease.snapshot().owners["conv-motion"]
  };
}

function pendingGeometry(h, phase) {
  assert.equal(h.phaseQueue.length, 1);
  const job = h.phaseQueue[0];
  assert.equal(job.phase, phase);
  assert.equal(job.owner, "conv-motion");
  assert.equal(job.key, phase === "read" ? "geometry" : "geometry-post");
  return job;
}

test("worker lease tracks the loop across suspend, resume, idle and unmount", t => {
  const { h, loop, messages, owner } = workerProbe(t);
  const lease = h.win.wsActivityLease;
  assert.equal(owner().leases, 1);
  assert.equal(owner().raf, 0);
  h.setLiveDOM({ phase: "thinking" });
  loop(true);
  h.flushPhases();
  assert.equal(owner().raf, 1);
  assert.equal(h.observedCount(), 1);

  lease.setDocumentActive(false);
  assert.equal(owner().activeLeases, 0);
  assert.equal(owner().raf, 0, "release the frame source before the worker acknowledges");
  assert.equal(h.observedCount(), 0);
  assert.equal(h.canvas.hidden, true);
  assert.equal(messages("visibility").at(-1).visible, false);
  loop(true);
  assert.equal(owner().raf, 0);
  assert.equal(h.phaseQueue.length, 0);
  assert.equal(h.canvas.hidden, true);

  lease.setDocumentActive(true);
  assert.equal(owner().activeLeases, 1);
  assert.equal(owner().raf, 0);
  assert.equal(messages("visibility").at(-1).visible, true);
  loop(true);
  assert.equal(owner().raf, 1);
  assert.equal(h.canvas.hidden, false);
  h.flushPhases();
  h.setLiveDOM({ phase: "idle" });
  loop(false);
  assert.equal(owner().raf, 0);
  assert.equal(h.observedCount(), 0);
  assert.equal(h.phaseQueue.length, 0);
  h.WsConvMotion.unmount();
  assert.equal(owner(), undefined);
});

for (const boundary of ["suspend", "destroy"]) {
  for (const phase of ["read", "write"]) {
    test(`worker geometry cancels on ${boundary} before ${phase}`, t => {
      const { h, loop, messages, owner } = workerProbe(t);
      const lease = h.win.wsActivityLease;
      h.setLiveDOM({ phase: "thinking" });
      pendingGeometry(h, "read");
      assert.equal(h.canvas._rectReads, 0);
      if (phase === "write") {
        loop(true);
        h.phaseQueue.shift().fn();
        assert.equal(h.canvas._rectReads, 1);
      }
      const stale = pendingGeometry(h, phase);
      const reads = h.canvas._rectReads;
      if (boundary === "destroy") h.WsConvMotion.unmount();
      else lease.setDocumentActive(false);
      assert.equal(h.phaseQueue.length, 0, "the scheduler ticket was cancelled");
      loop(true);
      assert.equal(h.flushPhases(), 0);
      assert.equal(h.canvas._rectReads, reads);
      assert.equal(messages("geometry").length, 0);
      assert.equal(messages("size").length, 0);

      if (boundary === "destroy") {
        stale.fn();
        assert.equal(h.canvas._rectReads, reads);
        assert.equal(h.phaseQueue.length, 0);
        assert.equal(messages("geometry").length, 0);
        assert.equal(owner(), undefined);
        return;
      }

      assert.equal(owner().raf, 0);
      h.canvas._rect.width = 430;
      h.convlive.querySelector(".spin")._rect.top = 60;
      lease.setDocumentActive(true);
      const fresh = pendingGeometry(h, "read");
      stale.fn(); // Simulate a callback already captured by a draining batch.
      assert.equal(pendingGeometry(h, "read"), fresh);
      assert.equal(h.canvas._rectReads, reads);
      assert.equal(messages("geometry").length, 0);
      loop(true);
      h.flushPhases();
      assert.equal(h.canvas._rectReads, reads + 1);
      assert.deepEqual(messages("geometry").map(g => g.anchorY), [69]);
      assert.deepEqual(messages("size").map(s => s.width), [430]);
    });
  }
}

test("worker geometry discards a pending write when a scroll dirties the measurement", t => {
  const { h, loop, messages } = workerProbe(t);
  h.setLiveDOM({ phase: "thinking" });
  loop(true);
  pendingGeometry(h, "read");
  h.phaseQueue.shift().fn();
  const stale = pendingGeometry(h, "write");
  h.convlive.querySelector(".spin")._rect.top = 90;
  h.convo.dispatchEvent({ type: "scroll" });
  pendingGeometry(h, "read");
  stale.fn();
  assert.equal(messages("geometry").length, 0);
  assert.equal(messages("size").length, 0);
  assert.equal(h.canvas._rectReads, 1);
  h.flushPhases();
  assert.equal(h.canvas._rectReads, 2);
  assert.deepEqual(messages("geometry").map(g => g.anchorY), [99]);
});

function historyProbe(t, weak = true) {
  const maps = [];
  class ObservedMap extends Map {
    constructor(...args) { super(...args); maps.push(this); }
  }
  const cleared = new WeakSet();
  let created = 0;
  class RowRef extends WeakRef {
    constructor(row) { super(row); created++; }
    deref() { return cleared.has(this) ? undefined : super.deref(); }
    clear() { cleared.add(this); }
  }
  const probe = workerProbe(t, {
    Map: ObservedMap,
    WeakRef: weak ? RowRef : undefined,
    FinalizationRegistry: weak ? FinalizationRegistry : undefined
  });
  function history(key) {
    const candidates = maps.filter(map => map.has(key));
    assert.equal(candidates.length, 1, "expected one history containing " + key);
    return candidates[0];
  }
  function tool(call) {
    return probe.h.entriesEl.appendChild(makeFakeElement("summary", {
      classes: ["au-row"], attrs: { "data-call": call }
    }));
  }
  return { ...probe, history, tool, RowRef, created: () => created };
}

for (const [total, detached] of [[640, 128], [2048, 2048]]) {
  test(`worker history holds no strong row references at idle after detaching ${detached} of ${total}`, t => {
    const { h, history, tool, RowRef, messages, reply, loop } = historyProbe(t);
    let connectedChecks = 0;
    const rows = Array.from({ length: total }, (_, i) => {
      const row = tool(String(i));
      const connected = Object.getOwnPropertyDescriptor(row, "isConnected").get;
      Object.defineProperty(row, "isConnected", { get() { connectedChecks++; return connected(); } });
      return row;
    });
    h.engine.syncEntries(rows, false);
    const seen = history("call:0");
    assert.equal(seen.size, total);
    for (const row of rows.slice(0, detached)) h.entriesEl.removeChild(row);
    const beforeInsert = connectedChecks;
    const fresh = tool("fresh");
    h.engine.syncEntries([fresh], true);
    assert.ok(connectedChecks - beforeInsert <= 4, "one fresh key examines at most four old rows");
    assert.equal(messages("arrival").length, 1);
    loop(true);
    h.flushPhases();
    reply({ type: "entryRetired", id: messages("arrival")[0].id });
    loop(false);
    h.flushPhases();
    assert.equal(h.phaseQueue.length + h.rafQueue.size + h.timers.size, 0);
    assert.ok(connectedChecks <= rows.length * 8, "bounded history reads");

    assert.ok(seen.size >= total + 1 - 4, "the cursor cannot remove the whole detached batch");
    assert.ok(seen.has("call:fresh"));
    for (const [key, ref] of seen) {
      assert.equal(typeof key, "string");
      assert.ok(ref instanceof RowRef, key + " must be weak");
      assert.deepEqual(Reflect.ownKeys(ref), [], "no strong side fields on " + key);
      const target = ref.deref();
      assert.ok(target, key);
      assert.equal(key, "call:" + target.getAttribute("data-call"));
      assert.equal(target, key === "call:fresh" ? fresh : rows[target.getAttribute("data-call")], key);
    }
  });
}

test("worker history reuses weak references on reseed and drops superseded and dead references", t => {
  const { h, tool, history, created, messages } = historyProbe(t);
  const original = tool("stable");
  const reseed = () => h.doc.dispatchEvent({ type: "ws-history-page" });
  for (let i = 0; i < 100; i++) reseed();
  const seen = history("call:stable");
  const first = seen.get("call:stable");
  assert.equal(first.deref(), original);
  assert.equal(created(), 1);
  h.entriesEl.removeChild(original);
  const replacement = tool("stable");
  for (let i = 0; i < 100; i++) reseed();
  assert.equal(created(), 2);
  assert.equal(seen.size, 1);
  const current = seen.get("call:stable");
  assert.equal(current.deref(), replacement);
  first.clear();
  h.engine.syncEntries(Array.from({ length: 512 }, (_, i) => tool(String(i))), false);
  assert.equal(seen.get("call:stable"), current, "pruning after old target collection preserves replacement");
  h.engine.syncEntries([replacement], true);
  assert.equal(messages("arrival").length, 0);
  assert.equal(created(), seen.size + 1, "one superseded reference across all reseeds");
  h.entriesEl.removeChild(replacement);
  current.clear();
  h.engine.syncEntries(Array.from({ length: 256 }, (_, i) => tool("next-" + i)), false);
  assert.equal(seen.has("call:stable"), false);
  h.WsConvMotion.unmount();
  assert.equal(seen.size, 0);
});

test("worker scalar history plateaus while mounted and in-flight replacements survive", t => {
  const { h, tool, history, messages, reply } = historyProbe(t, false);
  const mounted = tool("mounted"), flying = tool("flying");
  h.engine.syncEntries([mounted], false);
  h.engine.syncEntries([flying], true);
  const seen = history("call:mounted");
  h.entriesEl.removeChild(flying);
  const sizes = [];
  for (let batch = 0; batch < 32; batch++) {
    const rows = Array.from({ length: 128 }, (_, i) => tool(`${batch}-${i}`));
    h.engine.syncEntries(rows, false);
    rows.forEach(row => h.entriesEl.removeChild(row));
    sizes.push(seen.size);
  }
  assert.ok(Math.max(...sizes) < 768, "removed scalar identities plateau");
  assert.ok(sizes.at(-1) <= sizes[8] + 128);
  h.engine.syncEntries([mounted], true);
  const replacement = tool("flying");
  const owner = tool("mounted");
  h.engine.syncEntries([replacement, owner], true);
  const latest = tool("flying");
  h.engine.syncEntries([latest], true);
  for (const old of [mounted, replacement]) h.entriesEl.removeChild(old);
  h.flushPhases();
  assert.equal(messages("geometry").at(-1).entries[0].gone, false);
  reply({ type: "entryRetired", id: messages("arrival")[0].id });
  h.engine.syncEntries(Array.from({ length: 1024 }, (_, i) => tool("more" + i)), false);
  assert.ok(!seen.has("call:flying") && !seen.has("call:mounted"));
  h.engine.syncEntries([owner, latest], true);
  assert.equal(messages("arrival").length, 1, "mounted and active owners never replay");
  for (const value of seen.values()) assert.equal(typeof value, "number");
  h.WsConvMotion.unmount();
  assert.equal(seen.size, 0);
});

function minimalTool(id) {
  return { isConnected: true, matches: () => true, querySelectorAll: () => [], getAttribute: k => k === "data-call" ? id : null };
}

for (const index of [WeakMap, undefined]) {
  test(`containerless scalar history with ${index?.name || "private marks"}`, t => {
    const arrivals = [];
    const port = { post(m) { if (m.type === "arrival") arrivals.push(m.kind); }, dispose() {} };
    const motion = vm.runInNewContext(adapterOnlySource + ";WsConvMotion", {
      WeakRef: undefined, WeakSet: undefined, WeakMap: index,
      WsConvMotionCore: { version: 1, createLocalPort: () => port, isToolInk: () => true }
    });
    const e = motion.createEngine({ convoVisible: true, enabled: true });
    t.after(e.destroy);
    const rows = Array.from({ length: 640 }, (_, i) => minimalTool(String(i)));
    e.syncEntries(rows, false);
    e.syncEntries(rows, true);
    assert.deepEqual(arrivals, []);
    const fresh = minimalTool("new");
    delete fresh.matches;
    delete fresh.querySelectorAll;
    e.syncEntries([fresh], true);
    assert.deepEqual(arrivals, ["tool"]);
  });
}

for (const n of [1024, 2048]) {
  test(`scalar pruning visits no descendants with ${n} mounted tools`, t => {
    const { h, tool } = historyProbe(t, false);
    const batch = prefix => Array.from({ length: n }, (_, i) => tool(prefix + i));
    const old = batch("old");
    h.engine.syncEntries(old, false);
    old.forEach(row => h.entriesEl.removeChild(row));
    const rows = batch("new");
    let visits = 0;
    h.convo.onVisit = () => visits++;
    h.engine.syncEntries(rows.slice(0, 64), false);
    assert.equal(visits, 0);
  });
}

function streamProbe(t, weak = true) {
  const { h, messages, reply, history, tool } = historyProbe(t, weak);
  const animated = [];
  function lead(attrs) {
    const row = makeFakeElement("div", { classes: ["msg", "fromlead"], attrs });
    row.matches = selector => selector.includes(".fromlead");
    return h.entriesEl.appendChild(track(row));
  }
  function track(row) {
    row.animate = () => { animated.push(row); return { cancel() {} }; };
    return row;
  }
  function live(start, segment = "0") {
    return lead({ "data-live-start": start, "data-live-seg": segment, "data-live-h": "A" });
  }
  function final(entry, segment = "0") {
    return lead({ "data-entry": entry, "data-reply-seg": segment, "data-reply-h": "AB" });
  }
  function sync(rows, expected, fresh = true, tools = 0) {
    h.engine.syncEntries(rows, fresh);
    assert.equal(messages("arrival").length, expected.length + tools, "worker arrivals");
    assert.equal(animated.length, expected.length, "row reveals");
    expected.forEach((row, i) => assert.equal(animated[i], row, "revealed row " + i));
  }
  function pruneLive(row) {
    h.entriesEl.removeChild(row);
    reply({ type: "entryRetired", id: messages("arrival")[0].id });
    const key = "live:" + row.getAttribute("data-live-start") + ":0";
    const seen = history(key);
    const ref = seen.get(key);
    assert.equal(ref.deref(), row);
    ref.clear();
    h.engine.syncEntries(Array.from({ length: 512 }, (_, i) => tool(String(i))), false);
    assert.equal(seen.has(key), false, "stale revision must miss the row cache");
  }
  function user(held = false) {
    const row = lead({ "data-key": "user" });
    row.className = "msg user" + (held ? " held" : "");
    row.matches = selector => selector.includes(".user");
    return row;
  }
  return { live, final, sync, pruneLive, user, track, history, reply, messages };
}

test("worker history cleanup after settlement keeps a stale revision from stealing the next reply", t => {
  const { live, final, sync, pruneLive } = streamProbe(t);
  const original = live("30");
  sync([original], [original]);
  sync([final("r30")], [original]);
  pruneLive(original);
  sync([live("30")], [original]);
  const next = final("r31");
  sync([next], [original, next]);
});

test("worker history cleanup preserves a pending segment through empty ticks and history reseeding", t => {
  const { live, final, sync, pruneLive } = streamProbe(t);
  const original = live("50");
  sync([original], [original]);
  pruneLive(original);
  sync([], [original]);
  sync([live("older"), final("old-reply")], [original], false);
  sync([live("50")], [original]);
  sync([final("r50")], [original]);
  const next = final("r51");
  sync([next], [original, next]);
});

for (const older of ["settled", "abandoned"]) {
  test(`worker history ignores a pruned ${older} stream while a newer split reply is pending`, t => {
    const { live, final, sync, pruneLive } = streamProbe(t);
    const original = live("60");
    sync([original], [original]);
    if (older === "settled") sync([final("r60")], [original]);
    pruneLive(original);
    const newer = live("61"), split = live("", "1");
    const expected = [original, newer, split];
    sync([newer, split], expected);
    sync([live("60")], expected);
    sync([final("r61", "1")], expected);
    const next = final("r62");
    sync([next], [...expected, next]);
  });
}

test("worker burst bounds reads and payloads while preserving keyed handoffs and ignoring late replies", t => {
  const { h, messages, reply, history } = historyProbe(t);
  const reads = [];
  let connectedChecks = 0;
  function track(el, label) {
    const rect = el.getBoundingClientRect;
    el.getBoundingClientRect = () => { reads.push(label); return rect(); };
    const connected = Object.getOwnPropertyDescriptor(el, "isConnected").get;
    Object.defineProperty(el, "isConnected", { get() { connectedChecks++; return connected(); } });
    return el;
  }
  function tool(i, label = "call-" + i) {
    const row = track(makeFakeElement("summary", { classes: ["au-row"], attrs: { "data-call": String(i) } }), "row-" + i);
    row.appendChild(track(makeFakeElement("span", { classes: ["au-tok"], textContent: label }), label));
    return h.entriesEl.appendChild(row);
  }

  const rows = Array.from({ length: 640 }, (_, i) => tool(i));
  h.engine.syncEntries(rows, true);
  assert.ok(connectedChecks <= rows.length * 8, "history pruning must not scan all mounted rows per insert");
  const groupNames = Array.from({ length: 10 }, (_, i) => "group-" + i);
  const groups = groupNames.map(name => h.entriesEl.appendChild(track(makeFakeElement("li"), name)));
  for (const group of groups) assert.equal(h.engine.spawnFX(group, { count: 2 }), true);
  const arrivals = messages("arrival"), flocks = messages("spawnFx");
  assert.equal(arrivals.length, rows.length);
  assert.equal(flocks.length, groups.length);
  const byId = m => m.id;
  const entryIds = arrivals.slice(-12).map(byId);
  const flockIds = flocks.slice(-6).map(byId);
  const labels = rows.slice(-12).map(row => row.firstChild.textContent);
  const groupReads = groupNames.slice(-6);

  function checkPass(count) {
    assert.deepEqual(reads, [], "no eager layout");
    pendingGeometry(h, "read");
    h.phaseQueue.shift().fn();
    assert.deepEqual(reads, [...labels, ...groupReads], "only the newest 12 badges and 6 groups are measured");
    assert.equal(messages("geometry").length, count, "no payload before the write");
    pendingGeometry(h, "write");
    h.flushPhases();
    assert.equal(messages("geometry").length, count + 1);
    const g = messages("geometry").at(-1);
    assert.deepEqual(Array.from(g.entries, byId), entryIds);
    assert.deepEqual(Array.from(g.entries, e => e.label), labels);
    assert.deepEqual(Array.from(g.spawnFx, byId), flockIds);
    assert.equal(reads.length, 18, "writes never measure again");
    reads.length = 0;
  }

  checkPass(0);
  const seen = history("call:0");
  let previous = [tool("inactive")];
  h.engine.syncEntries(previous, false);
  h.entriesEl.removeChild(rows.at(-1));
  for (let round = 0; round < 3; round++) {
    for (const row of previous) h.entriesEl.removeChild(row);
    const batch = Array.from({ length: 640 }, (_, i) => tool(`batch-${round}-${i}`));
    h.engine.syncEntries(batch, false);
    assert.ok(previous.every(row => !seen.has("call:" + row.getAttribute("data-call"))), "inactive rows pruned");
    assert.equal(seen.get("call:" + (rows.length - 1))?.deref(), rows.at(-1), "detached active row survives pruning");
    h.engine.syncEntries([rows[0], rows[320], batch[0]], true);
    assert.equal(messages("arrival").length, rows.length, "mounted keys stay quiet through churn");
    previous = batch;
  }
  const replacement = tool(rows.length - 1, "replacement");
  h.engine.syncEntries([tool(0, "history"), replacement, replacement], true);
  assert.equal(messages("arrival").length, rows.length, "neither history nor an in-flight handoff replays");
  labels[labels.length - 1] = "replacement";
  for (const { id } of arrivals.slice(0, -12)) reply({ type: "entryRetired", id });
  for (const { id } of flocks.slice(0, -6)) reply({ type: "spawnFxDone", id });
  checkPass(1);

  const id = entryIds.at(-1);
  reply({ type: "entryLanded", id });
  assert.equal(replacement.firstChild.classList.contains("d-motion-tok-flash"), true);
  assert.equal(rows.at(-1).firstChild.classList.contains("d-motion-tok-flash"), false);
  reply({ type: "entryRetired", id });
  assert.equal(replacement.firstChild.classList.contains("d-motion-tok-flash"), false);
});

test("worker eviction clears flashes, reveal animations and both spawn pulses before retirement", t => {
  const { h, messages, reply } = workerProbe(t);
  const cancelled = [], started = [];
  function animate(el, name) {
    el.animate = () => {
      started.push(name);
      return { cancel() { cancelled.push(name); } };
    };
    return el;
  }
  const { tok } = h.addToolRow("first");
  const user = animate(makeFakeElement("div", { attrs: { "data-entry": "user", "data-sumi": "user" } }), "reveal");
  user.matches = sel => sel.includes(".msg.user");
  h.engine.syncEntries([h.entriesEl.appendChild(user)], true);
  const badge = animate(makeFakeElement("span"), "badge");
  const lookup = h.doc.getElementById;
  h.doc.getElementById = id => id === "sbadge" ? badge : lookup(id);
  const group = animate(makeFakeElement("li"), "group");
  assert.equal(h.engine.spawnFX(h.entriesEl.appendChild(group), { count: 1 }), true);
  h.flushPhases();
  const [first, second] = messages("arrival");
  const [flock] = messages("spawnFx");
  reply({ type: "entryLanded", id: first.id });
  reply({ type: "spawnFxPlanned", id: flock.id, firstDur: 0.2 });
  const flashing = () => tok.classList.contains("d-motion-tok-flash");
  assert.equal(flashing(), true);
  assert.deepEqual(started, ["reveal", "group", "badge"]);

  for (let i = 0; i < 10; i++) h.addToolRow("extra-" + i);
  for (let i = 0; i < 5; i++) assert.equal(h.engine.spawnFX(null), true);
  assert.equal(flashing(), true);
  assert.deepEqual(cancelled, []);
  h.addToolRow("evict-flash");
  assert.equal(flashing(), false);
  assert.deepEqual(cancelled, [], "the second row still owns its reveal");
  h.addToolRow("evict-reveal");
  assert.deepEqual(cancelled, ["reveal"]);
  assert.equal(h.engine.spawnFX(null), true);
  assert.deepEqual(cancelled.slice().sort(), ["badge", "group", "reveal"]);
  assert.equal(h.engine.getState().spawnAnims, 0);

  reply({ type: "entryLanded", id: first.id });
  reply({ type: "entryRetired", id: second.id });
  reply({ type: "spawnFxPlanned", id: flock.id, firstDur: 0.2 });
  reply({ type: "spawnFxDone", id: flock.id });
  assert.equal(flashing(), false);
  assert.equal(started.length, 3, "an evicted flock cannot restart its pulse");
  assert.equal(cancelled.length, 3, "late replies cannot cancel twice");
});

test("no-Node static-canvas fallback: without WsConvMotionCore, canvas stays static/hidden, syncSpawns decorates, and lifecycle methods are safe", () => {
  const h = createHarness({ noCore: true, manualTimers: true });
  const overlay = h.grid.children.find(c => c.className === "d-conv-motion-overlay");
  assert.ok(overlay);
  assert.equal(h.win.WsConvMotionCore, undefined);
  assert.equal(h.WsConvMotion.classifyTool("ws/exec.shell"), "file");

  const st0 = h.engine.getState();
  assert.equal(st0.engine, "static");
  assert.equal(st0.canvasHidden, true);
  assert.equal(st0.rafActive, false);
  assert.equal(st0.rafId, 0);
  assert.equal(st0.loopRate, "idle");
  assert.equal(h.canvas.hidden, true);
  assert.equal(overlay.hidden, true);
  assert.equal(h.engine.spawnBlockReason(), "static");
  assert.equal(h.engine.spawnFX(null, { count: 2 }), false);
  assert.equal(h.engine.pulseSpawnBadge(0), false);
  assert.equal(h.engine.pulseAnchor("ok"), false);

  h.setLiveDOM({ phase: "thinking" });
  h.setLiveDOM({ phase: "tool", tool: "ws/exec.shell", done: 1, failed: 1 });
  h.engine.observe({ phase: "tool", tool: "ws/exec.shell", done: 2, failed: 2, hasActivity: true, hasRows: false });
  assert.equal(h.engine.pulseAnchor("fail"), false);
  h.engine.stepFrame(0.016);
  h.engine.measureGeometry();
  h.engine.relayout();
  h.engine.cancelSpawnFx();

  const act = h.convlive.querySelector(".clive .activity");
  assert.ok(act);
  assert.equal(act.getAttribute("data-motion-fallback"), "1");
  assert.equal(act.getAttribute("data-motion-active"), null);

  function append(parent, tag, classes, attrs, textContent) {
    return parent.appendChild(makeFakeElement(tag, {
      classes: classes.split(" "), ownerDocument: h.doc, attrs, textContent
    }));
  }
  const userRow = append(h.entriesEl, "div", "msg user", { "data-entry": "e1" });
  userRow.matches = sel => sel.includes(".msg.user") || sel.includes(".user");
  h.engine.syncEntries([h.entriesEl], true);

  const list = append(h.entriesEl, "ul", "au-calls");
  const group = append(list, "li", "au-do-group", { "data-do-id": "g1" });
  const head = append(group, "div", "conv-row au-row au-do-head", { "data-sumi": "wsdo", "data-do-group": "g1" });
  append(append(head, "span", "row-content"), "span", "au-tool", {}, "ws/do");
  const child = append(list, "li", "au-do-child", { "data-do-id": "g1" });
  const det = append(child, "details", "au-call-details");
  const row = append(det, "summary", "au-row", { "data-sumi": "spawn", "data-call": "c1" });
  append(append(row, "span", "row-content"), "span", "au-tool", {}, "agent.spawn_playbook");
  append(det, "pre", "au-call-input", {}, '{"playbook":"code-review-lite","label":"review","tier":"small"}');

  h.convMotionSync("entries", [h.entriesEl]);
  assert.equal(group.getAttribute("data-wsdp-spawn"), "1");
  assert.equal(row.getAttribute("data-wsdp-spawn-row"), "1");
  assert.ok(head.querySelector(".d-wsdp-robots"));
  assert.ok(head.querySelector(".d-wsdp-chips"));

  const st1 = h.engine.getState();
  assert.equal(st1.engine, "static");
  assert.equal(st1.canvasHidden, true);
  assert.equal(st1.rafActive, false);
  assert.equal(st1.arrivals.length, 0);
  assert.equal(st1.spawnFx.length, 0);
  assert.equal(h.canvas.hidden, true);
  assert.equal(overlay.hidden, true);
  assert.equal(h.rafStats.requests, 0);

  h.WsConvMotion.unmount();
  assert.equal(h.WsConvMotion.getInstance(), null);
  assert.equal(h.timers.size, 0);
  assert.equal(h.rafQueue.size, 0);
  assert.equal(h.listenerCount(), 0);
});

for (const weak of [true, false]) {
  test(`held outbox survives split and settlement, WeakRef=${weak}`, t => {
    const { final, sync, track, history, reply, messages } = streamProbe(t, weak);
    const { convlive, swapLive, parse } = require("./conv-live-harness.cjs").harness({});
    const seg = i => `<div class="msg fromlead" data-live-seg="${i}" ${i ? "" : 'data-live-start="80"'}><div class="bub"></div></div>`;
    const bubble = '<div class="msg user held" data-entry="u"></div>';
    const swap = html => swapLive('<div class="clive">' + html + '</div>');
    swap(seg(0));
    const zero = track(convlive.querySelector(".fromlead"));
    sync([convlive], [zero]);
    swap(seg(0) + bubble);
    const held = track(convlive.querySelector(".held"));
    sync([convlive], [zero, held]);
    messages("arrival").forEach(({ id }) => reply({ type: "entryRetired", id }));
    sync(Array.from({ length: 510 }, (_, i) => minimalTool(String(i))), [zero, held], false);
    assert.ok(held.isEqualNode(parse(bubble)[0]));
    assert.equal(history("entry:u").size, 512);
    swap(seg(0) + seg(1) + bubble);
    assert.equal(convlive.querySelector(".held"), held);
    const one = track(convlive.querySelectorAll(".fromlead")[1]);
    const expected = [zero, held, one];
    sync([convlive], expected);
    sync([minimalTool("509")], expected);
    sync([track(minimalTool("new"))], expected, true, 1);
    assert.equal(messages("arrival").at(-1).kind, "tool");
    const children = [0, 1].map(i => `<div class="msg fromlead" data-reply-seg="${i}" data-reply-h="AB"></div>`);
    const [batch] = parse('<div data-entry="r80">' + children.join("") + '</div>');
    batch.children.forEach(track);
    sync([batch], expected, true, 1);
    assert.ok(history("entry:r80:0").has("entry:r80:1"));
    const next = final("r81");
    sync([next], [...expected, next], true, 1);
  });
}

for (const reused of [false, true]) {
  test(`delivered turn abandons pruned stream with held key reuse=${reused}`, t => {
    const { live, final, sync, pruneLive, user } = streamProbe(t);
    const zero = live("90"), expected = [zero];
    sync([zero], expected);
    if (reused) { const held = user(true); expected.push(held); sync([held], expected); }
    const delivered = user();
    if (!reused) expected.push(delivered);
    sync([delivered], expected);
    pruneLive(zero);
    sync([live("90")], expected);
    const next = final("r91");
    sync([next], [...expected, next]);
  });
}
