const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const asset = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");

// companionOverlaySelector is a local of startCompanionRelay; evaluate its
// declaration line alone so the test reads the shipped value, not a copy.
function overlaySelector() {
  const line = asset("dashboard-companion-relay.js").split("\n").find(l => l.includes("var companionOverlaySelector ="));
  assert.ok(line, "companionOverlaySelector declaration exists");
  const ctx = vm.createContext({});
  vm.runInContext(line.trim() + "\nthis.out = companionOverlaySelector;", ctx);
  return ctx.out;
}

const EXPECTED = ["ws-companion-hit", "ws-companion-dock", "ws-companion-resize", "ws-companion-crown-resize", "ws-companion-gear", "ws-companion-menu"];

test("companionOverlaySelector lists exactly the stage overlay classes, each created by the stage", () => {
  const parts = overlaySelector().split(",").map(s => s.trim());
  assert.deepEqual(parts, EXPECTED.map(c => "." + c));
  const stage = asset("dashboard-companion-stage.js");
  for (const cls of EXPECTED) assert.ok(stage.includes(cls), cls + " is created by dashboard-companion-stage.js");
});

// FakeNode is a minimal DOM: parent links, classes, attributes, geometry, and
// listeners that bubble to the document. Its matches() evaluates only the
// compound selectors the relay ships (#id, .class, [attr], comma lists) and
// throws on anything else, so an unsupported selector fails instead of
// quietly never matching.
const SELECTOR_TOKEN = /#[\w-]+|\.[\w-]+|\[[\w-]+\]/g;

class FakeNode {
  constructor(tag, parent, { id = "", classes = [], attrs = [], box = null } = {}) {
    this.tagName = tag;
    this.parent = parent;
    this.id = id;
    this.classes = new Set(classes);
    this.attrs = new Set(attrs);
    this.box = box;
    this.listeners = new Map();
    this.classList = { contains: c => this.classes.has(c) };
  }

  matches(selector) {
    return selector.split(",").some(part => {
      const compound = part.trim();
      const tokens = compound.match(SELECTOR_TOKEN) || [];
      if (!tokens.length || tokens.join("") !== compound) throw new Error("FakeNode cannot evaluate selector " + JSON.stringify(compound));
      return tokens.every(t => t[0] === "#" ? this.id === t.slice(1) : t[0] === "." ? this.classes.has(t.slice(1)) : this.attrs.has(t.slice(1, -1)));
    });
  }

  closest(selector) {
    for (let n = this; n; n = n.parent) if (n.matches(selector)) return n;
    return null;
  }

  getBoundingClientRect() {
    const b = this.box || { left: 0, top: 0, width: 0, height: 0 };
    return { left: b.left, top: b.top, width: b.width, height: b.height, right: b.left + b.width, bottom: b.top + b.height };
  }

  addEventListener(type, fn, opts) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push({ fn, opts });
  }
}

// dispatch walks from the target toward the document, honoring abort signals
// (the relay detaches its listeners by aborting one AbortController).
function dispatch(target, type, init = {}) {
  const event = { type, target, relatedTarget: null, clientX: NaN, clientY: NaN, ...init };
  for (let node = target; node; node = node.parent) {
    for (const { fn, opts } of node.listeners.get(type) || []) {
      if (opts?.signal?.aborted) continue;
      fn(event);
    }
    if (event.bubbles === false) break;
  }
  return event;
}

