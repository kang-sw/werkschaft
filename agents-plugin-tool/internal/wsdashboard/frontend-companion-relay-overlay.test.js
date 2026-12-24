const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const asset = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");

// companionOverlaySelector is a local of startCompanionRelay; evaluate its
// declaration line alone so the test reads the shipped value, not a copy.
function overlaySelector() {
  const line = readAssetSource("wsdashboard", "dashboard-companion-relay.js").split("\n").find(l => l.includes("var companionOverlaySelector ="));
  assert.ok(line, "companionOverlaySelector declaration exists");
  const ctx = vm.createContext({});
  vm.runInContext(line.trim() + "\nthis.out = companionOverlaySelector;", ctx);
  return ctx.out;
}

const EXPECTED = ["ws-companion-hit", "ws-companion-dock", "ws-companion-resize", "ws-companion-crown-resize", "ws-companion-gear", "ws-companion-menu"];

test("companionOverlaySelector lists exactly the stage overlay classes, each created by the stage", () => {
  const parts = overlaySelector().split(",").map(s => s.trim());
  assert.deepEqual(parts, EXPECTED.map(c => "." + c));
  const stage = readAssetSource("wsdashboard", "dashboard-companion-stage.js");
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

  removeEventListener(type, fn) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter(item => item.fn !== fn));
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
function relayHarness({ framed = false, sessionId = "", hidden = false, compactOnly = false } = {}) {
  const doc = new FakeNode("#document", null);
  doc.hidden = hidden;
  doc.visibilityState = hidden ? "hidden" : "visible";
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

  const parentState = { hover: false, hit: null, point: null, sessions: [] };
  const parentDoc = {
    querySelector: sel => (parentState.hover && sel === '.ws-companion[data-hover="1"]' ? {} : null),
    elementFromPoint: (x, y) => { parentState.point = [x, y]; return parentState.hit; }
  };
  const win = new FakeNode("window", null);
  Object.assign(win, { document: doc, WsShell: { companionContext: () => ({ landmarks: {} }) }, frameElement: null });
  win.parent = framed ? { document: parentDoc, WsCompanion: { onSessionSwitch: id => parentState.sessions.push(id) } } : win;
  if (framed) win.frameElement = { getBoundingClientRect: () => ({ left: 100, top: 50 }) };

  const posts = [], compactPosts = [], timers = new Map(), microtasks = [], frames = new Map(), mutations = [], resizes = [];
  // scans counts the relay's document queries (q, boardQ, querySelector).
  const state = { rightCol: undefined, hidden, serializations: 0, collects: 0, reads: 0, scans: 0, phase: "idle", asks: [], noteText: "", hud: { roots: [], completed: 0 }, hudFound: false, entries: [] };
  if (sessionId) doc.querySelector = sel => { state.scans++; return sel.includes(".clive") ? { dataset: { phase: state.phase } } : null; };
  let now = 10000, timerId = 0;
  const ctx = vm.createContext({
    window: win, doc, $: id => byId[id] || null,
    rid: sessionId, companionStreamReady: true, lead: {}, boardLatest: null, TL_ASK: "ask",
    boardQ: () => { state.scans++; return state.asks.map(id => ({ getAttribute: k => k === "data-id" ? id : null, id: "item-" + id })); },
    q: () => { state.scans++; return []; },
    region: name => name === "tree" && state.hudFound ? {} : null, hudReadData: () => state.hud, entriesBox: () => ({ children: state.entries }),
    pageHidden: () => state.hidden, showRegions() {},
    shPost(kind, payload) {
      if (kind === "companion-input") { compactPosts.push(payload); return; }
      state.rightCol = payload.rightColActive;
      posts.push(payload);
    },
    MutationObserver: class { constructor(fn) { this.fn = fn; mutations.push(this); } observe() {} disconnect() {} },
    ResizeObserver: class { constructor(fn) { this.fn = fn; resizes.push(this); } observe() {} disconnect() {} },
    AbortController, performance: { now: () => now }, Date: { now: () => 1796544000000 + (now - 10000) },
    innerWidth: 1280, innerHeight: 900,
    setTimeout(fn, delay = 0) {
      const id = ++timerId;
      timers.set(id, { id, fn, runAt: now + Math.max(0, Number(delay) || 0) });
      return id;
    },
    clearTimeout(id) { timers.delete(id); }
  });
  win.WsShell.companionContext = () => {
    state.collects++;
    return { landmarks: {}, noteText: state.noteText };
  };
  win.performance = ctx.performance;
  win.getComputedStyle = () => ({ visibility: "visible" });
  win.requestAnimationFrame = fn => { frames.set(++timerId, fn); return timerId; };
  win.cancelAnimationFrame = id => frames.delete(id);
  win.setTimeout = ctx.setTimeout;
  win.clearTimeout = ctx.clearTimeout;
  ctx.queueMicrotask = fn => microtasks.push(fn);
  ctx.JSON = { stringify(value) { state.serializations++; return JSON.stringify(value); } };
  for (const node of Object.values(page)) {
    const measure = node.getBoundingClientRect.bind(node);
    node.getBoundingClientRect = () => {
      assert.equal(win.wsLayoutScheduler.phase(), "read", "geometry reads run in the shared read phase");
      state.reads++;
      return measure();
    };
  }
  vm.runInContext(fs.readFileSync(path.join(__dirname, "../wswhiteboard/assets/layout-phase.js"), "utf8") +
    fs.readFileSync(path.join(__dirname, "../wswhiteboard/assets/activity-lease.js"), "utf8"), ctx);
  const boot = compactOnly
    ? "this.relay = startCompactInputRelay();"
    : "this.relay = startCompanionRelay();";
  vm.runInContext(readAssetSource("wsdashboard", "dashboard-companion-relay.js") + "\n" + boot, ctx, { filename: "dashboard-companion-relay.js" });
  // Drain microtasks and the real scheduler, without advancing typing cooldowns.
  const flush = () => {
    for (let i = 0; i < 8 && (microtasks.length || frames.size); i++) {
      while (microtasks.length) microtasks.shift()();
      const work = [...frames.values()];
      frames.clear();
      work.forEach(fn => fn(now));
    }
  };
  const advanceBy = ms => {
    const target = now + ms;
    while (true) {
      let next = null;
      for (const entry of timers.values()) {
        if (entry.runAt <= target && (!next || entry.runAt < next.runAt || (entry.runAt === next.runAt && entry.id < next.id))) {
          next = entry;
        }
      }
      if (!next) break;
      timers.delete(next.id);
      now = Math.max(now, next.runAt);
      next.fn();
    }
    now = target;
  };
  flush();
  return { page, doc, win, state, frames, timers, mutations, resizes, parentState, posts, compactPosts, flush, advanceBy, relay: ctx.relay, rightCol: () => state.rightCol, dispatch };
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
  w.advanceBy(250);
  assert.equal(builds, 1);
  w.flush();
  assert.equal(builds, 1, "subsequent notification scans reuse the resolved input");
  w.relay.dispose();
});

