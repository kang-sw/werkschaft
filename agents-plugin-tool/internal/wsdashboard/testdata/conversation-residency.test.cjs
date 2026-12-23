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
const key = i => "e" + String(i).padStart(4, "0");

function fixture({ count = 12, cap = 4, top = 800, client = 400, rowHeight = 200, payload = null, MutationObserver = null } = {}) {
  const listeners = new Map(), resets = [], removed = [], requests = [], frames = new Map(), natural = new Map();
  let sequence = 0, ctx, selection = { isCollapsed: true };
  const stats = { rects: 0 };
  const checkMutation = () => { if (ctx && ctx.wsLayoutInstance.phase() === "read") throw Error("mutation in read phase"); };
  function element(node) {
    Object.defineProperty(node, "style", { value: new Proxy({}, { set(obj, prop, value) { checkMutation(); obj[prop] = value; return true; } }), configurable: true });
    node.contains = target => { for (let n = target; n; n = n.parentNode) if (n === node) return true; return false; };
    node.addEventListener = (name, fn) => { const k = node === pane ? "pane:" + name : node; const list = listeners.get(k) || []; list.push(fn); listeners.set(k, list); };
    node.click = () => (listeners.get(node) || []).forEach(fn => fn({ target: node }));
    node.getBoundingClientRect = () => {
      assert.notEqual(ctx.wsLayoutInstance.phase(), "write", "geometry must not be read in a write");
      stats.rects++;
      if (node === pane) return { top: 100, bottom: 100 + client, height: client, width: 400 };
      // As browsers do, a display: none node has no box: a zero rect, not its place.
      for (let n = node; n && n !== box; n = n.parentNode) if (n.hidden) return { top: 0, bottom: 0, height: 0, width: 0 };
      let offset = 0;
      for (const sibling of box.children) { if (sibling === node || sibling.contains(node)) break; offset += height(sibling); }
      const y = 100 + offset - pane.scrollTop;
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
      node[name] = (...args) => {
        checkMutation();
        const old = name === "replaceChild" ? args[1] : name === "removeChild" ? args[0] : null;
        if (old && node === box && old.hasAttribute("data-entry") && !old.hasAttribute("data-convo-spacer")) removed.push(old.getAttribute("data-entry"));
        return original(...args);
      };
    });
    node.children.forEach(element);
    return node;
  }
  function parseRows(html) { return parse(html).map(element); }
  function height(node) {
    if (node.hidden) return 0;
    if (node.hasAttribute("data-convo-spacer")) return parseFloat(node.style.height) || 0;
    return natural.get(node.getAttribute("data-entry")) || Number(node.getAttribute("data-height")) || (node.hasAttribute("data-entry") ? rowHeight : 0);
  }
  const pane = new El("div"); pane.isRoot = true;
  const reg = new El("div"), box = new El("div"); box.setAttribute("class", "centries");
  pane.appendChild(reg); reg.appendChild(box);
  element(pane);
  let scrollTop = top;
  Object.defineProperty(pane, "scrollTop", {
    get() { assert.notEqual(ctx.wsLayoutInstance.phase(), "write", "scrollTop read during write"); return scrollTop; },
    set(value) { checkMutation(); scrollTop = value; }
  });
  pane.style.overflowAnchor = "auto";
  const doc = {
    hidden: false, activeElement: null,
    addEventListener(name, fn) { const list = listeners.get(name) || []; list.push(fn); listeners.set(name, list); },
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
    getComputedStyle: node => ({ marginTop: "0px", marginBottom: "0px", display: node.hidden ? "none" : "block" }),
    getSelection: () => selection,
    fetch: true
  };
  if (MutationObserver) win.MutationObserver = MutationObserver;
  ctx = vm.createContext({
    window: win, doc, console, setTimeout, clearTimeout,
    $: id => id === "convo" ? pane : null,
    region: name => name === "entries" ? reg : null,
    onSessionReset(fn) { resets.push(fn); },
    restoreOpen() {}, fmtTimes() {}, sweepOutImgs() {}, mermaid() {}, math() {},
    wsT: () => "Load older", visible: () => true, rid: "session",
    sessionCurrent: () => () => true,
    CustomEvent: class { constructor(type, init) { this.type = type; this.detail = init.detail; } },
    ConvoScroll: { captureAnchor: () => null, restoreAnchor() {}, plannedTop: () => pane.scrollTop },
    fetch(url) { requests.push(url); return Promise.resolve({ ok: true, json: async () => payload || { html: "", end: true } }); }
  });
  vm.runInContext(fs.readFileSync(path.join(shared, "layout-phase.js"), "utf8"), ctx);
  vm.runInContext(fs.readFileSync(path.join(shared, "residency-ledger.js"), "utf8"), ctx);
  ctx.convo = pane;
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-conversation.js"), ctx);
  const nav = source("dashboard-conv-navigation.js");
  vm.runInContext(nav.slice(nav.indexOf("  var histBefore ="), nav.indexOf("  // --- #entry=")), ctx);
  for (let i = 1; i <= count; i++) {
    const html = '<div class="msg" data-entry="' + key(i) + '" data-height="' + rowHeight + '"><span>exact ' + i + '</span><div><b>body</b><i>tail</i></div></div>';
    box.appendChild(parseRows(html)[0]);
  }
  win.wsResidencyLedger.configure({ convoEntries: cap });
  const cache = win.wsResidencyLedger.createByteCache("conversation", { name: "conversation-entries", droppable: true });
  function settle() {
    for (let i = 0; frames.size && i < 30; i++) ctx.wsLayoutInstance.flush();
    assert.equal(frames.size, 0, "scheduler settles without recurring work");
  }
  function move(value) { pane.scrollTop = value; (listeners.get("pane:scroll") || []).forEach(fn => fn({ target: pane })); settle(); }
  // An evicted key resolves to the range spacer that now stands for it.
  const row = i => ctx.entryKeys(box)[key(i)];
  const spacers = () => box.children.filter(n => n.hasAttribute("data-convo-spacer"));
  const mounted = () => box.children.filter(n => !n.hasAttribute("data-convo-spacer")).map(n => n.getAttribute("data-entry"));
  const fire = (type, target) => doc.dispatchEvent({ type, target });
  return { ctx, win, doc, pane, box, reg, cache, removed, requests, row, mounted, spacers, settle, move, fire, natural, parseRows, stats,
    pending: () => frames.size,
    select(value) { selection = value; }, reset() { resets.forEach(fn => fn()); },
    top: () => pane.scrollTop, manual: () => reg.children.find(n => n.tagName === "BUTTON") };
}

