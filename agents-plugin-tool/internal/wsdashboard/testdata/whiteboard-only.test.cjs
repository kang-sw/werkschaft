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
  const boots = [];
  const probes = { n: 0 };
  // Fake timers + window/document event plumbing so hold-confirm.js (a frame
  // asset injected before this bundle in production) can run in the sandbox.
  const timers = [];
  const winL = {};
  const docL = {};
  const ctx = {
    rid: "r1",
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
      setItem: (k, v) => store.set(k, v),
      removeItem: (k) => store.delete(k),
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
      hidden: false,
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
  vm.runInContext(src + "\nthis.api = { wbOnlyOn, wbFoldSync, wbNeedsFoldForMutations, wbRevealClustered, wbSyncFromServer };", ctx);
  const fire = (map) => (t, e) => (map[t] || []).slice().forEach((f) => f(e));
  return {
    ctx, box, btn, convlive, store, calls, posts, warnings, rafs, observer, probes, boots, timers,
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
  const i = h.timers.findIndex((t) => t.ms === 1500);
  assert.ok(i >= 0, "a 1500ms hold timer must be armed");
  h.timers.splice(i, 1)[0].fn();
}
function keyDown(el, key) {
  (el.listeners.keydown || []).slice().forEach((f) => f(ev("keydown", { key })));
}
// Full pointer hold: press, arm the 1500ms timer, verify ready, release inside,
// then flush the 80ms click-suppression timer so later plain clicks work.
function holdToggle(h, btn) {
  pointerDown(btn);
  armHold(h);
  assert.equal(btn.getAttribute("data-hold-state"), "ready");
  pointerUp(h);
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

test("default OFF folds nothing and sends no flag", () => {
  const { ctx, box, btn } = load();
  const n = populate(box);
  assert.equal(ctx.api.wbOnlyOn(), false);
  assert.equal(btn.getAttribute("aria-pressed"), "false");
  assert.equal(n.r1.hasAttribute("data-wb-folded"), false);
  assert.equal(n.plain.hidden, true);
});

test("a session with no toggle is OFF even with a stored on", () => {
  const { ctx, box, store } = load({ capable: false, stored: "on" });
  const n = populate(box);
  ctx.api.wbFoldSync();
  assert.equal(ctx.api.wbOnlyOn(), false);
  assert.equal(n.r1.hasAttribute("data-wb-folded"), false);
  assert.equal(box.querySelectorAll("[data-wb-clone]").length, 0);
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on", "storage is left alone");
});

test("a stored on session starts ON and folds replies into drawers", () => {
  for (const stored of ["on", "1"]) {
    const { ctx, box, btn } = load({ stored });
    const n = populate(box);
    ctx.api.wbFoldSync();
    assert.equal(ctx.api.wbOnlyOn(), true, "stored=" + stored + " starts ON");
    assert.equal(btn.getAttribute("aria-pressed"), "true");
    for (const [reply, turn, text] of [[n.r1, n.tool, "tool reply"], [n.r2, n.plain, "plain reply"]]) {
      assert.equal(reply.hasAttribute("data-wb-folded"), true, "original stays in place, hidden");
      assert.ok(box.querySelectorAll(".msg").includes(reply));
      const clones = turn.querySelector("[data-conv-turn-drawer]").children;
      assert.equal(clones.length, 1);
      assert.equal(clones[0].hasAttribute("data-wb-clone"), true);
      assert.equal(clones[0].hasAttribute("data-entry"), false, "clones never carry an entry key");
      assert.equal(clones[0].children[0].attrs.text, text);
    }
    assert.equal(n.plain.hidden, false, "the plain summary shows while ON");
    assert.equal(n.turnline.hasAttribute("data-wb-folded"), true, "its turnline hides");
    assert.equal(n.tool.querySelector("[data-conv-turn-folded]").hidden, false, "the tool turn names the folded replies");
  }
});

test("toggling is persisted per session, scroll-locked, and reversible", () => {
  const h = load();
  const { ctx, box, btn, store, calls } = h;
  const n = populate(box);
  btn.click();
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.deepEqual(calls.slice(0, 2), ["capture", "restore-sync"]);
  assert.equal(n.r1.hasAttribute("data-wb-folded"), true);
  holdToggle(h, btn);
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false);
  assert.equal(ctx.api.wbOnlyOn(), false);
  assert.equal(n.r1.hasAttribute("data-wb-folded"), false);
  assert.equal(n.r2.hasAttribute("data-wb-folded"), false);
  assert.equal(box.querySelectorAll("[data-wb-clone]").length, 0);
  assert.equal(n.plain.hidden, true);
  assert.equal(n.turnline.hasAttribute("data-wb-folded"), false);
});

test("a re-sync after a merge does not duplicate clones", () => {
  const { ctx, box } = load({ stored: "on" });
  const n = populate(box);
  ctx.api.wbFoldSync();
  ctx.api.wbFoldSync();
  assert.equal(n.tool.querySelector("[data-conv-turn-drawer]").children.length, 1);
});

// --- folded-turn clusters ---------------------------------------------------

const hm = (ms) => new Date(ms).toTimeString().slice(0, 5);
const T0 = new Date(2026, 10, 28, 17, 3).getTime();
const MIN = 60000;

// A completed tool turn row as the server renders it (anchor + stats attrs).
function foldedTurn(n, { ts = T0 + n * MIN, calls = 2, mails = 0, tok = 0, est = false, failed = 0, live = false, replies = "" } = {}) {
  const a = {
    class: "toolsline d-turn" + (live ? " live d-turn-live" : ""), "data-conv-turn": "1", "data-entry": "e" + n,
    "data-key": "turn-e" + n, "data-turn-key": "t" + n, "data-turn-rev": "r" + n,
    "data-turn-calls": String(calls), "data-turn-mails": String(mails), "data-turn-tok": String(tok), "data-turn-ts": String(ts),
  };
  if (replies) a["data-replies"] = replies;
  if (est) a["data-turn-tok-est"] = "1";
  if (failed) a["data-turn-failed"] = String(failed);
  return new El("details", a, [new El("div", { "data-conv-turn-drawer": "" })]);
}
function plainTurn(n, { ts = T0 + n * MIN } = {}) {
  const sum = summary("turn-plain-e" + n, "r" + n, true);
  sum.attrs["data-turn-ts"] = String(ts);
  sum.attrs["data-turn-tok"] = "100";
  sum.attrs["data-turn-calls"] = "0";
  sum.attrs["data-turn-mails"] = "0";
  const host = new El("div", { class: "turn-plain-host", "data-entry": "h" + n }, [sum, new El("details", { class: "turnline" })]);
  return { host, reply: reply("r" + n, "plain " + n), sum };
}
function sysMail(n, { ts = T0 + n * MIN } = {}) {
  return new El("div", { class: "mailline turn-trigger recv nobody", "data-entry": "m" + n, "data-mail-system": "1", "data-mail-ts": String(ts) });
}
const headers = (box) => box.children.filter((c) => c.hasAttribute("data-wb-cluster-key"));
const state = (el) => (el.hasAttribute("data-wb-clustered") ? "clustered" : el.hasAttribute("data-wb-cluster-open") ? "open" : "plain");

test("18 consecutive folded turns collapse into one range header with aggregated counts", () => {
  const { ctx, box } = load({ stored: "on" });
  const turns = [];
  for (let i = 0; i < 18; i++) turns.push(box.appendChild(foldedTurn(i, { calls: i < 13 ? 1 : 0, mails: i < 3 ? 2 : 0, tok: 1000, ts: T0 + i * 5 * MIN })));
  ctx.api.wbFoldSync();
  const hs = headers(box);
  assert.equal(hs.length, 1);
  const h = hs[0];
  assert.equal(h.getAttribute("data-wb-cluster-key"), "t0");
  assert.equal(h.getAttribute("aria-expanded"), "false");
  assert.equal(box.children[0], h, "the header sits immediately before the first member");
  assert.equal(h.wbCount.textContent, "js.conv.cluster.turns.other:18");
  assert.equal(h.wbCalls.textContent, "js.conv.cluster.tools.other:13");
  assert.equal(h.wbMails.textContent, "js.conv.cluster.mails.other:6");
  assert.equal(h.wbTok.textContent, "+18.0k tok");
  assert.equal(h.wbTime.textContent, hm(T0) + ".." + hm(T0 + 17 * 5 * MIN));
  assert.equal(box.children.length, 19, "members are never reparented or cloned");
  turns.forEach((t, i) => {
    assert.equal(box.children[i + 1], t);
    assert.equal(state(t), "clustered");
  });
});

test("identical first and last times show one HH:MM, zero chips stay hidden", () => {
  const { ctx, box } = load({ stored: "on" });
  box.appendChild(foldedTurn(1, { ts: T0, calls: 0 }));
  box.appendChild(foldedTurn(2, { ts: T0 + 20000, calls: 0 }));
  ctx.api.wbFoldSync();
  const h = headers(box)[0];
  assert.equal(h.wbTime.textContent, hm(T0), "no .. when the minutes are identical");
  assert.equal(h.wbCalls.hasAttribute("hidden"), true);
  assert.equal(h.wbMails.hasAttribute("hidden"), true);
  assert.equal(h.wbTok.hasAttribute("hidden"), true);
});

test("an estimated token sum is marked with ~", () => {
  const { ctx, box } = load({ stored: "on" });
  box.appendChild(foldedTurn(1, { tok: 500, est: true }));
  box.appendChild(foldedTurn(2, { tok: 700 }));
  ctx.api.wbFoldSync();
  assert.equal(headers(box)[0].wbTok.textContent, "~+1.2k tok");
});

test("a standalone system mail row between folded turns joins the cluster", () => {
  const { ctx, box } = load({ stored: "on" });
  const a = box.appendChild(foldedTurn(1, { mails: 1 }));
  const m = box.appendChild(sysMail(2));
  const b = box.appendChild(foldedTurn(3, { mails: 1 }));
  ctx.api.wbFoldSync();
  assert.equal(headers(box).length, 1);
  const h = headers(box)[0];
  assert.equal(h.wbCount.textContent, "js.conv.cluster.turns.other:2", "only turns are counted as turns");
  assert.equal(h.wbMails.textContent, "js.conv.cluster.mails.other:3", "the system mail counts as a mail");
  assert.deepEqual([a, m, b].map(state), ["clustered", "clustered", "clustered"]);
  assert.equal(h.wbTime.textContent, hm(T0 + MIN) + ".." + hm(T0 + 3 * MIN));
});

test("a run of only system mails is labelled by its mails", () => {
  const { ctx, box } = load({ stored: "on" });
  box.appendChild(sysMail(1));
  box.appendChild(sysMail(2));
  ctx.api.wbFoldSync();
  const h = headers(box)[0];
  assert.equal(h.wbCount.textContent, "js.conv.cluster.mails.other:2");
  assert.equal(h.wbMails.hasAttribute("hidden"), true);
});

test("a board-nudge wake row counts as a system row; a plain mail wake does not", () => {
  const { ctx, box } = load({ stored: "on" });
  box.appendChild(foldedTurn(1));
  const nudge = box.appendChild(new El("details", { class: "mail-notification turn-trigger", "data-entry": "w2", "data-board-nudge": "1", "data-mail-ts": String(T0 + 2 * MIN) }));
  box.appendChild(foldedTurn(3));
  const unmatched = box.appendChild(new El("details", { class: "mail-notification turn-trigger", "data-entry": "w4" }));
  box.appendChild(foldedTurn(5));
  ctx.api.wbFoldSync();
  assert.equal(headers(box).length, 1);
  assert.equal(state(nudge), "clustered");
  assert.equal(state(unmatched), "plain", "an unmatched wake row is a boundary");
});

test("plain folded turns cluster through their in-place host and keep their replies hidden", () => {
  const { ctx, box } = load({ stored: "on" });
  const p1 = plainTurn(1), p2 = plainTurn(2);
  box.appendChild(p1.reply); box.appendChild(p1.host);
  box.appendChild(p2.reply); box.appendChild(p2.host);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "next-update" }));
  ctx.api.wbFoldSync();
  assert.equal(headers(box).length, 1, "the hidden replies between the hosts do not break the run");
  assert.equal(state(p1.host), "clustered");
  assert.equal(state(p2.host), "clustered");
  assert.equal(p1.host.parentNode, box);
  assert.equal(headers(box)[0].wbTok.textContent, "+200 tok");
  assert.equal(p1.reply.hasAttribute("data-wb-folded"), true);
});

