const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

function companion(globals = {}) {
  const context = vm.createContext({ window: {}, URLSearchParams, AbortController, ...globals });
  for (const name of ["builtins", "scenes", "packs", "focus", "compositor", "scenarios", "menu", "reflex", "quip", "alert", "vrm-fx", "vrm-studio", "vrm-motion", "vrm-props-paint", "vrm-props-stickers", "vrm-props-models", "vrm-props-math", "vrm-props", "vrm-variants", "vrm-pose-beats", "vrm-pose", "vrm-colead-state", "vrm-colead-frame", "vrm-colead", "vrm-speech", "vrm-expr", "vrm-viewport-bounds", "vrm-viewport", "vrm-textures", "vrm-avatar", "vrm", "stage-signals", "stage-geometry", "stage-layout", "stage-bay", "stage"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", `dashboard-companion-${name}.js`), "utf8"), context);
  }
  return context.window.WsCompanion;
}

function snapshot(...entries) {
  const nodes = entries.map(([rid, x = {}]) => ({
    dataset: {rid, asks: x.asks ?? "", busy: x.busy ? "1" : "", active: x.active ? "1" : ""},
    matches: () => !!x.ended,
    hasAttribute: key => key === "data-ap" ? !!x.approval : key === "data-g" && !!x.parent,
    querySelector: key => (key === ".hb.err" && x.failure || key === ".kap" && x.rollup) ? {} : null,
    closest: key => key === ".rkids" && x.parent ? {dataset: {parent: x.parent}} : null
  }));
  return {querySelectorAll: key => { assert.equal(key, ".rs[data-rid]"); return nodes; }};
}

test("companion rail snapshots baseline silently and arbitrate error, child approval, asks and background turns", () => {
  const { railSignals } = companion(), observer = railSignals();
  const busy = {busy: true, active: true};
  assert.equal(observer.read(snapshot(["active"], ["background", busy], ["parent"], ["child", {parent: "parent"}]), "active", true), null);
  assert.equal(observer.posture("active", "idle").activity, "tool");
  assert.equal(observer.posture("background", "idle").activity, "idle");
  const failed = observer.read(snapshot(["active", {asks: "3 4"}], ["background", {failure: true}],
    ["parent", {rollup: true}], ["child", {parent: "parent", approval: true}]), "active", false);
  assert.equal(failed.kind, "session.error");
  assert.equal(failed.rid, "background");
  assert.equal(observer.posture("active", "thinking").rid, "child");
  assert.equal(observer.posture("active", "error").activity, "permission");
  assert.equal(observer.posture("active", "permission").rid, "active");
  assert.equal(observer.read(snapshot(["active", {asks: "4"}], ["background"], ["parent"], ["child", {parent: "parent"}]), "active", false), null);
  const approved = observer.read(snapshot(["active", {asks: "4"}], ["background", {asks: "1"}],
    ["parent", {rollup: true}], ["child", {parent: "parent", approval: true}]), "active", false);
  assert.equal(approved.token, "perm:child");
  assert.equal(observer.read(snapshot(["active", {asks: "4"}], ["background", {asks: "1"}], ["parent", {rollup: true}]), "active", false).token, "perm:parent");
  assert.equal(observer.read(snapshot(["active", {asks: "4 7"}], ["background", {approval: true}]), "active", false).token, "ask:active:7");
  assert.equal(observer.read(snapshot(["active", busy], ["background", busy]), "active", true), null);
  assert.equal(observer.read(snapshot(["active", busy], ["background", {busy: true}]), "active", false), null);
  const done = observer.read(snapshot(["active"], ["background"]), "active", false);
  assert.equal(done.rid, "background");
  assert.equal(done.kind, "global.session_done");
  assert.equal(observer.read(snapshot(["active"], ["background", {busy: true}]), "active", false), null);
  assert.equal(observer.read(snapshot(["active"], ["background"]), "active", false), null);
  assert.equal(observer.read(snapshot(["active"], ["background", {failure: true, asks: "11"}]), "active", true), null);
  assert.equal(observer.posture("active", "typing_user").activity, "error");
  assert.equal(observer.read(snapshot(["active"], ["background", {failure: true, asks: "11"}]), "active", false), null);
});

test("companion cross-source ask and permission dedup prefers the frame in either arrival order", () => {
  const { signalPairs, scenarioRunner } = companion(), pairs = signalPairs(), runner = scenarioRunner();
  const state = {routeKind: "session", pose: "stand", idleMs: 0};
  for (const [token, first, second] of [["ask:current:4", "rail", "frame"], ["perm:current", "frame", "rail"]]) {
    assert.equal(pairs.observe({token, source: first}, 0), false);
    assert.equal(pairs.observe({token, source: second}, 200), true);
    assert.equal(pairs.observe({token, source: first}, 400), false);
  }
  const rail = {token: "ask:other:3", source: "rail", rid: "other"};
  const frame = {token: "ask:current:4", source: "frame", rid: "current"};
  runner.fire("ask.open", 0, state, rail);
  runner.fire("ask.open", 100, state, frame);
  runner.fire("ask.open", 110, state, rail);
  assert.equal(runner.tick(110).signal.rid, "current");
  runner.reset();
  runner.fire("ask.open", 200, state, rail);
  runner.preferFrame({...rail, source: "frame"});
  assert.equal(runner.tick(300).start, 200);
  assert.equal(runner.tick(300).signal.source, "frame");
});

test("companion bezier solver handles linear, anticipate, overshoot and endpoints", () => {
  const { solveBezier } = companion();
  assert.equal(solveBezier(0, [0.1, 0.8, 0.2, 0.9]), 0);
  assert.equal(solveBezier(1, [0.1, 0.8, 0.2, 0.9]), 1);
  assert.equal(solveBezier(0.5, [0, 0, 1, 1]), 0.5);
  assert.ok(solveBezier(0.2, [0.36, -0.45, 0.65, 1]) < 0);
  assert.ok(solveBezier(0.7, [0.34, 1.45, 0.64, 1]) > 1);
  assert.ok(solveBezier(0.5, [0.1, 0.8, 0.2, 0.9]) > 0.8);
});

test("companion timing overrides safe curves and falls back from opaque v1 extensions", () => {
  const { timing } = companion();
  const defaults = timing({passive: "custom", easings: 123});
  const edited = timing({
    stageEffects: {stay: {keyframes: [{p: 0, lift: 0}, {p: 1, lift: -1}]}},
    propMotions: {attach: {keyframes: [{p: 0, scale: 1}, {p: 1, scale: 2}], edge: "left"},
      "hand-liftoff": {keyframes: [{p: 0, alpha: 2}]},
      broken: {keyframes: [{p: 0.5}, {p: 0.4}]}},
    physics: {drag: {stiffness: 300, damping: 0, impulse: 0, maxDeg: 45, bodyFallbackScale: 0}},
    passive: {typing_user: {gesture: "point"}, streaming: {pose: "legacy", gaze: "prop:drone"}, thinking: {gesture: "bad path"}}
  });
  assert.equal(edited.stage.stay.sample(0.5, {}).lift, -0.5);
  assert.equal(edited.prop.attach.sample(0.5, {}).scale, 1.5);
  assert.equal(edited.prop.attach.edge, "left");
  assert.equal(edited.prop["hand-liftoff"].sample(0.3, {}).along, defaults.prop["hand-liftoff"].sample(0.3, {}).along);
  assert.equal(edited.prop.broken, undefined);
  assert.equal(edited.drag.stiffness, 300);
  assert.equal(edited.drag.damping, 7.5);
  assert.equal(edited.drag.impulse, 0);
  assert.equal(edited.drag.maxSwing, Math.PI / 4);
  assert.equal(edited.drag.bodyFallbackScale, 0);
  assert.equal(edited.passive.typing_user, edited.passive.user_typing);
  assert.equal(edited.passive.user_typing.gesture, "point");
  assert.equal(edited.passive.replying.pose, "legacy");
  assert.equal(edited.passive.replying.gaze, "prop:drone");
  assert.equal(timing({passive: {replying: {}, streaming: {pose: "legacy"}}}).passive.replying.pose, "typing");
  assert.equal(edited.passive.thinking.gesture, undefined);
  assert.equal(defaults.passive.thinking.fx, "ponder");
});

test("companion starters select motion per beat while preserving legacy scenario overrides", () => {
  const { scenarioRunner } = companion();
  const guards = {routeKind: "session", pose: "stand", idleMs: 0};
  const runner = scenarioRunner({legacy: {on: "session.streaming", pose: "perched"}});
  runner.fire("mail.send", 0, guards);
  assert.equal(runner.tick(0).beat.prop.motion, "hand-liftoff");
  assert.equal(runner.tick(0).beat.prop.from, "hand");
  runner.fire("mail.recv", 1, guards);
  assert.equal(runner.tick(1).beat.prop.motion, "bonk-from-edge");
  assert.equal(runner.tick(1).beat.prop.id, "mail");
  runner.fire("mail.recv", 2, guards);
  assert.equal(runner.tick(2).count, 2);
  runner.fire("user.drag", 3, guards);
  assert.equal(runner.tick(3, true).beat.prop, undefined);
  runner.clear();
  runner.fire("session.streaming", 4, guards);
  assert.equal(runner.tick(4).entry.id, "legacy");
  runner.fire("session.replying", 5, guards);
  assert.equal(runner.tick(5).entry.id, "working_tatata");
  const override = scenarioRunner({mailbox_bonk: {prop: "mail", durationMs: 500}});
  override.fire("mail.recv", 0, guards);
  assert.equal(override.tick(0).beat.prop, "mail");
  assert.equal(override.tick(500), null);
});

test("companion scenarios evaluate guarded pack overrides and advance multi-beat steps", () => {
  const { scenarioRunner } = companion();
  const runner = scenarioRunner({
    startled_poke: { disabled: true },
    reading: {
      on: "user.poke", priority: 80, cooldownMs: 1000,
      when: {streak: 2, windowMs: 400, idleMs: 500, routeKind: "session", pose: "stand"},
      steps: [{ms: 200, pose: "reading"}, {ms: 100, expression: "smile"}]
    }
  });
  const state = {routeKind: "session", pose: "stand", idleMs: 600};
  runner.fire("user.poke", 100, {...state, routeKind: "home"});
  runner.fire("user.poke", 750, state);
  assert.equal(runner.tick(750), null);
  runner.fire("user.poke", 800, state);
  assert.equal(runner.tick(999).beat.pose, "reading");
  assert.equal(runner.tick(1000).beat.expression, "smile");
  assert.equal(runner.tick(1100), null);
  runner.fire("user.poke", 1200, state);
  runner.fire("user.poke", 1300, state);
  assert.equal(runner.tick(1300), null);
  runner.fire("user.poke", 1850, state);
  runner.fire("user.poke", 1900, state);
  assert.equal(runner.tick(1900).entry.id, "reading");
});

function vrmPackEntry(id, rev) { return {id, rev, renderer: "vrm", schema: "ws-companion-vrm/v1"}; }
function vrmManifest(id) {
  return { id, schema: "ws-companion-vrm/v1", name: id, model: "avatar.vrm" };
}

test("packLoader resolves clean empty-state (null) when companion_pack is empty or catalog has no VRM packs", async () => {
  const calls = [], activated = [], failed = [];
  const { packLoader } = companion({
    fetch: async url => {
      calls.push(url);
      return { ok: true, json: async () => ({ resolvedAuto: { packId: "" }, packs: [] }) };
    }
  });
  const loader = packLoader(v => activated.push(v), () => failed.push(true));

  // Empty selector "" activates null immediately with zero network fetches.
  loader.load("", { routeKind: "home" });
  assert.deepEqual(activated, [null]);
  assert.equal(calls.length, 0);
  assert.equal(failed.length, 0);

  // "auto" with empty catalog resolves cleanly to null without calling failed().
  loader.load("auto", { routeKind: "session", harness: "claude" });
  await new Promise(r => setImmediate(r));
  assert.equal(calls.length, 1);
  assert.equal(failed.length, 0);
  assert.equal(activated.at(-1), null);
  loader.dispose();
});

test("packLoader degrades gracefully (T1) on legacy 2D or missing pack IDs and retries stale VRM revisions", async () => {
  const calls = [], activated = [], failed = [];
  let catalogReads = 0;
  const { packLoader } = companion({
    fetch: async url => {
      calls.push(url);
      if (url.startsWith("/api/companion/packs?")) {
        const rev = ++catalogReads === 1 ? "r1" : "r2";
        return { ok: true, json: async () => ({
          resolvedAuto: { packId: "rig-vrm" },
          packs: [
            { id: "old-2d", rev: "d1", renderer: "2d", schema: "ws-companion/v1" },
            vrmPackEntry("rig-vrm", rev)
          ]
        }) };
      }
      if (url === "/api/companion/packs") {
        return { ok: true, json: async () => ({
          resolvedAuto: { packId: "" },
          packs: [{ id: "old-2d", rev: "d1", renderer: "2d", schema: "ws-companion/v1" }]
        }) };
      }
      if (url.endsWith("pack.json?rev=r1")) return { ok: false, status: 409 };
      if (url.endsWith("pack.json?rev=r2")) return { ok: true, json: async () => vrmManifest("rig-vrm") };
      return { ok: false, status: 404 };
    }
  });
  const loader = packLoader(v => activated.push(v), () => failed.push(true));

  // Legacy 2D pack ID degrades cleanly to empty-state (null), zero failures.
  loader.load("old-2d", { routeKind: "home" });
  await new Promise(r => setImmediate(r));
  assert.equal(activated.at(-1), null);
  assert.equal(failed.length, 0);

  // Stale 409 on pack.json retries against fresh catalog revision r2.
  loader.load("auto", { routeKind: "session", harness: "example", model: "work" });
  for (let i = 0; i < 6; i++) await new Promise(r => setImmediate(r));
  assert.equal(catalogReads, 2);
  assert.equal(failed.length, 0);
  assert.equal(activated.at(-1).id, "rig-vrm");
  assert.equal(activated.at(-1).rev, "r2");
  assert.equal(activated.at(-1).renderer, "vrm");
  loader.dispose();
});

test("packLoader resolves auto on home/settings routes and unannotated VRM packs to packs[0]", async () => {
  const calls = [], activated = [], failed = [];
  const { packLoader } = companion({
    fetch: async url => {
      calls.push(url);
      if (url === "/api/companion/packs") {
        // Simulates server fallback or unannotated uploaded VRM pack on home/settings (no query params).
        return { ok: true, json: async () => ({
          resolvedAuto: { packId: "uploaded-vrm", matchedBy: "fallback" },
          packs: [vrmPackEntry("uploaded-vrm", "u1"), vrmPackEntry("second-vrm", "u2")]
        }) };
      }
      if (url.startsWith("/api/companion/packs?harness=")) {
        // Even if resolvedAuto.packId were empty in a stubbed response, client falls back to vrmPacks[0].
        return { ok: true, json: async () => ({
          resolvedAuto: { packId: "" },
          packs: [vrmPackEntry("uploaded-vrm", "u1")]
        }) };
      }
      if (url.includes("/uploaded-vrm/pack.json?rev=u1")) {
        return { ok: true, json: async () => vrmManifest("uploaded-vrm") };
      }
      return { ok: false, status: 404 };
    }
  });
  const loader = packLoader(v => activated.push(v), () => failed.push(true));

  loader.load("auto", { routeKind: "home" });
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.equal(calls[0], "/api/companion/packs");
  assert.equal(failed.length, 0);
  assert.equal(activated.at(-1)?.id, "uploaded-vrm");

  loader.load("auto", { routeKind: "session", harness: "claude" });
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.equal(failed.length, 0);
  assert.equal(activated.at(-1)?.id, "uploaded-vrm");
  loader.dispose();
});

test("packLoader reports unrecoverable fetch/manifest errors via failed() and resets wanted for retry", async () => {
  let attempt = 0;
  const activated = [], failed = [];
  const { packLoader } = companion({
    fetch: async url => {
      if (url === "/api/companion/packs") {
        attempt++;
        if (attempt === 1) return { ok: false, status: 500 };
        return { ok: true, json: async () => ({
          resolvedAuto: { packId: "ok-vrm", matchedBy: "fallback" },
          packs: [vrmPackEntry("ok-vrm", "r1")]
        }) };
      }
      if (url.includes("/ok-vrm/pack.json?rev=r1")) {
        if (attempt === 2) return { ok: true, json: async () => ({ schema: "bad-schema", id: "ok-vrm", model: "avatar.vrm" }) };
        return { ok: true, json: async () => vrmManifest("ok-vrm") };
      }
      return { ok: false, status: 404 };
    }
  });
  const loader = packLoader(v => activated.push(v), () => failed.push(true));

  // First load hits 500 -> failed() called and wanted cleared.
  loader.load("ok-vrm", { routeKind: "home" });
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.equal(failed.length, 1);
  assert.equal(activated.length, 0);

  // Same selector without force retries because wanted was reset on failure;
  // invalid manifest also triggers failed() and resets wanted.
  loader.load("ok-vrm", { routeKind: "home" });
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.equal(failed.length, 2);
  assert.equal(activated.length, 0);

  // Third load with same selector succeeds once server returns a valid VRM manifest.
  loader.load("ok-vrm", { routeKind: "home" });
  for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r));
  assert.equal(failed.length, 2);
  assert.equal(activated.length, 1);
  assert.equal(activated[0].id, "ok-vrm");
  loader.dispose();
});

