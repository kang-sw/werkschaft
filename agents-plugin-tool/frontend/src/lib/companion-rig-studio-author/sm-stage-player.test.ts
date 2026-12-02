import assert from "node:assert/strict";
import { test } from "node:test";
import { beatsOf, BEAT_DEFAULT_MS, BEAT_MAX_MS, BEAT_MIN_MS, clipNames, createIntentPlayer } from "./sm-stage-player.ts";
import type { PlayerDeps } from "./sm-stage-player.ts";

const settle = () => new Promise<void>(resolve => setImmediate(resolve));

/** A stage stand-in: known clips, a log of starts and halts, and timers fired by hand. */
function rig(known: string[]) {
  const log: string[] = [];
  const timers: { ms: number; fn: () => void; live: boolean }[] = [];
  const deps: PlayerDeps = {
    resolve: names => names.find(name => known.includes(name)) ?? null,
    async start(key) { log.push("start " + key); },
    halt() { log.push("halt"); },
    after(ms, fn) {
      const timer = { ms, fn, live: true };
      timers.push(timer);
      return () => { timer.live = false; };
    },
  };
  const fire = async () => {
    await settle();
    const next = timers.find(timer => timer.live);
    assert.ok(next, "a beat is waiting on its timer");
    next.live = false;
    next.fn();
    await settle();
  };
  return { log, timers, player: createIntentPlayer(deps), fire };
}

test("a single-beat intent resolves clip, then gesture, then pose, and falls back to the std library", () => {
  assert.deepEqual(clipNames({ ms: 1, pose: "wave", gesture: "nod" }), [
    "nod", "std:pose/nod", "std:motion/nod", "std:hand/nod", "wave", "std:pose/wave", "std:motion/wave", "std:hand/wave"]);
  assert.deepEqual(clipNames({ ms: 1, clip: "std:motion/wave" }), ["std:motion/wave"]);
  assert.deepEqual(clipNames({ ms: 1, expression: "happy" }), [], "an expression alone names no clip");
});

test("beats merge step over top-level fields and clamp ms", () => {
  const beats = beatsOf({ pose: "idle", expression: "joy", steps: [{ ms: 50, pose: "wave" }, { ms: 99_999 }, { ms: 0, expression: "sad" }] });
  assert.deepEqual(beats.map(beat => [beat.pose, beat.expression, beat.ms]), [
    ["wave", "joy", BEAT_MIN_MS], ["idle", "joy", BEAT_MAX_MS], ["idle", "sad", BEAT_DEFAULT_MS]]);
  assert.deepEqual(beatsOf({ pose: "wave", durationMs: 700 }).map(beat => beat.ms), [700]);
  assert.deepEqual(beatsOf({ speech: "hi" }), [], "speech alone has nothing to play");
});

test("steps play in order, each held for its ms, then the stage halts", async () => {
  const { log, timers, player, fire } = rig(["wave", "std:pose/think"]);
  const done = player.play({ steps: [{ ms: 800, pose: "wave" }, { ms: 600, pose: "think" }] });
  await settle();
  assert.deepEqual(log, ["start wave"]);
  assert.equal(player.active(), true);
  await fire();
  assert.deepEqual(log, ["start wave", "start std:pose/think"]);
  assert.deepEqual(timers.map(timer => timer.ms), [800, 600]);
  await fire();
  assert.deepEqual(await done, { played: 2, skipped: 0, cancelled: false });
  assert.deepEqual(log.at(-1), "halt");
  assert.equal(player.active(), false);
});

test("an unknown pose is skipped and the next beat still plays", async () => {
  const { log, player, fire } = rig(["wave"]);
  const done = player.play({ steps: [{ ms: 500, pose: "no-such-pose", expression: "happy" }, { ms: 500, pose: "wave" }] });
  await fire();
  await fire();
  assert.deepEqual(await done, { played: 1, skipped: 1, cancelled: false });
  assert.deepEqual(log, ["start wave", "halt"]);
});

test("a clip that fails to start is skipped, not thrown", async () => {
  const deps: PlayerDeps = {
    resolve: names => names[0] ?? null,
    async start() { throw new Error("load failed"); },
    halt() {},
    after: (_ms, fn) => { queueMicrotask(fn); return () => undefined; },
  };
  assert.deepEqual(await createIntentPlayer(deps).play({ pose: "wave" }), { played: 0, skipped: 1, cancelled: false });
});

test("play cancels the previous playback; stop halts once and ends the wait", async () => {
  const { log, player, fire } = rig(["wave", "nod"]);
  const first = player.play({ steps: [{ ms: 1000, pose: "wave" }, { ms: 1000, pose: "nod" }] });
  await settle();
  const second = player.play({ pose: "nod", durationMs: 500 });
  assert.deepEqual(await first, { played: 1, skipped: 0, cancelled: true }, "the replaced playback stops after its current beat");
  assert.ok(!log.slice(0, 3).includes("start nod") || log.indexOf("start nod") > log.indexOf("halt"), "the second beat of the first intent never starts");
  await fire();
  assert.equal((await second).cancelled, false);
  const third = player.play({ pose: "wave" });
  await settle();
  player.stop();
  assert.equal((await third).cancelled, true);
  assert.equal(player.active(), false);
  const halts = log.filter(entry => entry === "halt").length;
  player.stop();
  assert.equal(log.filter(entry => entry === "halt").length, halts, "stopping while idle does not touch the stage");
});
