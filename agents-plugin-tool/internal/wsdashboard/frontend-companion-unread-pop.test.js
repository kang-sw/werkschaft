const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");

const assets = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");
const tick = () => new Promise(r => setImmediate(r));

function fakeElement(tag) {
  const el = {
    tagName: tag.toUpperCase(), className: "", textContent: "", hidden: false, offsetWidth: 40,
    dataset: {}, attrs: {}, style: {},
    classList: {
      add(...n) { el.className = [...new Set([...el.className.split(/\s+/).filter(Boolean), ...n])].join(" "); },
      remove(...n) { el.className = el.className.split(/\s+/).filter(c => c && !n.includes(c)).join(" "); },
      contains(n) { return el.className.split(/\s+/).includes(n); }
    },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    getAttribute(k) { return this.attrs[k] ?? null; }
  };
  return el;
}

// Loads only compositor (clamp/record) + stage-signals and drives signals.create with a small
// stage-state double, so the unread rules are tested without a rig.
function mountSignals({ open = false } = {}) {
  const docListeners = {};
  const doc = {
    hidden: false,
    visibilityState: "visible",
    documentElement: { dataset: {}, classList: { contains: () => false }, hasAttribute: () => false, getAttribute: () => null },
    createElement: tag => fakeElement(tag),
    addEventListener(type, fn) { (docListeners[type] ||= []).push(fn); }
  };
  const state = { open };
  const posts = [];
  let answer = null;
  const timers = new Map();
  let nextTimer = 1;
  const table = {
    "js.companion.messenger.unread_pop": "안 읽은 컴패니언 메시지 {0}건",
    "js.companion.messenger.body_open": "메신저 열기"
  };
  const win = {
    WsCompanion: {},
    addEventListener() {}, removeEventListener() {},
    wsT: k => table[k] || k,
    WsCompanionMessenger: { isOpen: () => state.open }
  };
  const context = vm.createContext({
    document: doc,
    setTimeout: (fn, ms) => { const id = nextTimer++; timers.set(id, { fn, ms }); return id; },
    clearTimeout: id => { timers.delete(id); },
    fetch: async (url, init) => {
      posts.push({ url, init, body: JSON.parse(init.body) });
      return { ok: true, status: 200, json: async () => answer };
    },
    window: win
  });
  context.globalThis = context;
  for (const name of ["compositor", "stage-signals"]) vm.runInContext(readAssetSource("wsdashboard", `dashboard-companion-${name}.js`), context);
  const C = context.window.WsCompanion;
  let popSyncs = 0;
  const S = {
    doc, options: {}, now: 0,
    character: fakeElement("button"),
    narrowBtn: fakeElement("button"),
    narrowBadge: fakeElement("span"),
    unreadPop: fakeElement("button"),
    unreadPopNum: fakeElement("span"),
    unreadPopTip: fakeElement("span"),
    knockTimers: new Set(),
    unreadCount: 0,
    brainUnread: null,
    latestPhoneSnap: null,
    vrmRailVisible: false
  };
  const signals = C.stageSignals.create(S, {
    isVrm: () => false, markVrmActivity() {}, schedule() {}, syncUnreadPop() { popSyncs++; }
  });
  return {
    S, signals, state, posts, timers,
    setAnswer(a) { answer = a; },
    popSyncs: () => popSyncs,
    fireVisibility() { for (const fn of docListeners.visibilitychange || []) fn({ type: "visibilitychange" }); }
  };
}

test("unread pop: legacy unreadClient stands in until the daemon's Brain unread event supersedes it", () => {
  const { S, signals, popSyncs } = mountSignals();
  signals.phoneState({ seq: 1, state: "laptop_ambient", unreadClient: 3, unreadAgent: 0 });
  assert.equal(S.unreadCount, 3, "an older daemon (no Brain event yet) keeps the legacy count");
  assert.equal(S.unreadPopNum.textContent, "3");
  assert.equal(S.narrowBadge.textContent, "3");
  assert.equal(S.character.dataset.unread, "1");
  assert.ok(popSyncs() > 0, "every count change asks the layout to re-place the pop");

  // The rail stream's initial zero event marks a Brain-unread daemon: the
  // legacy phone count no longer counts.
  signals.brainUnread({ epoch: "e1", seq: 0, replyId: "brain-1", unread: 0 });
  assert.equal(S.unreadCount, 0);
  assert.equal(S.narrowBadge.hidden, true);
  signals.phoneState({ seq: 2, state: "laptop_ambient", unreadClient: 5, unreadAgent: 0 });
  assert.equal(S.unreadCount, 0, "unreadClient is ignored once the Brain event is known");
});

