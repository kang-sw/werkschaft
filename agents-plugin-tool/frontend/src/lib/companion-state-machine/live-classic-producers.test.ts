import { test } from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import vm from "node:vm";
import { createLiveSignals } from "./live-signals.ts";
import type { StateMachineEvent } from "./types.ts";
import { waitUntil } from "../../../../internal/wstestutil/js/testwait.mjs";

const { readAssetSource } = createRequire(import.meta.url)(
  "../../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };

function readAsset(name: string): string {
  return readAssetSource("wsdashboard", name);
}

function makeSignalCollector() {
  const events: StateMachineEvent[] = [];
  let t = 1000;
  const signals = createLiveSignals(ev => events.push(ev), () => ++t);
  const stateMachine = {
    reportMetadata(patch: Record<string, unknown>) {
      for (const [topic, data] of Object.entries(patch)) signals.report(topic, data);
    },
    reportSignal(kind: string, payload?: unknown) {
      return signals.event(kind, payload);
    },
  };
  return { events, signals, stateMachine };
}

test("dashboard-companion-focus.js reports away edges to WsCompanion.stateMachine", () => {
  const { signals, stateMachine } = makeSignalCollector();
  const listeners = new Map<string, Array<() => void>>();
  const doc = {
    visibilityState: "visible",
    addEventListener(type: string, fn: () => void) {
      const list = listeners.get(type) ?? [];
      list.push(fn);
      listeners.set(type, list);
    },
    removeEventListener() {},
  };
  const win = {
    WsCompanion: { levelOf: () => "avatar", stateMachine },
    addEventListener() {},
    removeEventListener() {},
  };
  const ctx = vm.createContext({ window: win, document: undefined, setTimeout, clearTimeout });
  vm.runInContext(readAsset("dashboard-companion-focus.js"), ctx);

  const reporter = (win.WsCompanion as unknown as {
    focusReporter: (env: unknown) => { dispose: () => void; away: () => boolean };
  }).focusReporter({ document: doc, window: win, setTimeout: () => 1, clearTimeout: () => {}, fetch: () => Promise.resolve() });

  doc.visibilityState = "hidden";
  for (const fn of listeners.get("visibilitychange") ?? []) fn();
  assert.equal(reporter.away(), true);
  assert.equal(signals.context().ui.away, true);

  doc.visibilityState = "visible";
  for (const fn of listeners.get("visibilitychange") ?? []) fn();
  assert.equal(reporter.away(), false);
  assert.equal(signals.context().ui.away, false);
  reporter.dispose();
});

test("dashboard-companion-stage-window.js reports real windowMode, scenery, weather unknown fallback, and clear reset", async () => {
  const { events, signals, stateMachine } = makeSignalCollector();
  let weatherCb: ((snap: unknown) => void) | null = null;
  let weatherUnsubbed = false;

  const makeEl = (tag: string) => {
    const el: Record<string, unknown> = {
      tagName: tag.toUpperCase(),
      className: "",
      dataset: {} as Record<string, string>,
      style: { getPropertyValue: () => "180px" },
      parentNode: null as unknown,
      children: [] as unknown[],
      setAttribute() {},
      removeAttribute() {},
      append(...nodes: unknown[]) {
        for (const n of nodes) {
          (n as Record<string, unknown>).parentNode = el;
          (el.children as unknown[]).push(n);
        }
      },
      after() {},
      remove() { el.parentNode = null; },
      replaceWith() {},
      closest(sel: string) { return sel === ".rail-session-panel" ? panel : null; },
    };
    return el;
  };
  const panel = makeEl("div");
  const rlist = makeEl("div");
  const rail = Object.assign(makeEl("aside"), {
    dataset: { companionDock: "rail-slot" } as Record<string, string>,
    ownerDocument: {
      hidden: false,
      createElement: makeEl,
      addEventListener() {},
      removeEventListener() {},
    },
    querySelector(sel: string) { return sel === "#rlist" ? rlist : null; },
  });

  const stageHandle = {
    bind() {},
    setPreset() {},
    setOptions() {},
    applyWeatherState() {},
    isVisible: () => true,
    dispose() {},
  };

  const win: Record<string, unknown> = {
    wsCompanionStageWindow: "/fake-stage.js",
    wsCompanionSceneModules: {},
    WsWeatherFeed: {
      subscribe(cb: (snap: unknown) => void) {
        weatherCb = cb;
        return () => { weatherUnsubbed = true; };
      },
    },
    WsCompanion: {
      stateMachine,
      stageWindowImport: () => Promise.resolve({ mount: () => Promise.resolve(stageHandle) }),
    },
  };

  class FakeMO {
    observe() {}
    disconnect() {}
  }

  const ctx = vm.createContext({ window: win, MutationObserver: FakeMO, Promise, Object, Set, parseFloat, Number });
  vm.runInContext(readAsset("dashboard-companion-stage-window.js"), ctx);

  let currentScene = "ocean";
  let currentMode = "menu-slot";
  let currentTod = "golden";
  const stageWindow = (win.WsCompanion as {
    stageWindow: (rail: unknown, scene: () => string, isIdle: () => boolean, act: () => boolean, extra: unknown) => {
      sync: () => void;
      dispose: () => void;
    };
  }).stageWindow(rail, () => currentScene, () => false, () => false, {
    windowMode: () => currentMode,
    tod: () => currentTod,
  });

  stageWindow.sync();
  await waitUntil("stageWindow mount and weather subscription", () =>
    signals.context().ui.windowMode === "menu-slot" && weatherCb !== null
  );

  assert.equal(signals.context().ui.windowMode, "menu-slot");
  assert.equal(signals.context().scenery.sceneKind, "ocean");
  assert.equal(signals.context().scenery.timeOfDayPreset, "golden");
  assert.equal(signals.context().scenery.weatherKind, "unknown");

  const emitWeather = weatherCb as ((snap: unknown) => void) | null;
  assert.ok(emitWeather, "weather feed subscribed");
  emitWeather({ adapted: { weather: "rain", coverage: 0.8, precipIntensity: 0.45 } });
  assert.deepEqual(signals.context().scenery, {
    sceneKind: "ocean", weatherKind: "rain", cloudCover: 0.8, precipitation: 0.45, timeOfDayPreset: "golden",
  });

  // Unknown weather string falls back to "unknown" without leaking.
  emitWeather({ adapted: { weather: "SECRET_SQUALL", coverage: 0.3, precipIntensity: 0.1 } });
  assert.equal(signals.context().scenery.weatherKind, "unknown");
  assert.equal(JSON.stringify(signals.context()).includes("SECRET_SQUALL"), false);

  // Switch windowMode -> emits ui:window_mode with real mode.
  currentMode = "menu-full";
  stageWindow.sync();
  assert.equal(events.some(e => e.kind === "ui:window_mode" && e.payload.windowMode === "menu-full"), true);

  // Clear/dispose resets scenery & stops weather.
  stageWindow.dispose();
  assert.equal(weatherUnsubbed, true);
  assert.equal(signals.context().scenery.sceneKind, "unknown");
  assert.equal(signals.context().scenery.weatherKind, "unknown");
  assert.equal(signals.context().ui.windowMode, "bottom");
});

test("dashboard-companion-messenger-control.js reports messenger open/close", () => {
  const { events, signals, stateMachine } = makeSignalCollector();
  const win: Record<string, unknown> = {
    innerWidth: 1400,
    WsCompanion: { stateMachine },
    addEventListener() {},
    removeEventListener() {},
  };
  const ctx = vm.createContext({ window: win, Promise, Object, Number, setTimeout, clearTimeout });
  vm.runInContext(readAsset("dashboard-companion-messenger-control.js"), ctx);

  const classes = new Set<string>(["is-closed"]);
  const popup = {
    dataset: {} as Record<string, string>,
    classList: {
      add: (c: string) => classes.add(c),
      remove: (c: string) => classes.delete(c),
    },
    setAttribute() {},
    hasAttribute: () => false,
    contains: () => false,
  };
  const S = {
    mounted: true,
    popup,
    openState: false,
    opts: {},
    brainMode: false,
    brainFrame: null,
  };
  const ctrl = (win.WsCompanionMessengerControl as {
    install: (c: unknown) => { open: (o?: unknown) => boolean; close: (o?: unknown) => boolean };
  }).install({
    S,
    t: (_k: string, fb: string) => fb,
    statusForSnapshot: () => ({}),
    docRef: () => ({ documentElement: { getAttribute: () => "dark" }, body: {} }),
    fetchImpl: () => () => Promise.resolve({ ok: false, status: 503, json: () => Promise.resolve({}) }),
    render() {},
    reposition() {},
    repositionPhased() {},
    buildDom() {},
    isBrainActive: () => false,
    dispose() {},
  });

  assert.equal(ctrl.open({ focus: false }), true);
  assert.equal(signals.context().messenger.open, true);
  assert.equal(ctrl.close(), true);
  assert.equal(signals.context().messenger.open, false);
  assert.deepEqual(events.map(e => e.kind), ["messenger:open", "messenger:close"]);
});

test("dashboard-companion-stage-signals.js reports unreadCount direction and knockBody poke", () => {
  const { events, signals, stateMachine } = makeSignalCollector();
  const win: Record<string, unknown> = {
    WsCompanion: {
      stateMachine,
      clamp: (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v)),
    },
    WsCompanionMessenger: { isBrainDenied: () => true },
  };
  const ctx = vm.createContext({
    window: win,
    performance: { now: () => 100 },
    Math,
    Number,
    Object,
    Set,
    Map,
    Array,
    setTimeout: () => 1,
    clearTimeout: () => {},
  });
  vm.runInContext(readAsset("dashboard-companion-vrm-actuators.js"), ctx);
  vm.runInContext(readAsset("dashboard-companion-stage-signals.js"), ctx);

  const rect = { left: 0, top: 0, width: 100, height: 100 };
  const S = {
    now: 500,
    beat: { expression: "idle" },
    hit: { getBoundingClientRect: () => rect },
    rig: {},
    character: { dataset: {} as Record<string, string> },
    brainUnread: { unread: 0 },
    unreadCount: 0,
    knockTimers: new Set(),
    doc: { createElement: () => ({ style: {}, dataset: {}, className: "", textContent: "", append() {} }) },
    size: 100,
    vrmHeight: 100,
  };
  const api = (win.WsCompanion as {
    stageSignals: { create: (S: unknown, deps: unknown) => { syncUnread: () => void; knockBody: (x?: number, y?: number) => void } };
  }).stageSignals.create(S, { syncUnreadPop() {} });

  S.brainUnread.unread = 3;
  api.syncUnread();
  S.brainUnread.unread = 1;
  api.syncUnread();
  api.knockBody(50, 40);

  assert.deepEqual(events.map(e => [e.kind, e.payload]), [
    ["messenger:unread", { unreadCount: 3 }],
    ["messenger:read", { unreadCount: 1 }],
    ["ui:pointer", { hover: "stage", action: "poke", knock: { kind: "knock_startle", count: 1, dirX: 0, dirY: -0.19999999999999996 } }],
  ]);
  Object.assign(rect, { left: 20, top: 30, width: 80, height: 40 });
  api.knockBody(1000, -100);
  assert.equal((events.at(-1)!.payload as any).knock.dirX, 1);
  assert.equal((events.at(-1)!.payload as any).knock.dirY, -1);
  api.knockBody();
  const keyboard = events.at(-1)!;
  assert.equal(keyboard.kind, "ui:pointer");
  assert.equal("dirX" in (keyboard.payload as any).knock, false);
  assert.equal("dirY" in (keyboard.payload as any).knock, false);
  rect.width = 0;
  api.knockBody(50, 40);
  assert.equal("dirX" in (events.at(-1)!.payload as any).knock, false);
  assert.equal("dirY" in (events.at(-1)!.payload as any).knock, false);
});