test("hidden and absorbed siblings never break a run", () => {
  const { ctx, box } = load({ stored: "on" });
  box.appendChild(foldedTurn(1, { replies: "x4" }));
  box.appendChild(new El("span", { hidden: "", "data-entry": "x1", "data-turn-absorbed": "1" }));
  box.appendChild(new El("span", { hidden: "", "data-entry": "x2", "data-turn-live-absorbed": "1" }));
  box.appendChild(new El("span", { hidden: "", "data-entry": "x3", "data-mail-wake": "suppressed" }));
  const folded = box.appendChild(reply("x4", "folded reply"));
  box.appendChild(foldedTurn(2));
  ctx.api.wbFoldSync();
  assert.equal(folded.hasAttribute("data-wb-folded"), true, "the claimed reply is folded away");
  assert.equal(headers(box).length, 1);
  assert.equal(headers(box)[0].wbCount.textContent, "js.conv.cluster.turns.other:2");
});

const breakers = {
  "user message": () => new El("div", { class: "msg user", "data-entry": "b" }),
  "user batch": () => new El("div", { class: "user-batch", "data-entry": "b" }),
  "whiteboard update": () => new El("article", { class: "wbeffects wbupdate", "data-entry": "b" }, [new El("section", { class: "wbupdate-topic" })]),
  "approval card": () => new El("div", { class: "permwait", "data-entry": "b" }),
  "live turn": () => foldedTurn(90, { live: true }),
  "failed turn": () => foldedTurn(91, { failed: 2 }),
  "compact boundary": () => new El("details", { class: "sysline boundary-badge compaction", "data-entry": "b" }),
  "notice boundary": () => new El("details", { class: "sysline boundary-badge notice fail", "data-entry": "b" }),
  "command": () => new El("div", { class: "cmdrun", "data-entry": "b" }),
  "peer mail": () => new El("article", { class: "mail-block", "data-entry": "b" }),
  "unfolded reply": () => reply("b", "visible reply"),
  "error banner": () => new El("div", { class: "errbanner" }),
};
for (const [name, make] of Object.entries(breakers)) {
  test("breaker: " + name + " splits runs and is never hidden", () => {
    const { ctx, box } = load({ stored: "on" });
    const members = [1, 2].map((n) => box.appendChild(foldedTurn(n)));
    const brk = box.appendChild(make());
    members.push(...[3, 4].map((n) => box.appendChild(foldedTurn(n))));
    ctx.api.wbFoldSync();
    assert.equal(headers(box).length, 2, "two runs of two");
    assert.equal(state(brk), "plain");
    assert.deepEqual(members.map(state), ["clustered", "clustered", "clustered", "clustered"]);
    assert.equal(box.children.indexOf(headers(box)[1]) > box.children.indexOf(brk), true);
  });
  test("breaker: " + name + " between single turns clusters nothing", () => {
    const { ctx, box } = load({ stored: "on" });
    const a = box.appendChild(foldedTurn(1));
    box.appendChild(make());
    const b = box.appendChild(foldedTurn(2));
    ctx.api.wbFoldSync();
    assert.equal(headers(box).length, 0);
    assert.deepEqual([a, b].map(state), ["plain", "plain"]);
  });
}

