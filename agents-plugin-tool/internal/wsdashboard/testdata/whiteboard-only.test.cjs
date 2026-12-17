"use strict";

// Whiteboard-only mode client: capability gating, persistence, the send flag,
// and the incremental fold of lead replies into turn drawers. Runs the real
// dashboard-whiteboard-only.js against a minimal DOM.

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const src = fs.readFileSync(path.join(__dirname, "..", "assets", "dashboard-whiteboard-only.js"), "utf8");

// writes counts every DOM mutation the script performs, so a test can assert a
// no-change sync is write-free.
const writes = { n: 0 };

// Minimal DOM-event stand-in: the handlers under test only call the cancel and
// propagation guards, never read the event beyond these fields.
function ev(type, extra) {
  return Object.assign({ type, preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {} }, extra);
}

class El {
  constructor(tag, attrs = {}, children = []) {
    this.nodeType = 1;
    this.tag = tag;
    this.attrs = { ...attrs };
    this.children = [];
    this.parentNode = null;
    this.listeners = {};
    this.text = "";
    children.forEach((c) => this.appendChild(c));
  }
  get style() {
    const self = this;
    return {
      get display() { return self.attrs.style === "display:none" ? "none" : ""; },
      set display(v) { if (v === "none") self.attrs.style = "display:none"; else delete self.attrs.style; },
      setProperty() {},
      removeProperty() {},
    };
  }
  get hidden() { return "hidden" in this.attrs; }
  set hidden(v) { writes.n++; if (v) this.attrs.hidden = ""; else delete this.attrs.hidden; }
  get textContent() { return this.text; }
  set textContent(v) { writes.n++; this.text = String(v); }
  getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
  setAttribute(k, v) { writes.n++; this.attrs[k] = String(v); }
  removeAttribute(k) { writes.n++; delete this.attrs[k]; }
  hasAttribute(k) { return k in this.attrs; }
  toggleAttribute(k, on) { if (on) this.attrs[k] = ""; else delete this.attrs[k]; }
  appendChild(c) { writes.n++; if (c.parentNode) c.parentNode.children = c.parentNode.children.filter((x) => x !== c); c.parentNode = this; this.children.push(c); return c; }
  insertBefore(c, ref) {
    writes.n++;
    if (c.parentNode) c.parentNode.children = c.parentNode.children.filter((x) => x !== c);
    c.parentNode = this;
    const at = ref ? this.children.indexOf(ref) : -1;
    if (at < 0) this.children.push(c); else this.children.splice(at, 0, c);
    return c;
  }
  remove() { writes.n++; if (this.parentNode) this.parentNode.children = this.parentNode.children.filter((x) => x !== this); this.parentNode = null; }
  addEventListener(t, f) { (this.listeners[t] ||= []).push(f); }
  removeEventListener(t, f) { const a = this.listeners[t]; if (a) { const i = a.indexOf(f); if (i >= 0) a.splice(i, 1); } }
  click() { (this.listeners.click || []).slice().forEach((f) => f(ev("click"))); }
  // hold-confirm.js contract surface: a fixed hit rect, a connected flag, and
  // ancestor lookup for its .rs row probe.
  getBoundingClientRect() { return { left: 0, top: 0, right: 120, bottom: 24, width: 120, height: 24 }; }
  get isConnected() { return true; }
  closest(sel) { let n = this; while (n) { if (n.matches && n.matches(sel)) return n; n = n.parentNode; } return null; }
  get classList() {
    const self = this;
    const list = () => (self.attrs.class || "").split(/\s+/).filter(Boolean);
    const save = (arr) => { if (arr.length) self.attrs.class = arr.join(" "); else delete self.attrs.class; };
    return {
      add(...cs) { const a = list(); for (const c of cs) if (!a.includes(c)) a.push(c); save(a); },
      remove(...cs) { save(list().filter((c) => !cs.includes(c))); },
      contains(c) { return list().includes(c); },
      toggle(c, on) {
        const a = list();
        const has = a.includes(c);
        const want = on === undefined ? !has : !!on;
        if (want && !has) a.push(c);
        if (!want && has) save(a.filter((x) => x !== c));
        else if (want) save(a);
      },
    };
  }
  cloneNode(deep) {
    const c = new El(this.tag, this.attrs);
    if (deep) this.children.forEach((k) => c.appendChild(k.cloneNode(true)));
    return c;
  }
  matches(sel) {
    if (sel.includes(",")) return sel.split(",").some((s) => this.matches(s.trim()));
    const classes = new Set((this.attrs.class || "").split(/\s+/).filter(Boolean));
    for (const m of sel.matchAll(/\.([\w-]+)|\[([\w-]+)(?:="([^"]*)")?\]/g)) {
      if (m[1] && !classes.has(m[1])) return false;
      if (m[2] && !(m[2] in this.attrs)) return false;
      if (m[3] !== undefined && this.attrs[m[2]] !== m[3]) return false;
    }
    return true;
  }
  walk(out = []) { this.children.forEach((c) => { out.push(c); c.walk(out); }); return out; }
  querySelectorAll(sel) { return this.walk().filter((n) => n.matches(sel)); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

function reply(key, text) {
  return new El("div", { class: "msg fromlead", "data-entry": key }, [new El("div", { class: "bub", text })]);
}
function summary(key, replies, plain) {
  const a = { class: "d-turn", "data-conv-turn": "1", "data-key": key, "data-replies": replies };
  if (plain) { a["data-conv-turn-plain"] = "1"; a.hidden = ""; }
  return new El("details", a, [new El("span", { "data-conv-turn-folded": "", hidden: "" }, [new El("span", { "data-conv-turn-folded-count": "" })]), new El("div", { "data-conv-turn-drawer": "" })]);
}

function load({ capable = true, stored = null, serverWbonly = null, serverRev = null, postFn = null, hold = true } = {}) {
  let box = new El("div", { class: "centries" });
  const btn = capable ? new El("button", { id: "wbonly", title: "SERVER-OFF-TITLE", "aria-pressed": serverWbonly === true ? "true" : "false" }) : null;
  const cliveAttrs = serverWbonly === null ? null : { class: "conv clive", "data-wbonly": serverWbonly ? "1" : "0" };
  if (cliveAttrs && serverRev !== null) cliveAttrs["data-wbonly-rev"] = String(serverRev);
  const convlive = new El("div", { id: "r-convlive" }, cliveAttrs ? [new El("div", cliveAttrs)] : []);
  const byId = { wbonly: btn };
  const store = new Map(stored ? [["ws.dashboard.whiteboardFirst.r1", stored]] : []);
  const calls = [];
  const posts = [];
  const warnings = [];
  const rafs = [];
  const observer = { cb: null, taken: 0, targets: [] };
  const boots = [], resets = [], vibrations = [], storageWrites = [];
  const probes = { n: 0 };
  // Fake timers + window/document event plumbing so hold-confirm.js (a frame
  // asset injected before this bundle in production) can run in the sandbox.
  const timers = [];
  const winL = {};
  const docL = {};
  const ctx = {
    rid: "r1",
    onSessionReset: (f) => resets.push(f),
    navigator: { vibrate: (ms) => vibrations.push(ms) },
    shHidden: false,
    onSessionBoot: (f) => boots.push(f),
    getComputedStyle: (row) => { probes.n++; return { display: row.attrs.style === "display:none" ? "none" : "block" }; },
    root: new El("html"),
    $: (id) => byId[id] || null,
    region: (name) => (name === "convlive" ? convlive : null),
    entriesBox: () => box,
    doc: { createElement: (tag) => new El(tag) },
    wsT: (k) => k,
    wsTn: (k, n) => k + (n === 1 ? ".one" : ".other") + ":" + n,
    ConvoScroll: {
      captureAnchor: () => { calls.push("capture"); return { anchor: true }; },
      restoreAnchor: (tok, sync) => { assert.ok(tok && tok.anchor); calls.push(sync ? "restore-sync" : "restore"); },
    },
    requestAnimationFrame: (fn) => { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame: () => {},
    noteWarn: (msg) => warnings.push(msg),
    post: postFn ? (route, body, done) => { posts.push({ route, body, done }); postFn(route, body, done); }
      : (route, body, done) => { posts.push({ route, body, done }); done(true, { whiteboard_only: !!body.whiteboard_only }); },
    localStorage: {
      getItem: (k) => (store.has(k) ? store.get(k) : null),
      setItem: (k, v) => { storageWrites.push([k, v]); store.set(k, v); },
      removeItem: (k) => { storageWrites.push([k]); store.delete(k); },
    },
    MutationObserver: class {
      constructor(cb) { observer.cb = cb; }
      observe(target, options) { observer.targets.push({ target, options }); }
      disconnect() { observer.targets = []; }
      takeRecords() { observer.taken++; return []; }
    },
    addEventListener: (t, f) => { (winL[t] ||= []).push(f); },
    removeEventListener: (t, f) => { const a = winL[t]; if (a) { const i = a.indexOf(f); if (i >= 0) a.splice(i, 1); } },
    document: {
      body: new El("body"), createElement: (tag) => new El(tag), hidden: false,
      addEventListener: (t, f) => { (docL[t] ||= []).push(f); },
      removeEventListener: (t, f) => { const a = docL[t]; if (a) { const i = a.indexOf(f); if (i >= 0) a.splice(i, 1); } },
    },
    setTimeout: (fn, ms) => { const t = { fn, ms }; timers.push(t); return t; },
    clearTimeout: (t) => { const i = timers.indexOf(t); if (i >= 0) timers.splice(i, 1); },
  };
  ctx.window = ctx;
  vm.createContext(ctx);
  // hold-confirm.js runs first so window.WsHoldConfirm exists at wbInit time;
  // hold:false exercises the fail-closed path when the controller is absent.
  if (hold !== false) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "..", "assets", "hold-confirm.js"), "utf8"), ctx);
  }
  vm.runInContext(src + "\nthis.api = { wbOnlyOn, wbSyncFromServer };", ctx);
  const fire = (map) => (t, e) => (map[t] || []).slice().forEach((f) => f(e));
  return {
    ctx, box, btn, convlive, store, calls, posts, warnings, rafs, observer, probes, boots, timers, resets, vibrations, storageWrites,
    fireWin: fire(winL),
    fireDoc: fire(docL),
    flushTimers() { let guard = 0; while (timers.length && guard++ < 100) timers.shift().fn(); },
    swapBox: (next) => { box = next; },
  };
}