test("unpinned eviction is bidirectional and farthest first; spacers keep height/key and byte accounting", () => {
  const h = fixture();
  const html = h.row(1).outerHTML;
  h.settle();
  assert.deepEqual(h.mounted(), [4, 5, 6, 7].map(key));
  assert.deepEqual(h.removed, [1, 2, 3, 8, 9, 10, 11, 12].map(key), "evicted runs apply in document order");
  const spacer = h.row(1);
  assert.equal(h.row(3), spacer, "adjacent evicted rows share one range spacer");
  assert.deepEqual(h.spacers().map(n => [n.getAttribute("data-entry"), n.getAttribute("data-last"), n.getAttribute("data-count")]), [[key(1), key(3), "3"], [key(8), key(12), "5"]]);
  assert.equal(spacer.getAttribute("data-cursor"), key(1));
  assert.equal(spacer.getAttribute("data-height"), "600");
  assert.equal(spacer.style.height, "600px");
  assert.equal(spacer.getAttribute("class"), null);
  assert.equal(spacer.children.length, 0);
  assert.equal(h.cache.peek(key(1)), html);
  assert.equal(h.cache.bytes(), h.cache.keys().reduce((n, k) => n + h.cache.peek(k).length * 2, 0));
  assert.equal(h.win.wsResidencyLedger.snapshot().cachedBytes.conversation, h.cache.bytes());
  assert.equal(h.win.wsResidencyLedger.snapshot().detachedNodes.total, 0);
  h.removed.length = 0;
  h.move(1600);
  assert.deepEqual(h.mounted(), [8, 9, 10, 11].map(key));
  assert.deepEqual(h.removed, [4, 5, 6, 7].map(key));
  h.move(0);
  assert.deepEqual(h.mounted(), [1, 2, 3, 4].map(key));
});

