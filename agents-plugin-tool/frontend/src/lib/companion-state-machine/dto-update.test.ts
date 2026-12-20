import { test } from "node:test";
import assert from "node:assert/strict";
import { buildContext, sanitizeEvent } from "./dto.ts";
import { EVENT_PAYLOAD_KEYS } from "./types.ts";

export const UPDATE_PAYLOADS = {
  "alert:fired": { urgency: "alarm", activeCount: 2 },
  "alert:dismissed": { activeCount: 1 },
  "alarm:state": { armedCount: 3 },
  "messenger:open": {}, "messenger:close": {}, "messenger:read": { unreadCount: 0 },
  "ui:route_change": { routeKind: "convo" }, "ui:focus_change": { focused: true },
  "session:compacted": {}, "session:streaming": {}, "mail:sent": {}, "daemon:reloaded": {},
  "user:message_send": { surface: "companion-messenger" }, "brain:state": { state: "work_start" },
  "session:switch": { changed: true }, "clip:mark": { clip: "laptop_swap", mark: "custom_trough", timeSec: 0.62 },
};

test("every new event strips prose, tokens and unknown keys", () => {
  for (const [kind, payload] of Object.entries(UPDATE_PAYLOADS)) {
    const result = sanitizeEvent({ kind, atMs: 5, title: "SECRET", payload: {
      ...payload, title: "SECRET", message: "SECRET", token: "SECRET", sessionId: "SECRET",
    } });
    assert.deepEqual(result, { kind, atMs: 5, payload }, kind);
    assert.equal(JSON.stringify(result).includes("SECRET"), false);
    assert.deepEqual(Object.keys(result!.payload), EVENT_PAYLOAD_KEYS[kind as keyof typeof EVENT_PAYLOAD_KEYS]);
  }
});

test("new event enums and types reject unrecognized strings and nonfinite quantities", () => {
  for (const [kind, payload] of [
    ["alert:fired", { urgency: "SECRET" }], ["ui:route_change", { routeKind: "session" }],
    ["ui:focus_change", { focused: "true" }], ["session:switch", { changed: 1 }],
    ["brain:state", { state: "working" }], ["user:message_send", { surface: "terminal" }],
    ["clip:mark", { clip: "../secret", mark: "trough", timeSec: 1 }],
    ["clip:mark", { clip: "std:motion/wave", mark: "trough", timeSec: 1 }],
    ["clip:mark", { clip: "clip", mark: "x".repeat(65), timeSec: 1 }],
    ["clip:mark", { clip: "clip", mark: "trough", timeSec: Infinity }],
    ["alert:dismissed", { activeCount: NaN }], ["alarm:state", { armedCount: "3" }],
    ["ui:pointer", { hover: "stage", action: "SECRET" }],
  ] as const) assert.equal(sanitizeEvent({ kind, atMs: 1, payload }), null, kind);
  assert.equal(sanitizeEvent({ kind: "clip:mark", atMs: 1, payload: {} }), null);
});

test("optional click metadata keeps legacy pointer payload unchanged", () => {
  assert.deepEqual(sanitizeEvent({ kind: "ui:pointer", atMs: 1, payload: { hover: "stage" } }),
    { kind: "ui:pointer", atMs: 1, payload: { hover: "stage" } });
  assert.deepEqual(sanitizeEvent({ kind: "ui:pointer", atMs: 1, payload: { hover: "stage", action: "click", text: "SECRET" } }),
    { kind: "ui:pointer", atMs: 1, payload: { hover: "stage", action: "click" } });
});

test("new context is metadata-only with bounded enums/counts and no cloned helper", () => {
  const raw = {
    alerts: { activeCount: 1e9, activeAlarmCount: -1, urgentActive: true, lastUrgency: "alarm", title: "SECRET" },
    messenger: { open: true, unreadCount: 3, text: "SECRET" },
    ui: { routeKind: "studio", focused: true, visible: false, away: true, windowMode: "menu-slot", title: "SECRET" },
    scenery: { sceneKind: "midwater", weatherKind: "rain", cloudCover: 4, precipitation: -2,
      timeOfDayPreset: "golden", shader: "SECRET" },
    pendingLaptopSwap: true, swapLaptop: () => {}, builtin: { onEvent() {} },
  };
  const context = buildContext(raw);
  assert.deepEqual(context.alerts, { activeCount: 9999, activeAlarmCount: 0, urgentActive: true, lastUrgency: "alarm" });
  assert.deepEqual(context.scenery, { sceneKind: "midwater", weatherKind: "rain", cloudCover: 1,
    precipitation: 0, timeOfDayPreset: "golden" });
  assert.equal(context.ui.routeKind, "studio");
  assert.equal(context.ui.focused, true); assert.equal(context.ui.visible, false); assert.equal(context.ui.away, true);
  assert.equal(context.messenger.open, true); assert.equal(context.pendingLaptopSwap, true);
  assert.equal("swapLaptop" in context, false); assert.equal("builtin" in context, false);
  assert.equal(JSON.stringify(context).includes("SECRET"), false);
  assert.deepEqual(structuredClone(context), context);
});

test("custom scenery names never cross; real existing window modes remain accepted", () => {
  const c = buildContext({ scenery: { sceneKind: "SECRET", weatherKind: "SECRET", timeOfDayPreset: "SECRET" },
    ui: { routeKind: "SECRET", windowMode: "menu-full" }, alerts: { lastUrgency: "SECRET" } });
  assert.equal(c.scenery?.sceneKind, "unknown"); assert.equal(c.scenery?.weatherKind, "unknown");
  assert.equal(c.scenery?.timeOfDayPreset, "unknown"); assert.equal(c.ui.routeKind, "other");
  assert.equal(c.ui.windowMode, "menu-full"); assert.equal(c.alerts?.lastUrgency, "normal");
  assert.equal(JSON.stringify(c).includes("SECRET"), false);
});

