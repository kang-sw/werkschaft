// Companion alert UX polish and the user-away detector:
// - the rail ask.open winner carries its source (rid, title, reason) and
//   the source pill renders it textContent-only and jumps through the rail;
// - a sustained permission wait does not hold the `oo` startle;
// - focus.js stamps input in memory, posts away:true once after the
//   threshold and away:false once on the first input, and cleans up.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assets = path.join(__dirname, "..", "assets");
const read = name => fs.readFileSync(path.join(assets, name), "utf8");
const MODULES = ["builtins", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage"];

function companion(globals = {}) {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController, ...globals });
  for (const name of MODULES) vm.runInContext(read(`dashboard-companion-${name}.js`), context);
  return { C: context.window.WsCompanion, context };
}

function fakeElement(tag) {
  const el = {
    tagName: tag.toUpperCase(), className: "", title: "", hidden: false, textContent: "", dataset: {}, attrs: {}, listeners: {},
    children: [], offsetWidth: 180, offsetHeight: 24, removed: false,
    style: { setProperty(k, v) { this[k] = String(v); }, removeProperty(k) { delete this[k]; } },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return this.attrs[k] ?? null; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); },
    removeEventListener(type, fn) { this.listeners[type] = (this.listeners[type] || []).filter(f => f !== fn); },
    append(...items) { this.children.push(...items); },
    remove() { this.removed = true; },
    set innerHTML(_v) { throw new Error("innerHTML must not be used"); },
    get innerHTML() { return undefined; }
  };
  return el;
}

function fakeAlertDoc(rows = {}) {
  const selectors = [];
  return {
    selectors,
    createElement: fakeElement,
    getElementById: () => null,
    querySelector(sel) {
      selectors.push(sel);
      const m = /^\.rs\[data-rid="(.*)"\]$/.exec(sel);
      return m && rows[m[1]] || null;
    }
  };
}

function railRow(clicks, href = "/s/x") {
  const link = { href, click() { clicks.push(href); } };
  return { querySelector: sel => sel === "a.rl[href]" ? link : null };
}

function clickEvent(extra = {}) {
  const ev = { button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false, prevented: false, stopped: false, ...extra };
  ev.preventDefault = () => { ev.prevented = true; };
  ev.stopPropagation = () => { ev.stopped = true; };
  return ev;
}

test("alert source titles fold unsafe characters, clip with an ellipsis and fall back to the rid", () => {
  const { C } = companion();
  const A = C.alertSource;
  assert.equal(A.TITLE_MAX, 32);
  assert.equal(A.cleanTitle("  Fix‮ the\n\tbuild  ", "rid"), "Fix the build");
  assert.equal(A.cleanTitle("", "rid-7"), "rid-7");
  assert.equal(A.cleanTitle("​‏", "rid-8"), "rid-8");
  const long = A.cleanTitle("가".repeat(40), "rid");
  assert.equal(Array.from(long).length, 32);
  assert.ok(long.endsWith("…"));
  assert.equal(A.cleanTitle("x".repeat(32), "rid"), "x".repeat(32), "exactly max runes is not clipped");

  const labelled = { querySelector: sel => sel === ".rl .rid" ? { textContent: " Renamed  session " } : null };
  assert.equal(A.rowTitle(labelled, "abc"), "Renamed session");
  const bare = { querySelector: sel => sel === ".rid" ? { textContent: "def" } : null };
  assert.equal(A.rowTitle(bare, "def"), "def");
  assert.equal(A.rowTitle({ querySelector: () => null }, "ghi"), "ghi");
  assert.equal(A.rowTitle(null, "jkl"), "jkl");
});