// --- hold-gesture helpers: drive WsHoldConfirm's real pointer/keyboard paths ---
function pointerDown(el) {
  (el.listeners.pointerdown || []).slice().forEach((f) => f(ev("pointerdown", { button: 0, isPrimary: true, pointerId: 1, clientX: 10, clientY: 10 })));
}
function pointerUp(h) {
  h.fireWin("pointerup", ev("pointerup", { pointerId: 1, clientX: 10, clientY: 10 }));
}
function armHold(h) {
  const ms = h.ctx.api.wbOnlyOn() ? 1500 : 500;
  const i = h.timers.findIndex((t) => t.ms === ms);
  assert.ok(i >= 0, ms + "ms hold timer must be armed");
  h.timers.splice(i, 1)[0].fn();
}
function keyDown(el, key, repeat = false) {
  (el.listeners.keydown || []).slice().forEach((f) => f(ev("keydown", { key, repeat })));
}
function holdToggle(h, btn) {
  const before = h.posts.length;
  pointerDown(btn);
  armHold(h);
  assert.equal(btn.getAttribute("data-hold-state"), "ready");
  assert.equal(h.posts.length, before, "readiness alone never toggles");
  pointerUp(h);
  btn.click();
  assert.equal(h.posts.length, before + 1, "release and trailing click toggle once");
  h.flushTimers();
}

