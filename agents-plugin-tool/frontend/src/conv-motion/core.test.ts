import assert from "node:assert/strict";
import test from "node:test";

import { classifyTool, createConvMotionCore, isToolInk, PALETTES, MOTION_REGISTRY, evalHermite2D } from "./core.ts";
import { CONV_MOTION_INBOUND_TYPES, CONV_MOTION_OUTBOUND_TYPES } from "./protocol.ts";
import { fakeCanvas, outbox, recordingContext } from "./test-fakes.ts";

function seeded(): () => number {
  let s = 7;
  return () => {
    s = (s * 16807) % 2147483647;
    return (s - 1) / 2147483646;
  };
}

function attached() {
  const rec = recordingContext();
  const canvas = fakeCanvas(rec);
  const box = outbox();
  const surfaces: unknown[] = [];
  const core = createConvMotionCore({
    rng: seeded(),
    emit: box.push,
    contextFor: s => { surfaces.push(s); return canvas.getContext("2d"); },
  });
  core.handle({ type: "canvas", canvas, width: 300, height: 200, dpr: 2 });
  return { rec, canvas, box, core, surfaces };
}

function geometryFor(id: number, label: string) {
  return {
    type: "geometry" as const,
    anchorX: 30, anchorY: 120, anchorVisible: true,
    entries: [{ id, gone: false, visible: true, left: 10, width: 200, x: 180, y: 60, badge: true, label }],
    spawnFx: [],
  };
}

test("classifyTool normalizes agy literal and 8-hex aliased ws MCP names", () => {
  const cases: [string, string][] = [
    ["ws/git.status", "git"],
    ["mcp_git_status", "git"],
    ["mcp_ws_git_status", "git"],
    ["mcp_wsflow_git_status", "git"],
    ["mcp_ws_ws_git_status", "file"],
    ["mcp_ws_mcp_git_status", "file"],
    ["mcp_wsflow_e9b3c778_ws_git_status", "file"],
    ["mcp_ws_ws.do", "file"],
    ["mcp_ws_mcp__ws__do", "file"],
    // The existing token fallback recognizes mailbox anywhere in the suffix.
    ["mcp_ws_mcp_ws_mailbox_send", "agent"],
    ["mcp_ws_exec_shell", "exec"],
    ["mcp_ws_e9b3c778_exec_shell", "exec"],
    ["mcp_ws_e9b3c778_git_status", "git"],
    ["mcp_wsflow_e9b3c778_whiteboard_update", "tickets"],
    ["mcp_ws_e9b3c778_agent_list", "agent"],
    ["mcp_ws_nothex99_git_status", "file"],
    ["mcp_ws_e9b3c77_git_status", "file"],
    ["mcp_ws_e9b3c7780_git_status", "file"],
    ["mcp_ws_E9B3C778_git_status", "file"],
    ["mcp_other_e9b3c778_git_status", "file"],
  ];
  for (const [name, want] of cases) assert.equal(classifyTool(name), want, name);
});

test("canvas message resolves the surface context once and sizes the backing store", () => {
  const { rec, canvas, surfaces, core } = attached();
  assert.equal(surfaces.length, 1);
  assert.equal(surfaces[0], canvas);
  assert.equal(canvas.width, 600);
  assert.equal(canvas.height, 400);
  assert.deepEqual(rec.transforms.at(-1), [2, 0, 0, 2, 0, 0]);
  core.handle({ type: "size", width: 320, height: 200, dpr: 2 });
  assert.equal(canvas.width, 640);
  const snap = core.snapshot();
  assert.equal(snap.W, 320);
  assert.equal(snap.H, 200);
  assert.equal(snap.hasSurface, true);
});

test("non-finite or empty sizes are ignored", () => {
  const { canvas, core } = attached();
  core.handle({ type: "size", width: Number.NaN, height: 10, dpr: 1 });
  core.handle({ type: "size", width: 0, height: 10, dpr: 1 });
  assert.equal(canvas.width, 600);
  assert.equal(core.snapshot().W, 300);
});

