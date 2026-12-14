import { test } from "node:test";
import assert from "node:assert/strict";
import { buildContext } from "./dto.ts";
import { CLASSIC_EVENT_MAP } from "./classic-map.ts";
import {
  adaptWeatherMetadata, coalesceUpdateEvents, createLiveSignals, normalizeMarkClipId, normalizeRouteKind,
  normalizeScenery, normalizeWindowMode, scrollVelocityBucket, summarizeLiveAlerts, translateUpdateClassic,
} from "./live-signals.ts";
import { UPDATE_EVENTS_MAX } from "./types.ts";
import type { StateMachineEvent } from "./types.ts";
import { createUserAlertController } from "../../user-alert.ts";
import type { UserAlertMetadata } from "../../user-alert.ts";
import { mountUserAlarms } from "../../alarm-command.ts";
import { waitUntil } from "../../../../internal/wstestutil/js/testwait.mjs";

class FakeEl {
  tagName: string;
  id = "";
  className = "";
  hidden = false;
  textContent = "";
  type = "";
  disabled = false;
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  children: FakeEl[] = [];
  parentNode: FakeEl | null = null;
  listeners = new Map<string, Set<(ev: unknown) => void>>();

  constructor(tag: string) {
    this.tagName = tag.toUpperCase();
  }
  setAttribute(k: string, v: string): void {
    this.attrs.set(k, String(v));
    if (k === "id") this.id = String(v);
  }
  getAttribute(k: string): string | null { return this.attrs.get(k) ?? null; }
  hasAttribute(k: string): boolean { return this.attrs.has(k); }
  get childNodes(): FakeEl[] { return this.children; }
  appendChild(child: FakeEl): FakeEl {
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  remove(): void {
    if (!this.parentNode) return;
    this.parentNode.children = this.parentNode.children.filter(c => c !== this);
    this.parentNode = null;
  }
  contains(node: unknown): boolean {
    if (node === this) return true;
    return this.children.some(c => c.contains(node));
  }
  querySelector(sel: string): FakeEl | null {
    const cls = sel.startsWith(".") ? sel.slice(1) : "";
    for (const c of this.children) {
      if (cls && c.className.split(/\s+/).includes(cls)) return c;
      const found = c.querySelector(sel);
      if (found) return found;
    }
    return null;
  }
  addEventListener(type: string, fn: (ev: unknown) => void): void {
    let set = this.listeners.get(type);
    if (!set) { set = new Set(); this.listeners.set(type, set); }
    set.add(fn);
  }
  removeEventListener(type: string, fn: (ev: unknown) => void): void {
    this.listeners.get(type)?.delete(fn);
  }
  focus(): void {}
}

function makeFakeAlarmDom() {
  const root = new FakeEl("html");
  root.setAttribute("data-rid", "sess-1");
  root.setAttribute("data-hosted", "1");
  root.setAttribute("data-sysopen", "1");
  const composer = new FakeEl("div");
  composer.id = "composer";
  const sbwrap = new FakeEl("div");
  sbwrap.className = "sbwrap";
  composer.appendChild(sbwrap);
  const byId = new Map<string, FakeEl>([["composer", composer]]);
  const doc = {
    activeElement: null,
    documentElement: root,
    createElement: (tag: string) => new FakeEl(tag),
    createElementNS: (_ns: string, tag: string) => new FakeEl(tag),
    getElementById: (id: string) => byId.get(id) ?? null,
    querySelector: () => null,
    addEventListener: () => {},
    removeEventListener: () => {},
  };
  return {
    doc: doc as unknown as Document,
    root: root as unknown as HTMLElement,
    composer: composer as unknown as HTMLElement,
  };
}

test("privacy allowlist: real user-alert and alarm-command hooks emit metadata only without leaking prose", async () => {
  const SECRET = "TOP_SECRET_PROSE_991";
  const events: StateMachineEvent[] = [];
  let now = 1000;
  const signals = createLiveSignals(ev => events.push(ev), () => ++now);

  // Real user-alert controller forwarding metadata into liveSignals.
  const metaLog: UserAlertMetadata[] = [];
  const alertsCtrl = createUserAlertController({
    tabId: "tab-test",
    storage: null,
    locks: null,
    createChannel: () => null,
    addStorageListener: () => () => {},
    fetchImpl: null,
    nativeNotify: () => null,
    browserNotification: () => null,
    synthesizer: {
      playNormal: () => true,
      playAlarm: () => true,
      stop: () => {},
      stopAll: () => {},
      isAlarmPlaying: () => false,
      dispose: () => {},
    },
    onMetadata(meta) {
      metaLog.push(meta);
      signals.report("alerts", meta);
    },
  });

  await alertsCtrl.receiveAlert({
    alert_id: "alert-" + SECRET,
    reply_id: "reply-" + SECRET,
    title: "Title " + SECRET,
    message: "Body " + SECRET,
    topic: "topic-" + SECRET,
    alarm_id: "alarm-" + SECRET,
    urgency: "alarm",
  });
  alertsCtrl.dismiss("alert-" + SECRET);
  alertsCtrl.dispose();

  assert.equal(metaLog.length, 2);
  assert.deepEqual(metaLog[0], { activeCount: 1, activeAlarmCount: 1, urgentActive: true, lastUrgency: "alarm", edge: "fired" });
  assert.deepEqual(metaLog[1], { activeCount: 0, activeAlarmCount: 0, urgentActive: false, lastUrgency: "alarm", edge: "dismissed" });

  // Real alarm-command controller forwarding armedCount after reload without extra fetches.
  const { doc, root, composer } = makeFakeAlarmDom();
  let getCount = 0;
  let serverAlarms = [
    { id: "al-1-" + SECRET, reply_id: "sess-1", condition: "Condition A " + SECRET, created_at: "2026-12-06T00:00:00Z" },
    { id: "al-2-" + SECRET, reply_id: "sess-1", condition: "Condition B " + SECRET, created_at: "2026-12-06T00:01:00Z" },
  ];
  let serverRev = 2;
  const fakeFetch = (async () => {
    getCount++;
    return {
      ok: true,
      status: 200,
      json: async () => ({ alarms: serverAlarms, rev: serverRev }),
    };
  }) as unknown as typeof fetch;

  const alarmHandle = mountUserAlarms({
    doc, root, composer,
    fetch: fakeFetch,
    onArmedCount(armedCount) {
      signals.report("alarms", { armedCount });
    },
  });

  alarmHandle.wake(2);
  await waitUntil(
    "first alarm fetch and alarm:state event",
    () => getCount === 1 && events.some(e => e.kind === "alarm:state" && (e.payload as { armedCount: number }).armedCount === 2),
  );
  assert.equal(getCount, 1);

  // Same rev: no extra fetch, no duplicate event (mountUserAlarms uses promises only, no timers).
  alarmHandle.wake(2);
  await new Promise(r => setTimeout(r, 0));
  assert.equal(getCount, 1);

  // Higher rev with unchanged count: 1 reload fetch, 0 duplicate alarm:state events.
  serverRev = 3;
  alarmHandle.wake(3);
  await waitUntil("alarm rev 3 fetch", () => getCount === 2);
  await new Promise(r => setTimeout(r, 0));
  assert.equal(getCount, 2);

  // Higher rev with fewer alarms: emits updated count.
  serverAlarms = [serverAlarms[0]!];
  serverRev = 4;
  alarmHandle.wake(4);
  await waitUntil(
    "alarm rev 4 fetch and alarm:state update",
    () => getCount === 3 && events.some(e => e.kind === "alarm:state" && (e.payload as { armedCount: number }).armedCount === 1),
  );
  assert.equal(getCount, 3);

  alarmHandle.reset();
  alarmHandle.destroy();

  // Scenery with custom shader/weather/time strings.
  signals.report("scenery", {
    sceneKind: "custom-shader-" + SECRET,
    ...adaptWeatherMetadata({ weather: "custom-weather-" + SECRET, coverage: 2, precipIntensity: -1, note: SECRET }),
    timeOfDayPreset: "custom-tod-" + SECRET,
  });

  const ctx = buildContext({ ...signals.context(), lead: { sessionId: "sess-1" } });
  const serialized = JSON.stringify({ events, ctx, metaLog });
  assert.equal(serialized.includes(SECRET), false);

  assert.deepEqual(events.map(e => [e.kind, e.payload]), [
    ["alert:fired", { urgency: "alarm", activeCount: 1 }],
    ["alert:dismissed", { activeCount: 0 }],
    ["alarm:state", { armedCount: 2 }],
    ["alarm:state", { armedCount: 1 }],
    ["alarm:state", { armedCount: 0 }],
  ]);
  assert.deepEqual(ctx.scenery, {
    sceneKind: "unknown",
    weatherKind: "unknown",
    cloudCover: 1,
    precipitation: 0,
    timeOfDayPreset: "unknown",
  });
});

test("routeKind precedence enforces studio > settings > overview > board/convo > other", () => {
  assert.equal(normalizeRouteKind({
    mode: "rig-studio", pathname: "/settings", settingsOpen: true, overview: true, tab: "board",
  }), "studio");
  assert.equal(normalizeRouteKind({
    pathname: "/companion/studio/pack-a", settingsOpen: true, overview: true, tab: "convo",
  }), "studio");
  assert.equal(normalizeRouteKind({
    pathname: "/settings", overview: true, tab: "board",
  }), "settings");
  assert.equal(normalizeRouteKind({
    pathname: "/s/abc", settingsOpen: true, overview: true, tab: "convo",
  }), "settings");
  assert.equal(normalizeRouteKind({
    pathname: "/", overview: true, tab: "board",
  }), "overview");
  assert.equal(normalizeRouteKind({ pathname: "/s/abc", tab: "board" }), "board");
  assert.equal(normalizeRouteKind({ pathname: "/s/abc", tab: "convo" }), "convo");
  assert.equal(normalizeRouteKind({ pathname: "/insights", tab: "gallery" }), "other");
});

test("weatherKind unknown fallback, real windowMode preservation, and alert/scenery normalization", () => {
  assert.deepEqual(adaptWeatherMetadata(null), { weatherKind: "unknown", cloudCover: 0, precipitation: 0 });
  assert.deepEqual(adaptWeatherMetadata({ weather: "thunderstorm", coverage: 0.75, precipIntensity: 0.6 }), {
    weatherKind: "thunderstorm", cloudCover: 0.75, precipitation: 0.6,
  });
  assert.deepEqual(adaptWeatherMetadata({ weather: "hurricane", coverage: NaN, precipIntensity: 9 }), {
    weatherKind: "unknown", cloudCover: 0, precipitation: 1,
  });
  assert.deepEqual(normalizeScenery({ sceneKind: "midwater", weatherKind: "fog", cloudCover: 0.4, precipitation: 0.1, timeOfDayPreset: "blue" }), {
    sceneKind: "midwater", weatherKind: "fog", cloudCover: 0.4, precipitation: 0.1, timeOfDayPreset: "blue",
  });
  for (const mode of ["bottom", "scene-front", "menu-slot", "menu-full"] as const) {
    assert.equal(normalizeWindowMode(mode), mode);
  }
  assert.equal(normalizeWindowMode("invalid-mode"), "bottom");
  assert.equal(scrollVelocityBucket(12.6), 13);
  assert.equal(scrollVelocityBucket(-999), -100);
  assert.equal(scrollVelocityBucket(NaN), 0);
  assert.deepEqual(summarizeLiveAlerts([{ urgency: "normal" }, { urgency: "alarm" }], "alarm"), {
    activeCount: 2, activeAlarmCount: 1, urgentActive: true, lastUrgency: "alarm",
  });
});

test("change-only emission, silent hydration, and messenger read/unread direction", () => {
  const events: StateMachineEvent[] = [];
  let t = 500;
  const signals = createLiveSignals(ev => events.push(ev), () => ++t);

  // Silent hydration sets context without emitting startup events.
  signals.report("ui", { windowMode: "menu-slot", routeKind: "convo", focused: true, hover: "stage", scrollVelocity: 0, silent: true });
  signals.report("messenger", { open: true, unreadCount: 2 }, { silent: true });
  assert.equal(events.length, 0);
  assert.equal(signals.context().ui.windowMode, "menu-slot");
  assert.equal(signals.snapshot().messenger.open, true);
  assert.equal(signals.snapshot().messenger.unreadCount, 2);

  // Re-reporting identical values emits nothing.
  signals.report("ui", { windowMode: "menu-slot", routeKind: "convo", focused: true, hover: "stage", scrollVelocity: 0 });
  signals.report("messenger", { open: true, unreadCount: 2 });
  assert.equal(events.length, 0);

  // Real transitions emit once each; messenger decrease emits messenger:read, increase emits messenger:unread.
  signals.report("ui", { windowMode: "menu-full", route: { pathname: "/settings" }, focused: false, hover: "rail", scrollVelocity: 14.2 });
  signals.report("messenger", { open: false, unreadCount: 0 });
  signals.report("messenger", { unreadCount: 3 });

  assert.deepEqual(events.map(e => [e.kind, e.payload]), [
    ["ui:window_mode", { windowMode: "menu-full" }],
    ["ui:route_change", { routeKind: "settings" }],
    ["ui:focus_change", { focused: false }],
    ["ui:pointer", { hover: "rail", action: "hover" }],
    ["ui:scroll", { scrollVelocity: 14 }],
    ["messenger:close", {}],
    ["messenger:read", { unreadCount: 0 }],
    ["messenger:unread", { unreadCount: 3 }],
  ]);
});

test("coalesceUpdateEvents keeps latest hover/scroll while preserving discrete click/poke and max cap", () => {
  const q: StateMachineEvent[] = [];
  coalesceUpdateEvents(q, { kind: "ui:pointer", atMs: 1, payload: { hover: "rail", action: "hover" } });
  coalesceUpdateEvents(q, { kind: "ui:scroll", atMs: 2, payload: { scrollVelocity: 10 } });
  coalesceUpdateEvents(q, { kind: "ui:pointer", atMs: 3, payload: { hover: "stage", action: "click" } });
  coalesceUpdateEvents(q, { kind: "ui:pointer", atMs: 4, payload: { hover: "stage", action: "poke" } });
  coalesceUpdateEvents(q, { kind: "ui:pointer", atMs: 5, payload: { hover: "composer" } });
  coalesceUpdateEvents(q, { kind: "ui:scroll", atMs: 6, payload: { scrollVelocity: -25 } });

  assert.deepEqual(q, [
    { kind: "ui:pointer", atMs: 3, payload: { hover: "stage", action: "click" } },
    { kind: "ui:pointer", atMs: 4, payload: { hover: "stage", action: "poke" } },
    { kind: "ui:pointer", atMs: 5, payload: { hover: "composer" } },
    { kind: "ui:scroll", atMs: 6, payload: { scrollVelocity: -25 } },
  ]);

  const capped: StateMachineEvent[] = [];
  let droppedTotal = 0;
  for (let i = 0; i < UPDATE_EVENTS_MAX + 5; i++) {
    droppedTotal += coalesceUpdateEvents(capped, { kind: "ui:focus_change", atMs: i, payload: { focused: i % 2 === 0 } }).dropped;
  }
  assert.equal(capped.length, UPDATE_EVENTS_MAX);
  assert.equal(droppedTotal, 5);
  assert.equal(capped[0]!.atMs, 5);
});

test("clipMark forwards std:motion/<key> as canonical timingId <key>, preserves pack keys, rejects malformed IDs, and rate-limits", () => {
  const events: StateMachineEvent[] = [];
  let now = 10_000;
  const signals = createLiveSignals(ev => events.push(ev), () => now);

  assert.equal(normalizeMarkClipId("std:motion/wave"), "wave");
  assert.equal(normalizeMarkClipId("pack_greeting"), "pack_greeting");

  // Standard layer mark canonicalizes std:motion/<key> -> <key>; pack mark keeps own clip key.
  assert.equal(signals.clipMark({ clip: "std:motion/wave", mark: "apex", timeSec: 0.35 }, 1), true);
  assert.equal(signals.clipMark({ clip: "pack_greeting", mark: "hold_start", timeSec: 0.7 }, 1), true);
  assert.deepEqual(events, [
    { kind: "clip:mark", atMs: 10_000, payload: { clip: "wave", mark: "apex", timeSec: 0.35 } },
    { kind: "clip:mark", atMs: 10_000, payload: { clip: "pack_greeting", mark: "hold_start", timeSec: 0.7 } },
  ]);

  // Malformed std and non-std IDs remain rejected by strict timingId validation.
  for (const bad of [
    { clip: "std:motion/", mark: "apex", timeSec: 0.1 },
    { clip: "std:motion/../secret", mark: "apex", timeSec: 0.1 },
    { clip: "std:motion/bad key", mark: "apex", timeSec: 0.1 },
    { clip: "std:pose/stand", mark: "apex", timeSec: 0.1 },
    { clip: "pack/secret", mark: "apex", timeSec: 0.1 },
    { clip: "wave", mark: "x".repeat(65), timeSec: 0.1 },
    { clip: "wave", mark: "apex", timeSec: Number.POSITIVE_INFINITY },
  ]) {
    assert.equal(signals.clipMark(bad, 1), false);
  }
  assert.equal(events.length, 2);

  // Per-frame cap of 4 marks (already emitted 2 in frame 1).
  assert.equal(signals.clipMark({ clip: "std:motion/wave", mark: "m3", timeSec: 0.4 }, 1), true);
  assert.equal(signals.clipMark({ clip: "std:motion/wave", mark: "m4", timeSec: 0.5 }, 1), true);
  assert.equal(signals.clipMark({ clip: "std:motion/wave", mark: "m5", timeSec: 0.6 }, 1), false);
  assert.equal(signals.diagnostics().droppedMarks, 1);

  // Rolling 1-second cap of 16 marks across frames (4 already in window).
  for (let i = 0; i < 12; i++) {
    now += 10;
    assert.equal(signals.clipMark({ clip: "std:motion/nod", mark: "k" + i, timeSec: 0.1 }, 2 + Math.floor(i / 4)), true);
  }
  assert.equal(signals.clipMark({ clip: "std:motion/nod", mark: "over16", timeSec: 0.1 }, 99), false);
  assert.equal(signals.diagnostics().droppedMarks, 2);

  // After 1000ms elapses, window opens again.
  now += 1000;
  assert.equal(signals.clipMark({ clip: "std:motion/nod", mark: "after_sec", timeSec: 0.2 }, 100), true);
});

test("legacy isolation: translateUpdateClassic ignores route.switch and CLASSIC_EVENT_MAP excludes update-only kinds", () => {
  assert.equal(translateUpdateClassic("route.switch", 10, {}), null);
  assert.deepEqual(translateUpdateClassic("session.compacted", 11, {}), { kind: "session:compacted", atMs: 11, payload: {} });
  assert.deepEqual(translateUpdateClassic("session.streaming", 12, {}), { kind: "session:streaming", atMs: 12, payload: {} });
  assert.deepEqual(translateUpdateClassic("mail.send", 13, {}), { kind: "mail:sent", atMs: 13, payload: {} });
  assert.deepEqual(translateUpdateClassic("daemon.reloaded", 14, {}), { kind: "daemon:reloaded", atMs: 14, payload: {} });
  assert.deepEqual(
    translateUpdateClassic("user.typing", 15, { typing: { active: true, lastTypedMs: 15, source: "browser", surface: "main-composer", text: "SECRET" } }),
    { kind: "user:typing_activity", atMs: 15, payload: { active: true, lastTypedMs: 15, source: "browser", surface: "main-composer" } },
  );

  const classicTargets = new Set(Object.values(CLASSIC_EVENT_MAP).map(v => v.event));
  for (const updateOnly of ["alert:fired", "alert:dismissed", "alarm:state", "ui:route_change", "ui:focus_change", "daemon:reloaded", "clip:mark"]) {
    assert.equal(classicTargets.has(updateOnly as StateMachineEvent["kind"]), false, updateOnly);
  }
});