test("superseded VRM pack loads ignore stale responses after switching packs", async () => {
  let releaseOld, signalOld;
  const stale = new Promise(done => { releaseOld = done; });
  const seen = [];
  const { packLoader } = companion({
    fetch: async url => {
      if (url.startsWith("/api/companion/packs?")) return { ok: true, json: async () => ({ resolvedAuto: { packId: "old-vrm" }, packs: [vrmPackEntry("old-vrm", "r1")] }) };
      if (url === "/api/companion/packs") return { ok: true, json: async () => ({ resolvedAuto: { packId: "next-vrm" }, packs: [vrmPackEntry("next-vrm", "r2")] }) };
      if (url.includes("/old-vrm/pack.json")) {
        signalOld();
        await stale;
        return { ok: true, json: async () => vrmManifest("old-vrm") };
      }
      if (url.includes("/next-vrm/pack.json")) return { ok: true, json: async () => vrmManifest("next-vrm") };
      return { ok: false, status: 404 };
    }
  });
  const ready = new Promise(done => { signalOld = done; });
  let loader;
  const mounted = new Promise((done, fail) => {
    loader = packLoader(value => { seen.push(value?.id ?? null); if (value?.id === "next-vrm") done(); }, () => fail(new Error("unexpected pack failure")));
  });
  loader.load("auto", { routeKind: "session", model: "old" });
  await ready;
  loader.load("auto", { routeKind: "settings", model: "old" });
  await mounted;
  releaseOld();
  await new Promise(done => setImmediate(done));
  assert.deepEqual(seen, ["next-vrm"]);
  loader.dispose();
});