test("alert source pill renders labels as text, localizes the reason and links the session", () => {
  const { C, context } = companion();
  context.window.wsT = key => ({
    "js.companion.alert.approval": "승인 대기",
    "js.companion.alert.ask": "새 질문",
    "js.companion.alert.open": "이 세션 열기"
  })[key] || key;
  const parent = fakeElement("div"), doc = fakeAlertDoc();
  const pill = C.alertSource.create(parent, doc);
  assert.equal(pill.element(), null, "the pill is built lazily on the first alert");
  assert.equal(pill.show({ rid: "", title: "x", reason: "ask" }), false);

  const hostile = "<img src=x onerror=alert(1)>";
  assert.equal(pill.show({ rid: "a b/c", title: hostile, reason: "approval" }), true);
  const el = pill.element();
  assert.equal(parent.children[0], el);
  assert.equal(el.tagName, "A");
  assert.equal(el.className, "ws-companion-alert-src");
  const [title, sep, reason] = el.children;
  assert.equal(title.textContent, hostile, "a session label is literal text");
  assert.equal(sep.textContent, "·");
  assert.equal(reason.textContent, "승인 대기");
  assert.equal(el.dataset.reason, "approval");
  assert.equal(el.attrs.href, "/s/a%20b%2Fc");
  assert.equal(el.attrs["aria-label"], hostile + " · 승인 대기");
  assert.equal(el.title, "이 세션 열기: " + hostile);
  assert.equal(el.hidden, false);
  assert.equal(pill.isVisible(), true);
  assert.deepEqual({ ...pill.current() }, { rid: "a b/c", reason: "approval", title: hostile });

  pill.show({ rid: "r2", title: "n".repeat(50), reason: "ask" });
  assert.equal(reason.textContent, "새 질문");
  assert.equal(el.dataset.reason, "ask");
  assert.equal(Array.from(title.textContent).length, 32);
  assert.ok(el.title.endsWith("n".repeat(50)), "the tooltip keeps the longer label");
  const box = pill.position({ vw: 1600, vh: 900, position: { x: 120, y: 800 }, vrmHeight: 160, above: 500 });
  assert.ok(box.top <= 500 - 24 - 6, "the pill sits above a visible quip");
  assert.match(el.style.transform, /^translate3d\(\d+px,\d+px,0\)$/);

  delete context.window.wsT;
  pill.show({ rid: "r3", title: "Build", reason: "approval" });
  assert.equal(reason.textContent, "Approval", "English fallback without a table");
  pill.show({ rid: "r3", title: "Build", reason: "bogus" });
  assert.equal(reason.textContent, "New ask");

  pill.dispose();
  assert.equal(el.removed, true);
  assert.equal(el.listeners.click.length, 0);
  assert.equal(pill.element(), null);
  assert.doesNotMatch(read("dashboard-companion-alert.js"), /\.innerHTML\s*=|\.outerHTML\s*=|insertAdjacentHTML|createContextualFragment/);
});

