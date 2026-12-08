"use strict";

// Shared fixtures for the live-turn conversation tests: a minimal DOM, the
// production conversation/audit sources wired in a vm against one document,
// and the markup builders for running and completed turns.

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const assetsDir = path.join(__dirname, "..", "assets");
const convSrc = fs.readFileSync(path.join(assetsDir, "dashboard-conversation.js"), "utf8");
const auditSrc = fs.readFileSync(path.join(assetsDir, "dashboard-audit-rows.js"), "utf8");
const navSrc = fs.readFileSync(path.join(assetsDir, "dashboard-conv-navigation.js"), "utf8");
const foldSrc = fs.readFileSync(path.join(assetsDir, "dashboard-whiteboard-only.js"), "utf8");
const auditViewSrc = fs.readFileSync(path.join(assetsDir, "dashboard-audit.js"), "utf8");
const shellSrc = fs.readFileSync(path.join(assetsDir, "dashboard.js"), "utf8");

function sliceBetween(src, startMarker, endMarker) {
  const start = src.indexOf(startMarker);
  const end = src.indexOf(endMarker, start);
  assert.ok(start >= 0 && end > start, `markers not found: ${startMarker} .. ${endMarker}`);
  return src.slice(start, end);
}

// Minimal DOM: elements hold either text or element children, which is all the
// fixtures use. Setting details.open fires the document's capturing toggle
// listeners, as a browser does for a changed open attribute only.
let toggleHook = null;
class El {
  constructor(tag) {
    this.nodeType = 1;
    this.tagName = tag.toUpperCase();
    this.attrs = new Map();
    this.children = [];
    this.parentNode = null;
    this.text = "";
    this.auSource = undefined;
    const self = this;
    this.classList = {
      list: () => (self.attrs.get("class") || "").split(/\s+/).filter(Boolean),
      toggle: (c, on) => { const want = on === undefined ? !self.classList.contains(c) : on; if (want) self.classList.add(c); else self.classList.remove(c); return want; },
      contains: (c) => self.classList.list().includes(c),
      add: (c) => { if (!self.classList.contains(c)) self.attrs.set("class", self.classList.list().concat(c).join(" ")); },
      remove: (c) => self.attrs.set("class", self.classList.list().filter((x) => x !== c).join(" ")),
    };
  }
  addEventListener(type, fn) { (this.listeners ||= {})[type] = fn; }
  get className() { return this.attrs.get("class") || ""; }
  set className(v) { this.attrs.set("class", v); }
  get title() { return this.getAttribute("title") || ""; }
  set title(v) { this.setAttribute("title", v); }
  get style() { return { display: /display:\s*none/.test(this.attrs.get("style") || "") ? "none" : "" }; }
  get hidden() { return this.attrs.has("hidden"); }
  set hidden(v) { if (v) this.attrs.set("hidden", ""); else this.attrs.delete("hidden"); }
  get isConnected() { let n = this; while (n.parentNode) n = n.parentNode; return n.isRoot === true; }
  get open() { return this.attrs.has("open"); }
  set open(v) {
    const was = this.open;
    if (v) this.attrs.set("open", ""); else this.attrs.delete("open");
    if (was !== !!v && toggleHook) toggleHook(this);
  }
  get textContent() { return this.text + this.children.map((c) => c.textContent).join(""); }
  set textContent(v) { this.children.forEach((c) => { c.parentNode = null; }); this.children = []; this.text = String(v); }
  get childNodes() { return this.children; }
  get nodeName() { return this.tagName; }
  get firstElementChild() { return this.children[0] || null; }
  get firstChild() { return this.children[0] || null; }
  get lastElementChild() { return this.children[this.children.length - 1] || null; }
  get nextSibling() { return this.sibling(1); }
  get nextElementSibling() { return this.sibling(1); }
  get previousElementSibling() { return this.sibling(-1); }
  sibling(d) {
    if (!this.parentNode) return null;
    const s = this.parentNode.children;
    return s[s.indexOf(this) + d] || null;
  }
  get attributes() { return Array.from(this.attrs, ([name, value]) => ({ name, value })); }
  getAttribute(k) { return this.attrs.has(k) ? this.attrs.get(k) : null; }
  setAttribute(k, v) { if (k === "open") { this.open = true; return; } this.attrs.set(k, String(v)); }
  hasAttribute(k) { return this.attrs.has(k); }
  removeAttribute(k) { if (k === "open") { this.open = false; return; } this.attrs.delete(k); }
  detach(ch) { if (ch.parentNode) ch.parentNode.children.splice(ch.parentNode.children.indexOf(ch), 1); ch.parentNode = null; }
  appendChild(ch) { this.detach(ch); ch.parentNode = this; this.children.push(ch); return ch; }
  removeChild(ch) { this.detach(ch); return ch; }
  remove() { if (this.parentNode) this.parentNode.removeChild(this); }
  insertBefore(ch, ref) {
    this.detach(ch);
    ch.parentNode = this;
    const i = ref ? this.children.indexOf(ref) : -1;
    if (i < 0) this.children.push(ch); else this.children.splice(i, 0, ch);
    return ch;
  }
  replaceChild(next, old) {
    assert.ok(this.children.includes(old), "replaceChild: old is not a child");
    this.detach(next);
    const i = this.children.indexOf(old);
    this.children[i] = next;
    next.parentNode = this;
    old.parentNode = null;
    return old;
  }
  isEqualNode(other) {
    return this.tagName === other.tagName && this.text === other.text &&
      this.attrs.size === other.attrs.size &&
      [...this.attrs].every(([name, value]) => other.getAttribute(name) === value) &&
      this.children.length === other.children.length &&
      this.children.every((child, i) => child.isEqualNode(other.children[i]));
  }
  cloneNode(deep) {
    const copy = new El(this.tagName);
    copy.attrs = new Map(this.attrs);
    copy.text = this.text;
    if (deep) this.children.forEach(child => copy.appendChild(child.cloneNode(true)));
    return copy;
  }
  matches(sel) { return sel.split(",").some((s) => matchOne(this, s.trim())); }
  closest(sel) { for (let n = this; n && n.matches; n = n.parentNode) if (n.matches(sel)) return n; return null; }
  querySelectorAll(sel) {
    const out = [];
    (function walk(n) { n.children.forEach((c) => { if (c.matches(sel)) out.push(c); walk(c); }); })(this);
    return out;
  }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
  get outerHTML() {
    const attrs = [...this.attrs].map(([k, v]) => (v === "" ? ` ${k}` : ` ${k}="${v}"`)).join("");
    return `<${this.tagName.toLowerCase()}${attrs}>${this.text}${this.children.map((c) => c.outerHTML).join("")}</${this.tagName.toLowerCase()}>`;
  }
}