function populate(box) {
  const tool = summary("turn-e2", "e3", false), plain = summary("turn-plain-e5", "e5", true);
  const turnline = new El("details", { class: "turnline" });
  const r1 = reply("e3", "tool reply"), r2 = reply("e5", "plain reply");
  box.appendChild(tool);
  box.appendChild(r1);
  box.appendChild(r2);
  box.appendChild(new El("div", { class: "turn-plain-host", "data-entry": "e6" }, [plain, turnline]));
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "next-update" }));
  return { tool, plain, turnline, r1, r2 };
}

test("whiteboard-first preserves all chronological rows without clones or observers", () => {
  const h = load({ stored: "on" });
  const first = reply("e1", "first"), last = reply("e2", "last");
  h.box.appendChild(first); h.box.appendChild(last);
  const before = h.box.children.slice();
  h.ctx.wbApply(false); h.ctx.wbApply(true);
  assert.deepEqual(h.box.children, before);
  assert.equal(first.hidden, false); assert.equal(last.hidden, false);
  assert.doesNotMatch(src, /MutationObserver|cloneNode|entriesBox|wbFoldSync|wbMergeSync|wbClusterSync/);
});
test("a session without a toggle is OFF despite stored posture", () => {
  const h = load({ capable: false, stored: "on" });
  assert.equal(h.ctx.api.wbOnlyOn(), false);
});