function relayFixture() {
  let now = 10000, timer = 0, hidden = false, phase = "idle", children = [], rows = [], subdeep = 0, asks = [], permissions = [], treeAgents = [], completed = 0;
  const timers = new Map(), listeners = {}, posts = [], held = [];
  const doc = {
    body: {classList: {contains: () => false}},
    querySelector(selector) {
      if (selector.includes(".clive")) return {dataset: {phase, subdeep}};
      return null;
    },
    addEventListener(name, fn) { (listeners[name] ||= []).push(fn); }
  };
  const context = vm.createContext({
    doc, window: {WsShell: {companionContext: () => ({landmarks: {}})}, addEventListener() {}},
    AbortController, MutationObserver: class { observe() {} disconnect() {} }, ResizeObserver: class { observe() {} disconnect() {} },
    performance: {now: () => now}, Date: class extends Date { static now() { return now; } },
    setTimeout(fn) { timers.set(++timer, fn); return timer; }, clearTimeout(id) { timers.delete(id); },
    rid: "lead", lead: {}, boardLatest: null, TL_ASK: "ask", companionStreamReady: true,
    q: selector => selector.startsWith("#r-convlive .permwait") ? permissions : selector.startsWith("#r-tree .agent") ? treeAgents : [], boardQ: () => asks, region: () => ({}), hudReadData: () => ({roots: children, completed}),
    entriesBox: () => ({children: rows}), $: () => null, pageHidden: () => hidden,
    showRegions: () => { while (held.length) held.shift()(); }, shPost: (_, payload) => posts.push(payload),
    innerHeight: 1000, innerWidth: 1000
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "assets", "dashboard-companion-relay.js"), "utf8") + "\nthis.relay = startCompanionRelay();", context);
  function flush() { const work = [...timers.values()]; timers.clear(); work.forEach(fn => fn()); }
  function update() { now += 300; listeners.change.forEach(fn => fn()); flush(); }
  function events() { return posts.splice(0).flatMap(p => p.events); }
  flush(); events();
  return {set children(value) { children = value; }, set treeAgents(value) { treeAgents = value; }, set completed(value) { completed = value; }, get rows() { return rows; }, set rows(value) { rows = value; }, set phase(value) { phase = value; }, set subdeep(value) { subdeep = value; }, set asks(value) { asks = value; }, set permissions(value) { permissions = value; },
    update, events, posts, now: () => now,
    input() { listeners.input.forEach(fn => fn({target: {matches: () => true}})); flush(); },
    visibility(value, swap) { hidden = value; if (swap) held.push(swap); listeners.visibilitychange.forEach(fn => fn()); flush(); },
    dispose: () => context.relay.dispose()};
}

function relayRow(key, classes, {childId, ms, cause, child, label} = {}) {
  const names = new Set(classes.split(" "));
  return {dataset: {entry: key, childId, wakeCause: cause},
    hasAttribute: () => false,
    matches(selector) {
      return selector.split(", ").some(part => {
        const negative = [...part.matchAll(/:not\(([^)]+)\)/g)].map(x => x[1]);
        part = part.replace(/:not\([^)]+\)/g, "");
        const matches = s => [...s.matchAll(/\.([\w-]+)/g)].every(x => names.has(x[1])) &&
          (!s.startsWith("article") || names.has("article")) && (!s.includes("[data-board-nudge]") || names.has("board-nudge")) && (!s.includes("[data-mail-wake]") || names.has("mail-wake"));
        return matches(part) && !negative.some(matches);
      });
    },
    querySelector(selector) {
      if (selector === "time[data-ms]") return ms ? {dataset: {ms}} : null;
      if (selector === ".mpeer") return label ? {textContent: label} : null;
      if (selector.startsWith(":scope > details.mailline.")) return child === selector.split(".").pop() ? {} : null;
      return null;
    }};
}

// relayAgent is an ended-group row of the expanded tree; native marks the
// harness's own subagent, unknown a native row whose observation ended with
// the outcome unknown.
function relayAgent(id, {unknown = false, native = false} = {}) {
  const details = {dataset: {key: "agent-" + id}, querySelector: () => null};
  return {
    closest: selector => selector === ".tgroup.ended" ? {} : null,
    querySelector: selector => selector === ":scope > details[data-key]" ? details : null,
    classList: {contains: name => name === "done" || (native && name === "native")},
    matches: () => true,
    hasAttribute: name => unknown && name === "data-end-unknown"
  };
}

test("relay emits no subagent.done for a native row whose observation ended", () => {
  const f = relayFixture(), done = () => f.events().filter(e => e.kind === "subagent.done");
  f.children = [{id: "agy-native:call_1", state: "thinking", native: true}]; f.update(); f.events();
  f.children = []; f.treeAgents = [relayAgent("agy-native:call_1", {unknown: true, native: true})]; f.update();
  assert.equal(done().length, 0);
  // A native row that ended with a known end is read as done.
  f.children = [{id: "codex-native:call_2", state: "thinking", native: true}]; f.treeAgents = []; f.update(); f.events();
  f.children = []; f.treeAgents = [relayAgent("codex-native:call_2", {native: true})]; f.update();
  assert.equal(done().length, 1);
  f.dispose();
});

test("relay reads no finish from evicted native rows or a skipped transition", () => {
  const f = relayFixture(), done = () => f.events().filter(e => e.kind === "subagent.done").map(e => e.token);
  const agy = i => "agy-native:call_" + i;
  f.children = [0, 1, 2, 3, 4, 5].map(i => ({id: agy(i), state: "thinking", native: true})).concat([{id: "w", state: "thinking"}]);
  f.update(); f.events();
  // Six observations end with the outcome unknown; the finished-row cap
  // evicts call_0 before the page sees it. One ordinary child really
  // finishes and its fold raises the completed count by one.
  f.children = []; f.completed = 1;
  f.treeAgents = [1, 2, 3, 4, 5].map(i => relayAgent(agy(i), {unknown: true, native: true})).concat([relayAgent("w")]);
  f.update();
  assert.deepEqual(done(), ["subagent.done:lead:w:1"]);
  // A native row whose done transition the DOM skipped (running, then gone)
  // spends no later rise either.
  f.children = [{id: "codex-native:call_9", state: "thinking", native: true}, {id: "v", state: "thinking"}]; f.treeAgents = []; f.update(); f.events();
  f.children = [{id: "v", state: "thinking"}]; f.completed = 2; f.update();
  assert.deepEqual(done(), []);
  f.dispose();
});

test("relay reconciles both report orders, holding, resume, terminal and stale reports", () => {
  const f = relayFixture(), child = state => [{id: "c", state}];
  f.children = child("holding"); f.update(); assert.equal(f.events().filter(e => e.kind === "subagent.spawn").length, 0);
  f.children = child("thinking"); f.update(); assert.equal(f.events().filter(e => e.kind === "subagent.spawn").length, 1);
  const first = f.now();
  f.rows = [relayRow("01", "mailline recv child-report", {childId: "c", ms: first})]; f.update();
  assert.equal(f.events().filter(e => e.kind === "subagent.done").length, 1);
  f.children = child("holding"); f.update(); assert.equal(f.events().filter(e => e.kind === "subagent.done").length, 0);
  f.children = child("thinking"); f.update(); f.events();
  f.rows = [...f.rows, relayRow("02", "mailline recv child-report", {childId: "c", ms: first})]; f.update();
  assert.equal(f.events().filter(e => e.kind === "subagent.done").length, 0);
  f.children = child("holding"); f.update(); f.events();
  f.rows = [...f.rows, relayRow("03", "mailline recv child-report", {childId: "c", ms: f.now()})]; f.update();
  assert.equal(f.events().filter(e => e.kind === "subagent.done").length, 1);
  f.children = child("closed"); f.update(); assert.equal(f.events().filter(e => e.kind === "subagent.done").length, 0);
  f.children = child("thinking"); f.update(); f.events(); f.children = child("closed"); f.update();
  assert.equal(f.events().filter(e => e.kind === "subagent.done").length, 1);
  f.dispose();
});

