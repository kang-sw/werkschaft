"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { El, parse } = require("./conv-live-harness.cjs");
const { readAssetSource } = require("./asset-source.cjs");
const assets = path.join(__dirname, "../assets");
const shared = path.join(__dirname, "../../wswhiteboard/assets");
const source = name => fs.readFileSync(path.join(assets, name), "utf8");

const day = (y, m, d, h = 9, min = 0, s = 0) => new Date(y, m - 1, d, h, min, s).getTime();
const iso = ms => new Date(ms).toISOString();
const DATE_OPTIONS = { year: "numeric", month: "long", day: "numeric", weekday: "short" };
const label = (ms, lang = "en") => new Intl.DateTimeFormat(lang, DATE_OPTIONS).format(ms);
const localDay = ms => {
  const d = new Date(ms);
  return `${String(d.getFullYear()).padStart(4, "0")}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};

const HEADER_H = 20, HEADER_MT = 22, HEADER_MB = 14;

function fixture({ rows = [], cap = 1000, top = 0, client = 400, rowHeight = 200 } = {}) {
  const listeners = new Map(), frames = new Map(), natural = new Map(), timers = [];
  let sequence = 0, ctx, scrollTop = top;
  const selection = { isCollapsed: true };
  const checkMutation = () => { if (ctx && ctx.wsLayoutInstance.phase() === "read") throw Error("mutation in read phase"); };
  function element(node) {
    Object.defineProperty(node, "style", { value: new Proxy({}, { set(obj, prop, value) { checkMutation(); obj[prop] = value; return true; } }), configurable: true });
    node.contains = target => { for (let n = target; n; n = n.parentNode) if (n === node) return true; return false; };
    node.addEventListener = (name, fn) => { const k = node === pane ? "pane:" + name : node; const list = listeners.get(k) || []; list.push(fn); listeners.set(k, list); };
    node.getBoundingClientRect = () => {
      assert.notEqual(ctx.wsLayoutInstance.phase(), "write", "geometry must not be read in a write");
      if (node === pane) return { top: 100, bottom: 100 + client, height: client, width: 400 };
      for (let n = node; n && n !== box; n = n.parentNode) if (n.hidden) return { top: 0, bottom: 0, height: 0, width: 0 };
      const header = node.classList.contains("conv-date-sep");
      const owner = header ? (() => { let n = node.parentNode; while (n && n.parentNode !== box) n = n.parentNode; return n; })() : node;
      let offset = 0;
      for (const sibling of box.children) { if (sibling === owner || sibling.contains(owner)) break; offset += height(sibling); }
      const y = 100 + offset - scrollTop;
      if (header) return { top: y, bottom: y + HEADER_H, height: HEADER_H, width: 400 };
      return { top: y, bottom: y + height(node), height: height(node), width: 400 };
    };
    const baseMatch = node.matches.bind(node);
    node.matches = sel => sel.split(",").some(part => {
      const excluded = [];
      const simple = part.trim().replace(/:not\(([^)]+)\)/g, (_, inner) => { excluded.push(inner); return ""; });
      return !excluded.some(s => baseMatch(s)) && baseMatch(simple);
    });
    ["appendChild", "insertBefore", "replaceChild", "removeChild", "setAttribute", "removeAttribute"].forEach(name => {
      const original = node[name].bind(node);
      node[name] = (...args) => { checkMutation(); return original(...args); };
    });
    if (!node.replaceChildren) node.replaceChildren = (...nodes) => { while (node.children.length) node.removeChild(node.children[0]); nodes.forEach(n => node.appendChild(n)); };
    node.children.forEach(element);
    return node;
  }
  function parseRows(html) { return parse(html).map(element); }
  function rowGapOf(node) {
    if (node.classList.contains("user-batch")) return 10;
    if (node.classList.contains("reply-batch") || node.classList.contains("turn-with-summary") || node.classList.contains("cmdrun")) return 4;
    return 0;
  }
  function headerMb(row) {
    if (row.classList.contains("user-batch")) return HEADER_MB - 10;
    if (row.classList.contains("reply-batch") || row.classList.contains("turn-with-summary") || row.classList.contains("cmdrun")) return HEADER_MB - 4;
    return HEADER_MB;
  }
  function rowDisplay(node) {
    if (node.hidden) return "none";
    if (node.classList.contains("conv-date-sep") || node.classList.contains("user-batch") || node.classList.contains("reply-batch") || node.classList.contains("turn-with-summary") || node.classList.contains("cmdrun") || node.classList.contains("cardref") || node.classList.contains("msg")) return "flex";
    if (node.classList.contains("d-pdeny") || node.classList.contains("uiline")) return "grid";
    return "block";
  }
  function computed(node) {
    assert.notEqual(ctx.wsLayoutInstance.phase(), "write", "computed style must not be read in a write");
    const header = node.classList.contains("conv-date-sep");
    return {
      display: rowDisplay(node),
      flexDirection: header ? "row" : "column",
      marginTop: header ? HEADER_MT + "px" : "0px",
      marginBottom: header ? headerMb(node.parentNode) + "px" : "0px",
      rowGap: rowGapOf(node) + "px",
    };
  }
  function flow(row) {
    const hdr = row.children.find(c => c.classList.contains("conv-date-sep"));
    if (!hdr) return 0;
    const hs = computed(hdr), rs = computed(row);
    const gap = rs.display === "grid" || rs.display === "flex" ? parseFloat(rs.rowGap) || 0 : 0;
    return HEADER_H + parseFloat(hs.marginTop) + parseFloat(hs.marginBottom) + gap;
  }
  function height(node) {
    if (node.hidden) return 0;
    if (node.hasAttribute("data-convo-spacer")) return parseFloat(node.style.height) || 0;
    const base = natural.get(node.getAttribute("data-entry")) || Number(node.getAttribute("data-height")) || (node.hasAttribute("data-entry") ? rowHeight : 0);
    return base + flow(node);
  }
  const pane = new El("div"); pane.isRoot = true;
  const reg = new El("div"), box = new El("div"); box.setAttribute("class", "conv centries");
  pane.appendChild(reg); reg.appendChild(box);
  element(pane);
  Object.defineProperty(pane, "scrollTop", {
    get() { assert.notEqual(ctx.wsLayoutInstance.phase(), "write", "scrollTop read during write"); return scrollTop; },
    set(value) { checkMutation(); scrollTop = value; }
  });
  pane.style.overflowAnchor = "auto";
  const doc = {
    hidden: false, activeElement: null,
    addEventListener(name, fn) { listeners.set(name, (listeners.get(name) || []).concat(fn)); },
    dispatchEvent(event) { (listeners.get(event.type) || []).forEach(fn => fn(event)); },
    createElement(tag) {
      const node = element(new El(tag));
      if (tag === "template") {
        node.content = element(new El("div")); node.content.nodeType = 11;
        Object.defineProperty(node, "innerHTML", { set(html) { parseRows(html).forEach(n => node.content.appendChild(n)); } });
      }
      return node;
    }
  };
  const win = {
    document: doc, performance: { now: () => 0 },
    requestAnimationFrame(fn) { frames.set(++sequence, fn); return sequence; },
    cancelAnimationFrame(id) { frames.delete(id); },
    getComputedStyle: computed,
    getSelection: () => selection,
    fetch: true
  };
  ctx = vm.createContext({
    window: win, doc, console,
    setTimeout(fn, ms) { timers.push({ fn, ms }); },
    clearTimeout() {},
    $: id => id === "convo" ? pane : null,
    region: name => name === "entries" ? reg : null,
    onSessionReset() {},
    restoreOpen() {}, fmtTimes() {}, sweepOutImgs() {}, mermaid() {}, math() {},
    wsT: () => "Load older", visible: () => true, rid: "session",
    sessionCurrent: () => () => true,
    CustomEvent: class { constructor(type, init) { this.type = type; this.detail = init && init.detail; } },
    ConvoScroll: { captureAnchor: () => null, restoreAnchor() {}, plannedTop: () => pane.scrollTop },
    fetch() { return Promise.resolve({ ok: true, json: async () => ({ html: "", end: true }) }); }
  });
  vm.runInContext(fs.readFileSync(path.join(shared, "layout-phase.js"), "utf8"), ctx);
  vm.runInContext(fs.readFileSync(path.join(shared, "residency-ledger.js"), "utf8"), ctx);
  ctx.wsI18n = { lang: "en" };
  vm.runInContext(source("dashboard-time-format.js"), ctx);
  vm.runInContext(fs.readFileSync(path.join(assets, "generated", "conv-date-separator-classic.mjs"), "utf8"), ctx);
  ctx.convo = pane;
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-conversation.js"), ctx);
  const nav = readAssetSource("wsdashboard", "dashboard-conv-navigation.js");
  vm.runInContext(nav.slice(nav.indexOf("  var histBefore ="), nav.indexOf("  // --- #entry=")), ctx);
  win.wsResidencyLedger.configure({ convoEntries: cap });
  const cache = win.wsResidencyLedger.createByteCache("conversation", { name: "conversation-entries", droppable: true });

  const keyList = rows.map(r => r.key);
  const key = k => typeof k === "number" ? "e" + String(k).padStart(4, "0") : k;
  function makeRow(r) {
    if (r.html) return r.html;
    const k = key(r.key);
    let attrs = `class="${r.cls || "msg"}" data-entry="${k}" data-height="${r.height || rowHeight}"`;
    if (r.at !== undefined && r.at !== null) attrs += ` data-at="${r.at}"`;
    if (r.hidden) attrs += ` hidden`;
    let inner = r.inner;
    if (inner === undefined) {
      inner = `<div class="mh">${r.timeMs !== undefined ? `<time data-ms="${r.timeMs}">09:00</time>` : ""}</div><div class="bub">body ${k}</div>`;
    }
    return `<div ${attrs}>${inner}</div>`;
  }
  function appendRow(r) { return box.appendChild(parseRows(makeRow(r))[0]); }
  rows.forEach(appendRow);
  function settle() {
    for (let i = 0; frames.size && i < 100; i++) ctx.wsLayoutInstance.flush();
    assert.equal(frames.size, 0, "scheduler settles");
  }
  function merge(list, changed) {
    const src = doc.createElement("div");
    list.forEach(r => src.appendChild(parseRows(makeRow(r))[0]));
    const added = ctx.mergeEntries(box, src, changed);
    settle();
    return added;
  }
  function mergeRegion(list) {
    const html = '<div class="conv centries">' + list.map(makeRow).join("") + "</div>";
    ctx.mergeEntriesRegion(reg, html);
    settle();
  }
  function move(value) {
    pane.scrollTop = value;
    (listeners.get("pane:scroll") || []).forEach(fn => fn({ target: pane }));
    settle();
  }
  const rowByKey = k => ctx.entryKeys(box)[key(k)];
  const mounted = () => box.children.filter(n => !n.hasAttribute("data-convo-spacer"));
  const spacers = () => box.children.filter(n => n.hasAttribute("data-convo-spacer"));
  const header = row => row.children.find(c => c.classList.contains("conv-date-sep")) || null;
  const headerLabel = row => { const h = header(row); if (!h) return null; const l = h.children.find(c => c.classList.contains("conv-date-label")); return l ? l.textContent : ""; };
  const fire = (type, target) => doc.dispatchEvent({ type, target });
  settle();
  return { ctx, win, doc, pane, box, reg, cache, rows, key, parseRows, makeRow, settle, merge, mergeRegion, move, fire, rowByKey, mounted, spacers, header, headerLabel, flow, timers, natural, setLang(lang) { ctx.wsI18n = { lang }; } };
}

const hdr = (h, k) => h.header(h.rowByKey(k));

test("initial hydration attaches the first and day-transition headers across row shapes with accessible text", () => {
  const d1 = day(2026, 12, 12, 9), d2 = day(2026, 12, 13, 9), d3 = day(2026, 12, 20, 9), d4 = day(2026, 12, 21, 9);
  const h = fixture({
    rows: [
      { key: 1, cls: "msg user", at: iso(d1) },
      { key: 2, cls: "msg fromlead", at: iso(d1 + 3600000) },
      { key: 3, cls: "reply-batch", at: iso(d2), inner: '<div class="msg fromlead"><div class="bub">reply</div></div>' },
      { key: 4, cls: "turnline", at: iso(d3), inner: '<summary class="conv-row"><span class="row-content">turn</span></summary><div class="conv-audit-items"></div>' },
      { key: 5, cls: "turnline", at: iso(d3 + 60000), html: `<details class="turnline" data-entry="e0005" data-at="${iso(d3 + 60000)}" data-height="200"><summary class="conv-row">turn 2</summary><div class="conv-audit-items"></div></details>` },
      { key: 6, cls: "compaction", at: iso(d3 + 120000), html: `<details data-audit-owner="compaction" class="sysline boundary-badge compaction" data-entry="e0006" data-at="${iso(d3 + 120000)}" data-height="200"><summary><span class="mk">✓</span><span class="nt">Compaction</span></summary><div class="conv-audit-items"></div></details>` },
      { key: 7, cls: "cardref", at: iso(d4), html: `<div class="cardref" data-entry="e0007" data-at="${iso(d4)}" data-height="200"><span class="crk">card</span><b class="cra">alias</b></div>` },
      { key: 8, cls: "sysline uiline conv-row", at: iso(d4 + 60000), html: `<div class="sysline uiline conv-row" data-entry="e0008" data-at="${iso(d4 + 60000)}" data-height="200"><span class="row-icon mk">↗</span><span class="row-content">ui</span><span class="row-time">09:00</span></div>` },
      { key: 9, cls: "d-pdeny", at: iso(d4 + 120000), html: `<div class="d-pdeny" role="note" data-entry="e0009" data-at="${iso(d4 + 120000)}" data-height="200"><span class="row-icon d-pdeny-mk">lock</span><span class="row-content d-pdeny-body">denied</span><span class="row-time">09:00</span></div>` },
    ],
  });
  assert.deepEqual([1, 3, 4, 7].map(k => !!hdr(h, k)), [true, true, true, true]);
  for (const k of [2, 5, 6, 8, 9]) assert.equal(hdr(h, k), null, `same-day row ${k} has no header`);
  const d1Ms = d1, d2Ms = d2, d3Ms = d3, d4Ms = d4;
  assert.equal(h.headerLabel(h.rowByKey(1)), label(d1Ms));
  assert.equal(h.headerLabel(h.rowByKey(3)), label(d2Ms));
  assert.equal(h.headerLabel(h.rowByKey(4)), label(d3Ms));
  assert.equal(h.headerLabel(h.rowByKey(7)), label(d4Ms));
  for (const k of [1, 3, 4, 7]) {
    const row = h.rowByKey(k), hd = hdr(h, k);
    assert.equal(row.getAttribute("data-date-sep"), localDay(day(2026, 12, k === 1 ? 12 : k === 3 ? 13 : k === 4 ? 20 : 21)));
    assert.equal(row.firstElementChild, hd, "header is the row's first child");
    assert.equal(hd.getAttribute("aria-hidden"), null);
    const lbl = hd.children[1];
    assert.equal(lbl.className, "conv-date-label");
    assert.equal(lbl.getAttribute("aria-hidden"), null, "date text stays readable to assistive tech");
    for (const rule of [hd.children[0], hd.children[2]]) {
      assert.equal(rule.className, "conv-date-rule");
      assert.equal(rule.getAttribute("aria-hidden"), "true");
      assert.equal(rule.children.length, 0);
    }
    const bub = row.querySelector(".bub");
    if (bub) assert.equal(bub.textContent.includes(lbl.textContent), false, "header text is outside bubble copy content");
  }
  // Details rows keep the header as a sibling of <summary>, outside compaction selectors.
  const compact = h.rowByKey(6), turn = h.rowByKey(4);
  assert.equal(compact.children.includes(hdr(h, 4)), false);
  assert.equal(compact.getAttribute("data-date-sep"), null, "same-day compaction has no header");
  assert.equal(turn.firstElementChild, hdr(h, 4));
  assert.notEqual(turn.firstElementChild.tagName, "SUMMARY");
  assert.equal(h.headerLabel(h.rowByKey(4)), label(d3Ms));
  // Cardrefs keep the card chrome on wrapped original children beneath the header.
  const card = h.rowByKey(7), body = card.children.find(c => c.classList.contains("conv-date-body"));
  assert.ok(body);
  assert.equal(hdr(h, 7).parentNode, card);
  assert.equal(body.children.some(c => c.classList.contains("conv-date-sep")), false);
  assert.equal(body.children.length, 2);
  // Every direct child of .centries remains keyed [data-entry] (or a keyed range spacer).
  assert.ok(h.box.children.every(n => !!n.getAttribute("data-entry")));
});

test("timestamp-less, invalid and hidden rows neither emit nor reset day continuity; time data-ms fallback works", () => {
  const d1 = day(2026, 12, 20, 8), d2 = day(2026, 12, 21, 8);
  const h = fixture({
    rows: [
      { key: 1, at: iso(d1) },
      { key: 2, at: "", inner: '<div class="bub">no timestamp</div>' },
      { key: 3, at: "garbage", timeMs: 0 },
      { key: 4, at: iso(d2), hidden: true },
      { key: 5, at: iso(d1 + 60000) },
      { key: 6, at: "", timeMs: d2 },
      { key: 7, at: iso(d2 + 60000) },
      { key: 8, at: "", timeMs: 0 },
    ],
  });
  assert.deepEqual([1, 3, 4, 5, 6, 7, 8].map(k => !!hdr(h, k)), [true, false, false, false, true, false, false]);
  assert.equal(h.headerLabel(h.rowByKey(1)), label(d1));
  assert.equal(h.headerLabel(h.rowByKey(6)), label(d2));
  assert.equal(h.rowByKey(4).getAttribute("data-date-sep"), null);
  assert.equal(h.rowByKey(2).getAttribute("data-date-sep"), null);
});

test("older-history prepend shifts the first header or keeps an earlier day cleanly", () => {
  const d1 = day(2026, 12, 12, 9), d2 = day(2026, 12, 13, 9), d3 = day(2026, 12, 20, 9);
  const h = fixture({ rows: [{ key: 5, at: iso(d2) }, { key: 6, at: iso(d2 + 3600000) }, { key: 7, at: iso(d3) }] });
  assert.ok(hdr(h, 5)); assert.equal(hdr(h, 6), null); assert.ok(hdr(h, 7));
  h.merge([{ key: 3, at: iso(d2 - 7200000) }, { key: 4, at: iso(d2 - 3600000) }]);
  assert.ok(hdr(h, 3), "new earliest row of the same day owns the header");
  assert.equal(hdr(h, 4), null);
  assert.equal(hdr(h, 5), null, "old first header transfers without duplication");
  assert.ok(hdr(h, 7));
  assert.equal(h.box.children.filter(n => h.header(n)).length, 2, "one header per day group");
  h.mergeRegion([{ key: 1, at: iso(d1) }, { key: 2, at: iso(d2 - 10800000) }]);
  assert.ok(hdr(h, 1));
  assert.equal(h.headerLabel(h.rowByKey(1)), label(d1));
  assert.ok(hdr(h, 2), "first row of the day group after the prepend owns its header");
  assert.equal(hdr(h, 3), null);
  assert.ok(hdr(h, 7));
  assert.equal(h.box.children.filter(n => h.header(n)).length, 3);
});

test("appending across local midnight rolls over, and same-key replacement reconciles boundaries", () => {
  const d1 = day(2026, 12, 20, 9), d2 = day(2026, 12, 21, 9), d3 = day(2026, 12, 22, 9);
  const h = fixture({ rows: [{ key: 1, at: iso(d1) }, { key: 2, at: iso(d1 + 3600000) }] });
  assert.ok(hdr(h, 1)); assert.equal(hdr(h, 2), null);
  h.merge([{ key: 3, at: iso(d2) }]);
  assert.ok(hdr(h, 3), "new next-day entry receives its date header");
  h.merge([{ key: 4, at: iso(d2 + 3600000) }]);
  assert.equal(hdr(h, 4), null);
  h.merge([{ key: 3, at: iso(d3) }], { e0003: true });
  assert.equal(h.headerLabel(h.rowByKey(3)), label(d3));
  assert.ok(hdr(h, 4), "later row whose day now differs gains a header");
  assert.equal(h.headerLabel(h.rowByKey(4)), label(d2));
  h.merge([{ key: 2, at: iso(d1) }], { e0002: true });
  assert.equal(hdr(h, 2), null);
  assert.equal(h.box.children.filter(n => h.header(n)).length, 3);
  assert.equal(h.timers.length, 0, "no periodic or deferred midnight timer is scheduled");
});

test("virtualized eviction transfers the first resident header, spacers exclude header DOM and height, and restore reconciles", () => {
  const d1 = day(2026, 12, 20, 9), d2 = day(2026, 12, 21, 9);
  const rows = [];
  for (let i = 1; i <= 4; i++) rows.push({ key: i, at: iso(d1 + (i - 1) * 60000) });
  for (let i = 5; i <= 8; i++) rows.push({ key: i, at: iso(d2 + (i - 5) * 60000) });
  const h = fixture({ rows, cap: 4, top: 800 });
  assert.deepEqual(h.mounted().map(n => n.getAttribute("data-entry")), ["e0004", "e0005", "e0006", "e0007"]);
  assert.ok(hdr(h, 4), "first resident row owns the first-day header after eviction");
  assert.ok(hdr(h, 5), "second day keeps its header");
  assert.equal(hdr(h, 7), null);
  const spacer = h.spacers().find(n => n.getAttribute("data-entry") === "e0001");
  assert.ok(spacer, "evicted rows collapse into a range spacer");
  assert.equal(spacer.children.length, 0, "spacers hold no header DOM");
  assert.equal(spacer.hasAttribute("data-date-sep"), false);
  // Rows 1-3 were measured without headers before the initial plan; base height 200 each.
  assert.equal(spacer.style.height, "600px");
  const cached = h.cache.peek("e0001");
  assert.equal(cached.includes("conv-date-sep"), false);
  assert.equal(cached.includes("data-date-sep"), false);
  // Restore the evicted head; the header moves back to e1 and e4 drops it without losing height.
  h.move(0);
  assert.deepEqual(h.mounted().slice(0, 4).map(n => n.getAttribute("data-entry")), ["e0001", "e0002", "e0003", "e0004"]);
  assert.ok(hdr(h, 1));
  assert.equal(hdr(h, 4), null);
  const boundaries = () => {
    let prev = "";
    for (const row of h.box.children) {
      if (row.hasAttribute("data-convo-spacer")) { assert.equal(h.header(row), null, "spacers never hold header DOM"); continue; }
      const dayKey = localDay(new Date(row.getAttribute("data-at")).getTime());
      const want = dayKey !== prev;
      if (want) prev = dayKey;
      assert.equal(!!h.header(row), want, "boundary on " + row.getAttribute("data-entry"));
      if (want) assert.equal(h.headerLabel(row), label(new Date(row.getAttribute("data-at")).getTime()));
    }
  };
  boundaries();
  const sp = h.spacers();
  for (const s of sp) assert.equal(s.children.length, 0);
  // Scrolling back down is not required to re-add a duplicate header to the restored/evicted heads.
  h.move(800);
  boundaries();
  assert.ok(h.rowByKey(5));
});

test("cold/missing cached restore keys do not claim a header from resident rows", () => {
  const d1 = day(2026, 12, 20, 9);
  const rows = [];
  for (let i = 1; i <= 8; i++) rows.push({ key: i, at: iso(d1 + (i - 1) * 60000) });
  const h = fixture({ rows, cap: 4, top: 800 });
  assert.ok(hdr(h, 4), "resident first row owns the first-day header");
  const cachedKeys = [...h.cache.keys()];
  assert.ok(cachedKeys.length > 0, "eviction cached the offscreen rows");
  for (const k of cachedKeys) h.cache.delete(k);
  h.move(0);
  assert.ok(hdr(h, 4), "cold spacer entries must not transfer the header off resident row 4");
  assert.equal(h.headerLabel(h.rowByKey(4)), label(d1));
  assert.equal(h.rowByKey(4).getAttribute("data-date-sep"), localDay(d1));
});

test("eviction-triggered byte-cap trimming still mounts planned restore entries with their header", () => {
  const d1 = day(2026, 12, 20, 9);
  const rows = [];
  for (let i = 1; i <= 8; i++) rows.push({ key: i, at: iso(d1 + (i - 1) * 60000) });
  const h = fixture({ rows, cap: 4, top: 800 });
  assert.ok(hdr(h, 4), "resident first row owns the first-day header");
  const initialBytes = h.cache.bytes();
  assert.ok(h.cache.has("e0001"), "older cached row is planned for restoration");
  // Budget fits the planning cache but overflows when the write pass caches
  // the evicted rows, so trimming drops the freshly read restore entries.
  h.win.wsResidencyLedger.configure({ cacheBytes: initialBytes + 100 });
  assert.equal(h.cache.bytes(), initialBytes, "configuring the budget does not trim planning cache");
  h.move(0);
  assert.ok(h.cache.bytes() < initialBytes, "eviction-triggered byte-cap trim ran inside the write pass");
  assert.equal(h.cache.has("e0008"), false, "the eviction batch trimmed older cached rows");
  assert.deepEqual(h.mounted().slice(0, 4).map(n => n.getAttribute("data-entry")), ["e0001", "e0002", "e0003", "e0004"]);
  assert.ok(hdr(h, 1), "restore uses the pre-eviction snapshot and keeps the first-day header");
  assert.equal(h.headerLabel(h.rowByKey(1)), label(d1));
  assert.equal(hdr(h, 4), null, "surviving same-day resident row does not duplicate the header");
  assert.equal(h.mounted().filter(n => h.header(n)).length, 1);
});

test("date-layout changes preserve the reading anchor and cardref body wrapping stays reversible", () => {
  const d1 = day(2026, 12, 20, 9), d2 = day(2026, 12, 21, 9);
  const h = fixture({
    rows: [
      { key: 1, at: iso(d1), html: `<div class="cardref" data-entry="e0001" data-at="${iso(d1)}" data-height="200"><span class="crk">card</span><b class="cra">alias</b></div>` },
      { key: 3, at: iso(d1 + 3600000) },
      { key: 4, at: iso(d2) },
    ],
  });
  assert.ok(hdr(h, 1));
  const card = h.rowByKey(1);
  const body = card.children.find(c => c.classList.contains("conv-date-body"));
  assert.ok(body);
  assert.equal(body.children.length, 2, "original card children stay inside the body");
  assert.equal(card.children.indexOf(hdr(h, 1)), 0);
  // A date-layout change at a fixed reading position shifts scrollTop to keep the visible
  // anchor row's content offset stable.
  const h2 = fixture({
    rows: [{ key: 1, at: iso(d1) }, { key: 2, at: iso(d1 + 60000) }],
    cap: 10, top: 300,
  });
  const anchor = h2.rowByKey(2);
  assert.ok(hdr(h2, 1));
  assert.equal(hdr(h2, 2), null);
  assert.equal(h2.pane.scrollTop, 356, "initial header flow is compensated without shifting the reading anchor");
  const before = anchor.getBoundingClientRect().top + h2.flow(anchor);
  h2.merge([{ key: 2, at: iso(d2 + 60000) }], { e0002: true });
  assert.ok(hdr(h2, 2), "replacement row on a new day gains its own header");
  assert.ok(hdr(h2, 1));
  const afterAnchor = h2.rowByKey(2);
  const after = afterAnchor.getBoundingClientRect().top + h2.flow(afterAnchor);
  assert.equal(Math.round(after), Math.round(before), "visible reading anchor keeps its content offset");
  assert.equal(h2.pane.scrollTop, 412, "scroll position compensates the newly added day header");
  // Same-key cardref replacement updates the day and keeps a single body wrapper.
  const h3 = fixture({
    rows: [{ key: 1, at: iso(d1), html: `<div class="cardref" data-entry="e0001" data-at="${iso(d1)}" data-height="200"><span class="crk">card</span><b class="cra">alias</b></div>` }],
  });
  h3.merge([{ key: 1, at: iso(d2), html: `<div class="cardref" data-entry="e0001" data-at="${iso(d2)}" data-height="200"><span class="crk">card</span><b class="cra">alias2</b></div>` }], { e0001: true });
  const card2 = h3.rowByKey(1);
  const bodies = card2.children.filter(c => c.classList.contains("conv-date-body"));
  assert.equal(bodies.length, 1);
  assert.equal(card2.children.indexOf(hdr(h3, 1)), 0);
  assert.equal(hdr(h3, 1).parentNode, card2);
  assert.equal(bodies[0].children.some(c => c.classList.contains("conv-date-sep")), false);
  assert.equal(h3.headerLabel(card2), label(d2));
  // A timestamp-less replacement removes the header and unwraps the card body.
  h3.merge([{ key: 1, at: "", html: `<div class="cardref" data-entry="e0001" data-height="200"><span class="crk">card</span></div>` }], { e0001: true });
  const plain = h3.rowByKey(1);
  assert.equal(h3.header(plain), null);
  assert.equal(plain.hasAttribute("data-date-sep"), false);
  assert.equal(plain.children.some(c => c.classList.contains("conv-date-body")), false);
});

test("permission-denial rows wrap card cells beneath the header and unwrap reversibly", () => {
  const d1 = day(2026, 12, 20, 9), d2 = day(2026, 12, 21, 9);
  const html = at => `<div class="d-pdeny" role="note" data-entry="e0001" data-at="${at}" data-height="200"><span class="row-icon d-pdeny-mk">lock</span><span class="row-content d-pdeny-body"><span class="d-pdeny-hd"><b>Permission denied</b></span></span><span class="row-time">09:00</span></div>`;
  const h = fixture({ rows: [{ key: 1, at: iso(d1), html: html(iso(d1)) }] });
  const row = h.rowByKey(1);
  const body = row.children.find(c => c.classList.contains("conv-date-body"));
  assert.ok(body, "card cells sit in a body wrapper");
  assert.equal(body.children.length, 3);
  assert.equal(row.children.indexOf(hdr(h, 1)), 0);
  h.merge([{ key: 1, at: iso(d2), html: html(iso(d2)) }], { e0001: true });
  const next = h.rowByKey(1);
  const bodies = next.children.filter(c => c.classList.contains("conv-date-body"));
  assert.equal(bodies.length, 1);
  assert.equal(bodies[0].children.length, 3);
  assert.equal(h.headerLabel(next), label(d2));
  h.merge([{ key: 1, at: "", html: html("") }], { e0001: true });
  const plain = h.rowByKey(1);
  assert.equal(h.header(plain), null);
  assert.equal(plain.children.some(c => c.classList.contains("conv-date-body")), false);
  assert.equal(plain.children.length, 3);
});

test("wsDtf date-only kind caches per language and matches local year/month/day/short weekday", () => {
  const h = fixture({ rows: [{ key: 1, at: iso(day(2026, 12, 20, 9)) }] });
  const ms = day(2026, 12, 20, 9);
  const en = h.ctx.wsDtf("d");
  assert.equal(en.format(ms), label(ms, "en"));
  assert.equal(h.ctx.wsDtf("d"), en, "same language reuses the cached formatter");
  h.setLang("ko");
  const ko = h.ctx.wsDtf("d");
  assert.notEqual(ko, en);
  assert.equal(ko.format(ms), label(ms, "ko"));
  assert.equal(ko.format(NaN), "");
});

// Continuation cases share the real scheduler/read-write guards and byte-cache
// restoration fixture above; cards always retain their original entry key.
function continuationRow(key, at, topics = ["topic-a"], stale = false) {
  return { key, html: `<article class="wbeffects wbupdate" data-entry="e${String(key).padStart(4, "0")}" data-at="${iso(at)}"${stale ? ' data-wb-cont="1" data-wb-cont-next="1"' : ''}>${topics.map(topic => `<section class="wbupdate-topic" data-wb-topic="${topic}"><div class="wbupdate-bar"><span class="wbupdate-head"><time data-ms="${at}"></time></span><b>Label</b></div><div class="wbupdate-rows">body</div></section>`).join("")}</article>` };
}
const continuing = row => row.getAttribute("data-wb-cont") === "1";
const continues = row => row.getAttribute("data-wb-cont-next") === "1";

test("whiteboard same-topic initialization and prepend repair both seam sides", () => {
  const at = day(2026,12,22);
  const h = fixture({ rows: [continuationRow(2,at),continuationRow(3,at)] });
  assert.equal(continuing(h.rowByKey(2)), false);
  assert.equal(continuing(h.rowByKey(3)), true);
  assert.equal(continues(h.rowByKey(2)), true);
  const original = h.rowByKey(3);
  const incoming = h.doc.createElement("div");
  incoming.appendChild(h.parseRows(h.makeRow(continuationRow(1,at)))[0]);
  h.ctx.mergeEntries(h.box, incoming);
  assert.equal(continuing(h.rowByKey(2)), true, "old first row continues before history anchor restoration");
  assert.equal(continues(h.rowByKey(1)), true, "prepended row loses its bottom radius before history anchor restoration");
  h.settle();
  assert.equal(continuing(h.rowByKey(2)), true, "old first row continues the prepended card");
  assert.equal(h.rowByKey(3), original, "existing original stays mounted");
  assert.equal(h.box.wsWBNeighbors.size,3);
  h.ctx.convoResidencyClear();
  assert.equal(h.box.wsWBNeighbors, undefined, "teardown drops index and DOM references");
});

test("viewer-local midnight and autonomous date writes reset both seam sides", () => {
  const at = day(2026,12,22,23,59);
  const h = fixture({ rows: [continuationRow(1,at),continuationRow(2,at+120000,["topic-a"],true)] });
  assert.equal(continuing(h.rowByKey(2)),false);
  assert.equal(continues(h.rowByKey(1)),false);
  h.merge([continuationRow(2,at+1000)], {e0002:true});
  assert.equal(continuing(h.rowByKey(2)),true);
  assert.equal(continues(h.rowByKey(1)),true);
  // Date work is an autonomous geometry-changing write, without an SSE insert.
  const row = h.rowByKey(2);
  row.setAttribute("data-at",iso(at+120000));
  h.ctx.convoDateScan=true; h.ctx.queueConvoResidency(h.box); h.settle();
  assert.equal(continuing(row),false);
  assert.equal(continues(h.rowByKey(1)),false);
});

test("whiteboard visible breakers, multi-topic seams, and invisible runs use linked neighbors", () => {
  const at = day(2026,12,22);
  const rows=[continuationRow(1,at,["topic-x","topic-a"])];
  for(let key=2;key<302;key++) rows.push({key,hidden:true,at:iso(at)});
  rows.push(continuationRow(302,at,["topic-a","topic-b"]));
  const h=fixture({rows,cap:1000});
  assert.equal(continuing(h.rowByKey(302)),true);
  assert.equal(h.box.wsWBNeighbors.size,2,"hidden records have no index slots");
  const hidden=rows.slice(1,-1).map(r=>h.rowByKey(r.key));
  hidden.forEach(row=>Object.defineProperty(row,"previousElementSibling",{get(){throw Error("hidden sibling walk")},configurable:true}));
  h.ctx.convoWBPut(h.box,h.rowByKey(302));
  assert.equal(continuing(h.rowByKey(302)),true);
  hidden.forEach(row=>delete row.previousElementSibling);
  h.merge([{key:200,cls:"turnline",at:iso(at)}],{e0200:true});
  assert.equal(continuing(h.rowByKey(302)),false,"visible turn resets continuation");
  assert.equal(continues(h.rowByKey(1)),false);
  h.merge([continuationRow(303,at,["topic-a"])]);
  assert.equal(continuing(h.rowByKey(303)),false,"compare last topic, never any topic");
});

test("eviction and cached restore discard stale seam flags and repair the mounted successor", () => {
  const at=day(2026,12,22);
  const h=fixture({rows:Array.from({length:12},(_,i)=>continuationRow(i+1,at,["topic-a"],true)),cap:4,top:800});
  assert.ok(h.spacers().length>0);
  assert.ok(hdr(h, 4), "first surviving whiteboard row keeps its date header after head eviction");
  for(const row of h.mounted()){
    const before=row.previousElementSibling;
    if(before && before.hasAttribute("data-convo-spacer")) assert.equal(continuing(row),false);
  }
  h.move(0);
  for(const row of h.mounted()){
    const before=row.previousElementSibling;
    if(before && before.classList.contains("wbupdate")) {
      assert.equal(continuing(row),!row.hasAttribute("data-date-sep"));
      assert.equal(continues(before),!row.hasAttribute("data-date-sep"));
    }
    if(before && before.hasAttribute("data-convo-spacer")) assert.equal(continuing(row),false);
  }
  assert.equal(h.box.wsWBNeighbors.size,h.box.children.filter(row=>!row.hidden).length);
});
