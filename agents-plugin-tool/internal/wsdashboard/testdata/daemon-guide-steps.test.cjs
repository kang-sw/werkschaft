"use strict";
// Behavior tests for the hybrid guide tutorial (dashboard-daemon-guide-steps.js,
// dashboard-companion-guide.js): 0ms reaction bubbles, cursor bubble clamping,
// prep pulse + finish CTA, steps[] progression, companion reflex, teardown, and
// the localized default labels of all 11 locales. The real guide.js hook bag is
// replaced by a small stub so each case is deterministic; the live browser test
// drives the real overlay.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assets = path.join(__dirname, "..", "assets");
const tablesDir = path.join(__dirname, "..", "..", "wsi18n", "tables");
const read = (n) => fs.readFileSync(path.join(assets, n), "utf8");
const en = JSON.parse(fs.readFileSync(path.join(tablesDir, "en.json"), "utf8"));

function wsT(key) {
  const s = Object.prototype.hasOwnProperty.call(en, key) ? en[key] : key;
  const a = arguments;
  return s.replace(/\{(\d+)\}/g, (m, i) => (Number(i) + 1 < a.length ? String(a[Number(i) + 1]) : m));
}

class El {
  constructor(tag) {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.attrs = {};
    this.style = {};
    this.hidden = false;
    this.className = "";
    this.textContent = "";
    this.listeners = {};
    this.parentNode = null;
    this.offsetWidth = 120;
    this.offsetHeight = 30;
    this.anims = [];
  }
  // A WAAPI stand-in: records frames and options; finish() fires onfinish.
  animate(frames, opts) {
    const a = { frames, opts, cancelled: false, onfinish: null, cancel() { this.cancelled = true; }, finish() { if (this.onfinish) this.onfinish(); } };
    this.anims.push(a);
    return a;
  }
  appendChild(c) { c.parentNode = this; this.children.push(c); return c; }
  remove() {
    if (this.parentNode) this.parentNode.children = this.parentNode.children.filter((c) => c !== this);
    this.parentNode = null;
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k]; }
  addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); }
  click() { (this.listeners.click || []).forEach((f) => f({ stopPropagation() {}, target: this })); }
  find(cls) {
    for (const c of this.children) {
      if (c.className.split(" ").includes(cls)) return c;
      const d = c.find(cls);
      if (d) return d;
    }
    return null;
  }
  all(cls, acc = []) {
    for (const c of this.children) {
      if (c.className.split(" ").includes(cls)) acc.push(c);
      c.all(cls, acc);
    }
    return acc;
  }
}

function clock() {
  let now = 0, seq = 0;
  const timers = new Map();
  return {
    now: () => now,
    setTimeout(fn, ms) { const id = ++seq; timers.set(id, { at: now + ms, fn }); return id; },
    clearTimeout(id) { timers.delete(id); },
    advance(ms) {
      const to = now + ms;
      for (;;) {
        const due = [...timers.entries()].filter(([, t]) => t.at <= to).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        timers.delete(due[0]);
        now = Math.max(now, due[1].at);
        due[1].fn();
      }
      now = to;
    },
    pending: () => timers.size
  };
}

// Tracked target projections (slot.last) the stub core reports per selector.
const RECTS = { "#one": [100, 100, 150, 32], "#two": [800, 600, 200, 40], "#three": [400, 300, 150, 32], "#twin": [103, 102, 150, 32] };

// rig builds the stubbed guide core and loads dashboard-daemon-guide-steps.js.
function rig(opts) {
  opts = opts || {};
  const clk = clock();
  const states = [];
  const doc = {
    hidden: !!opts.hidden,
    listeners: {},
    createElement: (t) => new El(t),
    addEventListener(t, f) { (this.listeners[t] = this.listeners[t] || []).push(f); },
    dispatchEvent(ev) { if (ev.type === "ws:guide-state") states.push(ev.detail); return true; }
  };
  const layer = new El("div");
  const slots = new Map();
  const emits = [];
  const hooks = {};
  const shows = [];
  let layerOps = 0;
  const hk = (n, a, b) => (typeof hooks[n] === "function" ? hooks[n](a, b) : undefined);
  const I = {
    emit: (name, f) => emits.push(Object.assign({ name }, f)),
    slots,
    scopes: () => [],
    ownLayer: () => false,
    ensureLayer: () => layer,
    placeLayer: () => { layerOps++; },
    syncHooks: () => {},
    chip: () => (opts.chip ? { hidden: false, getBoundingClientRect: () => opts.chip } : null),
    clearSlot(id, reason) {
      const slot = slots.get(id);
      if (!slot) return 0;
      slots.delete(id);
      slot.spot.remove();
      slot.card.remove();
      hk("cleared", slot, reason);
      return 1;
    }
  };
  const G = {
    hooks,
    internals: I,
    highlight(params) {
      if (!params.internal_step) {
        const r = hk("script", params);
        if (r) return r;
      }
      const action = String(params.action || "");
      const id = String(params.id || "default");
      if (action === "clear_all") { const ids = [...slots.keys()]; ids.forEach((k) => I.clearSlot(k)); return { payload: { cleared: ids.length } }; }
      if (action === "clear") return { payload: { cleared: I.clearSlot(id) } };
      if (params.target && (params.target.selector === "#missing" || params.target.selector === G.failSelector)) return { error: "target_not_found" };
      shows.push({ id, selector: params.target && params.target.selector, comment: params.comment });
      const slot = slots.get(id) || { id, spot: layer.appendChild(Object.assign(new El("div"), { className: "dg-spot" })), card: layer.appendChild(Object.assign(new El("div"), { className: "dg-card" })) };
      slots.set(id, slot);
      const r = RECTS[params.target && params.target.selector] || [10, 10, 50, 20];
      slot.spot.hidden = false;
      slot.last = { x: r[0], y: r[1], width: r[2], height: r[3], visible: true };
      return { payload: { visible: true } };
    }
  };
  class CustomEvent { constructor(type, init) { this.type = type; this.detail = init && init.detail; } }
  const ctx = {
    shell: true, daemonBridgeEnabled: true, doc, wsT, CustomEvent,
    window: { WsDaemonGuide: G, innerWidth: 1000, innerHeight: 800, matchMedia: (q) => ({ matches: !!opts.reduced && /prefers-reduced-motion: reduce/.test(q) }) },
    setTimeout: clk.setTimeout, clearTimeout: clk.clearTimeout
  };
  vm.runInNewContext(read("dashboard-daemon-guide-steps.js"), ctx, { filename: "dashboard-daemon-guide-steps.js" });
  return { clk, G, hooks, I, doc, layer, slots, emits, states, shows, ctx, layerOps: () => layerOps };
}