test("relay attributes delayed reports to the prior turn without consuming the resumed turn", () => {
  const f = relayFixture(), child = (state, start = 0) => [{id: "c", state, activeSince: start, elapsedMs: 100}];
  const done = () => f.events().filter(e => e.kind === "subagent.done").map(e => e.token);
  f.children = child("thinking"); f.update(); done();
  f.children = child("holding"); f.update(); assert.deepEqual(done(), []);
  const priorStamp = f.now();
  const resumedStamp = priorStamp + 80;
  f.children = child("thinking", resumedStamp - 100); f.update(); done();
  f.rows = [relayRow("01", "mailline recv child-report", {childId: "c"})]; f.update();
  assert.deepEqual(done(), []);
  f.rows.push(relayRow("02", "mailline recv child-report", {childId: "c", ms: priorStamp})); f.update();
  assert.deepEqual(done(), ["subagent.done:lead:c:1"]);
  f.rows.push(relayRow("03", "mailline recv child-report", {childId: "c", ms: priorStamp + 1})); f.update();
  assert.deepEqual(done(), []);
  f.rows.push(relayRow("04", "mailline recv child-report", {childId: "c", ms: resumedStamp + 20})); f.update();
  assert.deepEqual(done(), ["subagent.done:lead:c:2"]);
  f.children = child("holding"); f.update();
  f.children = child("closed"); f.update();
  assert.deepEqual(done(), []);
  f.dispose();
});

test("relay preserves legacy streaming edges, phase permission and typing during thinking", () => {
  const f = relayFixture();
  f.phase = "tool"; f.update(); let events = f.events();
  assert.equal(events.filter(e => e.kind === "session.streaming").length, 1);
  assert.equal(events.filter(e => e.kind === "session.tool").length, 1);
  f.phase = "replying"; f.update(); events = f.events();
  assert.equal(events.filter(e => e.kind === "session.streaming").length, 0);
  assert.equal(events.filter(e => e.kind === "session.replying").length, 1);
  f.phase = "permission"; f.update(); events = f.events();
  assert.equal(events.find(e => e.kind === "ask.open").token, "perm:lead");
  f.phase = "thinking"; f.update(); f.events(); f.input();
  assert.equal(f.posts.at(-1).activity, "typing_user");
  f.dispose();
});

test("relay classifies peer mail and compaction without nudge or background-exit ghosts", () => {
  const f = relayFixture();
  f.rows = [relayRow("01", "mail-notification board-nudge"), relayRow("02", "mail-notification mail-wake"),
    relayRow("03", "mail-notification"), relayRow("04", "article mail-block", {child: "recv"}),
    relayRow("05", "article mail-block", {child: "sent"}), relayRow("06", "mailline recv agent-card"),
    relayRow("07", "mailline recv agent-note", {childId: "x", cause: "background_exit"}),
    relayRow("08", "sysline compaction"), relayRow("09", "sysline compaction fail")];
  f.update(); const kinds = f.events().map(e => e.kind);
  assert.equal(kinds.filter(k => k === "mail.recv").length, 2);
  assert.equal(kinds.filter(k => k === "mail.send").length, 1);
  assert.equal(kinds.filter(k => k === "session.compacted").length, 1);
  assert.equal(kinds.filter(k => k === "subagent.done").length, 0);
  f.dispose();
});

test("relay applies held regions before visibility baseline", () => {
  const f = relayFixture(); f.visibility(true);
  f.visibility(false, () => { f.rows = [relayRow("01", "mailline recv")]; });
  assert.equal(f.events().filter(e => e.kind === "mail.recv").length, 0);
  f.rows = [relayRow("01", "mailline recv"), relayRow("02", "mailline recv")]; f.update();
  assert.equal(f.events().filter(e => e.kind === "mail.recv").length, 1);
  f.dispose();
});


test("relay suppresses ambiguous reports and tombstones a short-lived child", () => {
  const f = relayFixture();
  f.children = [{id: "a", label: "shared", state: "holding"}, {id: "b", label: "shared", state: "holding"}];
  f.update(); f.events();
  f.rows = [relayRow("01", "mailline recv child-report", {label: "shared"}),
    relayRow("02", "mailline recv child-report", {childId: "short"}),
    relayRow("03", "mailline recv child-report", {childId: "short"})];
  f.update();
  const done = f.events().filter(e => e.kind === "subagent.done");
  assert.equal(done.length, 1);
  assert.ok(done[0].token.endsWith("short:1"));
  f.dispose();
});


test("relay emits canonical whiteboard and child approval tokens", () => {
  const f = relayFixture();
  f.asks = [{id: "item-42", getAttribute: () => "42", getBoundingClientRect: () => ({width: 0})}];
  f.permissions = [{closest(selector) {
    if (selector === ".ag-source") return null;
    return {querySelector: () => ({dataset: {replyId: "child"}})};
  }, querySelector: () => null}];
  f.update();
  const asks = f.events().filter(e => e.kind === "ask.open");
  assert.deepEqual(asks.map(e => e.token).sort(), ["ask:lead:42", "perm:child"]);
  assert.equal(asks.find(e => e.token === "perm:child").rid, "child");
  f.dispose();
});

test("companion resize persists completed pointer and keyboard actions, clamps and resets", () => {
  const data = new Map(), listeners = {}, attrs = {}, captures = [];
  const storage = { getItem: key => data.get(key) ?? null, setItem: (key, value) => data.set(key, value), removeItem: key => data.delete(key) };
  const C = companion();
  // The helper closes over its own window, so load it with a storage-backed window.
  let raf;
  const context = vm.createContext({requestAnimationFrame: fn => { raf = fn; return 1; }, cancelAnimationFrame: () => { raf = null; }, window: {WsCompanion: C, localStorage: storage}});
  for (const name of ["stage-signals", "stage-geometry", "stage-layout", "stage"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, `assets/dashboard-companion-${name}.js`), "utf8"), context);
  }
  const grip = {addEventListener: (name, fn) => { listeners[name] = fn; }, setAttribute: (name, value) => { attrs[name] = value; }, setPointerCapture: id => captures.push(id)};
  let size = 220, changes = 0;
  const control = C.resizeControl(grip, {}, () => size, () => { changes++; size = control.value(220, 1600, 900); });
  assert.equal(control.value(220, 1600, 900), 220);
  const event = (id, x, y) => ({pointerId: id, clientX: x, clientY: y, button: 0, preventDefault() {}});
  listeners.pointerdown(event(7, 100, 100));
  listeners.pointermove(event(7, 300, 100));
  assert.equal(size, 220, "moves wait for rAF");
  raf();
  assert.equal(size, 360);
  assert.equal(data.size, 0);
  assert.deepEqual(captures, [7]);
  listeners.pointerup(event(7, 300, 100));
  assert.equal(data.get("ws.companion.vrmHeight"), "360");
  listeners.keydown({key: "ArrowDown", preventDefault() {}});
  assert.equal(data.get("ws.companion.vrmHeight"), "356");
  const restoredGrip = {addEventListener() {}, setAttribute() {}};
  const restored = C.resizeControl(restoredGrip, {}, () => size, () => {});
  assert.equal(restored.value(220, 1600, 900), 356);
  assert.equal(control.value(220, 150, 800), 126);
  assert.equal(attrs["aria-valuemax"], "126");
  assert.equal(control.value(220, 1600, 900), 356);
  listeners.pointerdown(event(8, 100, 100));
  listeners.pointermove(event(8, -1000, 100));
  listeners.pointerup(event(8, -1000, 100));
  assert.equal(data.get("ws.companion.vrmHeight"), "152");
  listeners.pointerdown(event(9, 100, 100));
  listeners.pointermove(event(9, 900, 100));
  listeners.pointercancel(event(9, 900, 100));
  assert.equal(size, 152);
  assert.equal(data.get("ws.companion.vrmHeight"), "152");
  listeners.pointerdown(event(10, 100, 100));
  listeners.pointermove(event(10, 180, 100)); raf();
  listeners.keydown({key: "Escape"});
  assert.equal(size, 152, "Escape reverts an applied live resize");
  assert.equal(data.get("ws.companion.vrmHeight"), "152");
  listeners.keydown({key: "End", preventDefault() {}});
  assert.equal(size, 360);
  listeners.keydown({key: "Home", preventDefault() {}});
  assert.equal(size, 152);
  listeners.dblclick();
  assert.equal(data.size, 0);
  assert.equal(size, 220);
  assert.ok(changes >= 4);
});