test("the observer watches row membership only, discards its own writes, and steady passes neither recount nor restyle", () => {
  const observers = [];
  let pending = [], taken = 0;
  class FakeObserver {
    constructor(fn) { this.fn = fn; observers.push(this); }
    observe(target, options) { this.target = target; this.options = options; }
    disconnect() {}
    takeRecords() { taken++; const records = pending; pending = []; return records; }
  }
  const h = fixture({ MutationObserver: FakeObserver });
  h.settle();
  const observer = observers[observers.length - 1];
  assert.equal(observer.target, h.box);
  assert.deepEqual(JSON.parse(JSON.stringify(observer.options)), { childList: true });
  assert.ok(taken > 0, "residency writes discard their own mutation records");
  assert.deepEqual(h.mounted(), [4, 5, 6, 7].map(key));
  const ledger = h.win.wsResidencyLedger, count = ledger.countDomNodes, style = h.win.getComputedStyle, rect = h.pane.getBoundingClientRect;
  let counts = 0, styles = 0, passes = 0;
  ledger.countDomNodes = n => { counts++; return count(n); };
  h.win.getComputedStyle = n => { styles++; return style(n); };
  h.pane.getBoundingClientRect = () => { passes++; return rect(); };
  h.fire("input", h.pane);
  assert.equal(h.pending(), 0, "an input outside the conversation box queues nothing");
  h.fire("input", h.row(5));
  h.settle();
  assert.equal(passes, 1);
  assert.equal(counts, 0, "unchanged rows are not recounted");
  assert.equal(styles, 0, "only rows being evicted read computed style");
  assert.deepEqual(h.mounted(), [4, 5, 6, 7].map(key));
  passes = 0; taken = 0;
  pending = [{ type: "childList" }];
  h.fire("input", h.row(5));
  h.settle();
  assert.equal(passes, 1, "a record left by another writer folds into the next pass as a rescan");
  assert.equal(pending.length, 0);
  assert.equal(counts, 0, "a rescan still counts only nodes it has not seen");
});

test("cached entries restore ahead of viewport with exact HTML and anchor compensation", () => {
  const h = fixture();
  h.settle();
  const exact = h.cache.peek(key(3));
  h.natural.set(key(3), 260);
  h.move(600); // e3 is wholly above the viewport, inside the restoration margin.
  assert.equal(h.row(3).hasAttribute("data-convo-spacer"), false);
  assert.equal(h.row(3).outerHTML, exact);
  assert.equal(h.top(), 660);
  assert.equal(h.pane.style.overflowAnchor, "auto");
});

test("focus, composing, selection, unsaved drafts and live asks are leased and never evicted", () => {
  const h = fixture({ cap: 1, top: 1200 });
  h.doc.activeElement = h.row(1).children[0];
  h.row(2).wsConvoComposing = true;
  h.select({ isCollapsed: false, anchorNode: h.row(3), focusNode: h.row(3), rangeCount: 0 });
  const draft = h.parseRows('<textarea></textarea>')[0]; draft.value = "draft";
  h.row(4).appendChild(draft);
  h.row(5).appendChild(h.parseRows('<div data-ask-open></div>')[0]);
  h.settle();
  for (let i = 1; i <= 5; i++) assert.equal(h.row(i).hasAttribute("data-convo-spacer"), false);
  const snapshot = h.win.wsResidencyLedger.snapshot();
  assert.ok(snapshot.protectedResidency.nodes > 0);
  assert.deepEqual(new Set(snapshot.protectedResidency.leases.map(l => l.reason)), new Set(["focus-ime", "selection", "open-ask"]));
  h.doc.activeElement = null; draft.value = ""; h.select({ isCollapsed: true });
  h.row(5).children.at(-1).remove();
  h.fire("compositionend", h.row(2)); h.fire("selectionchange"); h.fire("input", draft); h.settle();
  assert.equal(h.win.wsResidencyLedger.snapshot().protectedResidency.leases.length, 0);
  for (let i = 1; i <= 5; i++) assert.equal(h.row(i).hasAttribute("data-convo-spacer"), true);
});

test("following bottom is bounded and repeated up/down traversal reaches a node plateau", () => {
  const h = fixture({ count: 180, cap: 150, top: 35600 });
  h.settle();
  assert.equal(h.mounted().length, 150);
  const counts = [];
  for (let i = 0; i < 12; i++) {
    h.move(i % 2 ? 35600 : 0);
    assert.equal(h.mounted().length, 150);
    const expected = h.box.children.reduce((n, row) => n + h.win.wsResidencyLedger.countDomNodes(row), 0);
    const actual = h.win.wsResidencyLedger.snapshot().connectedNodes.conversation;
    assert.equal(actual, expected);
    counts.push(actual);
  }
  for (let i = 2; i < counts.length; i++) assert.equal(counts[i], counts[i - 2], "each scroll position returns to the same node count");
  assert.ok(Math.max(...counts) <= 752, "150 five-node rows plus at most two range spacers, not 30 per-row spacers");
  assert.equal(h.win.wsResidencyLedger.snapshot().detachedNodes.total, 0);
});