// relayHarness runs the shipped startCompanionRelay in a vm context on a small
// page: a main board, a right column with a card, a drawer, and a companion
// overlay with a dock. framed puts the relay in an iframe whose parent page
// reports the overlay under the pointer or a data-hover marker.
function relayHarness({ framed = false, sessionId = "" } = {}) {
  const doc = new FakeNode("#document", null);
  const html = new FakeNode("html", doc), body = new FakeNode("body", html);
  doc.documentElement = html;
  doc.body = body;
  doc.querySelector = () => null;
  const page = { html, body };
  page.board = new FakeNode("main", body, { id: "r-board", box: { left: 0, top: 0, width: 680, height: 800 } });
  page.rightCol = new FakeNode("aside", body, { id: "bgal", classes: ["bgal"], box: { left: 700, top: 0, width: 300, height: 800 } });
  page.card = new FakeNode("div", page.rightCol, { classes: ["card"], box: { left: 710, top: 10, width: 280, height: 100 } });
  page.drawer = new FakeNode("section", body, { id: "drawer", classes: ["drawer"], box: { left: 700, top: 0, width: 300, height: 800 } });
  page.drawerItem = new FakeNode("div", page.drawer, { classes: ["item"], box: { left: 710, top: 20, width: 280, height: 40 } });
  page.hit = new FakeNode("div", body, { classes: ["ws-companion-hit"], box: { left: 400, top: 300, width: 200, height: 200 } });
  page.dock = new FakeNode("div", page.hit, { classes: ["ws-companion-dock"], box: { left: 420, top: 320, width: 40, height: 40 } });
  const byId = { "r-board": page.board, bgal: page.rightCol, drawer: page.drawer };

  const parentState = { hover: false, hit: null, point: null };
  const parentDoc = {
    querySelector: sel => (parentState.hover && sel === '.ws-companion[data-hover="1"]' ? {} : null),
    elementFromPoint: (x, y) => { parentState.point = [x, y]; return parentState.hit; }
  };
  const win = { WsShell: { companionContext: () => ({ landmarks: {} }) }, addEventListener() {}, frameElement: null };
  win.parent = framed ? { document: parentDoc } : win;
  if (framed) win.frameElement = { getBoundingClientRect: () => ({ left: 100, top: 50 }) };

  const posts = [], timers = new Map(), state = { rightCol: undefined };
  let now = 10000, timerId = 0;
  const ctx = vm.createContext({
    window: win, doc, $: id => byId[id] || null,
    rid: sessionId, companionStreamReady: true, lead: {}, boardLatest: null, TL_ASK: "ask", boardQ: () => [], q: () => [],
    region: () => null, hudReadData: () => ({ roots: [], completed: 0 }), entriesBox: () => null,
    pageHidden: () => false, showRegions() {},
    shPost(kind, payload) { state.rightCol = payload.rightColActive; posts.push(payload); },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    AbortController, performance: { now: () => now }, innerWidth: 1280, innerHeight: 900,
    setTimeout(fn) { timers.set(++timerId, fn); return timerId; },
    clearTimeout(id) { timers.delete(id); }
  });
  vm.runInContext(asset("dashboard-companion-relay.js") + "\nthis.relay = startCompanionRelay();", ctx, { filename: "dashboard-companion-relay.js" });
  // Run queued work until quiet; publish() re-arms its own timer when state changes.
  const flush = () => {
    for (let i = 0; i < 8 && timers.size; i++) {
      const work = [...timers.values()];
      timers.clear();
      work.forEach(fn => fn());
    }
  };
  flush();
  return { page, parentState, posts, flush, relay: ctx.relay, rightCol: () => state.rightCol, dispatch };
}

test("board observation resolves its transport input once in the scheduled scan", () => {
  const w = relayHarness({ sessionId: "session" });
  let builds = 0;
  w.relay.board("raw transport markup", () => {
    builds++;
    return { before: [], order: [], topics: {}, after: [] };
  });
  assert.equal(builds, 0, "receiving a board does not resolve it eagerly");
  w.flush();
  assert.equal(builds, 1);
  w.flush();
  assert.equal(builds, 1, "subsequent notification scans reuse the resolved input");
});

test("pointer over the right column raises hover; overlay pointers leave the hover state alone", () => {
  const h = relayHarness();
  h.dispatch(h.page.card, "pointermove");
  h.flush();
  assert.equal(h.rightCol(), true);
  const posted = h.posts.length;
  // The dock sits under the overlay, which is not the right column. A
  // non-suppressed move would clear hover and post.
  h.dispatch(h.page.dock, "pointermove");
  h.flush();
  assert.equal(h.posts.length, posted, "overlay pointer posts nothing");
  assert.equal(h.rightCol(), true, "overlay pointer keeps hover");
  h.dispatch(h.page.board, "pointermove");
  h.flush();
  assert.equal(h.rightCol(), false, "plain page clears hover");
  h.relay.dispose();
});