function makeStageElement(tag) {
  const el = {
    tagName: tag.toUpperCase(), className: "", id: "", title: "", children: [], childNodes: [], dataset: {}, attrs: {}, listeners: {}, value: "", disabled: false,
    style: { setProperty(k, v) { this[k] = String(v); }, removeProperty(k) { delete this[k]; }, getPropertyValue(k) { return this[k] || ""; } }, hidden: false, textContent: "", offsetWidth: 240, offsetHeight: 200,
    classList: { add() {}, remove() {}, toggle() {}, contains: () => false },
    setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return this.attrs[k] ?? null; }, removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(type, fn) { (this.listeners[type] ||= []).push(fn); }, removeEventListener() {}, setPointerCapture() {}, remove() {}, focus() {},
    getBoundingClientRect: () => ({ left: 0, right: 240, top: 0, bottom: 260, width: 240, height: 260 }),
    append(...items) {
      for (const item of items) {
        this.childNodes.push(item);
        if (item && typeof item === "object") this.children.push(item);
      }
    },
    prepend(...items) { this.children.unshift(...items.filter(item => item && typeof item === "object")); },
    insertBefore(item) { this.append(item); },
    replaceChildren(...items) { this.children.length = 0; this.childNodes.length = 0; this.append(...items); },
    all() { return this.children.flatMap(child => [child, ...(child.all ? child.all() : [])]); },
    contains(other) { return other === this || this.all().includes(other); },
    querySelector(sel) {
      if (sel === "button") return this.all().find(c => c.tagName === "BUTTON") || null;
      return null;
    },
    querySelectorAll() { return []; }
  };
  return el;
}

function makeFakeRailDom() {
  const body = makeStageElement("body");
  const slotEl = makeStageElement("div");
  slotEl.id = "rail-companion-slot";
  slotEl.getBoundingClientRect = () => ({ left: 0, top: 620, right: 240, bottom: 880, width: 240, height: 260 });
  const railEl = makeStageElement("aside");
  railEl.id = "rail";
  railEl.offsetParent = body;
  railEl.getBoundingClientRect = () => ({ left: 0, top: 0, right: 240, bottom: 900, width: 240, height: 900 });
  railEl.querySelector = sel => sel === "#rail-companion-slot" ? slotEl : null;
  const doc = {
    documentElement: { dataset: { rid: "" }, classList: { contains: () => false }, hasAttribute: name => name === "data-sysopen" },
    body, hidden: false, activeElement: null,
    getElementById: id => id === "rail" ? railEl : (id === "rail-companion-slot" ? slotEl : null),
    createElement: makeStageElement,
    createElementNS: (_ns, tag) => makeStageElement(tag),
    addEventListener() {}, removeEventListener() {}
  };
  return { body, slotEl, railEl, doc };
}

function makeFakeVrmAdapter(opts) {
  return {
    renderer: "vrm",
    mount() { opts?.onReady?.(); },
    view(pose, _gesture, expression) {
      return { pose: pose || "stand", expression: expression || "idle", render() {} };
    },
    prop() { return { drawable: false, draw() {} }; },
    setGaze() {},
    setFx() {},
    setSoul() {},
    setSpeech() {},
    stopSpeech() {},
    resize() {},
    pause() {},
    resume() {},
    render() {},
    dispose() {},
    debugState: () => ({ ready: true, contextLost: false })
  };
}

function makeFakeMatchMedia(q) {
  return { matches: String(q || "").includes("min-width"), addEventListener() {}, removeEventListener() {} };
}

test("companion stage renders clean empty-state with zero errors when companion_pack is empty", async () => {
  const errors = [];
  const { body, slotEl, doc } = makeFakeRailDom();
  const win = {
    WsCompanion: {},
    WsShell: { companionContext: routeKind => ({ routeKind: routeKind || "session", activity: "idle", landmarks: {}, events: [] }) },
    addEventListener() {}, removeEventListener() {},
    matchMedia: makeFakeMatchMedia,
    innerWidth: 1680, innerHeight: 900, devicePixelRatio: 1
  };
  const fetches = [];
  const C = companion({
    window: win, document: doc,
    console: { ...console, error: (...a) => errors.push(a.join(" ")) },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    performance: { now: () => 0 }, wsT: key => key,
    requestAnimationFrame: () => 1, cancelAnimationFrame() {},
    fetch: async url => { fetches.push(url); return { ok: true, json: async () => ({ resolvedAuto: { packId: "" }, packs: [] }) }; }
  });

  const stage = C.mount({ pack: "", preset: "" }, () => {});
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(stage.debugState().renderer, "none");
  assert.equal(slotEl.hidden, true, "rail slot stays hidden when no VRM pack is active");
  assert.equal(body.children[0].all().filter(el => el.tagName === "CANVAS").length, 0, "empty-state mounts zero WebGL/2D canvases");
  assert.equal(fetches.length, 0, "empty companion_pack triggers zero fetches");
  assert.deepEqual(errors, [], "empty-state logs zero console errors");
  stage.dispose();
});

test("stage knocks route position, distinguish actual doze, and keep an away companion awake briefly", async t => {
  let raf, now = 0, setAway, expression, overrideBeat = "auto";
  const { body, doc } = makeFakeRailDom();
  const knocks = [], posts = [];
  const catalog = { resolvedAuto: { packId: "studio-vrm" }, packs: [vrmPackEntry("studio-vrm", "r1")] };
  const C = companion({
    window: {
      WsCompanion: {},
      WsShell: { companionContext: routeKind => ({ routeKind, activity: "idle", landmarks: {}, events: [] }) },
      addEventListener() {}, removeEventListener() {},
      matchMedia: makeFakeMatchMedia,
      innerWidth: 1680, innerHeight: 900, devicePixelRatio: 1
    },
    document: doc,
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    performance: { now: () => now },
    requestAnimationFrame: fn => { raf = fn; return 1; },
    cancelAnimationFrame: () => { raf = null; },
    wsT: key => key,
    setTimeout, clearTimeout,
    fetch: async (url, opts) => {
      if (url === "/api/companion/packs" || url.startsWith("/api/companion/packs?")) return { ok: true, json: async () => catalog };
      if (url.includes("/pack.json?")) return { ok: true, json: async () => ({
        id: "studio-vrm", schema: "ws-companion-vrm/v1", name: "Studio VRM", model: "avatar.vrm"
      }) };
      assert.equal(url, "/api/companion/knock");
      assert.equal(opts.method, "POST");
      posts.push(JSON.parse(opts.body));
      return { ok: true, status: 200 };
    }
  });
  C.focus = { away: () => false, show() {}, subscribe(fn) { setAway = fn; } };
  C.quickMenu = () => ({ rebuild() {}, measure() {}, place() {}, close() {} });
  C.makeVrmRig = (_pack, opts) => ({
    ...makeFakeVrmAdapter(opts),
    getCharacterBounds: () => ({ viewportX: 0, viewportY: 0, width: 240, height: 260 }),
    getCoLeadState: () => ({ activity: "idle", mode: "reading", overrideBeat, sleepyWeight: 0.85 }),
    view(pose, _gesture, expr) {
      expression = expr;
      return { pose, expression: expr, render() {} };
    },
    triggerKnock({ sleepy, dirX, dirY }) {
      knocks.push({ sleepy, dirX, dirY });
      return sleepy ? { kind: "wakeup_jolt", count: 1, wokeFromSleepy: true } : { kind: "knock_startle", count: 1 };
    }
  });
  const stage = C.mount({ pack: "studio-vrm", preset: "" }, () => {});
  t.after(() => stage.dispose());
  for (let i = 0; i < 4; i++) await new Promise(resolve => setImmediate(resolve));

  const step = () => {
    const fn = raf;
    assert.ok(fn, "expected scheduled animation frame");
    now += 50;
    fn(now);
  };
  const character = body.all().find(el => el.className === "ws-companion-character");
  const fx = body.all().find(el => el.className === "ws-companion-knock-fx");
  const click = event => character.listeners.click[0](event);
  step();
  click({ detail: 1, clientX: 60, clientY: 195 });
  assert.deepEqual(knocks.at(-1), { sleepy: false, dirX: -0.5, dirY: 0.5 });
  assert.deepEqual(posts.at(-1), { kind: "knock_startle", count: 1 });
  assert.equal(fx.children[0].className, "ws-knock-ring");
  assert.equal(fx.children[0].style.left, "60px");
  assert.equal(fx.children.length, 2);
  assert.equal(fx.children[1].textContent, "톡톡");

  setAway(true);
  step();
  assert.equal(expression, "idle_doze");
  click({ detail: 0 });
  assert.deepEqual(knocks.at(-1), { sleepy: true, dirX: undefined, dirY: undefined });
  assert.deepEqual(posts.at(-1), { kind: "wakeup_jolt", count: 1 });
  assert.equal(fx.children.at(-1).className, "ws-knock-word is-wake");
  assert.equal(fx.children.at(-1).textContent, "화들짝!");
  click({ detail: 0 });
  assert.equal(knocks.at(-1).sleepy, false, "the old doze beat cannot retrigger a wake before the next frame");
  overrideBeat = "sleepy";
  click({ detail: 0 });
  assert.equal(knocks.at(-1).sleepy, true, "a newly forced sleepy beat can be woken during the grace period");
  overrideBeat = "auto";
  for (let i = 0; i < 50; i++) step();
  assert.equal(expression, "idle", "away is temporarily suppressed after waking");
  for (let i = 0; i < 12; i++) step();
  assert.equal(expression, "idle_doze", "the unchanged away state resumes after the wake grace");
});

