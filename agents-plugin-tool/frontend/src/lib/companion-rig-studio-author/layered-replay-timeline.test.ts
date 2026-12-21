import assert from "node:assert/strict";
import { test } from "node:test";
import {
  clampWeight, diffLayerSnapshots, LayeredEventCollector,
  LAYERED_EVENTS_MAX, LAYERED_EVENTS_MAX_BYTES,
} from "./layered-replay-events.ts";
import type { CompanionStudioLayeredEvent, LayerSnap } from "./layered-replay-events.ts";

type Rec = { [key: string]: unknown };
const snap = (id: string, clip: string, weight = 1, extra: Partial<LayerSnap> = {}): LayerSnap =>
  ({ id, clip, weight, fadingOut: false, finished: false, ...extra });
const diff = (prev: LayerSnap[], next: LayerSnap[], t = 1.25) => {
  const out: CompanionStudioLayeredEvent[] = [];
  diffLayerSnapshots(new Map(prev.map(l => [l.id, l])), next, t, e => out.push(e));
  return out;
};
const mark = (t_sec: number, name = "m"): CompanionStudioLayeredEvent =>
  ({ t_sec, type: "mark", clip: "wave", mark: name });

test("clampWeight bounds finite weights and zeroes non-finite ones", () => {
  assert.deepEqual([clampWeight(0.5), clampWeight(-1), clampWeight(2), clampWeight(Number.NaN), clampWeight(Number.POSITIVE_INFINITY)], [0.5, 0, 1, 0, 0]);
});

test("layer diff: enter, fade-in completion, and silent steady state", () => {
  assert.deepEqual(diff([], [snap("base", "wave")]),
    [{ t_sec: 1.25, type: "layer", lane: "base", clip: "wave", action: "enter" }]);
  assert.deepEqual(diff([], [snap("base", "wave", 0.4)]), [
    { t_sec: 1.25, type: "layer", lane: "base", clip: "wave", action: "enter" },
    { t_sec: 1.25, type: "fade", lane: "base", clip: "wave", phase: "in", weight: 0.4 },
  ]);
  assert.deepEqual(diff([snap("base", "wave", 0.4)], [snap("base", "wave", 1)]),
    [{ t_sec: 1.25, type: "fade", lane: "base", clip: "wave", phase: "in", weight: 1 }]);
  assert.deepEqual(diff([snap("base", "wave")], [snap("base", "wave")]), []);
  // Over-range weights clamp to full, so no fade-in is fabricated.
  assert.deepEqual(diff([], [snap("base", "wave", 2)]),
    [{ t_sec: 1.25, type: "layer", lane: "base", clip: "wave", action: "enter" }]);
});

test("layer diff: clip change, crossfade only from a positive fading-in predecessor", () => {
  assert.deepEqual(diff([snap("base", "wave")], [snap("base", "bow")]),
    [{ t_sec: 1.25, type: "layer", lane: "base", clip: "bow", action: "change" }]);
  assert.deepEqual(diff([snap("base", "wave", 0.8)], [snap("base", "bow", 0.3)]), [
    { t_sec: 1.25, type: "layer", lane: "base", clip: "bow", action: "change" },
    { t_sec: 1.25, type: "fade", lane: "base", clip: "bow", phase: "crossfade", weight: 0.3 },
  ]);
  assert.deepEqual(diff([snap("base", "wave", 0)], [snap("base", "bow", 0.3)]),
    [{ t_sec: 1.25, type: "layer", lane: "base", clip: "bow", action: "change" }]);
});

test("layer diff: fade-out to zero keeps the lane; vanishing adds fade-out then exit", () => {
  assert.deepEqual(diff([snap("base", "wave")], [snap("base", "wave", 0)]),
    [{ t_sec: 1.25, type: "fade", lane: "base", clip: "wave", phase: "out", weight: 0 }]);
  assert.deepEqual(diff([snap("base", "wave")], []), [
    { t_sec: 1.25, type: "fade", lane: "base", clip: "wave", phase: "out", weight: 0 },
    { t_sec: 1.25, type: "layer", lane: "base", clip: "wave", action: "exit" },
  ]);
  assert.deepEqual(diff([snap("base", "wave", 0)], []),
    [{ t_sec: 1.25, type: "layer", lane: "base", clip: "wave", action: "exit" }]);
  // A NaN weight clamps to zero, so it reads as a fade-out rather than vanishing silently.
  assert.deepEqual(diff([snap("base", "wave")], [snap("base", "wave", Number.NaN)]),
    [{ t_sec: 1.25, type: "fade", lane: "base", clip: "wave", phase: "out", weight: 0 }]);
});