const sel = (s) => ({ kind: "selector", selector: s });
const show = (r, extra) => r.G.highlight(Object.assign({ action: "show", id: "g", target: sel("#a"), style: "spotlight" }, extra));
const hud = (r) => r.layer.find("dg-hud");
const bubble = (r, kind) => r.layer.all("dg-bubble").find((b) => b.attrs["data-kind"] === kind);
const bubbleText = (b) => b.find("dg-bubble-in").textContent;
const pos = (b) => /translate\((-?\d+)px,(-?\d+)px\)/.exec(b.style.transform).slice(1).map(Number);

test("a plain single-step show is untouched by the script hooks", () => {
  const r = rig();
  const res = show(r, { comment: "hi" });
  assert.equal(res.payload.visible, true);
  assert.equal(r.G.script(), null);
  assert.equal(hud(r), null);
  assert.equal(r.hooks.hold(), false);
  assert.equal(r.shows.length, 1);
});

test("after_click_message answers the target click at 0ms with no timer", () => {
  const r = rig();
  show(r, { after_click_message: "Nice click!" });
  assert.equal(hud(r), null, "a lone reaction message needs no HUD");
  const pending = r.clk.pending();
  r.hooks.targetClick(r.slots.get("g"), { clientX: 200, clientY: 300 });
  const b = bubble(r, "after");
  assert.ok(b, "bubble exists synchronously");
  assert.equal(bubbleText(b), "Nice click!");
  assert.deepEqual(pos(b), [212, 258]);
  assert.equal(r.clk.pending(), pending + 1, "only the bubble expiry timer is armed");
  assert.equal(r.states.at(-1).state, "after_click");
  r.clk.advance(3400);
  assert.equal(bubble(r, "after"), undefined, "bubble fades out and is removed");
  assert.equal(r.layer.all("dg-bubble").length, 0);
});

test("off_target_message anchors at the cursor, clamps to the viewport, and stays optional", () => {
  const r = rig();
  show(r, { off_target_message: "Not there" });
  r.hooks.offTarget({ clientX: 500, clientY: 400, target: { ownerDocument: r.doc } });
  assert.deepEqual(pos(bubble(r, "off")), [512, 358]);
  r.hooks.offTarget({ clientX: 5000, clientY: 5000, target: { ownerDocument: r.doc } });
  assert.deepEqual(pos(bubble(r, "off")), [872, 762], "clamped to the bottom-right corner");
  assert.equal(r.layer.all("dg-bubble").length, 1, "a new off-target bubble replaces the old one");
  r.hooks.offTarget({ clientX: -50, clientY: 2, target: { ownerDocument: r.doc } });
  assert.deepEqual(pos(bubble(r, "off")), [8, 18], "clamped to the top-left and flipped below the cursor");
  assert.equal(r.states.at(-1).state, "off_target");
  r.clk.advance(2800);
  assert.equal(r.layer.all("dg-bubble").length, 0);

  const q = rig();
  show(q, {});
  q.hooks.offTarget({ clientX: 10, clientY: 10, target: { ownerDocument: q.doc } });
  assert.equal(q.layer.all("dg-bubble").length, 0, "no message, no bubble");
});

test("next_prep_message shows the working pulse while the brain prepares the next step", () => {
  const r = rig();
  show(r, { next_prep_message: "Preparing step two…", after_click_message: "Clicked" });
  r.hooks.targetClick(r.slots.get("g"), { clientX: 10, clientY: 10 });
  const h = hud(r);
  assert.ok(h && !h.hidden);
  assert.equal(h.find("dg-hud-status").hidden, false);
  assert.equal(h.find("dg-hud-status-text").textContent, "Preparing step two…");
  assert.ok(h.find("dg-hud-dot"), "pulse dot present");
  assert.equal(r.slots.size, 0, "the spotlight is released while preparing");
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason, e.step, e.total]), [["guide_step", "click", 1, 1]]);
  assert.equal(r.states.at(-1).state, "prep");
  assert.equal(r.hooks.hold(), true);
  // The brain answers with the next highlight: prep ends silently.
  show(r, { id: "next" });
  assert.equal(hud(r), null);
  assert.equal(r.G.script(), null);
  assert.equal(r.emits.length, 1, "no guide_finished for a superseded script");
  assert.equal(r.clk.pending(), 0, "superseding leaves no prep timer or bubble timer");
});