test("companion stage renders FX spans and directed command quip safely with TTL expiry", async () => {
  let raf = null, rafId = 0, now = 0;
  const { body, doc } = makeFakeRailDom();
  const manifestData = {
    id: "studio-vrm", schema: "ws-companion-vrm/v1", name: "Studio VRM", model: "avatar.vrm"
  };
  const win = {
    WsCompanion: {},
    WsShell: { companionContext: routeKind => ({ routeKind: routeKind || "session", activity: "idle", landmarks: {}, events: [] }) },
    addEventListener() {}, removeEventListener() {},
    matchMedia: makeFakeMatchMedia,
    innerWidth: 1680, innerHeight: 900, devicePixelRatio: 1
  };
  const C = companion({
    window: win, document: doc,
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    performance: { now: () => now }, wsT: key => key,
    requestAnimationFrame: fn => { raf = fn; return ++rafId; },
    cancelAnimationFrame: () => { raf = null; },
    fetch: async url => {
      if (url.startsWith("/api/companion/packs?")) return { ok: true, json: async () => ({ resolvedAuto: { packId: "studio-vrm" }, packs: [vrmPackEntry("studio-vrm", "r1")] }) };
      if (url === "/api/companion/packs") return { ok: true, json: async () => ({ resolvedAuto: { packId: "studio-vrm" }, packs: [vrmPackEntry("studio-vrm", "r1")] }) };
      if (url.includes("/pack.json?")) return { ok: true, json: async () => manifestData };
      return { ok: false, status: 404 };
    }
  });
  C.quickMenu = () => ({ rebuild() {}, measure() {}, place() {}, close() {} });
  C.focus.away = () => false;
  const spoken = [];
  let views = 0, stopped = 0;
  C.makeVrmRig = (_, opts) => ({
    ...makeFakeVrmAdapter(opts),
    view(pose, gesture, expression) { views++; return { pose, gesture, expression, render() {} }; },
    startSpeech: text => spoken.push(text),
    stopSpeech: () => stopped++
  });

  const stage = C.mount({ pack: "studio-vrm", preset: "" }, () => {});
  for (let i = 0; i < 4; i++) await new Promise(resolve => setImmediate(resolve));
  const root = body.children[0];
  const step = (dt = 40) => {
    const fn = raf;
    raf = null;
    assert.ok(fn, "expected scheduled animation frame");
    now += dt;
    fn(now);
  };
  const fxNode = () => root.all().find(child => child.className === "ws-companion-fx");
  const quipNode = () => root.all().find(child => child.className === "ws-companion-quip");

  const send = payload => stage.command({ sessionId: "s1", ...payload });
  assert.equal(send({ quip: "too early" }), false);
  stage.reset("s1");
  step();
  stage.context({ routeKind: "session", activity: "replying", landmarks: {}, events: [{ kind: "session.replying" }] });
  for (let i = 0; i < 33; i++) step(50);
  const before = views;
  const quip = "<img src=x onerror=alert(1)>";
  assert.equal(send({ quip, ttl_ms: 15000 }), true);
  assert.equal(quipNode(), undefined);
  step();
  assert.equal(root.dataset.pose, "typing");
  assert.equal(views, before);
  assert.equal(quipNode().textContent, quip);
  assert.equal(quipNode().innerHTML, undefined);
  send({ quip, ttl_ms: 15000 });
  assert.deepEqual(spoken, [quip, quip]);
  send({ fx: "alert", ttl_ms: 1000 });
  step();
  assert.equal(fxNode().children[0].textContent, "!");
  assert.equal(fxNode().style.opacity, "1");
  assert.equal(root.dataset.scenario, "directed");
  assert.equal(root.dataset.pose, "typing");
  const composite = views;
  step();
  assert.equal(views, composite);
  for (let i = 0; i < 5; i++) step(50);
  assert.equal(fxNode().style.opacity, "1");
  for (let i = 0; i < 17; i++) step(50);
  assert.notEqual(root.dataset.scenario, "directed");
  assert.equal(quipNode().hidden, false);
  stage.returnHome();
  assert.equal(quipNode().hidden, true);
  send({ quip, ttl_ms: 15000 });
  stage.reset("s2");
  assert.equal(quipNode().hidden, true);
  assert.equal(stopped, 2);
  assert.equal(stage.command({ sessionId: "s2", quip, ttl_ms: 1000 }), true);
  for (let i = 0; i < 22; i++) step(50);
  assert.equal(quipNode().hidden, true);
  assert.equal(stopped, 3);
  stage.dispose();
});

test("companion commands validate IDs against the VRM vocabulary and built-in fx", () => {
  const { directedCommand, scenarioRunner } = companion();
  const runner = scenarioRunner();
  const pack = { id: "studio-vrm", renderer: "vrm", manifest: { schema: "ws-companion-vrm/v1", id: "studio-vrm", model: "avatar.vrm" } };
  const long = "<b>hi</b>\nthere " + "x".repeat(200);
  const full = directedCommand({ sessionId: "s1", scenario: "celebrate_done", expression: "happy", gesture: "nope",
    prop: "smartphone", fx: "sparkle", quip: long, ttl_ms: 60000 }, pack, runner);
  assert.equal(full.id, "celebrate_done");
  assert.equal(full.ttl, 15000, "TTL clamps to 15 s");
  assert.equal(full.beats.length, 1);
  const beat = full.beats[0];
  assert.equal(beat.expression, "happy", "known VRM expression is kept");
  assert.equal(beat.gesture, "wave", "an unknown gesture drops; the scenario's own stays");
  assert.equal(beat.prop, "smartphone", "known VRM prop is kept");
  assert.equal(beat.fx, "sparkle", "built-in fx badges are known");
  assert.equal(Array.from(full.quip).length, 140, "quips cut to 140 code points");
  assert.ok(full.quip.startsWith("<b>hi</b> there"), "control characters fold to spaces; markup stays literal text");

  const plain = directedCommand({ sessionId: "s1", expression: "ghost", gesture: "phone_buzz", ttl_ms: 10 }, pack, runner);
  assert.equal(plain.id, "directed");
  assert.equal(plain.ttl, 1000, "TTL clamps to 1 s");
  assert.deepEqual(JSON.parse(JSON.stringify(plain.beats)),
    [{ gesture: "phone_buzz" }],
    "unknown expression drops while valid VRM gesture stays");
  assert.equal(directedCommand({ sessionId: "s1", scenario: "no_such", expression: "Bad ID!", fx: "nope", quip: " \n " },
    pack, runner), null, "a command with nothing valid is dropped");
  assert.equal(directedCommand({ sessionId: "s1", prop: "smartphone" }, null, runner), null, "no active VRM pack drops VRM props");
  assert.equal(directedCommand("not a command", pack, runner), null);
});

test("directed scenarios step, hold, and yield to urgent rules and drag", () => {
  const runner = companion().scenarioRunner(), guards = { pose: "stand" };
  runner.direct([{ expression: "happy", ms: 400 }, { expression: "oo", ms: 300 }], 0, 2000);
  runner.fire("user.poke", 150, guards);
  assert.equal(runner.tick(200).beat.expression, "happy");
  assert.equal(runner.tick(500).beat.expression, "oo");
  assert.equal(runner.tick(1900).beat.expression, "oo");
  runner.endReply();
  assert.ok(runner.tick(1950));
  assert.equal(runner.tick(2000), null);
  for (const [event, id] of [["ask.open", "attention_point"], ["session.error", "gloom_fail"], ["user.drag", "drag_dangle"]]) {
    runner.reset();
    runner.direct({ expression: "happy" }, 0, 2000);
    runner.fire(event, 100, guards);
    assert.equal(runner.tick(200, true).entry.id, id);
    assert.equal(runner.direct({ expression: "cry" }, 200, 1000), false);
  }
});