test("the send path sets whiteboard_first only while ON", () => {
  const delivery = fs.readFileSync(path.join(__dirname, "..", "assets", "dashboard-composer-delivery.js"), "utf8");
  assert.match(delivery, /if \(typeof wbOnlyOn === "function" && wbOnlyOn\(\)\) body\.whiteboard_first = true;/);
});

test("init prefers server data-wbonly over localStorage and aligns storage", () => {
  const on = load({ serverWbonly: true, stored: null });
  assert.equal(on.ctx.api.wbOnlyOn(), true);
  assert.equal(on.btn.getAttribute("aria-pressed"), "true");
  assert.equal(on.store.get("ws.dashboard.whiteboardFirst.r1"), "on");

  const off = load({ serverWbonly: false, stored: "on" });
  assert.equal(off.ctx.api.wbOnlyOn(), false);
  assert.equal(off.btn.getAttribute("aria-pressed"), "false");
  assert.equal(off.store.has("ws.dashboard.whiteboardFirst.r1"), false);
});

test("a confirmed hold on #wbonly posts whiteboard-only and reverts with warning on error", () => {
  const pending = [];
  const h = load({
    serverWbonly: false,
    postFn: (route, body, done) => pending.push({ route, body, done }),
  });
  const { ctx, btn, store, posts, warnings } = h;

  holdToggle(h, btn);
  assert.equal(ctx.api.wbOnlyOn(), true);
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.deepEqual(JSON.parse(JSON.stringify(posts.map((p) => ({ route: p.route, body: p.body })))), [
    { route: "whiteboard-only", body: { whiteboard_only: true } },
  ]);
  pending.shift().done(false, "conversation closed");
  assert.equal(ctx.api.wbOnlyOn(), false, "error reverts UI");
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false, "error reverts storage");
  assert.deepEqual(warnings, ["conversation closed"]);

  // Rapid flip (held ON + held OFF): first fails late after second
  // succeeds; second wins.
  holdToggle(h, btn);
  holdToggle(h, btn);
  assert.equal(posts.length, 3);
  assert.deepEqual(JSON.parse(JSON.stringify(posts.slice(1).map((p) => p.body))), [{ whiteboard_only: true }, { whiteboard_only: false }]);
  pending.shift().done(false, "stale failure");
  assert.equal(ctx.api.wbOnlyOn(), false, "superseded request error must not revert or warn");
  assert.equal(warnings.length, 1);
  pending.shift().done(true, { whiteboard_only: false });
  assert.equal(ctx.api.wbOnlyOn(), false);

  // Rapid flip when BOTH requests fail (e.g. closed/offline): reverts
  // to last server-confirmed state (false), not the first flip's optimistic true.
  holdToggle(h, btn);
  holdToggle(h, btn);
  pending.shift().done(false, "conversation closed");
  pending.shift().done(false, "conversation closed");
  assert.equal(ctx.api.wbOnlyOn(), false, "double failure must revert to server-confirmed false");
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false);
  assert.equal(warnings.length, 2);

  // Rapid flip when first succeeds (true) and second fails: reverts to true.
  holdToggle(h, btn);
  holdToggle(h, btn);
  pending.shift().done(true, { whiteboard_only: true });
  pending.shift().done(false, "conversation closed");
  assert.equal(ctx.api.wbOnlyOn(), true, "second failure after first success reverts to confirmed true");
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.equal(warnings.length, 3);
});