test("alert source pill click jumps through the rail row link and keeps modified clicks native", () => {
  const { C } = companion();
  const clicks = [];
  const doc = fakeAlertDoc({ s1: railRow(clicks, "/s/s1"), 'q\\"x': railRow(clicks, "/s/quoted") });
  const pill = C.alertSource.create(fakeElement("div"), doc);
  pill.show({ rid: "s1", title: "Session one", reason: "approval" });
  const click = ev => pill.element().listeners.click.forEach(fn => fn(ev));

  const plain = clickEvent();
  click(plain);
  assert.deepEqual(clicks, ["/s/s1"], "the canonical rail link handles the jump");
  assert.equal(plain.prevented, true);
  assert.equal(plain.stopped, true);
  assert.equal(pill.isVisible(), false, "the pill hides after the jump");

  pill.show({ rid: "s1", title: "Session one", reason: "approval" });
  for (const mod of [{ metaKey: true }, { ctrlKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) {
    const ev = clickEvent(mod);
    click(ev);
    assert.equal(ev.prevented, false, "a modified click keeps the link's own behavior");
  }
  assert.equal(clicks.length, 1);

  pill.show({ rid: "gone", title: "Gone", reason: "ask" });
  const orphan = clickEvent();
  click(orphan);
  assert.equal(orphan.prevented, false, "without a rail row the plain link navigates");
  assert.equal(pill.isVisible(), false);

  assert.equal(C.alertSource.jump(doc, 'q"x'), true, "a quote in the rid is escaped in the selector");
  assert.equal(doc.selectors.at(-1), '.rs[data-rid="q\\"x"]');
  assert.equal(C.alertSource.jump(doc, ""), false);
  assert.equal(C.alertSource.jump(null, "s1"), false);
});

function railSnapshot(...entries) {
  const nodes = entries.map(([rid, x = {}]) => ({
    dataset: { rid, asks: x.asks ?? "", busy: "", active: "" },
    matches: () => false,
    hasAttribute: key => key === "data-ap" && !!x.approval,
    querySelector: key => key === ".rl .rid" && x.label ? { textContent: x.label } : null,
    closest: () => null
  }));
  return { querySelectorAll: () => nodes };
}

test("rail ask.open winners carry the source session title and reason", () => {
  const { C } = companion();
  const observer = C.railSignals();
  assert.equal(observer.read(railSnapshot(["active"], ["bg", { label: "Deploy fix" }]), "active", true), null);
  const approval = observer.read(railSnapshot(["active"], ["bg", { label: "Deploy fix", approval: true }]), "active", false);
  assert.equal(approval.kind, "ask.open");
  assert.equal(approval.rid, "bg");
  assert.equal(approval.title, "Deploy fix");
  assert.equal(approval.reason, "approval");
  assert.equal(approval.token, "perm:bg");
  assert.equal(observer.pending("bg"), true, "the approval stays pending while the row shows it");

  const asked = observer.read(railSnapshot(["active", { asks: "3" }], ["bg", { label: "Deploy fix", approval: true }]), "active", false);
  assert.equal(asked.reason, "ask");
  assert.equal(asked.rid, "active");
  assert.equal(asked.token, "ask:active:3");
  assert.equal(asked.title, "active", "an unlabelled row names its rid");
  assert.equal(observer.read(railSnapshot(["active", { asks: "3" }], ["bg", { label: "Deploy fix", approval: true }]), "active", false), null,
    "a held approval and a seen ask do not re-fire");

  const again = observer.read(railSnapshot(["active", { asks: "3 9" }], ["bg", { label: "Deploy fix", approval: true }]), "active", false);
  assert.equal(again.token, "ask:active:9");
  assert.equal(again.reason, "ask");

  observer.read(railSnapshot(["active", { asks: "3 9" }], ["bg", { label: "Deploy fix" }]), "active", false);
  assert.equal(observer.pending("bg"), false, "a resolved approval is no longer pending");
  const done = observer.read(railSnapshot(["active", { asks: "3 9" }], ["bg"]), "active", false);
  assert.equal(done, null);
});

test("a sustained permission wait is calm and the ask.open startle stays brief", () => {
  const { C } = companion();
  const passive = C.timing().passive.permission;
  assert.equal(passive.expression, "focused");
  assert.notEqual(passive.expression, "oo");
  assert.equal(passive.fx, undefined, "no `!` badge on the sustained posture");

  const attention = vm.runInNewContext(read("dashboard-companion-builtins.js"), { window: {} }).scenarios.attention_point;
  assert.equal(attention.expression, "oo");
  assert.equal(attention.fx, "alert");
  assert.ok(attention.durationMs >= 2200 && attention.durationMs <= 2800, "startle " + attention.durationMs + "ms");

  const runner = C.scenarioRunner();
  runner.fire("ask.open", 0, { routeKind: "session", pose: "stand", idleMs: 0 }, { source: "rail", rid: "bg" });
  assert.equal(runner.tick(100).beat.expression, "oo");
  assert.equal(runner.tick(attention.durationMs + 1), null, "the startle ends and the passive posture takes over");
});

function fakeFocusEnv(opts = {}) {
  const posts = [], timers = new Map(), listeners = { win: new Map(), doc: new Map() };
  let clock = 0, seq = 0;
  const target = bucket => ({
    addEventListener(type, fn, options) { bucket.set(type, [...(bucket.get(type) || []), { fn, options }]); },
    removeEventListener(type, fn) { bucket.set(type, (bucket.get(type) || []).filter(l => l.fn !== fn)); }
  });
  const doc = { visibilityState: opts.hidden ? "hidden" : "visible", ...target(listeners.doc) };
  const win = target(listeners.win);
  const env = {
    document: doc, window: win, awayThresholdMs: 1000,
    now: () => clock,
    setTimeout(fn, ms) { const id = ++seq; timers.set(id, { fn, at: clock + ms, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    fetch(url, init) { posts.push({ url, body: JSON.parse(init.body), keepalive: init.keepalive }); return Promise.resolve({ ok: true }); }
  };
  const fire = (bucket, type) => { for (const l of [...(listeners[bucket].get(type) || [])]) l.fn({ type }); };
  return {
    env, doc, posts, timers, listeners,
    at(t) { clock = t; },
    input(type = "pointerdown") { fire("win", type); },
    relay(type) { fire("doc", type); },
    visibility(state) { doc.visibilityState = state; fire("doc", "visibilitychange"); },
    runTimers() {
      for (const [id, timer] of [...timers]) {
        if (timer.at > clock) continue;
        timers.delete(id);
        timer.fn();
      }
    },
    count(bucket) { let n = 0; for (const list of listeners[bucket].values()) n += list.length; return n; }
  };
}

test("focus away detector stamps input in memory and posts each away edge once", () => {
  const { C } = companion();
  const f = fakeFocusEnv();
  const reporter = C.focusReporter(f.env);
  const edges = [];
  reporter.subscribe(away => edges.push(away));
  for (const type of ["pointerdown", "keydown", "wheel", "touchstart"]) {
    const [l] = f.listeners.win.get(type);
    assert.equal(l.options.capture, true);
    assert.equal(l.options.passive, true);
  }
  reporter.config({ enabled: true, director: "agent" });
  reporter.token("t1");
  reporter.show("rid1", "pack1");
  assert.deepEqual(f.posts.map(p => p.body), [{ token: "t1", sessionId: "rid1", pack: "pack1" }], "an active report omits away");
  assert.equal(f.timers.size, 1, "one timer is armed");

  for (let t = 100; t <= 500; t += 100) {
    f.at(t);
    for (const type of ["pointerdown", "keydown", "wheel", "touchstart"]) f.input(type);
  }
  assert.equal(f.posts.length, 1, "input never posts");
  assert.equal(f.timers.size, 1, "input never arms more timers");

  f.at(1000);
  f.runTimers();
  assert.equal(reporter.away(), false);
  assert.equal(f.timers.size, 1);
  assert.equal([...f.timers.values()][0].ms, 500, "the timer re-arms for the time left");

  f.at(1500);
  f.runTimers();
  assert.equal(reporter.away(), true);
  assert.deepEqual(f.posts.at(-1).body, { token: "t1", sessionId: "rid1", pack: "pack1", away: true });
  assert.equal(f.posts.at(-1).keepalive, true, "an away post survives a suspended phone tab");
  assert.equal(f.posts.length, 2);
  assert.deepEqual(edges, [true]);
  assert.equal(f.timers.size, 0, "no timer runs while away");
  reporter.show("rid1", "pack1");
  assert.equal(f.posts.length, 2, "an unchanged report while away is not re-sent");

  f.at(9000);
  f.input("keydown");
  assert.equal(reporter.away(), false);
  assert.deepEqual(f.posts.at(-1).body, { token: "t1", sessionId: "rid1", pack: "pack1", away: false });
  f.input("wheel");
  f.input("pointerdown");
  assert.equal(f.posts.length, 3, "only the first input after away posts");
  assert.deepEqual(edges, [true, false]);
  assert.equal(f.timers.size, 1);

  // A press or keystroke inside a session frame arrives as a relayed event.
  f.at(10000);
  f.runTimers();
  assert.equal(reporter.away(), true);
  f.at(10500);
  f.relay("ws-shell-activity");
  assert.equal(reporter.away(), false);
  f.at(11600);
  f.runTimers();
  f.relay("ws-shell-focus");
  assert.equal(reporter.away(), false);
  assert.equal(f.posts.filter(p => p.body.away === true).length, 3);
  assert.equal(f.posts.filter(p => p.body.away === false).length, 3);

  // A hidden tab is away at once; showing it again wakes.
  const before = f.posts.length;
  f.visibility("hidden");
  assert.equal(reporter.away(), true);
  assert.deepEqual(f.posts.at(-1).body, { token: "t1", sessionId: "", pack: "", away: true });
  f.input("pointerdown");
  assert.equal(reporter.away(), true, "input to a hidden tab does not wake");
  f.visibility("visible");
  assert.deepEqual(f.posts.at(-1).body, { token: "t1", sessionId: "rid1", pack: "pack1", away: false });
  assert.equal(f.posts.length, before + 2);

  reporter.dispose();
  assert.equal(f.count("win"), 0, "every window listener is removed");
  assert.equal(f.count("doc"), 0, "every document listener is removed");
  assert.equal(f.timers.size, 0, "the timer is cleared");
  f.at(99999);
  f.input();
  f.visibility("hidden");
  assert.equal(f.posts.length, before + 2, "a disposed reporter is silent");
  assert.deepEqual(edges, [true, false, true, false, true, false, true, false]);
});

test("focus away detector reports the home page, starts away when hidden and stays quiet outside agent mode", () => {
  const { C } = companion();
  const home = fakeFocusEnv();
  const reporter = C.focusReporter(home.env);
  reporter.config({ enabled: true, director: "agent" });
  reporter.token("t2");
  reporter.show("", "");
  assert.equal(home.posts.length, 0, "no clear before any report");
  home.at(1000);
  home.runTimers();
  assert.deepEqual(home.posts.map(p => p.body), [{ token: "t2", sessionId: "", pack: "", away: true }]);
  home.at(1200);
  home.input();
  assert.deepEqual(home.posts.at(-1).body, { token: "t2", sessionId: "", pack: "", away: false });
  reporter.dispose();

  const hidden = fakeFocusEnv({ hidden: true });
  const sleeper = C.focusReporter(hidden.env);
  assert.equal(sleeper.away(), true, "a hidden tab starts away");
  assert.equal(hidden.timers.size, 0);
  sleeper.config({ enabled: true, director: "agent" });
  sleeper.token("t3");
  assert.deepEqual(hidden.posts.map(p => p.body), [{ token: "t3", sessionId: "", pack: "", away: true }]);
  sleeper.dispose();

  const rules = fakeFocusEnv();
  const quiet = C.focusReporter(rules.env);
  const edges = [];
  quiet.subscribe(away => edges.push(away));
  quiet.config({ enabled: true, director: "rules" });
  quiet.token("t4");
  quiet.show("rid", "pack");
  rules.at(1000);
  rules.runTimers();
  rules.at(1100);
  rules.input();
  assert.equal(rules.posts.length, 0, "rules mode never posts");
  assert.deepEqual(edges, [true, false], "the stage still hears away edges");
  const stop = quiet.subscribe(() => edges.push("late"));
  stop();
  rules.at(5000);
  rules.runTimers();
  assert.deepEqual(edges, [true, false, true]);
  quiet.dispose();
});

test("focus away detector hears the shell relays when the document doubles as the window", () => {
  const { C } = companion();
  const f = fakeFocusEnv();
  delete f.env.window;
  const reporter = C.focusReporter(f.env);
  for (const type of ["ws-shell-focus", "ws-shell-activity"]) {
    assert.equal(f.listeners.doc.get(type)?.length, 1, `${type} listens on the document`);
  }
  reporter.config({ enabled: true, director: "agent" });
  reporter.token("t5");
  f.at(1000);
  f.runTimers();
  assert.equal(reporter.away(), true);
  f.at(1200);
  f.relay("ws-shell-activity");
  assert.equal(reporter.away(), false, "a relayed activity wakes a document-only detector");
  reporter.dispose();
  assert.equal(f.count("doc"), 0, "dispose removes the relays with the inputs");
});

test("the modal settings frame's presses relay as companion activity on the shell document", () => {
  const listener = read("dashboard-shell-bridge.js").match(/\n    window\.addEventListener\("message", function \(e\) \{[\s\S]*?\n    \}\);\n/);
  assert.ok(listener, "the shell message listener is found");
  const events = [], calls = [], settingsWin = {};
  let handler = null;
  const context = vm.createContext({
    window: { WsShell: { message: m => m }, addEventListener(type, fn) { if (type === "message") handler = fn; } },
    location: { origin: "http://localhost" },
    CustomEvent: class { constructor(type) { this.type = type; } },
    doc: { dispatchEvent(ev) { events.push(ev.type); } },
    shSettingsEntry: { el: { contentWindow: settingsWin } },
    shCloseSettings() { calls.push("close"); },
    shOpenSettings() { calls.push("open"); },
    shCompanion: null,
    shEnt: () => null
  });
  vm.runInContext(listener[0], context);
  const send = (source, data, origin = "http://localhost") => handler({ origin, source, data });
  send(settingsWin, { wsShell: "press" });
  send(settingsWin, { wsShell: "activity" });
  send(settingsWin, { wsShell: "key", key: "esc" });
  assert.deepEqual(events, ["ws-shell-activity", "ws-shell-activity", "ws-shell-activity"]);
  assert.deepEqual(calls, [], "presence relays change no settings state");
  send(settingsWin, { wsShell: "settings-close" });
  assert.deepEqual(calls, ["close"], "settings-close still closes the dialog");
  send(settingsWin, { wsShell: "press" }, "http://elsewhere");
  send({}, { wsShell: "press" });
  assert.equal(events.length, 3, "a close, a foreign origin and an unknown frame relay nothing");
});

test("the stage dozes on away edges and unsubscribes on dispose", () => {
  const src = read("dashboard-companion-stage.js");
  assert.match(src, /C\.focus\?\.subscribe\?\.\(/);
  assert.match(src, /stopAway\?\.\(\);/);
  assert.match(src, /awayDoze = !phoneBusy && S\.userAway && S\.posture\.activity !== "permission"/);
  const signals = read("dashboard-companion-stage-signals.js");
  assert.match(signals, /S\.alertCtrl\?\.show\(signal\)/);
  for (const name of ["dashboard-companion-focus.js", "dashboard-companion-alert.js"]) {
    assert.doesNotMatch(read(name), /localStorage|sessionStorage|setInterval/, name + " keeps activity in memory without polling");
  }
});