test("pure scrolling skips semantic serialization and unchanged context posts", () => {
  const h = relayHarness({ sessionId: "session" });
  h.posts.length = 0;
  h.state.serializations = 0;
  for (let i = 0; i < 30; i++) {
    h.dispatch(h.page.board, "scroll");
    h.flush();
  }
  assert.equal(h.state.serializations, 0, "scroll does no full or semantic serialization");
  assert.equal(h.posts.length, 0, "unchanged geometry posts no snapshots");
  h.relay.dispose();
});

test("geometry changes coalesce to one read-phase snapshot without semantic rescans", () => {
  const h = relayHarness();
  h.posts.length = 0;
  h.state.serializations = 0;
  h.state.reads = 0;
  h.page.rightCol.box.width = 320;
  for (let i = 0; i < 20; i++) {
    h.dispatch(h.page.board, "scroll");
    h.resizes[0].fn();
  }
  assert.equal(h.posts.length, 0, "geometry waits for the shared read phase");
  h.flush();
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].landmarks["right-col"].width, 320);
  assert.equal(h.state.reads, 1);
  assert.equal(h.state.serializations, 0);
  h.relay.dispose();
});

test("hidden geometry lease is quiescent, input edges arrive immediately and DOM transitions are held; wake refreshes once", () => {
  const h = relayHarness({ sessionId: "session" });
  h.posts.length = 0;
  h.dispatch(h.page.board, "scroll");
  assert.equal(h.frames.size, 1, "a geometry refresh is pending before hide");
  h.state.hidden = true;
  h.doc.hidden = true;
  h.doc.visibilityState = "hidden";
  h.dispatch(h.doc, "visibilitychange");
  const snapshot = h.win.wsActivityLease.snapshot().owners["companion-relay"];
  for (const key of ["raf", "timers", "observers", "listeners", "activeLeases"]) assert.equal(snapshot[key], 0, key);
  assert.equal(h.frames.size, 0, "hide cancels the scheduler callback");
  h.state.reads = 0;
  for (let i = 0; i < 20; i++) h.dispatch(h.page.board, "scroll");
  assert.equal(h.frames.size, 0);
  assert.equal(h.state.reads, 0);

  // O(1) input edges still post promptly while hidden.
  h.dispatch(h.doc, "ws-companion-voice", { detail: { active: true, stage: "recording", source: "browser", surface: "main-composer" } });
  assert.ok(h.posts.at(-1).events.some(e => e.kind === "user:voice_activity"));
  const text = new FakeNode("textarea", h.page.board);
  h.dispatch(text, "compositionstart");
  assert.ok(h.posts.at(-1).events.some(e => e.kind === "user:typing_activity"));

  // DOM-derived transitions are held without scanning, timers or frames.
  const held = h.posts.length;
  h.state.scans = h.state.collects = 0;
  h.state.phase = "permission";
  for (let i = 0; i < 5; i++) h.mutations[0].fn();
  assert.equal(h.posts.length, held, "hidden mutations post nothing");
  assert.equal(h.state.scans, 0, "hidden mutations scan no DOM");
  assert.equal(h.state.collects, 0);
  assert.equal(h.timers.size, 0, "hidden mutations arm no timer");
  assert.equal(h.frames.size, 0);
  const beforeWake = h.posts.flatMap(p => p.events).map(e => e.token);
  const count = h.posts.length;
  h.page.rightCol.box.width = 360;
  h.state.hidden = h.doc.hidden = false;
  h.doc.visibilityState = "visible";
  h.dispatch(h.doc, "visibilitychange");
  h.dispatch(h.doc, "ws-page-visibility");
  h.flush();
  assert.equal(h.state.reads, 1, "wake reads geometry once");
  assert.ok(h.state.collects >= 1 && h.state.collects <= 2, "wake scans once per wake signal, not per held mutation");
  const woke = h.posts.slice(count);
  assert.equal(woke.filter(p => p.events.length).length, 1, "wake delivers the held transition once");
  assert.ok(woke.some(p => p.events.some(e => e.kind === "ask.open")), "held ask is delivered on wake");
  assert.equal(woke.at(-1).landmarks["right-col"].width, 360);
  const tokens = h.posts.flatMap(p => p.events).map(e => e.token);
  assert.deepEqual(tokens.slice(0, beforeWake.length), beforeWake, "no semantic edge is replayed or lost");
  assert.equal(new Set(tokens).size, tokens.length, "no semantic edge is replayed");
  h.relay.dispose();
  assert.equal(h.frames.size, 0);
  assert.equal(h.win.wsActivityLease.snapshot().totals.leases, 0);
});