test("exhaustion pauses auto history but manual history load and its existing endpoint stay available", async () => {
  const h = fixture({ top: 0 });
  h.doc.activeElement = h.row(1);
  h.settle();
  h.win.wsResidencyLedger.configure({ connectedNodes: 1 });
  h.ctx.nearTop(); h.settle();
  assert.equal(h.requests.length, 0);
  assert.ok(h.manual());
  h.manual().click();
  for (let i = 0; i < 12; i++) await Promise.resolve();
  assert.equal(h.requests.length, 1);
  assert.match(h.requests[0], /^\/s\/session\/history\?n=50&before=/);
  h.settle();
  h.doc.activeElement = null; h.win.wsResidencyLedger.configure({ connectedNodes: 24000 }); h.fire("focusout"); h.settle();
  assert.equal(h.manual(), undefined);
});

test("dropped HTML uses the existing before-cursor route even after the older-history end", async () => {
  const html = '<div class="msg" data-entry="e0003" data-height="200"><span>refetched</span></div>';
  const h = fixture({ payload: { html, before: key(2), end: false } });
  h.settle();
  h.win.wsResidencyLedger.configure({ cacheBytes: 1 });
  assert.equal(h.cache.bytes(), 0, "ledger pressure drops string data instead of retaining detached DOM");
  h.win.wsResidencyLedger.configure({ cacheBytes: 8 * 1024 * 1024 });
  h.ctx.histEnd = true;
  h.move(600);
  for (let i = 0; i < 12; i++) await Promise.resolve();
  h.settle();
  assert.match(h.requests[0], /before=e0004$/);
  assert.equal(h.row(3).hasAttribute("data-convo-spacer"), false);
  assert.equal(h.row(3).outerHTML, html);
  assert.equal(h.ctx.histEnd, true, "recovery must not change the older pagination cursor/end");
});

test("reset clears byte caches, item counts, leases and stale scheduled work", () => {
  const h = fixture();
  h.doc.activeElement = h.row(1);
  h.settle();
  h.ctx.queueConvoResidency();
  h.reset();
  h.settle();
  assert.equal(h.cache.bytes(), 0);
  assert.equal(h.win.wsResidencyLedger.snapshot().connectedNodes.conversation, 0);
  assert.equal(h.win.wsResidencyLedger.snapshot().protectedResidency.leases.length, 0);
});

test("hidden rows preserve their absence from flex spacing when evicted", () => {
  const h = fixture();
  h.row(1).hidden = true;
  h.settle();
  assert.equal(h.row(1).hasAttribute("data-convo-spacer"), true);
  assert.equal(h.row(1).getAttribute("data-count"), "4");
  assert.equal(h.row(1).hidden, false, "a range with a shown row takes flex space");
  assert.equal(h.row(1).getAttribute("data-height"), "600", "only the three shown rows contribute height");
  const only = h.ctx.convoSpacerMake(h.box, [{ k: "x1", at: "", s: 0, v: 0 }, { k: "x2", at: "", s: 0, v: 0 }], 10);
  assert.equal(only.hidden, true, "a range of only hidden rows stays out of flex spacing");
  assert.equal(only.getAttribute("data-height"), "0");
  const gapped = h.ctx.convoSpacerMake(h.box, [{ k: "y1", at: "", s: 50, v: 1 }, { k: "y2", at: "", s: 0, v: 0 }, { k: "y3", at: "", s: 70, v: 1 }], 10);
  assert.equal(gapped.getAttribute("data-height"), "130", "inner flex gaps between shown rows are preserved");
});

test("a selection range protects intermediate rows, beyond its endpoint rows", () => {
  const h = fixture({ cap: 1, top: 1800 });
  h.select({
    isCollapsed: false, anchorNode: h.row(1), focusNode: h.row(3), rangeCount: 1,
    getRangeAt: () => ({ intersectsNode: node => [h.row(1), h.row(2), h.row(3)].includes(node) })
  });
  h.settle();
  for (const i of [1, 2, 3]) assert.equal(h.row(i).hasAttribute("data-convo-spacer"), false);
  const leases = h.win.wsResidencyLedger.snapshot().protectedResidency.leases;
  assert.equal(leases.filter(l => l.reason === "selection").length, 3);
});