test("notifications and knock survive DTO round trips while malformed additions drop", () => {
  const notifications = { autoCues: false, disabled: ["mail_new"] };
  assert.deepEqual(buildContext(buildContext({ notifications })).notifications, notifications);
  for (const bad of [null, {}, { autoCues: 1, disabled: [] }, { autoCues: true, disabled: [1] }]) {
    assert.equal(buildContext({ notifications: bad }).notifications, undefined);
  }
  const knock = { kind: "wakeup_jolt", count: 2 };
  const ev = { kind: "ui:pointer", atMs: 1, payload: { hover: "stage", knock } };
  assert.deepEqual(sanitizeEvent(sanitizeEvent(ev)), ev);
  for (const bad of [null, {}, { kind: "bad", count: 1 }, { kind: "annoyed_tap", count: 0 },
      { kind: "annoyed_tap", count: 1.5 }, { kind: "annoyed_tap", count: Infinity }]) {
    assert.deepEqual(sanitizeEvent({ ...ev, payload: { hover: "stage", knock: bad } })?.payload, { hover: "stage" });
  }
  assert.deepEqual(EVENT_PAYLOAD_KEYS["ui:pointer"], ["hover", "action", "knock"]);
  assert.deepEqual(EVENT_PAYLOAD_KEYS["mail:received"], []);
});

test("knock coordinates clamp and malformed axes drop independently", () => {
  for (const [axes, expected] of [
    [{}, {}], [{ dirX: 8, dirY: -9 }, { dirX: 1, dirY: -1 }],
    [{ dirX: NaN, dirY: 0.5 }, { dirY: 0.5 }],
    [{ dirX: -0.5, dirY: Infinity }, { dirX: -0.5 }],
    [{ dirX: "0", dirY: null }, {}],
    [Object.create({ dirX: 1, dirY: 1 }), {}],
  ]) {
    const result = sanitizeEvent({ kind: "ui:pointer", atMs: 1,
      payload: { hover: "stage", action: "poke", knock: Object.assign(Object.create(Object.getPrototypeOf(axes)), { kind: "annoyed_tap", count: 3 }, axes) } });
    assert.deepEqual(result, { kind: "ui:pointer", atMs: 1,
      payload: { hover: "stage", action: "poke", knock: { kind: "annoyed_tap", count: 3, ...expected } } });
  }
});

const MEMORY = { schema: 1, value: { phase: "wave", nested: { n: 1 } }, savedAtMs: 1700000000000 };

test("buildContext copies a valid memory snapshot as an independent clone and round-trips it", () => {
  const raw = { memory: structuredClone(MEMORY) };
  const context = buildContext(raw);
  assert.deepEqual(context.memory, MEMORY);
  raw.memory.value.nested.n = 99;
  assert.deepEqual(context.memory, MEMORY, "later raw mutation cannot reach the built ctx");
  context.memory!.value["phase"] = "mutated";
  assert.equal(raw.memory.value.phase, "wave");
  assert.deepEqual(buildContext(buildContext({ memory: MEMORY })).memory, MEMORY);
  assert.deepEqual(structuredClone(buildContext({ memory: MEMORY })), buildContext({ memory: MEMORY }));
});

test("buildContext omits unset, inherited and accessor memory without invoking getters", () => {
  assert.equal("memory" in buildContext({}), false);
  assert.equal("memory" in buildContext({ memory: undefined }), false);
  assert.equal("memory" in buildContext(Object.create({ memory: MEMORY })), false);
  let calls = 0;
  const raw: Record<string, unknown> = {};
  Object.defineProperty(raw, "memory", { enumerable: true, get: () => { calls++; return MEMORY; } });
  assert.equal("memory" in buildContext(raw), false);
  assert.equal(calls, 0);
});

test("buildContext drops every invalid or function-bearing memory snapshot", () => {
  const invalid: unknown[] = [
    null, [], "snapshot", { schema: 2, value: {}, savedAtMs: 1 },
    { schema: 1, value: [], savedAtMs: 1 }, { schema: 1, value: {}, savedAtMs: 1.5 },
    { schema: 1, value: {}, savedAtMs: -1 }, { schema: 1, value: {}, savedAtMs: 1, ttlMs: 5 },
    { schema: 1, value: { fn: () => 1 }, savedAtMs: 1 },
    { schema: 1, value: { n: NaN }, savedAtMs: 1 },
    { schema: 1, value: JSON.parse('{"__proto__":{}}') as unknown, savedAtMs: 1 },
    { schema: 1, value: { s: "x".repeat(1100) }, savedAtMs: 1 },
    { schema: 1, value: { a: { b: { c: { d: {} } } } }, savedAtMs: 1 },
  ];
  for (const [index, memory] of invalid.entries()) {
    assert.equal("memory" in buildContext({ memory }), false, `case ${index}`);
  }
});

test("buildContext never copies host helper functions; memory-less ctx is safe for guarded packs", () => {
  const context = buildContext({ memory: MEMORY, setMemory: () => {}, swapLaptop: () => {}, builtin: {} });
  assert.deepEqual(context.memory, MEMORY);
  assert.equal("setMemory" in context, false);
  assert.equal("swapLaptop" in context, false);
  assert.equal("builtin" in context, false);
  assert.equal(Object.values(context).some(value => typeof value === "function"), false);
  // Older-host shape (no memory, no helpers): a guarded newer pack must not crash.
  const bare = buildContext({}) as unknown as { setMemory?: (payload: unknown) => void };
  assert.doesNotThrow(() => bare.setMemory?.({ schema: 1, value: {} }));
  assert.doesNotThrow(() => bare.setMemory?.(null));
});