test("OFF is a 1.5s hold: an early release posts nothing and a plain click while ON is swallowed", () => {
  const h = load({ serverWbonly: false });
  const { ctx, btn, posts } = h;
  holdToggle(h, btn); // ON, the post settles synchronously
  assert.equal(ctx.api.wbOnlyOn(), true);
  assert.equal(posts.length, 1);

  // Press and release well before the 1500ms timer: no POST, mode stays ON.
  pointerDown(btn);
  assert.equal(btn.getAttribute("data-hold-state"), "holding");
  pointerUp(h);
  assert.deepEqual(h.vibrations, []);
  assert.equal(h.ctx.document.body.children.length, 0);
  assert.equal(btn.classList.contains("d-hold-rejected"), false);
  h.flushTimers();
  assert.equal(ctx.api.wbOnlyOn(), true, "early release leaves the mode ON");
  assert.equal(posts.length, 1, "an aborted hold posts nothing");
  assert.equal(btn.getAttribute("data-hold-state"), null, "the aborted hold clears its visuals");

  // A plain click while ON is swallowed by the controller: only the hold turns OFF.
  btn.click();
  assert.equal(posts.length, 1, "a plain click while ON posts nothing");
  assert.equal(ctx.api.wbOnlyOn(), true);

  // The full 1.5s hold turns the mode OFF.
  holdToggle(h, btn);
  assert.equal(ctx.api.wbOnlyOn(), false);
  assert.equal(posts.length, 2);
  assert.equal(posts[1].body.whiteboard_only, false);
});

test("a mid-hold SSE flip to OFF guards the completed hold from re-enabling", () => {
  const h = load({ serverWbonly: true });
  const { ctx, btn, posts } = h;
  const clive = h.convlive.querySelector(".clive");
  pointerDown(btn); // the reader is holding to turn OFF
  clive.attrs["data-wbonly"] = "0";
  ctx.api.wbSyncFromServer(); // another tab flips OFF mid-hold
  assert.equal(ctx.api.wbOnlyOn(), false, "the SSE flip applies under the pointer");
  pointerUp(h); // the pointer lifts after the flip
  btn.click(); // browser click belonging to the canceled gesture
  h.flushTimers();
  assert.equal(ctx.api.wbOnlyOn(), false, "the completed hold must not flip a synced OFF back to ON");
  assert.equal(posts.length, 0, "a gesture the sync already settled posts nothing");
  assert.equal(btn.getAttribute("aria-pressed"), "false");
  btn.click();
  assert.equal(posts.length, 0);
  holdToggle(h, btn);
  assert.equal(posts.length, 1, "a fresh hold turns ON");
  assert.equal(posts[0].body.whiteboard_only, true);
});

test("title and accessible name always explain the next action", () => {
  const h = load({ serverWbonly: false });
  for (const key of ["js.wbonly.on.title", "js.wbonly.off.title", "js.wbonly.on.title"]) {
    assert.equal(h.btn.getAttribute("title"), key);
    assert.equal(h.btn.getAttribute("aria-label"), key);
    holdToggle(h, h.btn);
  }
});