test("companion gear and quick menu delegate to openSettings without creating a floating modal", async () => {
  let raf = null, now = 0;
  const openedBy = [];
  const { body, doc } = makeFakeRailDom();
  const win = {
    WsCompanion: {},
    WsShell: { companionContext: routeKind => ({ routeKind: routeKind || "session", activity: "idle", landmarks: {}, events: [] }) },
    addEventListener() {}, removeEventListener() {},
    matchMedia: makeFakeMatchMedia,
    innerWidth: 1680, innerHeight: 900, devicePixelRatio: 1
  };
  const manifestData = { id: "studio-vrm", schema: "ws-companion-vrm/v1", name: "Studio VRM", model: "avatar.vrm" };
  const packs = { resolvedAuto: { packId: "studio-vrm" }, packs: [vrmPackEntry("studio-vrm", "r1")] };
  const C = companion({
    window: win, document: doc,
    ResizeObserver: class { observe() {} disconnect() {} }, MutationObserver: class { observe() {} disconnect() {} },
    performance: { now: () => now }, wsT: key => key,
    requestAnimationFrame: fn => { raf = fn; return 1; }, cancelAnimationFrame: () => { raf = null; },
    fetch: async url => {
      if (url.includes("/pack.json?")) return { ok: true, json: async () => manifestData };
      if (url === "/api/companion/packs" || url.startsWith("/api/companion/packs?")) return { ok: true, json: async () => packs };
      return { ok: false, status: 404 };
    }
  });
  C.makeVrmRig = (_pack, opts) => makeFakeVrmAdapter(opts);
  assert.equal(C.settingsModal, undefined, "retired floating settings modal is no longer registered");

  const stage = C.mount({ pack: "studio-vrm", preset: "" }, () => {}, opener => openedBy.push(opener));
  for (let i = 0; i < 4; i++) await new Promise(resolve => setImmediate(resolve));
  const node = body.children[0];
  const hit = node.children.find(c => c.className === "ws-companion-hit");
  const dock = node.children.find(c => c.className === "ws-companion-dock");
  const grip = node.children.find(c => c.className === "ws-companion-resize");
  const menu = node.children.find(c => c.className === "ws-companion-menu");
  const character = hit.children.find(c => c.className === "ws-companion-character");
  const laptopHit = hit.children.find(c => c.className === "ws-companion-laptop-hit");
  const unreadPop = hit.children.find(c => c.className === "ws-companion-unread-pop");
  const gear = dock?.children.find(c => c.className === "ws-companion-gear");
  assert.ok(dock, "stage mounts static .ws-companion-dock directly under .ws-companion");
  assert.ok(grip, "stage mounts static .ws-companion-resize directly under .ws-companion");
  assert.ok(laptopHit, ".ws-companion-laptop-hit remains inside .ws-companion-hit");
  assert.equal(node.all().some(c => c.id === "companion-chat-btn"), false, "no #companion-chat-btn: the docked body is the messenger trigger");
  assert.deepEqual(dock.children.map(c => c.className), ["ws-companion-gear"],
    "the dock holds only the corner gear (the unread count rides the laptop pop)");
  assert.equal(menu.getAttribute("aria-label"), "js.companion.character", "the quick menu keeps the companion name");
  assert.equal(character.title || "", "", "the body has no native title: its hover pill renders data-tip");
  assert.equal(character.dataset.tip, "Open messenger");
  assert.equal(character.getAttribute("aria-label"), "Open messenger");
  assert.ok(unreadPop && unreadPop.hidden, "the laptop unread pop starts hidden inside .ws-companion-hit");
  assert.ok(gear, ".ws-companion-gear lives inside .ws-companion-dock");
  assert.equal(hit.children.some(c => c.className === "ws-companion-unread" || c.className === "ws-companion-gear" || c.className === "ws-companion-resize"),
    false, "gear and resize grip must live outside .ws-companion-hit");
  assert.equal(node.all().filter(c => c.tagName === "DIALOG").length, 0, "stage mounts no floating <dialog>");
  assert.equal(gear.hidden, false);

  // Clicking the gear closes any open quick menu and routes to openSettings(gear).
  menu.hidden = false;
  for (const fn of gear.listeners.click) fn({});
  assert.equal(menu.hidden, true, "gear click closes the quick menu");
  assert.deepEqual(openedBy, [gear]);

  // Opening the quick menu includes the Settings action, which closes the menu and routes to openSettings(character).
  // The body's aria-expanded describes the messenger dialog: the context menu never writes it.
  character.setAttribute("aria-expanded", "true");
  for (const fn of character.listeners.contextmenu || []) fn({ preventDefault() {} });
  assert.equal(menu.hidden, false);
  assert.equal(character.getAttribute("aria-expanded"), "true", "opening the quick menu leaves the messenger's aria-expanded alone");
  const settingsBtn = menu.children.find(c => c.tagName === "BUTTON" && c.textContent === "js.companion.settings");
  assert.ok(settingsBtn, "quick menu includes a Settings button");
  for (const fn of settingsBtn.listeners.click) fn({});
  assert.equal(menu.hidden, true);
  assert.equal(character.getAttribute("aria-expanded"), "true", "closing the quick menu leaves the messenger's aria-expanded alone");
  character.setAttribute("aria-expanded", "false");
  assert.deepEqual(openedBy, [gear, character]);

  stage.dispose();

  // Without an openSettings callback, the gear button stays hidden.
  body.children = [];
  const stageNoSettings = C.mount({ pack: "studio-vrm", preset: "" }, () => {});
  const hiddenGear = body.children[0].all().find(c => c.className === "ws-companion-gear");
  assert.equal(hiddenGear.hidden, true);
  stageNoSettings.dispose();
});

function focusHarness(visibility = "visible") {
  const listeners = {}, calls = [];
  const doc = { visibilityState: visibility, addEventListener: (name, fn) => { listeners[name] = fn; } };
  const env = { document: doc, fetch: (url, init) => {
    const call = { url, ...init, body: JSON.parse(init.body) };
    calls.push(call);
    return env.respond(call);
  }, respond: () => Promise.resolve({ ok: true, status: 204 }) };
  const reporter = companion().focusReporter(env);
  const bodies = () => calls.map(c => c.body);
  const hide = state => { doc.visibilityState = state; listeners.visibilitychange(); };
  return { reporter, calls, bodies, env, hide };
}

const agentConfig = { enabled: true, director: "agent", pack: "auto" };

test("companion focus reports the shown session and resolved pack on switches and dedups", () => {
  const { reporter, calls, bodies } = focusHarness();
  reporter.config(agentConfig);
  reporter.show("rid1", "default");
  assert.equal(calls.length, 0, "no token yet");
  reporter.token("t1");
  assert.deepEqual(bodies(), [{ token: "t1", sessionId: "rid1", pack: "default" }]);
  assert.equal(calls[0].url, "/api/companion/focus");
  assert.equal(calls[0].method, "POST");
  assert.equal(calls[0].credentials, "same-origin");
  assert.equal(calls[0].headers["Content-Type"], "application/json");
  reporter.show("rid1", "default");
  reporter.config({ ...agentConfig, preset: "other" });
  assert.equal(calls.length, 1, "same token, session and pack are not re-sent");
  reporter.show("rid2", "default");
  reporter.show("rid2", "mint");
  assert.deepEqual(bodies().slice(1), [{ token: "t1", sessionId: "rid2", pack: "default" }, { token: "t1", sessionId: "rid2", pack: "mint" }]);
  reporter.show("rid2", "");
  assert.deepEqual(bodies().at(-1), { token: "t1", sessionId: "", pack: "" }, "an unresolved pack clears");
  reporter.show("", "");
  assert.equal(calls.length, 4, "a second clear is not re-sent");
});

test("companion focus clears as away when hidden and reports again, waking, when visible", () => {
  const { reporter, bodies, hide } = focusHarness();
  reporter.config(agentConfig);
  reporter.token("t1");
  reporter.show("rid1", "default");
  hide("hidden");
  assert.deepEqual(bodies().slice(1), [{ token: "t1", sessionId: "", pack: "", away: true }], "a hidden tab is away at once, in the one clear");
  hide("hidden");
  reporter.show("rid2", "default");
  assert.equal(bodies().length, 2, "nothing is sent while hidden");
  hide("visible");
  assert.deepEqual(bodies().at(-1), { token: "t1", sessionId: "rid2", pack: "default", away: false });
  assert.equal(bodies().length, 3);
  reporter.show("rid3", "default");
  assert.deepEqual(bodies().at(-1), { token: "t1", sessionId: "rid3", pack: "default" }, "an active report omits away");
});

test("companion focus sends nothing in rules mode or when disabled", () => {
  const { reporter, calls, hide } = focusHarness();
  reporter.token("t1");
  reporter.show("rid1", "default");
  for (const config of [{ enabled: true, director: "rules" }, { enabled: false, director: "agent" }, { director: "agent" }, null]) {
    reporter.config(config);
    reporter.show("rid2", "default");
    hide("hidden");
    hide("visible");
    reporter.token("t2");
  }
  assert.equal(calls.length, 0);
});

test("companion focus clears on leaving agent mode and reports on token change", () => {
  const { reporter, bodies } = focusHarness();
  reporter.token("t1");
  reporter.show("rid1", "default");
  reporter.config(agentConfig);
  assert.deepEqual(bodies(), [{ token: "t1", sessionId: "rid1", pack: "default" }]);
  reporter.token("t2");
  assert.deepEqual(bodies().at(-1), { token: "t2", sessionId: "rid1", pack: "default" }, "a reconnect reports again");
  reporter.config({ ...agentConfig, director: "rules" });
  assert.deepEqual(bodies().at(-1), { token: "t2", sessionId: "", pack: "" });
  assert.equal(bodies().length, 3);
  reporter.config({ ...agentConfig, enabled: false });
  assert.equal(bodies().length, 3, "no repeat clear");
  reporter.config(agentConfig);
  assert.deepEqual(bodies().at(-1), { token: "t2", sessionId: "rid1", pack: "default" });
  reporter.config({ ...agentConfig, enabled: false });
  assert.deepEqual(bodies().at(-1), { token: "t2", sessionId: "", pack: "" });
  reporter.token("t3");
  assert.equal(bodies().length, 5, "a new token after a clear sends nothing");
});