test("dashboard-notifications.js wraps daemonReloadToast for daemon:reloaded and wires user-alert onMetadata", async () => {
  const { events, signals, stateMachine } = makeSignalCollector();
  let origToastCalls = 0;
  let capturedMountOpts: { onMetadata?: (meta: unknown) => void } | null = null;

  const win: Record<string, unknown> = {
    WsCompanion: { stateMachine },
    werkschaftSecondary: false,
    wsUserAlertModule: "fake-alert-mod",
    addEventListener() {},
  };
  const doc = {
    hidden: false,
    addEventListener() {},
  };

  // Run dashboard-notifications.js inside a simulated dashboard IIFE that already defines daemonReloadToast.
  const harness = `
    (function () {
      var framed = false, hostedPage = false, shell = true, rid = "s1", WsRail = null;
      var root = { hasAttribute: function () { return false; } };
      function q() { return []; }
      function wsT(k) { return k; }
      function wsTn(k) { return k; }
      function saveDraft() {}
      function go() {}
      function toolLabel(t) { return t; }
      function daemonReloadToast(version) {
        __onOrigToast(version);
      }
      ${readAsset("dashboard-notifications.js")}
      __expose({
        triggerToast: function (v) { daemonReloadToast(v); },
        reportAlert: reportUserAlertMeta
      });
    })();
  `;

  let exposed!: { triggerToast: (v: string) => void; reportAlert: (meta: unknown) => void };
  const ctx = vm.createContext({
    window: win,
    doc,
    Promise,
    Array,
    encodeURIComponent,
    __onOrigToast: () => { origToastCalls++; },
    __expose: (api: typeof exposed) => { exposed = api; },
  });
  vm.runInContext(harness, ctx);

  // Calling daemonReloadToast in the IIFE emits daemon:reloaded AND runs original toast.
  exposed.triggerToast("0.55.3");
  assert.equal(origToastCalls, 1);
  assert.deepEqual(events.at(-1), { kind: "daemon:reloaded", atMs: 1001, payload: {} });

  // reportUserAlertMeta forwards sanitized metadata into liveSignals.
  exposed.reportAlert({ activeCount: 1, activeAlarmCount: 1, urgentActive: true, lastUrgency: "alarm", edge: "fired", title: "SECRET" });
  assert.deepEqual(events.at(-1), { kind: "alert:fired", atMs: 1002, payload: { urgency: "alarm", activeCount: 1 } });
  assert.equal(JSON.stringify(signals.context()).includes("SECRET"), false);
  assert.equal(capturedMountOpts, null);
});