test("a single isolated folded turn stays a normal row", () => {
  const { ctx, box } = load({ stored: "on" });
  const a = box.appendChild(foldedTurn(1));
  ctx.api.wbFoldSync();
  assert.equal(headers(box).length, 0);
  assert.equal(state(a), "plain");
  assert.equal(box.children.length, 1);
});

test("expanding and collapsing toggles members in place and keeps drawer state", () => {
  const { ctx, box, calls } = load({ stored: "on" });
  const turns = [1, 2, 3].map((n) => box.appendChild(foldedTurn(n)));
  ctx.api.wbFoldSync();
  const h = headers(box)[0];
  turns[1].open = true;
  h.click();
  assert.equal(h.getAttribute("aria-expanded"), "true");
  assert.deepEqual(turns.map(state), ["open", "open", "open"]);
  assert.deepEqual(box.children.slice(1), turns, "members stay direct children in order");
  assert.equal(turns[1].open, true, "a member's drawer stays open");
  assert.ok(calls.includes("capture") && calls.includes("restore-sync"), "the toggle keeps the reading anchor");
  h.click();
  assert.equal(h.getAttribute("aria-expanded"), "false");
  assert.deepEqual(turns.map(state), ["clustered", "clustered", "clustered"]);
  assert.equal(turns[1].open, true, "drawer state survives a collapse");
  assert.equal(headers(box).length, 1);
  assert.equal(headers(box)[0], h, "the header node is reused");
});

test("repeated syncs and SSE ticks keep one header, leave an unchanged cluster write-free, and ignore header mutations", () => {
  const { ctx, box, rafs, observer } = load({ stored: "on" });
  const turns = [1, 2, 3].map((n) => box.appendChild(foldedTurn(n)));
  ctx.api.wbFoldSync();
  const h = headers(box)[0];
  h.click();
  const before = writes.n;
  ctx.api.wbFoldSync();
  ctx.api.wbFoldSync();
  assert.equal(writes.n, before, "an unchanged cluster performs no DOM write");
  assert.equal(headers(box).length, 1);
  assert.equal(headers(box)[0], h);
  assert.equal(h.getAttribute("aria-expanded"), "true", "open state survives the re-sync");

  // The observer ignores our own header insert/remove.
  observer.cb([{ addedNodes: [h], removedNodes: [h] }]);
  assert.equal(rafs.length, 0, "cluster header mutations never reschedule a sync");
  assert.equal(ctx.api.wbNeedsFoldForMutations([{ addedNodes: [h], removedNodes: [] }]), false);

  // A merge replaces member t2 with a refreshed node and appends a new turn.
  const fresh = foldedTurn(2, { calls: 7, tok: 4000 });
  box.children.splice(box.children.indexOf(turns[1]), 1, fresh);
  fresh.parentNode = box;
  const t4 = box.appendChild(foldedTurn(4, { ts: T0 + 30 * MIN }));
  observer.cb([{ addedNodes: [fresh, t4], removedNodes: [turns[1]] }]);
  assert.equal(rafs.length, 1, "a keyed entry mutation schedules one sync");
  rafs.shift()();
  assert.equal(headers(box).length, 1);
  assert.equal(headers(box)[0], h, "the header is patched, not recreated");
  assert.equal(h.wbCount.textContent, "js.conv.cluster.turns.other:4");
  assert.equal(h.wbCalls.textContent, "js.conv.cluster.tools.other:13", "2 + 7 (replaced) + 2 + 2 (appended)");
  assert.equal(h.wbTime.textContent, hm(T0 + MIN) + ".." + hm(T0 + 30 * MIN));
  assert.deepEqual([turns[0], fresh, turns[2], t4].map(state), ["open", "open", "open", "open"], "the replaced and the new member take the cluster's state");
});