test("companion focus ignores refusals, a gone stream, an older daemon and network errors", async () => {
  for (const respond of [
    () => Promise.resolve({ ok: false, status: 404 }),
    () => Promise.resolve({ ok: false, status: 410 }),
    () => Promise.resolve({ ok: false, status: 403 }),
    () => Promise.reject(new Error("offline")),
    () => { throw new Error("sync failure"); }
  ]) {
    const { reporter, calls, env } = focusHarness();
    env.respond = respond;
    reporter.config(agentConfig);
    reporter.token("t1");
    reporter.show("rid1", "default");
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(calls.length, 1, "no retry after a failure");
    reporter.show("rid2", "default");
    assert.equal(calls.length, 2, "later state changes still report");
  }
});

test("scene metadata matches TypeScript, manifest order, and every locale", async () => {
  const window = {};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-scenes.js"), "utf8"), {window});
  const registry = window.WsCompanionScenes;
  const {pathToFileURL} = require("node:url");
  const meta = await import(pathToFileURL(path.join(__dirname, "../../frontend/src/companion-scene/views.ts")).href);
  assert.deepEqual(JSON.parse(JSON.stringify(registry.VIEWS)), meta.SCENE_VIEWS);
  const manifest = JSON.parse(fs.readFileSync(path.join(__dirname, "../../../agents-plugin-wsflow/dashboard-config-manifest.json"), "utf8"));
  assert.deepEqual(Array.from(registry.SCENES), manifest.keys.find(k => k.key === "dashboard.companion_stage_scene").enum);
  const tables = path.join(__dirname, "../wsi18n/tables");
  const locales = fs.readdirSync(tables).filter(f => f.endsWith(".json"));
  assert.equal(locales.length, 11);
  for (const file of locales) {
    const table = JSON.parse(fs.readFileSync(path.join(tables, file), "utf8"));
    for (const key of [...Object.values(registry.SCENE_LABELS), ...Object.values(registry.VIEWS).flat().map(v => v.labelKey)]) assert.ok(table[key]?.trim(), `${file}: ${key}`);
  }
  assert.equal(registry.resolveView("colosseum", "outlook").id, "grand-rim");
});

test("quick menu gates scene choices, preserves foreign views and reports failed writes", async () => {
  const doc = makeStageElement("document");
  doc.documentElement = {hasAttribute: () => writable};
  doc.createElement = makeStageElement;
  let writable = false, cfg = {stageScene: "colosseum", stageSceneView: "outlook"};
  const window = {}, toasts = [], writes = [];
  window.WsToast = {show: (...args) => toasts.push(args)};
  const C = companion({window, document: doc, wsT: k => k});
  const node = makeStageElement("div"), hit = makeStageElement("button"), menu = makeStageElement("div");
  node.append(hit, menu);
  const controls = C.quickMenu(node, hit, menu, {signal: {aborted: false}}, {
    getConfig: () => cfg, setConfig: async (key, value) => {writes.push({key, value}); throw Error();},
    returnHome() {}, resetSize() {}, mute() {}
  });
  const selects = () => menu.all().filter(n => n.tagName === "SELECT");
  controls.rebuild(); assert.equal(selects().length, 0);
  writable = true; controls.rebuild();
  assert.deepEqual(selects()[0].children.map(o => o.value), Array.from(window.WsCompanionScenes.SCENES));
  assert.equal(selects()[1].children.length, 5);
  assert.equal(selects()[1].value, "grand-rim");
  assert.equal(cfg.stageSceneView, "outlook");
  selects()[0].value = "moraine";
  await selects()[0].listeners.change[0]();
  assert.deepEqual(writes, [{key: "dashboard.companion_stage_scene", value: "moraine"}]);
  assert.equal(toasts[0][0], "js.companion.settings_failed");
  assert.equal(selects()[0].value, "colosseum");
  for (const scene of ["moraine", "off", "ocean"]) {
    cfg = {...cfg, stageScene: scene}; controls.rebuild(); assert.equal(selects().length, scene === "off" ? 1 : 2);
  }
  cfg = {...cfg, stageScene: "ocean"}; controls.rebuild();
  const modeSelect = selects()[1];
  assert.equal(modeSelect.dataset.configKey, "dashboard.companion_window_mode");
  modeSelect.value = "menu-full";
  await modeSelect.listeners.change[0]();
  assert.deepEqual(writes.at(-1), {key: "dashboard.companion_window_mode", value: "menu-full"});
  assert.equal(toasts.at(-1)[0], "js.companion.settings_failed");
  let focused = false; hit.focus = () => {focused = true;};
  hit.listeners.keydown[0]({key: "F10", shiftKey: true, preventDefault() {}});
  doc.listeners.keydown[0]({key: "Escape"});
  assert.equal(menu.hidden, true); assert.equal(focused, true);
  menu.hidden = false; doc.listeners.pointerdown[0]({target: {}}); assert.equal(menu.hidden, true);
});

test("quick menu preserves select focus across changes and rebuilds without stale value flash", async () => {
  const doc = makeStageElement("document");
  doc.documentElement = {hasAttribute: () => true};
  doc.createElement = tag => {
    const el = makeStageElement(tag);
    el.focus = () => { doc.activeElement = el; };
    return el;
  };
  let cfg = {stageScene: "colosseum", stageSceneView: "grand-rim"};
  let failWrite = false;
  const window = {}, toasts = [];
  window.WsToast = {show: (...args) => toasts.push(args)};
  const C = companion({window, document: doc, wsT: k => k});
  const node = makeStageElement("div"), hit = makeStageElement("button"), menu = makeStageElement("div");
  menu.hidden = false;
  node.append(hit, menu);
  const controls = C.quickMenu(node, hit, menu, {signal: {aborted: false}}, {
    getConfig: () => cfg,
    setConfig: async () => { if (failWrite) throw new Error("fail"); },
    returnHome() {}, resetSize() {}, mute() {}
  });
  const selects = () => menu.all().filter(n => n.tagName === "SELECT");
  controls.rebuild();
  const sceneSel = selects()[0];
  sceneSel.focus();
  sceneSel.value = "moraine";
  // Successful write before SSE arrives keeps the chosen value and focus without reverting to stale config.
  await sceneSel.listeners.change[0]();
  assert.equal(sceneSel.value, "moraine");
  assert.equal(sceneSel.disabled, false);
  assert.equal(doc.activeElement, sceneSel);

  // Live SSE rebuild while View select has focus preserves focus on View, or falls back to Scene when View disappears.
  const viewSel = selects()[1];
  viewSel.focus();
  cfg = {stageScene: "colosseum", stageSceneView: "sunbeam"};
  controls.rebuild();
  assert.equal(doc.activeElement, selects()[1]);
  assert.equal(selects()[1].value, "sunbeam");

  cfg = {stageScene: "moraine", stageSceneView: "sunbeam"};
  controls.rebuild();
  assert.equal(selects().length, 2);
  assert.equal(doc.activeElement, selects()[0]);

  const modeSel = selects()[1];
  modeSel.focus(); modeSel.value = "menu-full";
  await modeSel.listeners.change[0]();
  cfg = {...cfg, windowMode: "menu-full"}; controls.rebuild();
  assert.equal(doc.activeElement, selects()[1]);
  assert.equal(selects()[1].value, "menu-full");

  // Failed write reverts value and restores focus to the rebuilt select.
  failWrite = true;
  selects()[0].focus();
  selects()[0].value = "colosseum";
  await selects()[0].listeners.change[0]();
  assert.equal(selects()[0].value, "moraine");
  assert.equal(doc.activeElement, selects()[0]);
  assert.equal(toasts.length, 1);
});

test("stage scene writes use the global config endpoint and reject HTTP failures", async () => {
  const source = fs.readFileSync(path.join(__dirname, "assets/dashboard-companion-stage.js"), "utf8");
  const method = source.match(/async setConfig\(key, value\) \{[\s\S]*?\n      \}/)[0];
  const calls = [];
  let ok = true;
  const writer = vm.runInNewContext("({" + method + "})", {fetch: async (...args) => {calls.push(args); return {ok};}});
  await writer.setConfig("dashboard.companion_stage_scene", "moraine");
  assert.equal(calls[0][0], "/api/config/set");
  assert.equal(calls[0][1].method, "POST");
  assert.deepEqual(JSON.parse(calls[0][1].body), {scope: "global", key: "dashboard.companion_stage_scene", value: "moraine"});
  await writer.setConfig("dashboard.companion_window_mode", "menu-full");
  assert.deepEqual(JSON.parse(calls[1][1].body), {scope: "global", key: "dashboard.companion_window_mode", value: "menu-full"});
  ok = false;
  await assert.rejects(writer.setConfig("dashboard.companion_stage_scene_view", "outlook"));
});