test("unread pop: count text caps at 9+, the tooltip and label are localized, and a rise pulses twice", () => {
  const { S, signals, timers } = mountSignals();
  signals.brainUnread({ epoch: "e1", seq: 1, replyId: "brain-1", unread: 0 });
  signals.brainUnread({ epoch: "e1", seq: 2, replyId: "brain-1", unread: 1 });
  assert.equal(S.unreadPopNum.textContent, "1");
  assert.equal(S.unreadPopTip.textContent, "안 읽은 컴패니언 메시지 1건");
  assert.equal(S.unreadPop.getAttribute("aria-label"), "안 읽은 컴패니언 메시지 1건 (메신저 열기)");
  assert.ok(S.unreadPop.classList.contains("is-arriving"), "a new reply replays the arrival pulse");
  const arrive = [...timers.values()].find(t => t.ms === 3100);
  assert.ok(arrive, "the pulse class drops after two 1.5s ring cycles");
  arrive.fn();
  assert.equal(S.unreadPop.classList.contains("is-arriving"), false);

  signals.brainUnread({ epoch: "e1", seq: 3, replyId: "brain-1", unread: 9 });
  assert.equal(S.unreadPopNum.textContent, "9");
  signals.brainUnread({ epoch: "e1", seq: 4, replyId: "brain-1", unread: 12 });
  assert.equal(S.unreadPopNum.textContent, "9+");
  assert.equal(S.unreadPopTip.textContent, "안 읽은 컴패니언 메시지 12건", "the tooltip keeps the exact count");

  // A stale (lower seq, same epoch) event never rolls the count back; a new
  // daemon epoch restarts seq.
  signals.brainUnread({ epoch: "e1", seq: 2, replyId: "brain-1", unread: 1 });
  assert.equal(S.unreadCount, 12);
  signals.brainUnread({ epoch: "e2", seq: 0, replyId: "brain-1", unread: 0 });
  assert.equal(S.unreadCount, 0);
});

test("unread pop: the first count after load does not pulse (only a rise does)", () => {
  const { S, signals } = mountSignals();
  signals.brainUnread({ epoch: "e1", seq: 5, replyId: "brain-1", unread: 2 });
  assert.equal(S.unreadPopNum.textContent, "2");
  assert.equal(S.unreadPop.classList.contains("is-arriving"), false);
});

test("unread pop: markBrainRead zeroes at once and POSTs the RAM-only read route; a closed messenger leaves new replies unread", async () => {
  const m = mountSignals();
  m.signals.brainUnread({ epoch: "e1", seq: 1, replyId: "brain-1", unread: 2 });
  assert.equal(m.posts.length, 0, "a closed messenger never auto-reads");
  m.setAnswer({ epoch: "e1", seq: 2, replyId: "brain-1", unread: 0 });
  m.signals.markBrainRead();
  assert.equal(m.S.unreadCount, 0, "optimistic zero hides the pop immediately");
  await tick(); await tick(); await tick();
  assert.equal(m.posts.length, 1);
  assert.equal(m.posts[0].url, "/api/companion/brain/read");
  assert.equal(m.posts[0].init.method, "POST");
  assert.deepEqual(m.posts[0].body, { replyId: "brain-1" });
  assert.equal(m.S.brainUnread.seq, 2, "the answer is applied");
  m.signals.markBrainRead();
  await tick();
  assert.equal(m.posts.length, 1, "nothing unread: no request");
});

test("unread pop: a reply landing while the messenger is open on a visible page is read at once; a hidden page waits for visibility", async () => {
  const m = mountSignals({ open: true });
  m.setAnswer({ epoch: "e1", seq: 3, replyId: "brain-1", unread: 0 });
  m.signals.brainUnread({ epoch: "e1", seq: 2, replyId: "brain-1", unread: 1 });
  assert.equal(m.S.unreadCount, 0);
  await tick(); await tick(); await tick();
  assert.equal(m.posts.length, 1, "visible open messenger reads the new reply");

  m.S.doc.visibilityState = "hidden";
  m.signals.brainUnread({ epoch: "e1", seq: 4, replyId: "brain-1", unread: 1 });
  await tick();
  assert.equal(m.S.unreadCount, 1, "a backgrounded tab keeps it unread");
  assert.equal(m.posts.length, 1);
  m.setAnswer({ epoch: "e1", seq: 5, replyId: "brain-1", unread: 0 });
  m.S.doc.visibilityState = "visible";
  m.fireVisibility();
  await tick(); await tick(); await tick();
  assert.equal(m.posts.length, 2, "returning to the tab with the messenger open reads it");
  assert.equal(m.S.unreadCount, 0);
});