test("a new system mail row at the end schedules a sync and joins the open cluster", () => {
  const { ctx, box, rafs, observer } = load({ stored: "on" });
  box.appendChild(foldedTurn(1));
  box.appendChild(foldedTurn(2));
  ctx.api.wbFoldSync();
  const m = box.appendChild(sysMail(3));
  observer.cb([{ addedNodes: [m], removedNodes: [] }]);
  assert.equal(rafs.length, 1);
  rafs.shift()();
  assert.equal(state(m), "clustered");
  assert.equal(headers(box).length, 1);
});

test("a live turn completing joins the previous cluster and keeps its open state", () => {
  const { ctx, box } = load({ stored: "on" });
  box.appendChild(foldedTurn(1));
  box.appendChild(foldedTurn(2));
  const live = box.appendChild(foldedTurn(3, { live: true }));
  ctx.api.wbFoldSync();
  assert.equal(state(live), "plain");
  headers(box)[0].click();
  live.attrs.class = "toolsline d-turn";
  ctx.api.wbFoldSync();
  assert.equal(state(live), "open", "the completed turn joins the opened cluster");
  assert.equal(headers(box).length, 1);
});

test("older history extending the front keeps an opened cluster open under one header", () => {
  const { ctx, box } = load({ stored: "on" });
  const a = box.appendChild(foldedTurn(5));
  const b = box.appendChild(foldedTurn(6));
  ctx.api.wbFoldSync();
  headers(box)[0].click();
  const older = foldedTurn(4);
  box.insertBefore(older, box.children[0]);
  ctx.api.wbFoldSync();
  assert.equal(headers(box).length, 1);
  assert.equal(headers(box)[0].getAttribute("data-wb-cluster-key"), "t4");
  assert.equal(box.children[0], headers(box)[0], "the header moves in front of the new first member");
  assert.deepEqual([older, a, b].map(state), ["open", "open", "open"]);
});

test("eviction of the oldest rows (and the header before them) leaves a consistent box", () => {
  const { ctx, box } = load({ stored: "on" });
  const t = [1, 2, 3].map((n) => box.appendChild(foldedTurn(n)));
  ctx.api.wbFoldSync();
  // evictEntries drops the oldest entry and every non-entry node before the new oldest.
  box.children.splice(0, 2);
  t[0].parentNode = null;
  ctx.api.wbFoldSync();
  assert.equal(headers(box).length, 1, "two members left: a fresh header is placed");
  assert.equal(box.children[0], headers(box)[0]);
  box.children.splice(0, 2);
  ctx.api.wbFoldSync();
  assert.equal(headers(box).length, 0, "a lone survivor dissolves the cluster");
  assert.equal(state(t[2]), "plain", "and shows as a normal row");
});

test("an entry jump target inside a collapsed cluster opens its cluster", () => {
  const { ctx, box } = load({ stored: "on" });
  const t = [1, 2, 3].map((n) => box.appendChild(foldedTurn(n)));
  ctx.api.wbFoldSync();
  const inner = t[1].children[0];
  inner.parentNode = t[1];
  ctx.api.wbRevealClustered(box, inner);
  assert.deepEqual(t.map(state), ["open", "open", "open"]);
  assert.equal(headers(box)[0].getAttribute("aria-expanded"), "true");
});

test("toggling the mode OFF removes every header and mark with no refetch, and ON restores clusters", () => {
  const h = load({ stored: "on" });
  const { ctx, box, btn } = h;
  const t = [1, 2, 3, 4].map((n) => box.appendChild(foldedTurn(n)));
  ctx.api.wbFoldSync();
  headers(box)[0].click();
  assert.equal(headers(box).length, 1);
  holdToggle(h, btn);
  assert.equal(ctx.api.wbOnlyOn(), false);
  assert.equal(headers(box).length, 0);
  assert.deepEqual(t.map(state), ["plain", "plain", "plain", "plain"]);
  assert.equal(box.children.length, 4, "every original row is still there");
  btn.click();
  assert.equal(headers(box).length, 1);
  assert.deepEqual(t.map(state), ["open", "open", "open", "open"], "the reader's open choice is kept for the session");
});

test("the entries merge contract: cluster code only marks members and adds a keyless header", () => {
  const conv = fs.readFileSync(path.join(__dirname, "..", "assets", "dashboard-conversation.js"), "utf8");
  assert.ok(conv.split("\n").length < 2000, "dashboard-conversation.js stays under the 2,000-line guard");
  const { ctx, box } = load({ stored: "on" });
  [1, 2].forEach((n) => box.appendChild(foldedTurn(n)));
  ctx.api.wbFoldSync();
  assert.equal(headers(box)[0].hasAttribute("data-entry"), false, "the header carries no entry key");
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

test("clicking #wbonly posts whiteboard-only immediately and reverts with warning on error", () => {
  const pending = [];
  const h = load({
    serverWbonly: false,
    postFn: (route, body, done) => pending.push({ route, body, done }),
  });
  const { ctx, btn, store, posts, warnings } = h;

  // Toggle ON with one plain click and sync immediately.
  btn.click();
  assert.equal(ctx.api.wbOnlyOn(), true);
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.deepEqual(JSON.parse(JSON.stringify(posts.map((p) => ({ route: p.route, body: p.body })))), [
    { route: "whiteboard-only", body: { whiteboard_only: true } },
  ]);
  pending.shift().done(false, "conversation closed");
  assert.equal(ctx.api.wbOnlyOn(), false, "error reverts UI");
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false, "error reverts storage");
  assert.deepEqual(warnings, ["conversation closed"]);

  // Rapid flip (plain click ON + held OFF): first fails late after second
  // succeeds; second wins.
  btn.click();
  holdToggle(h, btn);
  assert.equal(posts.length, 3);
  assert.deepEqual(JSON.parse(JSON.stringify(posts.slice(1).map((p) => p.body))), [{ whiteboard_only: true }, { whiteboard_only: false }]);
  pending.shift().done(false, "stale failure");
  assert.equal(ctx.api.wbOnlyOn(), false, "superseded click error must not revert or warn");
  assert.equal(warnings.length, 1);
  pending.shift().done(true, { whiteboard_only: false });
  assert.equal(ctx.api.wbOnlyOn(), false);

  // Rapid flip when BOTH requests fail (e.g. closed/offline): reverts
  // to last server-confirmed state (false), not the first flip's optimistic true.
  btn.click();
  holdToggle(h, btn);
  pending.shift().done(false, "conversation closed");
  pending.shift().done(false, "conversation closed");
  assert.equal(ctx.api.wbOnlyOn(), false, "double failure must revert to server-confirmed false");
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false);
  assert.equal(warnings.length, 2);

  // Rapid flip when first succeeds (true) and second fails: reverts to true.
  btn.click();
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
  btn.click(); // ON, the post settles synchronously
  assert.equal(ctx.api.wbOnlyOn(), true);
  assert.equal(posts.length, 1);

  // Press and release well before the 1500ms timer: no POST, mode stays ON.
  pointerDown(btn);
  assert.equal(btn.getAttribute("data-hold-state"), "holding");
  pointerUp(h);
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
  assert.equal(posts.length, 1, "a subsequent fresh click turns ON");
  assert.equal(posts[0].body.whiteboard_only, true);
});