test("gate messages close canAnimate; dispose ignores later messages", () => {
  const { core } = attached();
  assert.equal(core.canAnimate(), true);
  for (const [msg, reopen] of [
    [{ type: "visibility", visible: false }, { type: "visibility", visible: true }],
    [{ type: "reducedMotion", reduced: true }, { type: "reducedMotion", reduced: false }],
    [{ type: "enabled", enabled: false }, { type: "enabled", enabled: true }],
    [{ type: "stale", stale: true }, { type: "stale", stale: false }],
    [{ type: "convo", shown: false }, { type: "convo", shown: true }],
  ] as const) {
    core.handle(msg);
    assert.equal(core.canAnimate(), false, msg.type);
    core.handle(reopen);
    assert.equal(core.canAnimate(), true, reopen.type);
  }
  core.handle({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  core.handle({ type: "dispose" });
  assert.equal(core.canAnimate(), false);
  assert.equal(core.hasActiveWork(), false);
  core.handle({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  assert.equal(core.snapshot().runnerMode, "idle");
  assert.equal(core.snapshot().hasSurface, false);
});

test("cadence: thinking alone is low-rate, a stroke burst needs every frame", () => {
  const { core } = attached();
  assert.equal(core.hasActiveWork(), false);
  core.handle({ type: "runner", mode: "thinking", catId: "thinking", reset: true, popIn: null });
  assert.equal(core.hasActiveWork(), true);
  assert.equal(core.highFps(), false);
  // The low-rate draw key ignores wall time, so unchanged state draws once.
  assert.equal(core.drawKey(1000), core.drawKey(2000));
  core.handle({ type: "arrival", id: 1, kind: "tool", braid: false });
  assert.equal(core.highFps(), true);
  assert.notEqual(core.drawKey(1000), core.drawKey(1016));
  core.handle({ type: "runner", mode: "idle", catId: "file", reset: false, popIn: null });
  core.handle({ type: "clear" });
  assert.equal(core.hasActiveWork(), false);
});

test("a tool stroke lands on its badge: flash event and +N popup in the landing frame", () => {
  const { rec, box, core } = attached();
  core.handle({ type: "arrival", id: 4, kind: "tool", braid: false });
  core.handle(geometryFor(4, "+246"));
  core.step(0.3);
  assert.equal(box.ofType("entryLanded").length, 0);
  core.step(0.2);
  assert.deepEqual(box.ofType("entryLanded"), [{ type: "entryLanded", id: 4 }]);
  core.render();
  assert.ok(rec.texts.includes("+246"), "popup label renders in the landing frame");
  assert.deepEqual(core.snapshot().popups.map(p => p.text), ["+246"]);
  assert.equal(core.snapshot().popups[0]?.entryId, 4);
  core.step(1);
  assert.deepEqual(box.ofType("entryRetired"), [{ type: "entryRetired", id: 4 }]);
});

test("a row that left the document retires its stroke on the next step", () => {
  const { box, core } = attached();
  core.handle({ type: "arrival", id: 9, kind: "user", braid: false });
  assert.equal(isToolInk("user"), false);
  core.handle({
    type: "geometry", anchorX: 30, anchorY: 120, anchorVisible: false,
    entries: [{ id: 9, gone: true, visible: false, left: 0, width: 0, x: 0, y: 0, badge: false, label: "" }],
    spawnFx: [],
  });
  core.step(0.016);
  assert.deepEqual(box.ofType("entryRetired"), [{ type: "entryRetired", id: 9 }]);
  assert.deepEqual(core.snapshot().arrivals, []);
});

test("spawn FX plans a flock, clamps rings inside the canvas and reports done", () => {
  const { rec, box, core } = attached();
  core.handle({ type: "spawnFx", id: 3, count: 3, hasTarget: true });
  const planned = box.ofType("spawnFxPlanned");
  assert.equal(planned.length, 1);
  assert.ok(planned[0]!.firstDur > 0);
  assert.equal(core.snapshot().spawnFx[0]?.length, 3);
  assert.equal(new Set(core.snapshot().spawnFx[0]).size, 3, "one flock never repeats a trajectory");
  assert.equal(core.highFps(), true);
  core.handle({
    type: "geometry", anchorX: 30, anchorY: 120, anchorVisible: true, entries: [],
    spawnFx: [{ id: 3, gone: false, visible: true, ax: -500, ay: 9999, tx: 9999, ty: -40, badgeIn: true, bw: 300, bh: 200 }],
  });
  core.step(0.2);
  core.render();
  for (const call of rec.calls) assert.ok(call.length > 0);
  core.handle({ type: "cancelSpawnFx" });
  assert.deepEqual(box.ofType("spawnFxDone"), [{ type: "spawnFxDone", id: 3 }]);
  assert.deepEqual(core.snapshot().spawnFx, []);
});

test("clear retires every stroke and flock", () => {
  const { box, core } = attached();
  core.handle({ type: "arrival", id: 1, kind: "tool", braid: false });
  core.handle({ type: "arrival", id: 2, kind: "wb", braid: false });
  core.handle({ type: "spawnFx", id: 5, count: 1, hasTarget: false });
  core.handle({ type: "pulse", fail: false });
  assert.equal(core.snapshot().impacts, 1);
  core.handle({ type: "clear" });
  assert.deepEqual(box.ofType("entryRetired").map(m => m.id), [1, 2]);
  assert.deepEqual(box.ofType("spawnFxDone").map(m => m.id), [5]);
  assert.equal(core.snapshot().impacts, 0);
});

test("theme switches the palette used by render", () => {
  const { core } = attached();
  core.handle({ type: "theme", theme: "light" });
  assert.equal(core.snapshot().theme, "light");
  core.handle({ type: "theme", theme: "dark" });
  assert.equal(core.snapshot().theme, "dark");
  assert.ok(PALETTES.light && PALETTES.dark);
  assert.ok(MOTION_REGISTRY.get("thinking"));
  const p = evalHermite2D([{ p0: [0, 0], m0: [0, 0], p1: [10, 0], m1: [0, 0] }], 1);
  assert.equal(Math.round(p.x), 10);
});

test("protocol type lists stay unique", () => {
  assert.equal(new Set(CONV_MOTION_INBOUND_TYPES).size, CONV_MOTION_INBOUND_TYPES.length);
  assert.equal(new Set(CONV_MOTION_OUTBOUND_TYPES).size, CONV_MOTION_OUTBOUND_TYPES.length);
});