test("each shipped overlay class suppresses hover for pointerover and pointermove, and the drawer counts only while open", () => {
  const h = relayHarness();
  for (const cls of overlaySelector().split(",").map(s => s.trim().slice(1))) {
    h.dispatch(h.page.card, "pointermove");
    h.flush();
    assert.equal(h.rightCol(), true, cls + " setup");
    const overlay = new FakeNode("div", h.page.body, { classes: [cls] });
    h.dispatch(overlay, "pointerover");
    h.flush();
    assert.equal(h.rightCol(), true, cls + " keeps hover on pointerover");
    h.dispatch(overlay, "pointermove");
    h.flush();
    assert.equal(h.rightCol(), true, cls + " keeps hover on pointermove");
  }
  h.dispatch(h.page.board, "pointerover");
  h.flush();
  assert.equal(h.rightCol(), false, "pointerover on the plain page clears hover");
  h.dispatch(h.page.drawerItem, "pointermove");
  h.flush();
  assert.equal(h.rightCol(), false, "closed drawer is not the right column");
  h.page.drawer.classes.add("open");
  h.dispatch(h.page.drawerItem, "pointermove");
  h.flush();
  assert.equal(h.rightCol(), true, "open drawer is the right column");
  h.relay.dispose();
});

test("leaving the page clears hover unless the companion is under the pointer in the parent page", () => {
  const h = relayHarness({ framed: true });
  h.dispatch(h.page.card, "pointermove");
  h.flush();
  assert.equal(h.rightCol(), true);
  // The frame sits at (100, 50) in the parent viewport (see relayHarness), so a
  // frame-local leave at (30, 40) is probed in the parent at (130, 90).
  const leave = { bubbles: false, clientX: 30, clientY: 40 };
  // The parent's overlay element is under the pointer: the frame's leave is ignored.
  h.parentState.hit = h.page.dock;
  h.parentState.point = null;
  h.dispatch(h.page.html, "pointerleave", leave);
  h.flush();
  assert.deepEqual(h.parentState.point, [130, 90], "elementFromPoint receives the frame-rect-translated leave point");
  assert.equal(h.rightCol(), true, "overlay under the pointer keeps hover");
  // The parent's own data-hover marker also suppresses the clear, before any hit test.
  h.parentState.hit = h.page.board;
  h.parentState.hover = true;
  h.parentState.point = null;
  h.dispatch(h.page.html, "pointerleave", leave);
  h.flush();
  assert.equal(h.parentState.point, null, "data-hover marker short-circuits the hit test");
  assert.equal(h.rightCol(), true, "data-hover marker keeps hover");
  // Neither marker present: the leave probes the same translated point and clears hover.
  h.parentState.hover = false;
  h.parentState.point = null;
  h.dispatch(h.page.html, "pointerleave", leave);
  h.flush();
  assert.deepEqual(h.parentState.point, [130, 90], "the miss probes the same translated point");
  assert.equal(h.rightCol(), false, "a leave with nothing companion-shaped clears hover");
  h.relay.dispose();
});

test("focus inside the right column keeps it active until focus moves out", () => {
  const h = relayHarness();
  h.dispatch(h.page.card, "focusin");
  h.flush();
  assert.equal(h.rightCol(), true);
  h.dispatch(h.page.card, "focusout", { relatedTarget: h.page.board });
  h.flush();
  assert.equal(h.rightCol(), false);
  h.relay.dispose();
});

test("dispose detaches the pointer and focus handlers", () => {
  const h = relayHarness();
  h.relay.dispose();
  const posted = h.posts.length;
  h.dispatch(h.page.card, "pointermove");
  h.dispatch(h.page.card, "focusin");
  h.flush();
  assert.equal(h.posts.length, posted, "no post after dispose");
  assert.equal(h.rightCol(), false);
});