test("prep falls back to the localized default text and times out cleanly", () => {
  const r = rig();
  show(r, { interaction: "next" });
  hud(r).find("dg-hud-next").click();
  assert.equal(hud(r).find("dg-hud-status-text").textContent, en["js.dc.guide.preparing"]);
  r.clk.advance(30001);
  assert.equal(hud(r), null);
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason]), [["guide_step", "next"], ["guide_finished", "timeout"]]);
  assert.equal(r.states.at(-1).state, "end");
  assert.equal(r.clk.pending(), 0);
});

test("steps[] advance statically at 0ms and the final step carries the finish CTA", () => {
  const r = rig();
  const res = r.G.highlight({
    action: "show", id: "g",
    steps: [
      { target: sel("#one"), style: "spotlight", message: "One", after_click_message: "ok" },
      { target: sel("#two"), style: "ring", message: "Two", next_label: "Go on" },
      { target: sel("#three"), style: "pulse", message: "Three", finish_label: "All done!" }
    ]
  });
  assert.equal(res.payload.visible, true);
  let h = hud(r);
  assert.equal(h.find("dg-hud-badge").textContent, "1 / 3");
  assert.equal(h.find("dg-hud-badge").attrs["aria-label"], "Step 1 of 3");
  assert.equal(h.find("dg-hud-next").hidden, false);
  assert.equal(h.find("dg-hud-next").textContent, "Next");
  assert.equal(h.find("dg-hud-finish").hidden, true);
  const pending = r.clk.pending();
  h.find("dg-hud-next").click();
  assert.equal(r.shows.at(-1).selector, "#two", "step two is on screen synchronously");
  assert.equal(r.shows.at(-1).comment, "Two");
  assert.equal(h.find("dg-hud-badge").textContent, "2 / 3");
  assert.equal(h.find("dg-hud-next").textContent, "Go on");
  assert.equal(r.emits.length, 0, "static advance never wakes the brain");
  assert.equal(r.clk.pending(), pending, "static advance arms no timer");
  h.find("dg-hud-next").click();
  assert.equal(r.shows.at(-1).selector, "#three");
  assert.equal(h.find("dg-hud-badge").textContent, "3 / 3");
  assert.equal(h.find("dg-hud-next").hidden, true);
  assert.equal(h.find("dg-hud-finish").hidden, false);
  assert.equal(h.find("dg-hud-finish").textContent, "All done!");
  assert.deepEqual(r.states.map((s) => s.state), ["start", "advance", "advance"]);
  h.find("dg-hud-finish").click();
  assert.equal(hud(r), null);
  assert.equal(r.slots.size, 0);
  assert.equal(r.G.script(), null);
  assert.deepEqual(r.emits, [{ name: "guide_finished", highlight_id: "g", step: 3, total: 3, reason: "finished" }]);
  assert.equal(r.states.at(-1).state, "finish");
  assert.equal(r.hooks.hold(), false);
  assert.equal(r.clk.pending(), 0);
});

test("Previous steps back through steps[] with no wire traffic and is hidden when it cannot apply", () => {
  const r = rig();
  r.G.highlight({
    action: "show", id: "g",
    steps: [
      { target: sel("#one"), message: "One" },
      { target: sel("#two"), message: "Two" },
      { target: sel("#three"), message: "Three", finish_label: "Done" }
    ]
  });
  const h = hud(r), prev = h.find("dg-hud-prev");
  assert.ok(prev, "the HUD builds a Previous button");
  assert.equal(prev.textContent, en["js.dc.guide.previous"]);
  assert.equal(prev.hidden, true, "hidden on the first step");
  const kids = h.children.map((c) => c.className.split(" ").pop());
  assert.ok(kids.indexOf("dg-hud-prev") < kids.indexOf("dg-hud-badge") && kids.indexOf("dg-hud-badge") < kids.indexOf("dg-hud-next"), "Previous precedes the counter and Next: " + kids);
  h.find("dg-hud-next").click();
  h.find("dg-hud-next").click();
  assert.equal(h.find("dg-hud-badge").textContent, "3 / 3");
  assert.equal(prev.hidden, false, "visible past the first step");
  const pending = r.clk.pending(), states = r.states.length;
  prev.click();
  assert.equal(r.shows.at(-1).selector, "#two", "step two is on screen synchronously");
  assert.equal(r.shows.at(-1).comment, "Two");
  assert.equal(h.find("dg-hud-badge").textContent, "2 / 3");
  assert.equal(h.find("dg-hud-finish").hidden, true, "leaving the last step restores Next");
  assert.equal(h.find("dg-hud-next").hidden, false);
  assert.equal(r.states.length, states + 1);
  assert.equal(r.states.at(-1).state, "advance");
  assert.equal(r.emits.length, 0, "going back never wakes the brain");
  assert.equal(r.clk.pending(), pending, "going back arms no timer");
  prev.click();
  assert.equal(r.shows.at(-1).selector, "#one");
  assert.equal(prev.hidden, true, "hidden again on the first step");
  prev.click();
  assert.equal(r.shows.at(-1).selector, "#one", "Previous on step one is a no-op");
  assert.equal(h.find("dg-hud-badge").textContent, "1 / 3");
  h.find("dg-hud-next").click();
  assert.equal(r.shows.at(-1).selector, "#two", "forward still works after going back");
  assert.equal(r.emits.length, 0);
  assert.equal(r.clk.pending(), pending);
});

