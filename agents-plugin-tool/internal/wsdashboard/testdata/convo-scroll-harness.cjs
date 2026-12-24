"use strict";
// A fake layout engine for dashboard-convo-scroll.js, faithful where the
// controller's correctness depends on the browser:
//   - scroll events are asynchronous: queued by every scrollTop change (ours,
//     the user's, or a clamp after a shrink) and delivered at the start of the
//     next frame, before rAF callbacks;
//   - frame order is scroll events -> rAF -> layout -> ResizeObserver callbacks;
//   - heights are computed from a tree, so rows above the viewport can change
//     and a node can be replaced by a same-key node (a merge).
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const { readAssetSource } = require("./asset-source.cjs");

// CONVO_SCROLL_SRC names one complete controller file; by default the
// shipped controller is its ordered fragments joined (pages.go).
const SRC = process.env.CONVO_SCROLL_SRC ? fs.readFileSync(process.env.CONVO_SCROLL_SRC, "utf8") : readAssetSource("wsdashboard", "dashboard-convo-scroll.js");
const LAYOUT_SRC = fs.readFileSync(path.join(__dirname, "..", "..", "wswhiteboard", "assets", "layout-phase.js"), "utf8");
const TOP = 100, WIDTH = 400;

function createHarness(opts) {
  const o = Object.assign({ rows: 20, rowH: 60, client: 300, atBottom: true }, opts || {});
  const L = { clock: 1000, st: 0, client: o.client, events: [], raf: [], timers: [], timerSeq: 0, canceledTimers: [], ro: [], dirty: false,
    smooth: null, endPending: false, observed: new Set(), mo: [], layoutReads: 0, controllerWrites: 0, lastWriteReason: "",
    writeReads: 0, writeLog: [] };
  const winListeners = {};
  let sandbox = null;
  function currentPhase() { return sandbox && sandbox.wsLayoutInstance ? sandbox.wsLayoutInstance.phase() : ""; }
  function noteRead() { L.layoutReads++; if (currentPhase() === "write") L.writeReads++; }
  function noteWrite(entry) { L.writeLog.push(Object.assign({ phase: currentPhase() }, entry)); }

  class Node {
    constructor(tag, attrs) {
      this.tagName = tag.toUpperCase(); this.attrs = Object.assign({}, attrs || {});
      this.children = []; this.parentNode = null; this.h = 0; this.open = false; this.listeners = {};
    }
    appendChild(c) { c.parentNode = this; this.children.push(c); L.dirty = true; return c; }
    get isConnected() { let n = this; while (n.parentNode) n = n.parentNode; return n === convo; }
    height() { return this.children.length ? this.children.reduce((s, c) => s + c.height(), 0) : this.h; }
    offset() { // distance from the top of the scrollable content
      let off = 0;
      for (let n = this; n.parentNode; n = n.parentNode) {
        for (const sib of n.parentNode.children) { if (sib === n) break; off += sib.height(); }
      }
      return off;
    }
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; }
    hasAttribute(k) { return k in this.attrs; }
    get nextElementSibling() { const p = this.parentNode, i = p ? p.children.indexOf(this) : -1; return i >= 0 ? p.children[i + 1] || null : null; }
    closest(sel) {
      for (let n = this; n; n = n.parentNode) {
        if (sel === "[data-entry]" && "data-entry" in n.attrs) return n;
        if (sel === "summary" && n.tagName === "SUMMARY") return n;
      }
      return null;
    }
    getBoundingClientRect() {
      noteRead();
      if (!this.isConnected || this.contents) return { top: 0, bottom: 0, height: 0, width: 0 };
      const top = TOP - L.st + this.offset(), height = this.height();
      return { top, bottom: top + height, height, width: WIDTH };
    }
    scrollIntoView(opts) {
      const want = this.offset() - (L.client - this.height()) / 2;
      if (opts && opts.behavior === "smooth") L.smooth = { to: Math.max(0, Math.min(maxTop(), want)) };
      else browserSet(want);
    }
  }
  const convo = new Node("div", { id: "convo" });
  Object.defineProperties(convo, {
    scrollTop: {
      get() { noteRead(); return L.st; },
      set(v) { noteWrite({ kind: "offset", value: v }); L.controllerWrites++; browserSet(v); }
    },
    scrollHeight: { get() { noteRead(); return convo.height(); } },
    clientHeight: { get() { noteRead(); return L.client; } },
  });
  convo.clientTop = 0; convo.clientWidth = WIDTH;
  convo.setAttribute = (k, v) => { noteWrite({ kind: "dom", target: "convo", name: k, value: String(v) }); convo.attrs[k] = String(v); };
  convo.addEventListener = (type, fn) => { (convo.listeners[type] = convo.listeners[type] || []).push(fn); };
  convo.dispatch = (type, ev) => (convo.listeners[type] || []).forEach((fn) => fn(ev || {}));
  convo.getBoundingClientRect = () => { noteRead(); return { top: TOP, bottom: TOP + L.client, height: L.client, width: WIDTH }; };

  function maxTop() { return Math.max(0, convo.height() - L.client); }
  // The browser's own write: clamped, and its scroll event is queued.
  function browserSet(v) {
    const next = Math.max(0, Math.min(maxTop(), v));
    if (next === L.st) return false;
    L.st = next; L.events.push(1);
    return true;
  }
  function clamp() { L.dirty = true; if (L.st > maxTop()) { L.st = maxTop(); L.events.push(1); } }

  // As in the page: the two regions are display:contents (no box of their own)
  // around the .centries / .clive boxes that hold the content.
  const region = convo.appendChild(new Node("div", { id: "r-entries" }));
  const liveRegion = convo.appendChild(new Node("div", { id: "r-convlive" }));
  region.contents = liveRegion.contents = true;
  const entries = region.appendChild(new Node("div", { class: "centries" }));
  const live = liveRegion.appendChild(new Node("div", { class: "clive" }));
  live.h = 0;
  const rows = {};
  function addRow(key, height, at) {
    const r = new Node("div", { "data-entry": key });
    r.h = height; rows[key] = r;
    entries.appendChild(r);
    if (typeof at === "number") { entries.children.pop(); entries.children.splice(at, 0, r); }
    return r;
  }
  for (let i = 0; i < o.rows; i++) addRow("e" + i, o.rowH);
  if (o.atBottom) L.st = maxTop();

  const btnClasses = new Set(), btnAttrs = { "aria-hidden": "true" };
  let btnWrites = 0, btnTab = -1;
  const btnListeners = {};
  const btn = {
    addEventListener: (t, fn) => { btnListeners[t] = fn; },
    classList: { toggle(c, on) { noteWrite({ kind: "dom", target: "btn", name: "class", value: c, on: !!on }); btnWrites++; if (on) btnClasses.add(c); else btnClasses.delete(c); }, contains: (c) => btnClasses.has(c) },
    setAttribute(k, v) { noteWrite({ kind: "dom", target: "btn", name: k, value: String(v) }); btnWrites++; btnAttrs[k] = String(v); },
    get tabIndex() { return btnTab; }, set tabIndex(v) { noteWrite({ kind: "dom", target: "btn", name: "tabIndex", value: v }); btnWrites++; btnTab = v; },
  };

  function RO(cb) { L.ro.push(cb); this.observe = (el) => { L.observed.add(el); }; this.unobserve = (el) => { L.observed.delete(el); }; }
  function MO(cb) {
    const watches = new Map();
    L.mo.push({ cb, watches });
    this.observe = (node, options) => watches.set(node, options);
  }
  function notifyMutation(target, record) {
    for (const { cb, watches } of L.mo) {
      for (let node = target; node; node = node.parentNode) {
        const options = watches.get(node);
        if (!options?.[record.type] || (node !== target && !options.subtree)) continue;
        if (options.attributeFilter && !options.attributeFilter.includes(record.attributeName)) continue;
        cb([{ ...record, target }]);
        break;
      }
    }
  }
  const byId = { convo, "convo-bottom-btn": btn, "r-entries": region, "r-convlive": liveRegion };
  sandbox = {
    $: (id) => byId[id] || null, paneObserver: null, paneVisible: {}, visible: () => !L.hidden,
    ResizeObserver: RO, MutationObserver: MO,
    window: { addEventListener: (t, fn) => { winListeners[t] = fn; }, ResizeObserver: RO, MutationObserver: MO, getComputedStyle: (el) => ({ position: el.position || "static" }) },
    requestAnimationFrame: (fn) => { L.raf.push(fn); return L.raf.length; },
    cancelAnimationFrame: () => {},
    setTimeout: (fn, ms) => { const id = ++L.timerSeq; L.timers.push({ fn, at: L.clock + ms, id }); return id; },
    clearTimeout: (id) => {
      const hit = L.timers.find((t) => t.id === id);
      if (hit) L.canceledTimers.push(hit);
      L.timers = L.timers.filter((t) => t.id !== id);
    },
    Date: { now: () => L.clock }, Math, Object, Array, Set, isFinite,
    onFollow: o.onFollow,
    reducedMotion: () => false,
    entriesBox: () => entries,
    entryKeys: () => { const m = {}; entries.children.forEach((c) => { m[c.attrs["data-entry"]] = c; }); return m; },
  };
  // Install the same scheduler fragment that precedes this controller in the page.
  sandbox.window.requestAnimationFrame = sandbox.requestAnimationFrame;
  sandbox.window.cancelAnimationFrame = sandbox.cancelAnimationFrame;
  vm.createContext(sandbox);
  vm.runInContext(LAYOUT_SRC, sandbox, { filename: "layout-phase.js" });
  vm.runInContext(SRC + "\nvar ConvoScroll = createConvoScroll(onFollow);", sandbox, { filename: "dashboard-convo-scroll.js" });
  const cs = sandbox.ConvoScroll;

  // One browser frame.
  function frame() {
    L.clock += 16;
    if (L.smooth) {
      const d = L.smooth.to - L.st;
      if (Math.abs(d) < 1) { browserSet(L.smooth.to); L.smooth = null; L.endPending = true; }
      else browserSet(L.st + (d > 0 ? Math.max(1, d / 4) : Math.min(-1, d / 4)));
    }
    const due = L.timers.filter((t) => t.at <= L.clock);
    L.timers = L.timers.filter((t) => t.at > L.clock);
    due.forEach((t) => t.fn());
    const n = L.events.length; L.events = [];
    for (let i = 0; i < n; i++) convo.dispatch("scroll");
    if (L.endPending) { L.endPending = false; convo.dispatch("scrollend"); }
    L.raf.splice(0).forEach((fn) => fn(L.clock));
    if (L.dirty) { L.dirty = false; L.ro.forEach((cb) => cb([])); }
  }
  const frames = (n) => { for (let i = 0; i < (n || 1); i++) frame(); };
  const settleAll = () => frames(40);

  return {
    L, cs, convo, entries, live, rows, btn, frame, frames, settleAll, context: sandbox,
    get mode() { return cs.mode(); },
    get attr() { return convo.attrs["data-scroll"]; },
    get top() { return L.st; },
    get max() { return maxTop(); },
    get gap() { return maxTop() - L.st; },
    get btnShown() { return btnClasses.has("is-shown"); },
    get btnWrites() { return btnWrites; },
    resetBtnWrites() { btnWrites = 0; },
    // The user: input event first, then the browser's scroll it causes.
    wheel(dy) {
      L.smooth = null;
      convo.dispatch("wheel", { deltaY: dy, target: convo });
      browserSet(L.st + dy);
    },
    drag(to) { browserSet(to); },
    pointerdown(target, offsetX) { convo.dispatch("pointerdown", { target: target || convo, offsetX: offsetX == null ? 10 : offsetX }); },
    // A key with focus wherever it is: the controller listens on the window.
    key(key, target) { if (winListeners.keydown) winListeners.keydown({ key, target: target || convo }); },
    pointerup() { if (winListeners.pointerup) winListeners.pointerup({}); },
    pointermove(buttons) { if (winListeners.pointermove) winListeners.pointermove({ buttons }); },
    blur() { if (winListeners.blur) winListeners.blur({}); },
    hide() { L.hidden = true; },
    show() { L.hidden = false; cs.revealed(); },
    click(el) { convo.dispatch("click", { target: el }); },
    notifyMutation,
    btnClick() { if (btnListeners.click) btnListeners.click({}); },
    addRow, setH(r, h) { (typeof r === "string" ? rows[r] : r).h = h; clamp(); },
    setClient(px) { L.client = px; clamp(); },
    stream(px) { live.h += px; L.dirty = true; },
    clearStream() { live.h = 0; clamp(); },
    // A merge: the node is replaced by a new one with the same key.
    replaceRow(key, height) {
      const old = rows[key], at = entries.children.indexOf(old), r = new Node("div", { "data-entry": key });
      r.h = height == null ? old.h : height; r.parentNode = entries; entries.children[at] = r;
      old.parentNode = null; rows[key] = r; clamp();
      return r;
    },
    // dedupTurn: an older page's summary supersedes the row, which becomes a
    // hidden absorbed marker under the same key (display: none, no box).
    absorbRow(key) {
      const r = this.replaceRow(key, 0);
      r.attrs["data-turn-absorbed"] = "1";
      r.getBoundingClientRect = () => { noteRead(); return { top: 0, bottom: 0, height: 0, width: 0 }; };
      return r;
    },
    // Whiteboard-only mode: the row stays in place but is hidden by attr
    // (data-wb-folded, data-wb-clustered, hidden), display: none. Its layout
    // reads are counted in L.hiddenReads.
    hideRow(key, attr) {
      const r = rows[key];
      r.attrs[attr] = attr === "hidden" ? "" : "1"; r.h = 0; L.hiddenReads = L.hiddenReads || 0;
      r.getBoundingClientRect = () => { noteRead(); L.hiddenReads++; return { top: 0, bottom: 0, height: 0, width: 0 }; };
      clamp();
      return r;
    },
    // An unkeyed box child, as a whiteboard-only cluster header.
    addHeader(at, height) {
      const n = new Node("button", { class: "wb-cluster" });
      n.h = height; n.parentNode = entries; entries.children.splice(at, 0, n); clamp();
      return n;
    },
    remove(n) { const i = entries.children.indexOf(n); if (i >= 0) entries.children.splice(i, 1); n.parentNode = null; clamp(); },
    // A child that does not scroll with the content: its box stays at the
    // pane's top (a sticky header, the jump-arrow wrap) or hangs over the
    // content (absolute). It is first under #convo and takes no flow height.
    overlay(position, height) {
      const n = new Node("div", { class: "overlay-" + position });
      n.position = position; n.parentNode = convo; n.height = () => 0;
      n.getBoundingClientRect = () => { noteRead(); return { top: TOP + 8, bottom: TOP + 8 + height, height, width: WIDTH }; }; // sticky top: 8px, as .d-jump-wrap
      convo.children.unshift(n); L.dirty = true;
      return n;
    },
    summaryOf(key) {
      const s = new Node("summary"); s.h = 0; s.parentNode = rows[key];
      s.getBoundingClientRect = () => { const rc = rows[key].getBoundingClientRect(); return { top: rc.top, bottom: rc.top + 20, height: 20, width: WIDTH }; };
      return s;
    },
    topOf(key) { return rows[key].getBoundingClientRect().top - TOP; },
    viewportKey() { // the entry at the viewport's top edge
      return Object.keys(rows).find((k) => { const r = rows[k].getBoundingClientRect(); return r.bottom > TOP; });
    },
  };
}

module.exports = { createHarness, TOP };