test("semantic transitions overtake pending scroll geometry", () => {
  const h = relayHarness({ sessionId: "session" });
  h.posts.length = 0;
  h.dispatch(h.page.board, "scroll");
  h.state.phase = "tool";
  h.mutations[0].fn();
  assert.equal(h.posts.length, 0, "a DOM-derived transition waits for the coalesced flush");
  h.advanceBy(250);
  assert.equal(h.frames.size, 1, "the scroll frame is still pending");
  assert.equal(h.posts.length, 1, "semantic update arrives before the frame is drained");
  assert.ok(h.posts[0].events.some(e => e.kind === "session.tool"));
  h.flush();
  assert.equal(h.posts.length, 1, "unchanged scroll geometry adds no post");
  h.relay.dispose();
});

test("a session switch in an initially hidden frame is delivered without geometry", () => {
  const h = relayHarness({ sessionId: "new-session", framed: true, hidden: true });
  assert.deepEqual(h.parentState.sessions, ["new-session"]);
  assert.equal(h.posts[0].sessionId, "new-session");
  assert.equal(h.state.reads, 0);
  assert.equal(h.frames.size, 0);
  h.relay.dispose();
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

test("full relay posts typing-active flip immediately and coalesces keystrokes within 250ms", () => {
  const h = relayHarness({ sessionId: "session" });
  h.posts.length = 0;
  h.state.collects = 0;
  h.state.serializations = 0;
  const composer = new FakeNode("textarea", h.page.board, { id: "ctext" });
  composer.value = "a";

  // First keystroke flips typing.active false -> true: immediate semantic edge.
  h.dispatch(composer, "input");
  assert.equal(h.posts.length, 1, "typing-active flip posts promptly");
  assert.equal(h.posts[0].input.typing.active, true);
  assert.equal(h.state.collects, 1);
  assert.equal(h.state.serializations, 1);

  // N subsequent keystrokes in one tick and across <250ms coalesce to 1 trailing flush.
  for (let i = 0; i < 10; i++) {
    composer.value += "x";
    h.dispatch(composer, "input");
  }
  h.advanceBy(100);
  for (let i = 0; i < 10; i++) {
    composer.value += "y";
    h.dispatch(composer, "input");
  }
  h.advanceBy(149);
  assert.equal(h.posts.length, 1, "keystrokes <250ms do not post early");
  assert.equal(h.state.collects, 1);
  assert.equal(h.state.serializations, 1);

  h.advanceBy(1);
  assert.equal(h.posts.length, 2, "at most 1 immediate edge + 1 trailing post within 250ms");
  assert.equal(h.state.collects, 2);
  assert.equal(h.state.serializations, 2);
  h.relay.dispose();
});

test("compact relay posts typing-active flip immediately, coalesces keystrokes within 250ms, and clears timer on dispose", () => {
  const h = relayHarness({ sessionId: "session", compactOnly: true });
  const composer = new FakeNode("textarea", h.page.board, { id: "ctext" });
  composer.value = "a";
  h.state.serializations = 0;

  h.dispatch(composer, "input");
  assert.equal(h.compactPosts.length, 1, "typing-active flip posts immediately");
  assert.equal(h.compactPosts[0].input.typing.active, true);
  assert.equal(h.state.serializations, 1);

  for (let i = 0; i < 8; i++) {
    composer.value += "z";
    h.dispatch(composer, "input");
  }
  h.advanceBy(100);
  for (let i = 0; i < 7; i++) {
    composer.value += "z";
    h.dispatch(composer, "input");
  }
  h.advanceBy(149);
  assert.equal(h.compactPosts.length, 1);
  assert.equal(h.state.serializations, 1);
  h.advanceBy(1);
  assert.equal(h.compactPosts.length, 2, "1 immediate edge + 1 trailing post");
  assert.equal(h.state.serializations, 2);

  // Dispose clears any pending trailing timer.
  composer.value += "w";
  h.dispatch(composer, "input");
  assert.ok(h.timers.size > 0);
  h.relay.dispose();
  assert.equal(h.timers.size, 0, "compact dispose clears trailing and cooldown timers");
  const count = h.compactPosts.length;
  h.advanceBy(1000);
  assert.equal(h.compactPosts.length, count, "no post fires after dispose");
});

test("streaming mutation batches coalesce to <= 1 trailing flush per 250ms while visible and do no work while hidden; wake delivers held asks", () => {
  const h = relayHarness({ sessionId: "session" });
  h.state.phase = "replying";
  h.mutations[0].fn();
  h.advanceBy(250);
  assert.equal(h.posts.at(-1).activity, "replying");
  h.posts.length = 0;
  h.state.collects = 0;
  h.state.serializations = 0;

  // N streaming batches in one tick and across <250ms coalesce to 1 trailing flush.
  for (let i = 0; i < 15; i++) {
    h.state.noteText = "chunk-" + i;
    h.mutations[0].fn();
  }
  h.advanceBy(120);
  for (let i = 15; i < 30; i++) {
    h.state.noteText = "chunk-" + i;
    h.mutations[0].fn();
  }
  h.advanceBy(129);
  assert.equal(h.posts.length, 0, "streaming batches within <250ms wait for trailing flush");
  assert.equal(h.state.collects, 0);
  assert.equal(h.state.serializations, 0);

  h.advanceBy(1);
  assert.equal(h.posts.length, 1, "bounded to 1 trailing post after 250ms");
  assert.equal(h.state.collects, 1);
  assert.equal(h.state.serializations, 1);

  // Hide document: hidden streaming does no recurring work and never wakes geometry.
  h.state.hidden = h.doc.hidden = true;
  h.doc.visibilityState = "hidden";
  h.dispatch(h.doc, "visibilitychange");
  h.posts.length = 0;
  h.state.collects = 0;
  h.state.serializations = 0;
  h.state.reads = 0;

  for (let i = 0; i < 20; i++) {
    h.state.noteText = "hidden-chunk-" + i;
    h.mutations[0].fn();
  }
  // An ask opening while hidden is held for wake, not dropped.
  h.state.asks = ["ask-urgent"];
  h.mutations[0].fn();
  h.advanceBy(1000);
  assert.equal(h.posts.length, 0, "hidden streaming posts nothing");
  assert.equal(h.state.collects, 0);
  assert.equal(h.state.serializations, 0);
  assert.equal(h.timers.size, 0);
  assert.equal(h.state.reads, 0);
  assert.equal(h.frames.size, 0);

  h.state.hidden = h.doc.hidden = false;
  h.doc.visibilityState = "visible";
  h.dispatch(h.doc, "visibilitychange");
  assert.equal(h.state.collects, 1, "wake flushes the held state once");
  const askPost = h.posts.find(p => p.events.some(e => e.kind === "ask.open"));
  assert.ok(askPost, "held ask is delivered on wake");
  assert.equal(askPost.openAskCount, 1);
  assert.equal(askPost.noteText, "hidden-chunk-19");

  h.relay.dispose();
});

test("mutation and keystroke bursts scan the DOM only in the trailing flush, and not at all while hidden", () => {
  const h = relayHarness({ sessionId: "session" });
  h.state.phase = "replying";
  h.mutations[0].fn();
  h.advanceBy(250);
  const composer = new FakeNode("textarea", h.page.board, { id: "ctext" });
  composer.value = "a";
  h.dispatch(composer, "input");
  h.advanceBy(1000);
  h.posts.length = 0;
  h.state.collects = 0;
  h.state.scans = 0;

  // 50 streaming mutation batches, keystrokes and change events in one window.
  for (let i = 0; i < 50; i++) {
    h.state.noteText = "chunk-" + i;
    h.mutations[0].fn();
    composer.value += "x";
    h.dispatch(composer, "input");
    h.dispatch(h.doc, "change");
  }
  assert.equal(h.state.scans, 0, "the burst itself performs no DOM scan");
  assert.equal(h.state.collects, 0);
  assert.equal(h.timers.size >= 1, true, "one trailing flush is armed");
  h.advanceBy(250);
  assert.equal(h.state.collects, 1, "the burst is scanned once in the trailing flush");
  const perFlush = h.state.scans;
  assert.ok(perFlush > 0, "the counter observes collect()'s DOM queries");
  assert.equal(h.posts.length, 1);
  assert.equal(h.posts[0].noteText, "chunk-49");
  // Let the typing cooldown settle so only mutations remain in the hidden phase.
  h.advanceBy(5000);
  assert.equal(h.timers.size, 0);

  // Hidden: the same burst scans nothing and arms nothing.
  h.state.hidden = h.doc.hidden = true;
  h.doc.visibilityState = "hidden";
  h.dispatch(h.doc, "visibilitychange");
  h.state.scans = h.state.collects = 0;
  h.posts.length = 0;
  for (let i = 0; i < 50; i++) {
    h.state.noteText = "hidden-" + i;
    h.mutations[0].fn();
    h.dispatch(h.doc, "change");
  }
  h.advanceBy(5000);
  assert.equal(h.state.scans, 0, "hidden mutations perform 0 DOM scans");
  assert.equal(h.state.collects, 0);
  assert.equal(h.posts.length, 0);
  assert.equal(h.timers.size, 0, "hidden mutations arm no timer");

  h.state.hidden = h.doc.hidden = false;
  h.doc.visibilityState = "visible";
  h.dispatch(h.doc, "visibilitychange");
  assert.equal(h.state.collects, 1, "wake flushes once");
  assert.equal(h.posts.at(-1).noteText, "hidden-49");
  h.relay.dispose();
});

test("full relay dispose clears the trailing semantic timer", () => {
  const h = relayHarness({ sessionId: "session" });
  h.posts.length = 0;
  h.state.collects = 0;
  h.state.noteText = "pending-chunk";
  h.mutations[0].fn();
  assert.equal(h.timers.size, 1, "trailing semantic timer is pending");
  h.relay.dispose();
  assert.equal(h.timers.size, 0, "dispose clears the trailing semantic timer");
  h.advanceBy(1000);
  assert.equal(h.posts.length, 0);
  assert.equal(h.state.collects, 0);
});

test("sessionInactive stays false when data-process-running=0 has an active compacting marker", () => {
  const h = relayHarness({ sessionId: "session" });
  let headStopped = true, compactingAttr = false, compactingBadge = false, history = false;
  h.doc.documentElement.dataset = { get mode() { return history ? "history" : "live"; } };
  h.doc.querySelector = sel => {
    h.state.scans++;
    if (sel.includes(".clive")) return { dataset: { phase: h.state.phase } };
    if (sel === '#r-head .ended-chip, #r-head .nolive, #r-head .tph-id[data-process-running="0"]') {
      return headStopped ? { getAttribute: k => k === "data-compacting" && compactingAttr ? "1" : "0" } : null;
    }
    if (sel === '#r-head .tph-id[data-compacting="1"], #r-head .phase.compacting') {
      return (compactingAttr || compactingBadge) ? {} : null;
    }
    return null;
  };
  const flushChange = () => {
    h.posts.length = 0;
    h.dispatch(h.doc, "change");
    h.advanceBy(250);
    return h.posts.at(-1).sessionInactive;
  };
  assert.equal(flushChange(), true, "stopped non-compacting session is inactive");
  compactingAttr = true;
  assert.equal(flushChange(), false, "data-compacting=1 keeps session active");
  compactingAttr = false;
  assert.equal(flushChange(), true, "clearing data-compacting restores inactive");
  compactingBadge = true;
  assert.equal(flushChange(), false, ".phase.compacting badge keeps session active");
  history = true;
  assert.equal(flushChange(), true, "history mode stays inactive even if compacting marker exists");
  h.relay.dispose();
});

test("subagent.done attribution uses the explicit turn start across a union wait", () => {
  const h = relayHarness({ sessionId: "session" });
  h.state.hudFound = true;
  h.posts.length = 0;
  const dones = () => h.posts.flatMap(p => p.events || []).filter(e => e.kind === "subagent.done");
  const collect = () => { h.mutations[0].fn(); h.advanceBy(250); h.flush(); };
  // activeSince (1000) is the shifted union clock; elapsedMs (4000) is the
  // settled part, so deriving a turn start from them would give 5000. The
  // explicit turnStartedAtMs values below (2000, then 6000 after the wait)
  // are the only attribution boundary the relay may use.
  const node = extra => ({ id: "child1", replyId: "child1", label: "Child", state: "thinking", activeSince: 1000, elapsedMs: 4000, ...extra });
  const report = (entry, ms) => ({
    dataset: { entry, childId: "child1" },
    matches: sel => sel.includes("child-report"),
    querySelector: sel => sel.includes("time") ? { dataset: { ms: String(ms) } } : null,
    hasAttribute: () => false,
  });
  h.state.hud = { roots: [node({ turnStartedAtMs: 2000 })], completed: 0 };
  collect();
  assert.equal(dones().length, 0, "first turn opens without a done");
  // The union wait: own turn cleared, display clock (activeSince) unchanged.
  h.state.hud = { roots: [node({ state: "holding" })], completed: 0 };
  collect();
  assert.equal(dones().length, 0, "holding wait is not a finish");
  // The resumed turn shares the original union activeSince but starts at 6000.
  h.state.hud = { roots: [node({ turnStartedAtMs: 6000 })], completed: 0 };
  collect();
  assert.equal(dones().length, 0, "resumed turn opens without a done");
  // A prior-turn report timestamped inside the union (5500: after the
  // derived 5000, before the resumed turn at 6000) is attributed to the
  // prior turn, not consumed as the resumed turn's completion.
  h.state.entries = [report("e001", 5500)];
  collect();
  assert.equal(dones().length, 1, "prior-turn report completes the prior turn");
  h.state.entries = [...h.state.entries, report("e002", 6500)];
  collect();
  assert.equal(dones().length, 2, "valid resumed-turn report completes the current turn");
  h.relay.dispose();
});