test("Previous is hidden for a single step and while the brain prepares", () => {
  const one = rig();
  show(one, { interaction: "next" });
  assert.equal(hud(one).find("dg-hud-prev").hidden, true);
  const r = rig();
  r.G.highlight({
    action: "show", id: "g",
    steps: [{ target: sel("#one") }, { target: sel("#two"), interaction: "click", next_prep_message: "Opening…" }]
  });
  hud(r).find("dg-hud-next").click();
  assert.equal(hud(r).find("dg-hud-prev").hidden, false);
  r.hooks.targetClick(r.slots.get("g"), { clientX: 1, clientY: 1 });
  assert.equal(hud(r).find("dg-hud-status-text").textContent, "Opening…");
  assert.equal(hud(r).find("dg-hud-prev").hidden, true, "hidden while preparing");
  hud(r).find("dg-hud-prev").click();
  assert.equal(r.shows.at(-1).selector, "#two", "a hidden Previous is inert");
  assert.deepEqual(r.emits.map((e) => e.name), ["guide_step"]);
});

test("a Previous step whose target vanished ends the script and keeps the step index", () => {
  const r = rig();
  r.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#one") }, { target: sel("#two") }, { target: sel("#three") }] });
  hud(r).find("dg-hud-next").click();
  hud(r).find("dg-hud-next").click();
  r.G.failSelector = "#two";
  hud(r).find("dg-hud-prev").click();
  assert.equal(hud(r), null, "the HUD is gone");
  assert.equal(r.G.script(), null);
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason, e.step, e.total]), [["guide_finished", "target_not_found", 3, 3]]);
  assert.equal(r.slots.size, 0);
  assert.equal(r.clk.pending(), 0);
});

test("the finish CTA defaults to the localized label and works on a single step", () => {
  const r = rig();
  show(r, { is_final: true });
  const h = hud(r);
  assert.equal(h.find("dg-hud-finish").hidden, false);
  assert.equal(h.find("dg-hud-finish").textContent, en["js.dc.guide.finish"]);
  assert.equal(h.find("dg-hud-badge").hidden, true, "no counter for one step");
  h.find("dg-hud-finish").click();
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason, e.step, e.total]), [["guide_finished", "finished", 1, 1]]);
  const s = rig();
  show(s, { finish_label: "Wrap up" });
  assert.equal(hud(s).find("dg-hud-finish").textContent, "Wrap up");
});

test("an interaction step hands control to the brain, then a missing target ends the script", () => {
  const r = rig();
  r.G.highlight({
    action: "show", id: "g",
    steps: [
      { target: sel("#one"), message: "One" },
      { target: sel("#two"), message: "Click it", interaction: "click", next_prep_message: "Opening…" },
      { target: sel("#three"), message: "Three" }
    ]
  });
  hud(r).find("dg-hud-next").click();
  const h = hud(r);
  assert.equal(h.find("dg-hud-next").hidden, true, "a click step has no Next button");
  r.hooks.targetClick(r.slots.get("g"), { clientX: 1, clientY: 1 });
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason, e.step, e.total]), [["guide_step", "click", 2, 3]]);
  assert.equal(h.find("dg-hud-status-text").textContent, "Opening…");
  assert.equal(h.find("dg-hud-badge").textContent, "2 / 3");

  const m = rig();
  m.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#one") }, { target: sel("#missing") }] });
  hud(m).find("dg-hud-next").click();
  assert.equal(hud(m), null);
  assert.deepEqual(m.emits.map((e) => [e.name, e.reason, e.step]), [["guide_finished", "target_not_found", 1]]);

  const bad = rig();
  const err = bad.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#missing") }, { target: sel("#a") }] });
  assert.equal(err.error, "target_not_found");
  assert.equal(bad.G.script(), null);
  assert.equal(hud(bad), null);
});

test("dismiss, brain clear, and clear_all tear the script down without leaks", () => {
  const r = rig();
  r.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  r.hooks.targetClick(r.slots.get("g"), { clientX: 1, clientY: 1 });
  r.I.clearSlot("g", "dismissed");
  assert.equal(hud(r), null);
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason]), [["guide_finished", "dismissed"]]);
  assert.equal(r.states.at(-1).state, "end");

  const c = rig();
  c.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  c.G.highlight({ action: "clear", id: "g" });
  assert.equal(c.G.script(), null);
  assert.equal(hud(c), null);
  assert.equal(c.emits.length, 0);
  assert.equal(c.states.at(-1).reason, "superseded");

  const x = rig();
  x.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  hud(x).find("dg-hud-close").click();
  assert.equal(hud(x), null);
  assert.equal(x.emits.at(-1).reason, "dismissed");

  const a = rig();
  a.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  a.G.highlight({ action: "clear_all" });
  assert.equal(a.G.script(), null);
  assert.equal(a.layer.children.length, 0, "the layer holds no HUD or bubble after clear_all");
});