function matchOne(el, sel) {
  const attrRe = /\[([^\]=]+)(?:="([^"]*)")?\]/g;
  let m;
  while ((m = attrRe.exec(sel))) {
    if (m[2] === undefined ? !el.hasAttribute(m[1]) : el.getAttribute(m[1]) !== m[2]) return false;
  }
  const parts = sel.replace(attrRe, "").split(".");
  if (parts[0] && parts[0].toUpperCase() !== el.tagName) return false;
  return parts.slice(1).every((c) => el.classList.contains(c));
}

function parse(html) {
  const root = new El("div");
  let cur = root;
  const re = /<(\/?)([a-z0-9]+)((?:\s+[^\s=>]+(?:="[^"]*")?)*)\s*>|([^<]+)/g;
  let m;
  while ((m = re.exec(html))) {
    if (m[4] !== undefined) { cur.text += m[4]; continue; }
    if (m[1]) { cur = cur.parentNode; continue; }
    const el = new El(m[2]);
    for (const a of m[3].matchAll(/([^\s=]+)(?:="([^"]*)")?/g)) el.attrs.set(a[1], a[2] === undefined ? "" : a[2]);
    cur.appendChild(el);
    cur = el;
  }
  return root.children.slice().map((c) => { c.parentNode = null; return c; });
}

// Every call is a finished one, as the server renders the live turn. An empty
// dur with an empty tok is a finished call with neither duration nor tokens
// (denied, aborted, failed); tool: the call's full name.
const callLi = (id, { dur = "1s", tok = "+1k", fail = false, input = "ls", tool = "Bash" } = {}) =>
  `<li><details class="au-call-details" data-key="call-${id}"><summary class="conv-row au-row ${fail ? "au-fail" : "au-done"}" data-call="${id}">` +
  `<span class="row-icon au-mk">${fail ? "x" : "ok"}</span><span class="row-content trace-content"><span class="au-tool" title="${tool}">${tool.replace(/^mcp__\w+?__/, "")}</span></span>` +
  `<span class="row-time au-right"><span class="au-att" hidden></span><span class="au-dur">${dur}</span><span class="au-tok">${tok}</span></span></summary>` +
  `${input ? `<pre class="au-call-input">${input}</pre>` : ""}<div class="conv-audit-items"></div></details></li>`;

const turn = (rev, count, calls) =>
  `<details class="toolsline d-turn d-turn-live" data-conv-turn="1" data-entry="002" data-key="turn-live" data-turn-rev="${rev}">` +
  `<summary class="conv-row d-turn-sum" data-conv-turn-summary aria-expanded="false"><span class="d-turn-count">${count}</span></summary>` +
  `<div class="d-turn-drawer" data-conv-turn-drawer><div class="d-turn-gap"><ol class="au-calls">${calls.join("")}</ol></div></div></details>`;

// harness wires the production sources against one document and a fetch stub;
// bundles maps a call id to its audit bundle.
function harness(bundles, opts = {}) {
  const listeners = new Map();
  const fetches = [];
  const updatedEvents = [];
  const openState = {};
  const doc = {
    root: null,
    addEventListener(type, fn) { listeners.set(type, (listeners.get(type) || []).concat(fn)); },
    dispatchEvent(ev) { (listeners.get(ev.type) || []).forEach((fn) => fn(ev)); },
    createElement: (tag) => new El(tag),
  };
  toggleHook = (target) => doc.dispatchEvent({ type: "toggle", target });
  class CustomEvent { constructor(type, init) { this.type = type; this.detail = (init && init.detail) || {}; } }
  const pins = { n: 0 };
  const defaultFetch = (url) => {
    const call = /call=([^&]+)/.exec(url);
    const body = /\/event\/([^?]+)\?part=(in|out)/.exec(url);
    let payload = null;
    if (call) payload = bundles[decodeURIComponent(call[1])];
    else if (body) payload = { data: body[2] === "in" ? "INPUT " + body[1] : "OUTPUT " + body[1], end: true };
    return Promise.resolve({ ok: !!payload, status: payload ? 200 : 404, json: () => Promise.resolve(payload) });
  };
  const impl = opts.fetchImpl || defaultFetch;
  const fetch = (url) => { fetches.push(url); return impl(url); };

  const convo = new El("div");
  convo.isRoot = true;
  convo.setAttribute("id", "convo");
  const entriesReg = new El("div");
  entriesReg.setAttribute("id", "r-entries");
  const box = new El("div");
  box.setAttribute("class", "centries");
  entriesReg.appendChild(box);
  const convlive = new El("div");
  convlive.setAttribute("id", "r-convlive");
  convo.appendChild(entriesReg);
  convo.appendChild(convlive);
  doc.root = convo;

  const wrap = (nodes) => { const w = new El("div"); nodes.forEach((n) => w.appendChild(n)); return w; };
  // The production openKey, so the live turn's transient fold is tested as shipped.
  const openKey = vm.runInNewContext(sliceBetween(shellSrc, "  function openKey(d) {", "  function syncTurnAria(d) {") + ";openKey");
  const syncTurnAria = (d) => {
    const s = d && d.firstElementChild;
    if (s && s.hasAttribute && s.hasAttribute("data-conv-turn-summary")) s.setAttribute("aria-expanded", d.open ? "true" : "false");
  };
  const restoreOpen = (el) => {
    const all = el.tagName === "DETAILS" ? [el] : [];
    if (el.querySelectorAll) all.push(...el.querySelectorAll("details"));
    all.forEach((d) => {
      const k = openKey(d);
      if (k && Object.prototype.hasOwnProperty.call(openState, k)) d.open = openState[k];
      syncTurnAria(d);
    });
  };
  doc.addEventListener("toggle", (e) => {
    const d = e && e.target;
    if (!d || d.tagName !== "DETAILS") return;
    syncTurnAria(d);
    const k = openKey(d);
    if (k) openState[k] = d.open;
  });
  doc.addEventListener("ws-call-details-updated", (e) => {
    const el = e && e.detail && e.detail.el;
    updatedEvents.push({ el, connected: !!(el && el.isConnected), completed: !!(e && e.detail && e.detail.completed) });
  });

  const rid = opts.auRowsRid ?? "sess";
  const root = new El("html");
  root.setAttribute("data-rid", rid);
  const sandbox = {
    root, rid,
    doc, CustomEvent, fetch, window: { fetch }, Map, Object, Array, Promise, WeakSet, Number, isFinite,
    encodeURIComponent, decodeURIComponent, String, JSON,
    auInlinePending: new WeakSet(),
    auFocusedAuditEl: null,
    auRowsRid: rid,
    auEpoch: 0,
    auLatestAfter: "",
    auCoveredSince: "",
    auOpenBelowDone: false,
    auUnboundedDone: false,
    auReset410Done: false,
    auFailedJobs: [],
    auFetchQueue: Promise.resolve(),
    auEventsById: Object.create(null),
    auConvo: () => convo,
    auEntriesContainer: () => box,
    auFirstDataEntryAt: () => "",
    auCancelScheduledReconcile() {},
    auScheduleReconcile() {},
    auSetCurrentRow() {},
    auInitialSync() {},
    hadOwners: false,
    lastAttempt: null,
    stick: false,
    pinConvo() { pins.n++; },
    wsT: (k) => (k === "js.audit.tab.out" ? "Output" : k),
    auIsResultSummary: (ev, id) => !!ev && ev.call_id === id && ev.kind === "tool_result",
    auFmtSpan: (ms) => ms + "ms",
    auEstContextText: (inB, outB) => (inB || outB ? "+" + (inB + outB) + "B" : ""),
    auEstContextTitle: (inB, outB) => inB + "/" + outB,
    $: (id) => (id === "convo" ? convo : null),
    q: (sel, el) => (el || convo).querySelectorAll(sel),
    entriesBox: () => box,
    region: (name) => (name === "convlive" ? convlive : name === "entries" ? entriesReg : null),
    frag: (html) => wrap(parse(html)),
    openState, openKey, syncTurnAria,
    convoSwapping: 0,
    restoreOpen, fmtTimes() {},
  };
  vm.runInNewContext(
    sliceBetween(auditSrc, "    function auConvo(", "\n    function ") + "\n" +
    sliceBetween(auditSrc, "    var auReconcileQueued =", "\n    function auFlushScheduledReconcile(") + "\n" +
    sliceBetween(auditSrc, "    function auSetCurrentRow(", "\n    function auOpenAuditRow(") + "\n" +
    sliceBetween(auditSrc, "    function auRenderedEntries(box) {", "\n    function auRenderedOwners(") + "\n" +
    sliceBetween(auditSrc, "    doc.addEventListener(\"ws-history-reset\", function () {", "\n    doc.addEventListener(\"ws-approval-rows-changed\"") + "\n" +
    sliceBetween(convSrc, "  function entryKeys(box) {", "\n  // gapped reports") + "\n" +
    sliceBetween(auditViewSrc, "  function auApplyHydration(summaries, markChecked, opts) {", "\n  function auGetHydrationState(") +
    sliceBetween(navSrc, "  function entryText(msg) {", "  function copyEntry(msg) {") +
    foldSrc +
    ";globalThis.__api = { mergeEntries, swapConvLive, entryText, auRenderedEntries, wbFoldSync, wbNeedsFoldForMutations, syncCallSummary, liveCallStore, auApplyHydration, reset: () => doc.dispatchEvent({ type: 'ws-history-reset' }), cache: auPreviewCache, cap: AU_PREVIEW_CAP };",
    sandbox
  );
  const merge = (html) => sandbox.__api.mergeEntries(box, wrap(parse(html)));
  const swapLive = (html) => sandbox.__api.swapConvLive(convlive, html);
  return { doc, box, convlive, fetches, pins, merge, swapLive, openState, updatedEvents, api: sandbox.__api, parse, sandbox };
}

const flush = async () => { for (let i = 0; i < 40; i++) await Promise.resolve(); };
const eventsFetches = (h, id) => h.fetches.filter((u) => u.includes("/events?call=" + id));
const bundle = (id, { result = true } = {}) => ({
  call: { id: "ev-" + id, in_bytes: 5 },
  events: result ? [{ kind: "tool_result", call_id: id, id: "res-" + id, out_bytes: 7 }] : [],
});

// phase is the live region's data-phase ("tool" while a tool executes).
const liveRegionHtml = (rev, calls, phase = "replying") =>
  `<div class="conv clive" data-phase="${phase}"><details class="toolsline d-turn live d-turn-live" data-conv-turn="1" data-key="turn-live" data-turn-rev="${rev}">` +
  `<summary class="conv-row d-turn-sum" data-conv-turn-summary aria-expanded="false"><span class="d-turn-count">${rev}</span></summary>` +
  `<div class="d-turn-drawer" data-conv-turn-drawer><div class="d-turn-gap"><ol class="au-calls">${calls.join("")}</ol></div></div></details></div>`;

const completedTurn = (entry, rev, calls) =>
  `<details class="toolsline d-turn" data-conv-turn="1" data-entry="${entry}" data-key="turn-${entry}" data-turn-rev="${rev}">` +
  `<summary class="conv-row d-turn-sum" data-conv-turn-summary aria-expanded="false"><span class="d-turn-count">${rev}</span></summary>` +
  `<div class="d-turn-drawer" data-conv-turn-drawer><div class="d-turn-gap"><ol class="au-calls">${calls.join("")}</ol></div></div><div class="conv-audit-items"></div></details>`;

module.exports = { El, parse, callLi, turn, harness, flush, eventsFetches, bundle, liveRegionHtml, completedTurn };