test("dashboard-composer-pickers.js forwards alarm armedCount to parent shell WsCompanion.stateMachine when framed", () => {
  const { events, stateMachine } = makeSignalCollector();
  const parentWin = { WsCompanion: { stateMachine } };
  const win: Record<string, unknown> = {
    parent: parentWin,
    addEventListener() {},
  };

  const harness = `
    (function () {
      var rid = "sess-1", imgs = [], voiceInput = false;
      var ctext = null;
      var doc = { createElement: function () { return {}; } };
      var root = { hasAttribute: function () { return false; }, getAttribute: function () { return null; } };
      function $(id) { return null; }
      function region() { return null; }
      function q() { return []; }
      function wsT(k) { return k; }
      ${readAsset("dashboard-composer-pickers.js")}
      __expose({ reportUserAlarmCount: reportUserAlarmCount });
    })();
  `;

  let exposed!: { reportUserAlarmCount: (n: number) => void };
  const ctx = vm.createContext({
    window: win,
    Date,
    Object,
    Array,
    encodeURIComponent,
    __expose: (api: typeof exposed) => { exposed = api; },
  });
  vm.runInContext(harness, ctx);

  exposed.reportUserAlarmCount(3);
  exposed.reportUserAlarmCount(3);
  exposed.reportUserAlarmCount(0);

  assert.deepEqual(events.map(e => [e.kind, e.payload]), [
    ["alarm:state", { armedCount: 3 }],
    ["alarm:state", { armedCount: 0 }],
  ]);
});