test("Space starts a keyboard hold, an early keyup cancels, and Escape cancels a ready hold", () => {
  const h = load({ serverWbonly: true });
  const { ctx, btn, posts } = h;
  // Space down starts the hold; an early Space up cancels it.
  keyDown(btn, " ");
  assert.equal(btn.getAttribute("data-hold-state"), "holding");
  h.fireWin("keyup", ev("keyup", { key: " " }));
  h.flushTimers();
  assert.equal(ctx.api.wbOnlyOn(), true, "early keyup must not toggle");
  assert.equal(posts.length, 0);

  // Space down, ready, Space up confirms the OFF.
  keyDown(btn, " ");
  armHold(h);
  assert.equal(btn.getAttribute("data-hold-state"), "ready");
  h.fireWin("keyup", ev("keyup", { key: " " }));
  h.flushTimers();
  assert.equal(ctx.api.wbOnlyOn(), false);
  assert.equal(posts.length, 1);
  assert.equal(posts[0].body.whiteboard_only, false);

  // Escape cancels a ready hold.
  holdToggle(h, btn); // back ON
  assert.equal(ctx.api.wbOnlyOn(), true);
  const onPosts = posts.length;
  keyDown(btn, " ");
  armHold(h);
  h.fireWin("keydown", ev("keydown", { key: "Escape" }));
  h.flushTimers();
  assert.equal(btn.getAttribute("data-hold-state"), null);
  assert.equal(ctx.api.wbOnlyOn(), true, "Escape must not toggle");
  assert.equal(posts.length, onPosts, "Escape must not post");
});

test("without WsHoldConfirm both directions fail closed for clicks and keyboard activation", () => {
  for (const on of [false, true]) {
    const h = load({ serverWbonly: on, hold: false });
    const before = h.storageWrites.length;
    assert.equal(h.ctx.window.WsHoldConfirm, undefined);
    h.btn.click();
    for (const key of ["Enter", " "]) {
      keyDown(h.btn, key);
      h.fireWin("keyup", ev("keyup", { key }));
      h.btn.click();
    }
    assert.equal(h.ctx.api.wbOnlyOn(), on);
    assert.equal(h.storageWrites.length, before);
    assert.equal(h.posts.length, 0);
  }
});

test("a server flip and flip-back, including one coalesced revision, retires a ready gesture in either direction", () => {
  for (const on of [false, true]) {
    for (const coalesced of [false, true]) {
      const h = load({ serverWbonly: on, serverRev: 1 });
      const live = h.convlive.querySelector(".clive");
      pointerDown(h.btn);
      armHold(h);
      for (const rev of coalesced ? [3] : [2, 3]) {
        live.attrs["data-wbonly"] = (rev === 3 ? on : !on) ? "1" : "0";
        live.attrs["data-wbonly-rev"] = String(rev);
        h.ctx.api.wbSyncFromServer();
      }
      assert.equal(h.btn.getAttribute("data-hold-state"), null);
      pointerUp(h);
      h.btn.click();
      assert.equal(h.ctx.api.wbOnlyOn(), on);
      assert.equal(h.posts.length, 0);
      assert.deepEqual(h.vibrations, []);
    }
  }
});

test("newer SSE invalidates an ON hold even while optimistic OFF defers reconciliation", () => {
  const h = load({ serverWbonly: true, serverRev: 10, postFn() {} });
  holdToggle(h, h.btn);
  pointerDown(h.btn);
  const live = h.convlive.querySelector(".clive");
  live.attrs["data-wbonly-rev"] = "12";
  h.ctx.api.wbSyncFromServer();
  assert.equal(h.ctx.api.wbOnlyOn(), false);
  assert.equal(h.btn.getAttribute("data-hold-state"), null);
  h.flushTimers();
  pointerUp(h);
  h.btn.click();
  assert.equal(h.posts.length, 1);
  assert.deepEqual(h.vibrations, []);
  h.posts[0].done(true, { whiteboard_only: false, whiteboard_only_rev: 11 });
  assert.equal(h.ctx.api.wbOnlyOn(), true);
});

test("session reset and boot retire feedback, ready holds and late POST callbacks", () => {
  const h = load({ serverWbonly: false, serverRev: 1, postFn() {} });
  pointerDown(h.btn);
  pointerUp(h);
  assert.equal(h.ctx.document.body.children.length, 1);
  h.resets[0]();
  assert.equal(h.ctx.document.body.children.length, 0);
  assert.equal(h.timers.length, 0);
  h.boots[0]();
  pointerDown(h.btn);
  armHold(h);
  h.boots[0]();
  pointerUp(h);
  h.btn.click();
  assert.equal(h.posts.length, 0);
  holdToggle(h, h.btn);
  h.resets[0]();
  h.boots[0]();
  h.posts[0].done(true, { whiteboard_only: true, whiteboard_only_rev: 2 });
  assert.equal(h.ctx.api.wbOnlyOn(), false);
  assert.equal(h.store.size, 0);
});