test("the companion answers guide states at 0ms and releases everything", () => {
  const clk = clock();
  const roots = [new El("div")];
  const played = []; // what the stubbed companion stage actually animated
  const rejected = [];
  const docListeners = {};
  const removed = [];
  // The stub enforces the live contract: ws-companion-command is answered only for
  // sessionId "*" with VRM_EXPRESSIONS ids, a BUILTIN_VRM_GESTURES gesture, and a
  // directed ttl in [1000, 15000]; an unknown field is dropped like directedCommand,
  // and a beat left with neither expression nor gesture is dropped like a command
  // with nothing to show.
  const EXPRESSIONS = new Set(["idle", "idle_doze", "focused", "half_lid", "oo", "cry", "happy", "wink", "merong", "startled", "annoyed"]);
  const BUILTIN = new Set(["knock_startle", "annoyed_tap", "wakeup_jolt", "phone_buzz", "phone_pickup", "phone_typing", "phone_putdown", "phone_merong_facedown"]);
  const stage = (d) => {
    if (d.sessionId !== "*") return rejected.push(["session", d.sessionId]);
    if (d.expression != null && !EXPRESSIONS.has(d.expression)) return rejected.push(["expression", d.expression]);
    if (d.gesture != null && !BUILTIN.has(d.gesture)) return rejected.push(["gesture", d.gesture]);
    if (!(d.ttl_ms >= 1000 && d.ttl_ms <= 15000)) return rejected.push(["ttl", d.ttl_ms]);
    if (d.expression == null && d.gesture == null) return;
    played.push(d.expression || d.gesture);
  };
  const document = {
    querySelectorAll: () => roots,
    addEventListener(t, f) { docListeners[t] = f; },
    removeEventListener(t, f) { removed.push([t, f]); },
    dispatchEvent(ev) { if (ev.type === "ws-companion-command") stage(ev.detail); return true; }
  };
  const woke = [];
  const C = {
    triggerGesture(n) { if (!BUILTIN.has(n)) return false; played.push(n); return true; },
    wakeStage() { woke.push(1); }
  };
  class CustomEvent { constructor(type, init) { this.type = type; this.detail = init && init.detail; } }
  roots.forEach((n) => { n.removeAttribute = (k) => { delete n.attrs[k]; }; });
  clk.advance(1000);
  const ctx = { document, CustomEvent, Date: { now: clk.now }, setTimeout: clk.setTimeout, clearTimeout: clk.clearTimeout, window: { WsCompanion: C } };
  vm.runInNewContext(read("dashboard-companion-guide.js"), ctx, { filename: "dashboard-companion-guide.js" });
  assert.equal(typeof docListeners["ws:guide-state"], "function");
  const fire = (state) => docListeners["ws:guide-state"]({ detail: { state } });

  fire("start");
  assert.equal(roots[0].attrs["data-guide"], "active");
  assert.deepEqual(played, ["focused"], "a real VRM expression beat plays");
  assert.equal(woke.length, 1, "the stage is woken");
  clk.advance(400);
  fire("prep");
  assert.equal(roots[0].attrs["data-guide"], "prep");
  assert.deepEqual(played, ["focused"], "preparing is an aura only, no beat");
  fire("end");
  assert.equal(roots[0].attrs["data-guide"], undefined);
  assert.equal(clk.pending(), 0);
  clk.advance(400);
  fire("finish");
  assert.equal(roots[0].attrs["data-guide"], "finish");
  assert.equal(played.at(-1), "happy");
  clk.advance(2000);
  assert.equal(roots[0].attrs["data-guide"], undefined, "the finish aura expires on its own");
  clk.advance(400);
  fire("off_target");
  assert.equal(played.length, 2, "the off_target beat carries no expression any more");
  clk.advance(100);
  fire("after_click");
  assert.equal(played.length, 2, "beats inside the gesture gap are rate limited");
  assert.deepEqual(rejected, [], "the stage never rejected a guide beat");
  assert.equal(C.triggerGesture("point"), false, "the stub rejects names the VRM rig does not handle");
  C.guideReflex.dispose();
  assert.equal(removed.length, 1);
  assert.equal(removed[0][0], "ws:guide-state");
  assert.equal(roots[0].attrs["data-guide"], undefined);
  assert.equal(clk.pending(), 0, "dispose leaves no timer behind");
});

test("a [next, click] two-step script keeps the click handoff on its last step", () => {
  const r = rig();
  r.G.highlight({
    action: "show", id: "g",
    steps: [
      { target: sel("#a"), message: "Overview" },
      { target: sel("#open"), message: "Click Open", interaction: "click", next_prep_message: "Opening…" }
    ]
  });
  hud(r).find("dg-hud-next").click();
  const h = hud(r);
  assert.equal(r.G.script().step, 2);
  assert.equal(h.find("dg-hud-finish").hidden, true, "an explicit click step is not auto-finalized");
  assert.equal(h.find("dg-hud-next").hidden, true);
  assert.equal(r.states.at(-1).final, false);
  r.hooks.targetClick(r.slots.get("g"), { clientX: 1, clientY: 1 });
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason, e.step, e.total]), [["guide_step", "click", 2, 2]]);
  assert.equal(h.find("dg-hud-status-text").textContent, "Opening…");
  assert.equal(r.states.at(-1).state, "prep");

  const f = rig();
  f.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b"), interaction: "click", is_final: true }] });
  hud(f).find("dg-hud-next").click();
  assert.equal(hud(f).find("dg-hud-finish").hidden, false, "is_final still finalizes a click step");
});