const bottom = n => n * 200 - 400;

test("thousands of evicted rows collapse into O(1) range spacers and never exhaust connected nodes", () => {
  const h = fixture({ count: 3000, cap: 150, top: bottom(3000) });
  // Per-row spacers would need 750 + 2850 nodes; ranges keep 751 under this ceiling.
  h.win.wsResidencyLedger.configure({ connectedNodes: 1000 });
  h.settle();
  assert.equal(h.mounted().length, 150);
  assert.equal(h.spacers().length, 1);
  assert.equal(h.spacers()[0].getAttribute("data-count"), "2850");
  assert.equal(h.spacers()[0].style.height, 2850 * 200 + "px", "exact total placeholder height");
  for (const top of [bottom(3000) / 2, 0, bottom(3000)]) {
    h.move(top);
    assert.equal(h.mounted().length, 150);
    // Spacers separate mounted runs: a jump leaves at most one more, never one per row.
    assert.ok(h.spacers().length <= 3, "spacers stay bounded at " + top);
    const ledger = h.win.wsResidencyLedger;
    assert.equal(ledger.snapshot().connectedNodes.conversation, h.box.children.reduce((n, row) => n + ledger.countDomNodes(row), 0));
    assert.equal(ledger.canAutoExpand("conversation"), true);
    assert.equal(h.manual(), undefined);
    if (top === 0) assert.equal(h.row(1).outerHTML.includes("exact 1"), true, "scrolling back hydrates the oldest rows");
  }
});

test("per-pass geometry and protection checks are independent of evicted history size", () => {
  const measure = count => {
    const h = fixture({ count, cap: 150, top: bottom(count) });
    h.settle();
    let checks = 0;
    const protect = h.ctx.convoEntryProtection;
    h.ctx.convoEntryProtection = (...args) => { checks++; return protect(...args); };
    h.stats.rects = 0;
    h.fire("input", h.row(count - 1));
    h.move(bottom(count) - 30);
    return { rects: h.stats.rects, checks };
  };
  const small = measure(300), large = measure(3000);
  assert.deepEqual(large, small);
  assert.ok(small.rects <= 8, "pane, spacers and edge rows only: " + small.rects);
  assert.ok(small.checks <= 2, "only the event's row is rechecked: " + small.checks);
});

test("unrelated document input, focus and selection events queue no residency work", () => {
  const h = fixture({ count: 300, cap: 150, top: bottom(300) });
  h.settle();
  h.stats.rects = 0;
  const outside = h.parseRows('<input type="text">')[0];
  for (const type of ["focusin", "focusout", "input", "change", "compositionstart", "compositionend"]) h.fire(type, outside);
  h.select({ isCollapsed: false, anchorNode: outside, focusNode: outside, rangeCount: 0 });
  h.fire("selectionchange");
  assert.equal(h.pending(), 0);
  assert.equal(h.stats.rects, 0);
});

test("merged rows replace or split range spacers in key order", () => {
  const h = fixture();
  h.settle();
  const merged = h.parseRows('<div><div class="msg" data-entry="e0002" data-height="200"><span>new 2</span></div>' +
    '<div class="msg" data-entry="e00025" data-height="200"><span>between</span></div></div>')[0];
  h.ctx.mergeEntries(h.box, merged, null);
  const order = h.box.children.map(n => (n.hasAttribute("data-convo-spacer") ? "s:" : "") + n.getAttribute("data-entry"));
  assert.deepEqual(order.slice(0, 4), ["s:" + key(1), key(2), "e00025", "s:" + key(3)]);
  assert.equal(h.row(2).outerHTML.includes("new 2"), true);
  assert.equal(h.row(1).style.height, "200px");
  assert.equal(h.row(3).style.height, "200px");
  h.settle();
});

test("a hidden row at the bottom edge leaves with its laid-out neighbour instead of halting bottom eviction", () => {
  const h = fixture();
  h.row(12).hidden = true; h.row(10).hidden = true;
  h.settle();
  assert.equal(h.mounted().length, 4);
  assert.deepEqual(h.mounted(), [4, 5, 6, 7].map(key));
  const sp = h.row(12);
  assert.equal(sp.hasAttribute("data-convo-spacer"), true);
  assert.equal(h.row(8), sp, "the hidden rows join the bottom range");
  assert.equal(sp.getAttribute("data-height"), "600", "only the three shown rows contribute height");
});