test("wbSyncFromServer syncs idle changes, skips in-flight toggles, and ignores stale or unchanged ticks", () => {
  const pending = [];
  const h = load({
    serverWbonly: false,
    postFn: (_r, _b, done) => pending.push(done),
  });
  const { ctx, btn, convlive, store, warnings } = h;
  const clive = convlive.querySelector(".clive");

  // Unchanged server tick is write-free.
  const before = writes.n;
  ctx.api.wbSyncFromServer();
  assert.equal(writes.n, before);

  // Another tab toggles ON -> SSE updates data-wbonly to 1 -> syncs.
  clive.attrs["data-wbonly"] = "1";
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), true);
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");

  // While a local toggle OFF is in-flight, SSE carrying old 1 is skipped.
  holdToggle(h, btn);
  assert.equal(ctx.api.wbOnlyOn(), false);
  clive.attrs["data-wbonly"] = "1";
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), false, "in-flight toggle must not be clobbered by SSE");

  // Request completes OFF; an immediate stale SSE tick with 1 (already seen) is ignored,
  // then the real 0 tick arrives and updates wbLastServer without reverting.
  pending.shift()(true, { whiteboard_only: false });
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), false, "unchanged stale server attribute must not flicker");
  clive.attrs["data-wbonly"] = "0";
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), false);
  assert.equal(warnings.length, 0);
});

test("monotonic data-wbonly-rev syncs coalesced multi-tab flips and ignores stale pre-POST SSE frames", () => {
  const pending = [];
  const h = load({
    serverWbonly: false,
    serverRev: 100,
    postFn: (_r, _b, done) => pending.push(done),
  });
  const { ctx, btn, convlive, store, warnings } = h;
  const clive = convlive.querySelector(".clive");

  // (a) Tab A toggles ON -> POST succeeds (rev 101) -> Tab B flips OFF (rev 102)
  // before Tab A ever sees data-wbonly="1" -> Tab A receives data-wbonly="0"
  // with newer rev 102 and syncs cleanly to OFF.
  holdToggle(h, btn);
  assert.equal(ctx.api.wbOnlyOn(), true);
  pending.shift()(true, { whiteboard_only: true, whiteboard_only_rev: 101 });
  assert.equal(ctx.api.wbOnlyOn(), true);
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");

  // (b) Stale pre-POST SSE frame (rev 100, value 0) arriving after POST must be
  // ignored with zero DOM writes and must NOT revert Tab A.
  const beforeStale = writes.n;
  clive.attrs["data-wbonly"] = "0";
  clive.attrs["data-wbonly-rev"] = "100";
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), true, "stale pre-POST SSE rev must not revert Tab A");
  assert.equal(writes.n, beforeStale, "stale SSE tick must be write-free");

  // Same-rev SSE echo (rev 101, value 1) is also write-free.
  clive.attrs["data-wbonly"] = "1";
  clive.attrs["data-wbonly-rev"] = "101";
  ctx.api.wbSyncFromServer();
  assert.equal(writes.n, beforeStale, "same-rev SSE echo must be write-free");

  // Coalesced Tab B flip OFF (rev 102, value 0) has rev > 101 -> syncs Tab A OFF.
  clive.attrs["data-wbonly"] = "0";
  clive.attrs["data-wbonly-rev"] = "102";
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), false, "newer rev from Tab B must sync Tab A OFF");
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false);
  assert.equal(warnings.length, 0);
});