test("a failed same-id supersede leaves no stranded spotlight or card", () => {
  const r = rig();
  r.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  assert.equal(r.layer.all("dg-spot").length, 1);
  const res = r.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#missing") }, { target: sel("#c") }] });
  assert.equal(res.error, "target_not_found");
  assert.equal(r.G.script(), null);
  assert.equal(r.slots.size, 0);
  assert.equal(r.layer.all("dg-spot").length, 0);
  assert.equal(r.layer.all("dg-card").length, 0);
  assert.equal(hud(r), null);

  const s = rig();
  s.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  const plain = s.G.highlight({ action: "show", id: "g", target: sel("#missing"), style: "spotlight" });
  assert.equal(plain.error, "target_not_found");
  assert.equal(s.slots.size, 0, "a plain same-id miss also clears the old slot");
  assert.equal(s.layer.all("dg-spot").length + s.layer.all("dg-card").length, 0);
  assert.equal(hud(s), null);
  assert.equal(s.clk.pending(), 0);

  const ok = rig();
  ok.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  ok.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#c") }, { target: sel("#d") }] });
  assert.equal(ok.layer.all("dg-spot").length, 1, "a successful same-id supersede reuses the slot");
  assert.equal(ok.G.script().step, 1);
});

test("ESC during prep dismisses the HUD like the close button", () => {
  const r = rig();
  show(r, { next_prep_message: "Opening…" });
  r.hooks.targetClick(r.slots.get("g"), { clientX: 1, clientY: 1 });
  assert.equal(r.slots.size, 0);
  assert.equal(r.hooks.hold(), true, "the HUD holds the key hooks while preparing");
  assert.equal(r.hooks.escape(), true);
  assert.equal(hud(r), null);
  assert.equal(r.G.script(), null);
  assert.deepEqual(r.emits.map((e) => [e.name, e.reason]), [["guide_step", "click"], ["guide_finished", "dismissed"]]);
  assert.equal(r.states.at(-1).state, "end");
  assert.equal(r.clk.pending(), 0);
  assert.equal(r.hooks.escape(), false, "nothing left to dismiss");

  const s = rig();
  s.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#a") }, { target: sel("#b") }] });
  assert.equal(s.hooks.escape(), false, "outside prep the spotlight owns ESC");
});

test("the companion reflex degrades safely with no companion event support", () => {
  const roots = [new El("div")];
  roots.forEach((n) => { n.removeAttribute = (k) => { delete n.attrs[k]; }; });
  let listener;
  const document = {
    querySelectorAll: () => roots,
    addEventListener(t, f) { listener = f; },
    removeEventListener() {},
    dispatchEvent() { throw new Error("unmounted"); }
  };
  class CustomEvent { constructor(type, init) { this.type = type; this.detail = init && init.detail; } }
  const clk = clock();
  const ctx = { document, CustomEvent, Date: { now: clk.now }, setTimeout: clk.setTimeout, clearTimeout: clk.clearTimeout, window: { WsCompanion: {} } };
  vm.runInNewContext(read("dashboard-companion-guide.js"), ctx, { filename: "dashboard-companion-guide.js" });
  assert.doesNotThrow(() => listener({ detail: { state: "start" } }));
  assert.equal(roots[0].attrs["data-guide"], "active", "the aura still shows");
  const bare = { document: Object.assign({}, document, { dispatchEvent() { return true; } }), Date: { now: clk.now }, setTimeout: clk.setTimeout, clearTimeout: clk.clearTimeout, window: { WsCompanion: {} } };
  vm.runInNewContext(read("dashboard-companion-guide.js"), bare, { filename: "dashboard-companion-guide.js" });
  assert.doesNotThrow(() => bare.window.WsCompanion.guideReflex.onState({ detail: { state: "finish" } }));
  bare.window.WsCompanion.guideReflex.dispose();
  ctx.window.WsCompanion.guideReflex.dispose();
});