test("the toggle tooltip explains the hold while ON and restores the server title while OFF", () => {
  const h = load({ serverWbonly: false });
  const { ctx, btn } = h;
  assert.equal(btn.getAttribute("title"), "SERVER-OFF-TITLE");
  btn.click(); // ON
  assert.equal(btn.getAttribute("title"), "js.wbonly.off.title", "the sandbox wsT returns the key");
  holdToggle(h, btn); // OFF
  assert.equal(btn.getAttribute("title"), "SERVER-OFF-TITLE");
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
  btn.click(); // back ON (plain click while OFF)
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

test("without WsHoldConfirm a plain click still turns the mode ON but never OFF", () => {
  const h = load({ serverWbonly: false, hold: false });
  const { ctx, btn, posts } = h;
  assert.equal(h.ctx.window.WsHoldConfirm, undefined);
  btn.click();
  assert.equal(ctx.api.wbOnlyOn(), true);
  assert.equal(posts.length, 1);
  btn.click(); // ON: the fail-closed fallback ignores it (no hold available to turn OFF)
  assert.equal(ctx.api.wbOnlyOn(), true, "fail-closed: OFF without the controller is impossible");
  assert.equal(posts.length, 1);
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
  const { ctx, btn, convlive, store, warnings } = load({
    serverWbonly: false,
    serverRev: 100,
    postFn: (_r, _b, done) => pending.push(done),
  });
  const clive = convlive.querySelector(".clive");

  // (a) Tab A toggles ON -> POST succeeds (rev 101) -> Tab B flips OFF (rev 102)
  // before Tab A ever sees data-wbonly="1" -> Tab A receives data-wbonly="0"
  // with newer rev 102 and syncs cleanly to OFF.
  btn.click();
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

  // Tab A clicks ON (POST 1 in flight -> server rev 201), Tab B flips OFF (rev 202),
  // and SSE rev 202 arrives BEFORE POST 1's response (rev 201).
  btn.click();
  assert.equal(ctx.api.wbOnlyOn(), true);
  clive.attrs["data-wbonly"] = "0";
  clive.attrs["data-wbonly-rev"] = "202";
  ctx.api.wbSyncFromServer();
  assert.equal(ctx.api.wbOnlyOn(), true, "in-flight toggle waits for POST settlement");
  pending.shift()(true, { whiteboard_only: true, whiteboard_only_rev: 201 });
  assert.equal(ctx.api.wbOnlyOn(), false, "POST settles to newer SSE rev 202 (OFF)");
  assert.equal(store.has("ws.dashboard.whiteboardFirst.r1"), false);

  // Rapid ON-then-held-OFF with revs: first succeeds (rev 203, true), second fails -> reverts to true.
  btn.click();
  holdToggle(h, btn);
  pending.shift()(true, { whiteboard_only: true, whiteboard_only_rev: 203 });
  pending.shift()(false, "persist error");
  assert.equal(ctx.api.wbOnlyOn(), true, "second failure reverts to rev-203 confirmed true");
  assert.equal(store.get("ws.dashboard.whiteboardFirst.r1"), "on");
  assert.equal(warnings.length, 1);

  // Rapid held-OFF-then-click-ON executed out of order on server (the OFF intent
  // gets rev 204, the ON intent rev 205 and returns second): once drained, the
  // UI reconciles to rev 205 (ON).
  holdToggle(h, btn); // seq+1 -> OFF
  btn.click(); // seq+2 -> ON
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

test("plain sole reply at tail stays visible with a hidden summary and unclustered host", () => {
  const { ctx, box } = load({ stored: "on" });
  box.appendChild(foldedTurn(0));
  const p = appendPlain(box);
  ctx.api.wbFoldSync();
  assert.equal(isFolded(p.reply), false);
  assert.equal(p.sum.hidden, true);
  assert.equal(isFolded(p.host.querySelector(".turnline")), false);
  assert.equal(clones(p.sum).length, 0);
  assert.equal(state(p.host), "plain");
  assert.equal(headers(box).length, 0);
  const before = writes.n;
  ctx.api.wbFoldSync();
  assert.equal(writes.n, before, "tail no-op sync writes nothing");

  box.appendChild(new El("div", { class: "msg user", "data-entry": "next" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(p.reply), false);
  assert.equal(p.sum.hidden, true);
  assert.equal(clones(p.sum).length, 0);
  assert.equal(headers(box).length, 0);
});

test("silent live background tools and absorbed wake mail preserve the previous final reply", () => {
  const { ctx, box, convlive } = load({ stored: "on" });
  const p = appendPlain(box);
  const live = convlive.appendChild(foldedTurn(2, { live: true }));
  box.appendChild(new El("span", { hidden: "", "data-turn-live-absorbed": "1", "data-entry": "wake" }));
  box.appendChild(new El("span", { "data-absorbed": "1", "data-entry": "marker" }));
  box.appendChild(new El("div", { style: "display:none", "data-entry": "hidden-notice" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(p.reply), false);
  assert.equal(live.hasAttribute("open"), false);
});

for (const cls of ["msg fromlead streaming", "permwait"]) {
  test("live " + cls + " immediately folds the previous tail, even at unchanged mode revision", () => {
    const { ctx, box, convlive } = load({ serverWbonly: true, serverRev: 10 });
    const p = appendPlain(box);
    ctx.api.wbFoldSync();
    const event = convlive.appendChild(new El("div", { class: cls }));
    ctx.api.wbSyncFromServer(); // Same revision intentionally does nothing.
    ctx.api.wbFoldSync(); // The convlive SSE hook always performs this pass.
    assert.equal(isFolded(p.reply), true);
    assert.equal(p.sum.hidden, false);
    event.hidden = true;
    ctx.api.wbFoldSync();
    assert.equal(isFolded(p.reply), false, "hidden live rows do not qualify");
    assert.equal(clones(p.sum).length, 0, "stale clones are removed");
  });
}

for (const kind of ["tool-no-reply", "plain-no-reply", "plain-reply"]) {
  test("a new completed " + kind + " turn folds the previous tail", () => {
    const { ctx, box } = load({ stored: "on" });
    const p = appendPlain(box);
    ctx.api.wbFoldSync();
    let next;
    if (kind === "tool-no-reply") box.appendChild(foldedTurn(3));
    else if (kind === "plain-no-reply") box.appendChild(new El("details", { class: "turnline", "data-entry": "closed" }));
    else next = appendPlain(box, 2);
    ctx.api.wbFoldSync();
    assert.equal(isFolded(p.reply), true);
    if (next) assert.equal(isFolded(next.reply), false);
  });
}

test("reply, tool, board update, final reply folds only the intermediate and counts actual folds", () => {
  const { ctx, box } = load({ stored: "on" });
  const n = tailTool(box);
  ctx.api.wbFoldSync();
  assert.equal(isFolded(n.first), true);
  assert.equal(isFolded(n.final), false);
  assert.equal(clones(n.turn).length, 1);
  const firstClone = clones(n.turn)[0];
  const chip = n.turn.querySelector("[data-conv-turn-folded]");
  assert.equal(chip.hidden, false);
  assert.equal(chip.querySelector("[data-conv-turn-folded-count]").textContent, " (1)");
  const before = writes.n;
  ctx.api.wbFoldSync();
  assert.equal(writes.n, before, "unchanged partial folding writes nothing");
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "wb2" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(n.final), true);
  assert.equal(clones(n.turn).length, 2);
  assert.equal(clones(n.turn)[0], firstClone, "unchanged clone retains identity");
  assert.equal(chip.querySelector("[data-conv-turn-folded-count]").textContent, " (2)");
  assert.ok(clones(n.turn).every((c) => !c.hasAttribute("data-wb-folded")), "clones remain readable");
});

test("first and last completed replies around a user turn stay visible", () => {
  const { ctx, box } = load({ stored: "on" });
  const turn = box.appendChild(summary("tools", "r1 r2 r3", false));
  const r1 = reply("r1", "first");
  const r2 = reply("r2", "middle");
  const r3 = reply("r3", "last");
  box.insertBefore(new El("div", { class: "msg user", "data-entry": "user-1" }), turn);
  box.appendChild(r1);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-2" }));
  box.appendChild(r2);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-3" }));
  box.appendChild(r3);
  box.appendChild(new El("div", { class: "msg user", "data-entry": "user-2" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(r1), false);
  assert.equal(isFolded(r2), true);
  assert.equal(isFolded(r3), false);
  assert.equal(turn.querySelector("[data-conv-turn-folded-count]").textContent, " (1)");
});

test("first completed reply and tail reply stay visible without a following user", () => {
  const { ctx, box } = load({ stored: "on" });
  const turn = box.appendChild(summary("tools", "r1 r2 r3", false));
  const r1 = reply("r1", "first");
  const r2 = reply("r2", "middle");
  const r3 = reply("r3", "tail");
  box.insertBefore(new El("div", { class: "msg user", "data-entry": "user-1" }), turn);
  box.appendChild(r1);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-2" }));
  box.appendChild(r2);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-3" }));
  box.appendChild(r3);
  ctx.api.wbFoldSync();
  assert.equal(isFolded(r1), false);
  assert.equal(isFolded(r2), true);
  assert.equal(isFolded(r3), false);
  assert.equal(turn.querySelector("[data-conv-turn-folded-count]").textContent, " (1)");
});

test("two completed replies between users are both visible", () => {
  const { ctx, box } = load({ stored: "on" });
  const turn = box.appendChild(summary("tools", "r1 r2", false));
  const r1 = reply("r1", "first");
  const r2 = reply("r2", "last before user");
  box.insertBefore(new El("div", { class: "msg user", "data-entry": "user-1" }), turn);
  box.appendChild(r1);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-2" }));
  box.appendChild(r2);
  box.appendChild(new El("div", { class: "msg user", "data-entry": "user-2" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(r1), false);
  assert.equal(isFolded(r2), false);
  assert.equal(turn.querySelector("[data-conv-turn-folded]").hidden, true);
});

test("an exec notice does not consume the first-after-user exemption", () => {
  const { ctx, box } = load({ stored: "on" });
  const turn = box.appendChild(summary("tools", "r1 r2 r3", false));
  const notice = new El("div", { class: "msg fromlead exec-notice", "data-entry": "notice" });
  const r1 = reply("r1", "first");
  const r2 = reply("r2", "middle");
  const r3 = reply("r3", "last");
  box.insertBefore(new El("div", { class: "msg user", "data-entry": "user-1" }), turn);
  box.insertBefore(notice, turn);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-1" }));
  box.appendChild(r1);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-2" }));
  box.appendChild(r2);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-3" }));
  box.appendChild(r3);
  box.appendChild(new El("div", { class: "msg user", "data-entry": "user-2" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(r1), false);
  assert.equal(isFolded(r2), true);
  assert.equal(isFolded(r3), false);
  assert.equal(turn.querySelector("[data-conv-turn-folded-count]").textContent, " (1)");
});

test("a reply-batch can be the first completed reply after a user", () => {
  const { ctx, box } = load({ stored: "on" });
  const turn = box.appendChild(summary("tools", "r1 r2 r3", false));
  const r1 = new El("div", { class: "reply-batch", "data-entry": "r1" }, [reply("", "batch first")]);
  const r2 = reply("r2", "middle");
  const r3 = reply("r3", "last");
  box.insertBefore(new El("div", { class: "msg user", "data-entry": "user-1" }), turn);
  box.appendChild(r1);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-2" }));
  box.appendChild(r2);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "tool-3" }));
  box.appendChild(r3);
  box.appendChild(new El("div", { class: "msg user", "data-entry": "user-2" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(r1), false);
  assert.equal(isFolded(r2), true);
  assert.equal(isFolded(r3), false);
  assert.equal(turn.querySelector("[data-conv-turn-folded-count]").textContent, " (1)");
});

test("a board update after the only reply folds it immediately", () => {
  const { ctx, box } = load({ stored: "on" });
  const turn = box.appendChild(summary("tools", "mid", false));
  const mid = box.appendChild(reply("mid", "narration"));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(mid), false);
  assert.equal(turn.querySelector("[data-conv-turn-folded]").hidden, true, "zero folded replies hides chip");
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "update" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(mid), true);
  assert.equal(clones(turn).length, 1);
});

test("live persisted replies fold immediately and hand off to completed ownership", () => {
  const h = load({ stored: "on" });
  const { ctx, box, convlive, btn } = h;
  const mid = box.appendChild(reply("mid", "ACP persisted intermediate"));
  const live = convlive.appendChild(summary("live", "mid", false));
  live.attrs.class += " d-turn-live";
  live.attrs.open = "";
  ctx.api.wbFoldSync();
  assert.equal(isFolded(mid), true);
  assert.equal(clones(live).length, 1);
  assert.equal(live.hasAttribute("open"), true, "fold never changes disclosure state");
  const before = writes.n;
  ctx.api.wbFoldSync();
  assert.equal(writes.n, before);
  holdToggle(h, btn);
  assert.equal(isFolded(mid), false);
  assert.equal(clones(live).length, 0);
  assert.equal(live.querySelector("[data-conv-turn-folded]").hidden, true);
  btn.click();
  assert.equal(isFolded(mid), true);
  assert.equal(clones(live).length, 1);
  const done = summary("done", "mid final", false);
  box.insertBefore(done, mid);
  const final = box.appendChild(reply("final", "finished"));
  ctx.api.wbFoldSync(); // entries frame before the live frame clears
  assert.equal(clones(live).length, 0, "completed owner removes stale live clones");
  assert.equal(clones(done).length, 1);
  assert.equal(isFolded(mid), true);
  assert.equal(isFolded(final), false);
  live.remove();
  ctx.api.wbFoldSync();
  assert.equal(clones(done).length, 1);
  assert.equal(isFolded(final), false);
});

test("atomic split reply-batch is exempt and then folds as one node", () => {
  const h = load({ stored: "on" });
  const { ctx, box, btn } = h;
  const turn = box.appendChild(summary("split", "split-key", false));
  const batch = box.appendChild(new El("div", { class: "reply-batch", "data-entry": "split-key" }, [reply("", "a"), reply("", "b")]));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(batch), false);
  assert.equal(clones(turn).length, 0);
  box.appendChild(new El("div", { class: "user-batch", "data-entry": "next-user" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(batch), true);
  assert.equal(clones(turn).length, 1);
  assert.equal(clones(turn)[0].children.length, 2);
  holdToggle(h, btn);
  assert.equal(isFolded(batch), false);
  assert.equal(clones(turn).length, 0);
});

for (const cls of ["msg user", "user-batch", "wbupdate", "msg fromlead", "reply-batch", "permwait", "boundary", "fail", "peermail", "cardref", "cmdrun", "uiline", "mailline"]) {
  test("visible stream row " + cls + " updates reply visibility", () => {
    const { ctx, box } = load({ stored: "on" });
    const p = appendPlain(box);
    box.appendChild(new El("div", { class: cls, "data-entry": "breaker" }));
    ctx.api.wbFoldSync();
    assert.equal(isFolded(p.reply), cls !== "msg user");
  });
}

test("history prepend preserves the tail and warm session boot rebinds folding and observers", () => {
  const h = load({ serverWbonly: true });
  const { ctx, box, convlive } = h;
  const p = appendPlain(box, 2);
  ctx.api.wbFoldSync();
  const older = plainTurn(1);
  box.insertBefore(older.reply, p.reply); box.insertBefore(older.host, p.reply);
  ctx.api.wbFoldSync();
  assert.equal(isFolded(older.reply), true);
  assert.equal(isFolded(p.reply), false);
  assert.equal(state(p.host), "plain");
  const nextBox = new El("div", { class: "centries" });
  const next = appendPlain(nextBox, 3);
  h.swapBox(nextBox);
  h.boots.forEach((boot) => boot());
  assert.equal(isFolded(next.reply), false);
  assert.equal(h.observer.targets.length, 2);
  assert.equal(h.observer.targets[0].target, nextBox);
  assert.equal(h.observer.targets[1].target, convlive);
  nextBox.appendChild(new El("div", { class: "msg user", "data-entry": "next" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(next.reply), false);
  assert.equal(clones(next.sum).length, 0);
});

test("observer fallback recognizes live results, coalesces work, and anchors folding", () => {
  const { ctx, box, convlive, rafs, observer, calls } = load({ stored: "on" });
  const p = appendPlain(box);
  ctx.api.wbFoldSync();
  const row = convlive.appendChild(new El("div", { class: "permwait" }));
  const records = [{ addedNodes: [row], removedNodes: [] }];
  observer.cb(records); observer.cb(records);
  assert.equal(rafs.length, 1);
  rafs.shift()();
  assert.equal(isFolded(p.reply), true);
  assert.deepEqual(calls, ["capture", "restore-sync"]);
  assert.ok(observer.taken > 0);
});

test("convlive SSE syncs mode and folding inside the existing anchor transaction", () => {
  const board = fs.readFileSync(path.join(__dirname, "..", "assets", "dashboard-board.js"), "utf8");
  const swap = board.indexOf('swapConvLive(el, html);');
  const sync = board.indexOf('wbSyncFromServer();', swap);
  const fold = board.indexOf('wbFoldSync();', swap);
  const restore = board.indexOf('ConvoScroll.restoreAnchor(ctok)', swap);
  assert.ok(board.indexOf('ConvoScroll.captureAnchor()') < swap);
  assert.ok(swap < sync && sync < fold && fold < restore);
});

test("live folding preserves disclosure and wbSeen one-time auto-collapse across real live swaps", () => {
  const { harness, parse, callLi, liveRegionHtml } = require("./conv-live-harness.cjs");
  const h = harness({});
  const toggle = parse('<button aria-pressed="true"></button>')[0];
  h.sandbox.$ = (id) => id === "wbonly" ? toggle : null;
  const mid = parse('<div class="msg fromlead" data-entry="mid"><div class="bub">intermediate</div></div>')[0];
  h.box.appendChild(mid);
  const show = (rev, calls, phase) => {
    h.swapLive(liveRegionHtml(rev, calls, phase).replace('data-key="turn-live"', 'data-key="turn-live" data-replies="mid"'));
    h.api.wbFoldSync();
    return h.convlive.querySelector("details.d-turn-live");
  };
  let live = show("a", [callLi("tool")], "tool");
  live.open = true;
  live = show("b", [callLi("tool"), callLi("wb", { tool: "mcp__ws__whiteboard_update" })], "tool");
  assert.equal(live.open, true, "folding intermediate prose keeps reader-open live tools open");
  assert.equal(mid.getAttribute("data-wb-folded"), "1");
  assert.equal(live.querySelectorAll("[data-wb-clone]").length, 1);
  live = show("c", [callLi("tool"), callLi("wb", { tool: "mcp__ws__whiteboard_update" })], "thinking");
  assert.equal(live.open, false, "finished board update still auto-collapses once");
  live.open = true;
  const seen = h.api.liveCallStore().wbSeen;
  const keptClone = live.querySelector("[data-wb-clone]");
  keptClone.setAttribute("data-reader-state", "keep");
  live = show("d", [callLi("tool"), callLi("wb", { tool: "mcp__ws__whiteboard_update" })], "thinking");
  assert.equal(live.open, true, "reader reopen survives an already answered board call");
  assert.equal(h.api.liveCallStore().wbSeen, seen, "folding never resets wbSeen");
  assert.equal(live.querySelector("[data-wb-clone]"), keptClone, "live swaps retain the original clone node");
  assert.equal(keptClone.getAttribute("data-reader-state"), "keep");
  assert.equal(live.querySelectorAll("[data-wb-clone]").length, 1);
  assert.equal(live.querySelector("[data-wb-clone]").hasAttribute("data-wb-folded"), false);
});

test("tail eligibility probes only the last two visible rows on long history", () => {
  const { ctx, box, probes } = load({ stored: "on" });
  for (let i = 0; i < 200; i++) box.appendChild(new El("div", { class: "cmdrun", "data-entry": "old" + i }));
  const p = appendPlain(box);
  ctx.api.wbFoldSync();
  assert.equal(isFolded(p.reply), false);
  probes.n = 0;
  const before = writes.n;
  ctx.api.wbFoldSync();
  assert.equal(writes.n, before);
  assert.equal(probes.n, 0, "tail eligibility never reads computed style");
});

test("own closing reasoning host preserves the tail; another turn's reasoning host folds it", () => {
  const { ctx, box } = load({ stored: "on" });
  const turn = box.appendChild(summary("tools", "final", false));
  turn.attrs["data-turn-key"] = "close-own";
  const final = box.appendChild(reply("final", "finished with reasoning"));
  box.appendChild(new El("div", { class: "turn-with-summary", "data-entry": "close-own" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(final), false);
  assert.equal(clones(turn).length, 0);
  box.appendChild(new El("div", { class: "turn-with-summary", "data-entry": "close-other" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(final), true);
  assert.equal(clones(turn).length, 1);
});

test("replacing an earlier source retains later clones in reply order", () => {
  const { ctx, box } = load({ stored: "on" });
  const { turn, first } = tailTool(box);
  box.appendChild(new El("div", { class: "wbupdate", "data-entry": "next" }));
  ctx.api.wbFoldSync();
  const kept = clones(turn)[1];
  const replacement = reply("first", "corrected intermediate");
  box.insertBefore(replacement, first); first.remove();
  ctx.api.wbFoldSync();
  assert.deepEqual(clones(turn).map((n) => n.getAttribute("data-wb-clone-entry")), ["first", "final"]);
  assert.equal(clones(turn)[1], kept);
  assert.equal(clones(turn)[0].children[0].attrs.text, "corrected intermediate");
});


test("user prose and answer chips preserve completed replies across notices and live updates", () => {
  const { ctx, box, convlive, probes } = load({ stored: "on" });
  const first = tailTool(box);
  ctx.api.wbFoldSync();
  for (const cls of ["wbupdate", "sysline", "exec-notice"]) {
    box.appendChild(new El("div", { class: cls, "data-entry": cls }));
  }
  const notice = reply("notice", "background completion");
  notice.setAttribute("class", "msg fromlead exec-notice");
  box.appendChild(notice);
  box.appendChild(summary("notice-turn", "notice", false));
  const answer = box.appendChild(new El("div", { class: "msg user", "data-entry": "answer" }, [new El("wb:answers")]));
  const second = appendPlain(box, 2);
  box.appendChild(new El("div", { class: "msg user", "data-entry": "prose" }));
  const stream = convlive.appendChild(new El("div", { class: "msg fromlead streaming" }));
  ctx.api.wbFoldSync();
  assert.equal(isFolded(first.first), true);
  assert.equal(isFolded(first.final), false);
  assert.equal(isFolded(notice), true);
  assert.equal(isFolded(second.reply), false);
  assert.equal(isFolded(stream), false);
  assert.equal(clones(first.turn).length, 1);
  probes.n = 0;
  const before = writes.n;
  ctx.api.wbFoldSync();
  assert.equal(writes.n, before);
  assert.ok(probes.n <= 3, "anchors add no style probes");
  stream.remove();
  const tail = appendPlain(box, 3);
  ctx.api.wbFoldSync();
  assert.equal(isFolded(tail.reply), false);
  assert.equal(isFolded(first.final), false);
  const older = plainTurn(9);
  box.insertBefore(older.reply, box.children[0]);
  box.insertBefore(older.host, box.children[1]);
  ctx.api.wbFoldSync();
  assert.equal(isFolded(older.reply), true);
  answer.remove();
  ctx.api.wbFoldSync();
  assert.equal(isFolded(first.final), true);
  assert.equal(isFolded(second.reply), false);
});


test("browser pointerdown/up/click turns ON once and only a completed hold turns OFF", () => {
  const h = load({ serverWbonly: false, serverRev: 1 });
  pointerDown(h.btn);
  pointerUp(h);
  h.btn.click();
  assert.equal(h.ctx.api.wbOnlyOn(), true);
  assert.equal(h.posts.length, 1);
  pointerDown(h.btn);
  pointerUp(h);
  h.btn.click();
  assert.equal(h.ctx.api.wbOnlyOn(), true);
  assert.equal(h.posts.length, 1);
  pointerDown(h.btn);
  armHold(h);
  pointerUp(h);
  h.btn.click();
  assert.equal(h.ctx.api.wbOnlyOn(), false);
  assert.equal(h.posts.length, 2);
});