test("monotonic rev handles in-flight SSE racing ahead of POST and rapid flip rollback", () => {
  const pending = [];
  const h = load({
    serverWbonly: false,
    serverRev: 200,
    postFn: (_r, _b, done) => pending.push(done),
  });
  const { ctx, btn, convlive, store, warnings } = h;
  const clive = convlive.querySelector(".clive");

  // Tab A holds ON (POST 1 in flight -> server rev 201), Tab B flips OFF (rev 202),
  // and SSE rev 202 arrives BEFORE POST 1's response (rev 201).
  holdToggle(h, btn);
  assert.equal(ctx.api.wbOnlyOn(), true);
  clive.attrs["data-wbonly"] = "0";
  clive.attrs["data-wbonly-rev"] = "202";
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), true, "in-flight toggle waits for POST settlement");
  pending.shift()(true, { whiteboard_only: true, whiteboard_only_rev: 201 });
  assert.equal(ctx.api.wbOnlyOn(), false, "POST settles to newer SSE rev 202 (OFF)");
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false);

  // Rapid ON-then-held-OFF with revs: first succeeds (rev 203, true), second fails -> reverts to true.
  holdToggle(h, btn);
  holdToggle(h, btn);
  pending.shift()(true, { whiteboard_only: true, whiteboard_only_rev: 203 });
  pending.shift()(false, "persist error");
  assert.equal(ctx.api.wbOnlyOn(), true, "second failure reverts to rev-203 confirmed true");
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.equal(warnings.length, 1);

  // Rapid held-OFF-then-held-ON executed out of order on server (the OFF intent
  // gets rev 204, the ON intent rev 205 and returns second): once drained, the
  // UI reconciles to rev 205 (ON).
  holdToggle(h, btn); // seq+1 -> OFF
  holdToggle(h, btn); // seq+2 -> ON
  const firstDone = pending.shift();
  const secondDone = pending.shift();
  secondDone(true, { whiteboard_only: false, whiteboard_only_rev: 204 });
  assert.equal(ctx.api.wbOnlyOn(), false);
  firstDone(true, { whiteboard_only: true, whiteboard_only_rev: 205 });
  assert.equal(ctx.api.wbOnlyOn(), true, "drained out-of-order responses settle to highest server rev");
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.equal(warnings.length, 1);
});

// --- Tail final-reply exemption and live intermediate replies ----------------
const isFolded = (row) => row.getAttribute("data-wb-folded") === "1";
const clones = (turn) => turn.querySelectorAll("[data-wb-clone]");
function appendPlain(box, n = 1) {
  const p = plainTurn(n);
  box.appendChild(p.reply); box.appendChild(p.host);
  return p;
}
function tailTool(box) {
  const turn = summary("tools", "first final missing-key", false);
  const first = reply("first", "intermediate"), final = reply("final", "answer");
  box.appendChild(first); box.appendChild(turn);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "wb" }));
  box.appendChild(final);
  return { turn, first, final };
}

test("early ON release warns without changing mode or storage, then a full hold toggles exactly once", () => {
  for (const key of [null, "Enter", " "]) {
    const h = load({ serverWbonly: false, serverRev: 1 });
    const { btn, posts, ctx } = h;
    const down = () => key ? keyDown(btn, key) : pointerDown(btn);
    const up = () => key ? h.fireWin("keyup", ev("keyup", { key })) : pointerUp(h);
    const before = h.storageWrites.length;
    btn.click();
    down();
    up();
    btn.click();
    assert.equal(ctx.api.wbOnlyOn(), false);
    assert.equal(h.storageWrites.length, before);
    assert.equal(posts.length, 0);
    assert.equal(btn.classList.contains("d-hold-rejected"), true);
    assert.equal(ctx.document.body.children[0].textContent, "js.wbonly.on.reject");
    assert.deepEqual(h.vibrations, [40]);
    down();
    assert.equal(ctx.document.body.children.length, 0);
    armHold(h);
    if (key) keyDown(btn, key, true);
    assert.equal(btn.getAttribute("data-hold-state"), "ready");
    assert.equal(posts.length, 0);
    assert.equal(h.storageWrites.length, before);
    up();
    btn.click();
    assert.deepEqual(posts.map(p => p.body.whiteboard_only), [true]);
    assert.equal(ctx.api.wbOnlyOn(), true);
    assert.equal(h.store.get("ws.dashboard.whiteboardFirst.r1"), "on");
    holdToggle(h, btn);
    assert.deepEqual(posts.map(p => p.body.whiteboard_only), [true, false]);
  }
});