test("layer diff: a finished tombstone exits exactly once, then a revival enters afresh", () => {
  const tomb = snap("base", "wave", 0, { finished: true });
  assert.deepEqual(diff([snap("base", "wave")], [tomb]), [
    { t_sec: 1.25, type: "fade", lane: "base", clip: "wave", phase: "out", weight: 0 },
    { t_sec: 1.25, type: "layer", lane: "base", clip: "wave", action: "exit" },
  ]);
  assert.deepEqual(diff([tomb], [tomb]), [], "repeated finished snapshots stay silent");
  assert.deepEqual(diff([], [tomb]), [], "finished without a predecessor emits nothing");
  assert.deepEqual(diff([tomb], [snap("base", "bow")]),
    [{ t_sec: 1.25, type: "layer", lane: "base", clip: "bow", action: "enter" }]);
});

test("layer diff: next-lane transitions precede exits, in snapshot order", () => {
  const out = diff(
    [snap("gone", "idle"), snap("base", "wave")],
    [snap("base", "bow", 0.5), snap("fx", "sparkle")],
  );
  assert.deepEqual(out.map(e => e.type === "layer" ? `${e.lane}:${e.action}` : e.type === "fade" ? `${e.lane}:${e.phase}` : e.type),
    ["base:change", "base:crossfade", "fx:enter", "gone:out", "gone:exit"]);
});

test("collector clamps stamps to a non-decreasing horizon, preserving fractions", () => {
  const c = new LayeredEventCollector(5);
  c.add(mark(2)); c.add(mark(1)); c.add(mark(99)); c.add(mark(Number.NaN));
  assert.deepEqual(c.events.map(e => e.t_sec), [2, 2, 5, 5]);
  const frac = new LayeredEventCollector(1);
  frac.add(mark(0.0005)); frac.add(mark(0.0004));
  assert.deepEqual(frac.events.map(e => e.t_sec), [0.0005, 0.0005], "sub-ms stamps are kept, never snapped down");
  assert.equal(frac.truncated, false);
});

test("collector caps at 256 entries and stays truncated", () => {
  const c = new LayeredEventCollector(30);
  for (let i = 0; i < LAYERED_EVENTS_MAX + 1; i++) c.add(mark(i / 1000, "m" + i));
  assert.equal(c.events.length, LAYERED_EVENTS_MAX);
  assert.equal(c.truncated, true);
  c.add(mark(29, "late"));
  assert.equal(c.events.length, LAYERED_EVENTS_MAX, "later events are dropped once truncated");
});

test("collector caps serialized bytes at 64 KiB, tripping before the count cap", () => {
  const huge = new LayeredEventCollector(30);
  huge.add(mark(0, "x".repeat(LAYERED_EVENTS_MAX_BYTES)));
  assert.equal(huge.events.length, 0);
  assert.equal(huge.truncated, true);

  const c = new LayeredEventCollector(30);
  for (let i = 0; i < LAYERED_EVENTS_MAX; i++) c.add(mark(i / 1000, "x".repeat(1000)));
  assert.equal(c.truncated, true);
  assert.ok(c.events.length < LAYERED_EVENTS_MAX, `byte cap tripped first at ${c.events.length} events`);
  assert.ok(new TextEncoder().encode(JSON.stringify(c.events)).length <= LAYERED_EVENTS_MAX_BYTES);
});

test("collector passes spawn events through with seq/ttl/anchor intact", () => {
  const c = new LayeredEventCollector(5);
  const ev: CompanionStudioLayeredEvent = {
    t_sec: 0.25, type: "spawn", id: "spark", action: "spawn", kind: "particle",
    asset_id: "sparkle", anchor: "midpoint:head:chest", seq: 3, ttl_ms: 800,
  };
  c.add(ev);
  assert.deepEqual(c.events, [ev]);
  const rec = c.events[0] as Rec;
  assert.equal(rec["seq"], 3);
});