test("unread pop: Option C CSS (tonal surface, left tail, tabular count, two-cycle ring, reduced motion) and the dim exclusion", () => {
  const css = assets("dashboard-companion.css");
  const fdim = css.slice(0, css.indexOf("{", css.indexOf(":root[data-shell][data-fdim] .ws-companion-unread-pop")));
  assert.match(fdim, /:root\[data-shell\]\[data-fdim\] \.ws-companion-unread-pop/, "the pop stays above the modal dim");
  const base = css.match(/\n\.ws-companion-unread-pop \{([^}]*)\}/);
  assert.ok(base, "pop base rule");
  assert.match(base[1], /height:\s*26px/);
  assert.match(base[1], /border:\s*0/, "borderless tonal surface");
  assert.match(base[1], /background:\s*var\(--unread-pop-bg\)/);
  const tail = css.match(/\n\.ws-companion-unread-pop-tail \{([^}]*)\}/);
  assert.ok(tail, "tail rule");
  assert.match(tail[1], /left:\s*-5px/, "the tail points left toward the laptop lid");
  assert.match(tail[1], /fill:\s*var\(--unread-pop-bg\)/, "the tail shares the pop surface");
  assert.match(css, /\.ws-companion-unread-pop\[data-side="top"\] \.ws-companion-unread-pop-tail \{ display: none; \}/);
  assert.match(css, /\n\.ws-companion-unread-pop-num \{[^}]*font-variant-numeric:\s*tabular-nums/);
  assert.match(css, /\.ws-companion-unread-pop:hover \{[^}]*translate\(1px,\s*-2px\)/, "hover lift");
  assert.match(css, /\.ws-companion-unread-pop\.is-arriving::after \{ animation: ws-unread-pop-ring 1\.5s [^;]* 2; \}/, "two ring cycles");
  assert.match(css, /@keyframes ws-unread-pop-ring/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\) \{\s*\.ws-companion-unread-pop\.is-arriving,\s*\.ws-companion-unread-pop\.is-arriving::after \{ animation: none; \}/);
  assert.match(css, /\.ws-companion-unread-pop:is\(:hover, :focus-visible\) \.ws-companion-unread-pop-tip/);
});

test("unread pop: wiring (rail event -> lifecycle -> stage, outside-pointerdown exclusion, open marks read, i18n in every locale)", () => {
  const stream = readAssetSource("wsdashboard", "dashboard-stream.js");
  assert.match(stream, /"companion-brain-unread":\s*onCompanionBrainUnread/);
  assert.match(stream, /ws-companion-brain-unread/);
  assert.match(assets("dashboard-lifecycle.js"), /ws-companion-brain-unread[\s\S]{0,200}brainUnread/);
  const layout = readAssetSource("wsdashboard", "dashboard-companion-stage-layout.js");
  assert.match(layout, /\[S\.character, S\.laptopHit, S\.unreadPop, S\.narrowBtn\]/, "a pop click is a toggle target, not an outside press");
  assert.match(layout, /if \(isOpen\) deps\.signals\.markBrainRead\?\.\(\)/, "any open marks the Brain replies read");
  const stage = readAssetSource("wsdashboard", "dashboard-companion-stage.js");
  assert.match(stage, /hit\.append\(character, laptopHit, unreadPop, knockFxLayer\)/);
  assert.match(stage, /"Shift\+Space"/);
  const tables = path.join(__dirname, "..", "wsi18n", "tables");
  for (const file of fs.readdirSync(tables).filter(f => f.endsWith(".json"))) {
    const t = JSON.parse(fs.readFileSync(path.join(tables, file), "utf8"));
    assert.match(t["js.companion.messenger.unread_pop"] || "", /\{0\}/, file + " carries the unread_pop key with {0}");
  }
  const ko = JSON.parse(fs.readFileSync(path.join(tables, "ko.json"), "utf8"));
  assert.equal(ko["js.companion.messenger.unread_pop"], "안 읽은 컴패니언 메시지 {0}건");
});