test("the top walk passes hidden rows as companions of the next laid-out row and anchors on a laid-out row", () => {
  const h = fixture({ count: 30, cap: 30, top: 2000 });
  h.settle();
  for (const i of [1, 2, 5, 11]) h.row(i).hidden = true;
  const pass = { anchor: null }, out = [];
  const next = h.ctx.convoEdge(h.box, h.pane.getBoundingClientRect(), new Map(), true, pass);
  for (let r = next(); r; r = next()) out.push([r.k, Array.from(r.hid, x => x.k)]);
  // Hidden rows take no space: row 15 is the first laid out at the pane's top.
  assert.deepEqual(out, [[key(3), [key(1), key(2)]], [key(4), []], [key(6), [key(5)]], [key(7), []], [key(8), []],
    [key(9), []], [key(10), []], [key(12), [key(11)]], [key(13), []], [key(14), []]]);
  assert.equal(pass.anchor.node, h.row(15), "the anchor is a laid-out row");
});

test("an off-screen spacer of hidden rows is placed beside its neighbour: no restore churn", () => {
  const h = fixture();
  h.settle();
  const hidden = h.ctx.convoSpacerMake(h.box, [{ k: "e0013", at: "", s: 0, m: 0, v: 0 }, { k: "e0014", at: "", s: 0, m: 0, v: 0 }], 0);
  h.box.appendChild(hidden);
  assert.equal(hidden.hidden, true);
  // Room for two restores: the nearest cached rows come back, not the hidden range.
  h.win.wsResidencyLedger.configure({ convoEntries: 6 });
  h.move(h.top() + 10);
  assert.equal(hidden.parentNode, h.box, "never restored from its zero rect at y=0");
  assert.deepEqual(h.requests, [], "no cold history fetch for it");
  assert.deepEqual(h.mounted(), [3, 4, 5, 6, 7, 8].map(key));
  // Beside an in-view row the same spacer is placed at that row's edge.
  h.box.insertBefore(hidden, h.row(6));
  const cursors = h.ctx.convoCursors(h.pane.getBoundingClientRect()).filter(c => c.sp === hidden);
  assert.equal(cursors.length, 1);
  assert.equal(cursors[0].dt, h.row(5).getBoundingClientRect().bottom);
});

test("a selection that starts outside the box and ends inside protects every row up to its end", () => {
  const h = fixture({ cap: 1, top: 1800 });
  const header = h.parseRows('<div class="hdr">header</div>')[0];
  h.select({
    isCollapsed: false, anchorNode: header, focusNode: h.row(3), rangeCount: 1,
    getRangeAt: () => ({ startContainer: header, endContainer: h.row(3), intersectsNode: node => node === h.box || [h.row(1), h.row(2), h.row(3)].includes(node) })
  });
  h.settle();
  for (const i of [1, 2, 3]) assert.equal(h.row(i).hasAttribute("data-convo-spacer"), false, "row " + i + " stays mounted");
  const leases = h.win.wsResidencyLedger.snapshot().protectedResidency.leases;
  assert.equal(leases.filter(l => l.reason === "selection").length, 3);
});

test("a selection crossing the box from outside queues a pass; one wholly outside does not", () => {
  const h = fixture({ count: 300, cap: 150, top: bottom(300) });
  h.settle();
  const outside = h.parseRows('<div class="hdr">header</div>')[0], after = h.parseRows('<div class="live">live</div>')[0];
  h.select({ isCollapsed: false, anchorNode: outside, focusNode: after, rangeCount: 1,
    getRangeAt: () => ({ startContainer: outside, endContainer: after, intersectsNode: node => node === h.box }) });
  h.fire("selectionchange");
  assert.ok(h.pending() > 0, "a range spanning the box is the box's selection");
  h.settle();
  h.select({ isCollapsed: false, anchorNode: outside, focusNode: outside, rangeCount: 1,
    getRangeAt: () => ({ startContainer: outside, endContainer: outside, intersectsNode: () => false }) });
  h.fire("selectionchange");
  h.settle();
  h.select({ isCollapsed: true });
  h.fire("selectionchange");
  h.settle();
  h.fire("selectionchange");
  assert.equal(h.pending(), 0);
});