test("every locale ships the guide HUD labels", () => {
  const keys = ["finish", "hud_label", "next", "preparing", "previous", "step_aria", "step_counter"].map((k) => "js.dc.guide." + k);
  const files = fs.readdirSync(tablesDir).filter((f) => f.endsWith(".json"));
  assert.equal(files.length, 11);
  for (const f of files) {
    const t = JSON.parse(fs.readFileSync(path.join(tablesDir, f), "utf8"));
    for (const k of keys) assert.ok(t[k] && t[k].trim(), f + " lacks " + k);
    assert.match(t["js.dc.guide.step_aria"], /\{0\}/, f);
    assert.match(t["js.dc.guide.step_aria"], /\{1\}/, f);
    if (f !== "en.json") {
      for (const k of ["finish", "next", "preparing", "previous"]) assert.notEqual(t["js.dc.guide." + k], en["js.dc.guide." + k], f + " " + k + " is untranslated");
    }
  }
  assert.equal(JSON.parse(fs.readFileSync(path.join(tablesDir, "ko.json"), "utf8"))["js.dc.guide.finish"], "튜토리얼 끝내기");
  const src = read("dashboard-daemon-guide-steps.js");
  const used = [...src.matchAll(/wsT\("([^"]+)"/g)].map((m) => m[1]);
  assert.ok(used.length >= 5);
  for (const k of used) assert.ok(en[k], k + " missing from the English table");
});

// ---- step flight -------------------------------------------------------------
const flights = (r) => r.layer.all("dg-step-flight");
const tour3 = (r) => r.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#one") }, { target: sel("#two") }, { target: sel("#three") }] });
const box = (sel) => { const [x, y, w, h] = RECTS[sel]; return { x: x - 4, y: y - 4, w: w + 8, h: h + 8 }; };
const tx = (b) => "translate3d(" + b.x + "px," + b.y + "px,0)";
function assertMotionOnly(a) {
  assert.ok(Number.isFinite(a.opts.duration) && a.opts.duration > 0 && a.opts.duration <= 400, "finite duration " + a.opts.duration);
  assert.ok(a.opts.iterations === undefined || Number.isFinite(a.opts.iterations), "finite iterations");
  for (const f of a.frames) for (const k of Object.keys(f)) assert.ok(["transform", "opacity", "offset", "easing"].includes(k), "keyframe animates " + k);
}
function assertFlight(r, from, to) {
  const fl = flights(r);
  assert.equal(fl.length, 1, "exactly one flight node");
  assert.equal(fl[0].attrs["aria-hidden"], "true");
  const beam = fl[0].find("dg-step-beam"), flare = fl[0].find("dg-step-flare");
  assert.ok(beam && flare, "beam and landing flare");
  const a = beam.anims[0];
  assertMotionOnly(a);
  assert.equal(a.frames[0].transform, tx(from) + " scale(" + from.w / to.w + "," + from.h / to.h + ")", "starts on the previous spot rect");
  assert.equal(a.frames.at(-1).transform, tx(to) + " scale(1,1)", "lands on the new spot rect");
  assert.equal(a.frames[0].easing, "cubic-bezier(0.22, 1, 0.36, 1)");
  assert.equal(a.frames.at(-1).opacity, 0, "hands off to the real spotlight");
  assert.equal(beam.style.width, to.w + "px");
  assert.equal(beam.style.height, to.h + "px");
  const f = flare.anims[0];
  assertMotionOnly(f);
  assert.ok(f.opts.delay > 0 && f.opts.delay < a.opts.duration, "the flare settles as the flight lands");
  assert.ok(f.opts.delay + f.opts.duration <= 520, "the whole transition stays brief");
  assert.ok(f.frames.every((k) => k.transform.startsWith(tx(to))), "the flare rings the new target");
  return { root: fl[0], beam: a, flare: f };
}

test("Next and Previous fly a WAAPI ring from the previous spotlight rect into the new one", () => {
  const r = rig();
  tour3(r);
  const pending = r.clk.pending();
  hud(r).find("dg-hud-next").click();
  assert.equal(r.shows.at(-1).selector, "#two", "the spotlight still moves synchronously");
  const n1 = assertFlight(r, box("#one"), box("#two"));
  assert.deepEqual({ ...r.G.flight() }, { kind: "fly", anims: 2 });
  assert.equal(r.clk.pending(), pending, "the flight arms no timer");
  n1.flare.finish();
  assert.equal(flights(r).length, 0, "the node is removed when the flare ends");
  assert.equal(n1.root.parentNode, null);
  assert.equal(r.G.flight(), null);

  hud(r).find("dg-hud-prev").click();
  assert.equal(r.shows.at(-1).selector, "#one");
  const p = assertFlight(r, box("#two"), box("#one"));
  p.beam.finish(); // the beam ending first leaves the flare running
  assert.equal(flights(r).length, 1);
  p.flare.finish();
  assert.equal(flights(r).length, 0);
  assert.equal(r.clk.pending(), pending);
});

test("tour start flies from the monitor chip, else a top-center point, into step 0", () => {
  const chip = { left: 420, top: 6, width: 160, height: 28 };
  const r = rig({ chip });
  tour3(r);
  const pending = r.clk.pending();
  const e = assertFlight(r, { x: 420, y: 6, w: 160, h: 28 }, box("#one"));
  assert.equal(r.shows.length, 1, "step 0 is shown once, no double trigger");
  assert.equal(r.clk.pending(), pending, "no timer armed");
  e.flare.finish();
  assert.equal(flights(r).length, 0);

  const f = rig({ chip: { left: 0, top: 0, width: 0, height: 0 } });
  tour3(f);
  assertFlight(f, { x: 488, y: 8, w: 24, h: 24 }, box("#one"));
  const s = rig();
  s.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#one") }] });
  assertFlight(s, { x: 488, y: 8, w: 24, h: 24 }, box("#one"));
  // an immediate Next or dismissal cancels the entry flight without leaks
  const n = flights(s)[0];
  s.G.highlight({ action: "clear_all" });
  assert.equal(n.parentNode, null);
  assert.equal(s.layer.children.length, 0);
  assert.equal(s.G.flight(), null);
  const t = rig({ chip });
  tour3(t);
  const first = flights(t)[0];
  hud(t).find("dg-hud-next").click();
  assert.equal(first.parentNode, null);
  assert.equal(flights(t).length, 1);
  hud(t).find("dg-hud-close").click();
  assert.equal(t.layer.children.length, 0);
  for (const opts of [{ reduced: true, chip }, { hidden: true, chip }]) {
    const q = rig(opts);
    tour3(q);
    assert.equal(flights(q).length, 0);
    assert.equal(q.shows.at(-1).selector, "#one", "step 0 still shows");
  }
});

test("rapid Next / Previous cancels the prior flight and teardown leaves no node", () => {
  const r = rig();
  tour3(r);
  const h = hud(r);
  h.find("dg-hud-next").click();
  const a = flights(r)[0];
  h.find("dg-hud-next").click();
  assert.equal(flights(r).length, 1, "a newer step replaces the flight");
  assert.equal(a.parentNode, null, "the old node is gone at once");
  assert.ok(a.find("dg-step-beam").anims.concat(a.find("dg-step-flare").anims).every((x) => x.cancelled && x.onfinish === null));
  assertFlight(r, box("#two"), box("#three"));
  h.find("dg-hud-prev").click();
  assert.equal(flights(r).length, 1);
  const last = assertFlight(r, box("#three"), box("#two"));
  h.find("dg-hud-close").click();
  assert.equal(flights(r).length, 0, "dismissal removes the flight immediately");
  assert.equal(last.root.parentNode, null);
  assert.ok(last.beam.cancelled && last.flare.cancelled);
  assert.equal(r.G.flight(), null);
  assert.equal(r.layer.children.length, 0, "zero orphan nodes");

  const c = rig();
  tour3(c);
  hud(c).find("dg-hud-next").click();
  c.G.highlight({ action: "clear_all" });
  assert.equal(c.layer.children.length, 0, "clear_all drops the flight");

  const f = rig();
  tour3(f);
  hud(f).find("dg-hud-next").click();
  hud(f).find("dg-hud-next").click();
  hud(f).find("dg-hud-finish").click();
  assert.equal(f.layer.children.length, 0, "finishing drops the flight");

  const p = rig();
  p.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#one") }, { target: sel("#two"), interaction: "click", next_prep_message: "…" }] });
  hud(p).find("dg-hud-next").click();
  assert.equal(flights(p).length, 1);
  p.hooks.targetClick(p.slots.get("g"), { clientX: 1, clientY: 1 });
  assert.equal(flights(p).length, 0, "prep releases the flight with the spotlight");

  const m = rig();
  tour3(m);
  hud(m).find("dg-hud-next").click();
  m.G.failSelector = "#three";
  hud(m).find("dg-hud-next").click();
  assert.equal(m.layer.children.length, 0, "a missing target ends the script and the flight");
});

test("a near-identical rect plays only the landing flare; reduced motion and a hidden page spawn nothing", () => {
  const r = rig();
  r.G.highlight({ action: "show", id: "g", steps: [{ target: sel("#one") }, { target: sel("#twin") }] });
  hud(r).find("dg-hud-next").click();
  const fl = flights(r);
  assert.equal(fl.length, 1);
  assert.equal(fl[0].find("dg-step-beam"), null, "no flight under the 8px center delta");
  const f = fl[0].find("dg-step-flare").anims[0];
  assertMotionOnly(f);
  assert.equal(f.opts.delay, 0, "the focus pulse plays at once");
  assert.equal(r.G.flight().kind, "land");

  for (const opts of [{ reduced: true }, { hidden: true }]) {
    const q = rig(opts);
    tour3(q);
    hud(q).find("dg-hud-next").click();
    hud(q).find("dg-hud-prev").click();
    assert.equal(q.shows.at(-1).selector, "#one", "steps still advance");
    assert.equal(flights(q).length, 0, JSON.stringify(opts) + " spawns 0 flight nodes");
    assert.equal(q.G.flight(), null);
  }
});

test("the new guide assets honor the shared performance and ordering rules", () => {
  const steps = read("dashboard-daemon-guide-steps.js");
  const css = read("dashboard-daemon-guide-steps.css") + read("dashboard-companion-guide.css");
  assert.ok(!/innerHTML|insertAdjacentHTML/.test(steps), "text only");
  assert.ok(!/requestAnimationFrame\(/.test(steps), "no frame loop");
  assert.ok(!/setInterval/.test(steps), "no polling loop");
  assert.ok(!/infinite/.test(css), "animations are finite");
  assert.ok(/prefers-reduced-motion/.test(css));
  const stepsCSS = read("dashboard-daemon-guide-steps.css");
  for (const kf of stepsCSS.matchAll(/@keyframes [\w-]+ \{([\s\S]*?)\n\}/g)) {
    for (const prop of kf[1].matchAll(/([a-z-]+):/g)) assert.ok(prop[1] === "opacity" || prop[1] === "transform", "keyframe animates " + prop[1]);
  }
  const rm = stepsCSS.slice(stepsCSS.indexOf("@media (prefers-reduced-motion: reduce)"));
  assert.match(rm.slice(0, rm.indexOf("\n}\n")), /\.dg-step-flight \{ display: none; \}/, "reduced motion hides the step flight");
  assert.match(steps, /prefers-reduced-motion: reduce/, "reduced motion skips the flight in JS too");
  assert.ok(/\.dg-step-flight \{[^}]*pointer-events: none/.test(stepsCSS), "the flight is never a click target");
  const pages = fs.readFileSync(path.join(__dirname, "..", "pages.go"), "utf8");
  assert.ok(pages.indexOf('"dashboard-daemon-guide-steps.js"') > pages.indexOf('"dashboard-daemon-guide.js"'));
  assert.ok(pages.includes('"dashboard-companion-guide.js"') && pages.includes('"dashboard-companion-guide.css"'));
  const guide = read("dashboard-daemon-guide.js");
  for (const ev of ["guide_step", "guide_finished"]) assert.ok(guide.includes(ev + ": 1"), ev);
  for (const f of ["dashboard-daemon-guide.js", "dashboard-daemon-guide-steps.js", "dashboard-companion-guide.js"]) {
    assert.ok(Buffer.byteLength(read(f)) < 40960, f);
  }
});
