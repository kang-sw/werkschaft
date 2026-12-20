import assert from "node:assert/strict";
import { readdirSync } from "node:fs";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { beatsOf, BEAT_DEFAULT_MS, BEAT_MAX_MS, BEAT_MIN_MS, clipNames, createIntentPlayer } from "./sm-stage-player.ts";
import type { PlayerDeps } from "./sm-stage-player.ts";

const settle = () => new Promise<void>(resolve => setImmediate(resolve));

/** A stage stand-in: known clips, a log of beat plays and halts, and timers fired by hand. */
function rig(known: string[]) {
  const log: string[] = [];
  const seqs: number[] = [];
  const timers: { ms: number; fn: () => void; live: boolean }[] = [];
  const deps: PlayerDeps = {
    resolve: names => names.find(name => known.includes(name)) ?? null,
    async playBeat(_beat, key, seq) {
      log.push("start " + key);
      seqs.push(seq);
      return true;
    },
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
  return { log, seqs, timers, player: createIntentPlayer(deps), fire };
}

test("a single-beat intent resolves clip, then gesture, then pose, and falls back to the std library", () => {
  assert.deepEqual(clipNames({ pose: "wave", gesture: "nod" }), [
    "nod", "std:pose/nod", "std:motion/nod", "std:hand/nod", "wave", "std:pose/wave", "std:motion/wave", "std:hand/wave"]);
  assert.deepEqual(clipNames({ clip: "std:motion/wave" }), ["std:motion/wave"]);
  assert.deepEqual(clipNames({}), [], "an expression alone names no clip");
});

/** The std clips the Studio can open, read from the shipped library. */
function stdClips(): string[] {
  const root = fileURLToPath(new URL("../../../../internal/wsdashboard/assets/companion/clip-std/", import.meta.url));
  const out: string[] = [];
  for (const kind of readdirSync(root, { withFileTypes: true })) {
    if (!kind.isDirectory()) continue;
    for (const file of readdirSync(root + kind.name)) if (file.endsWith(".clip2.json")) out.push(`std:${kind.name}/${file.slice(0, -".clip2.json".length)}`);
  }
  return out;
}

test("every intent of the reference script's smoke run resolves to a shipped std clip", () => {
  const known = stdClips();
  assert.ok(known.includes("std:pose/idle-relaxed") && known.includes("std:motion/laptop_work"), "the alias targets exist");
  const resolve = (names: readonly string[]) => names.find(name => known.includes(name)) ?? null;
  const intents: [string, string?][] = [["stand"], ["typing"], ["stand", "point"], ["stand"], ["dangle"], ["stand", "headrub"], ["stand", "wave"], ["stand", "cup_hands"]];
  const keys = intents.map(([pose, gesture]) => resolve(clipNames({ pose, gesture })));
  assert.ok(keys.every(Boolean), `8/8 play: ${JSON.stringify(keys)}`);
  assert.equal(keys[0], "std:pose/idle-relaxed");
  assert.equal(keys[1], "std:motion/laptop_work");
  assert.equal(keys[7], "std:pose/idle-relaxed", "cup_hands has no std clip: the beat falls through to its pose");
});

test("a name that is not an alias never reaches the table's prototype", () => {
  assert.deepEqual(clipNames({ pose: "constructor" }).filter(name => !name.startsWith("std:") && name !== "constructor"), []);
});

test("an intent with nothing playable never halts the stage", async () => {
  const { log, player, fire } = rig([]);
  const done = player.play({ pose: "nope", durationMs: 400 });
  await fire();
  assert.deepEqual(await done, { played: 0, skipped: 1, cancelled: false });
  player.stop();
  assert.deepEqual(log, [], "the owner's timeline was never touched");
});

test("stopping while a clip is still loading cancels once and halts once", async () => {
  const log: string[] = [];
  let loaded!: (ok: boolean) => void;
  const deps: PlayerDeps = {
    resolve: names => names[0] ?? null,
    playBeat(_beat, key) { log.push("start " + key); return new Promise<boolean>(resolve => { loaded = resolve; }); },
    halt() { log.push("halt"); },
    after: () => () => undefined,
  };
  const player = createIntentPlayer(deps);
  const done = player.play({ pose: "wave" });
  await settle();
  player.stop();
  loaded(true);
  assert.deepEqual(await done, { played: 0, skipped: 0, cancelled: true });
  assert.deepEqual(log, ["start wave", "halt"]);
});

test("hold pauses the final beat's remaining time: no halt during hold, resume re-arms only the remainder", async () => {
  const { log, timers, player, fire } = rig(["wave"]);
  const done = player.play({ pose: "wave", durationMs: 400 });
  await settle();
  assert.deepEqual(log, ["start wave"]);
  const release = player.hold!();
  assert.equal(timers[0]!.live, false, "hold cancels the in-flight beat timer");
  await settle();
  assert.equal(player.active(), true, "playback is paused, not ended");
  assert.deepEqual(log, ["start wave"], "the final beat must not expire into a halt during the hold");
  release();
  assert.equal(timers.length, 2, "resume re-arms the beat timer");
  assert.ok(timers[1]!.ms > 0 && timers[1]!.ms <= 400, "only the remaining time is re-armed, got " + timers[1]!.ms);
  await fire();
  assert.deepEqual(await done, { played: 1, skipped: 0, cancelled: false });
  assert.deepEqual(log, ["start wave", "halt"], "the halt lands only after resume and the remainder");
});

test("hold fences onStep for a beat whose playBeat settles during the hold", async () => {
  const log: string[] = [];
  const timers: { ms: number; fn: () => void; live: boolean }[] = [];
  let loaded!: (ok: boolean) => void;
  const deps: PlayerDeps = {
    resolve: names => names[0] ?? null,
    playBeat(_beat, key) { log.push("start " + key); return new Promise<boolean>(resolve => { loaded = resolve; }); },
    halt() { log.push("halt"); },
    onStep(beat) { log.push("step " + (beat.pose ?? "")); },
    after(ms, fn) { const timer = { ms, fn, live: true }; timers.push(timer); return () => { timer.live = false; }; },
  };
  const player = createIntentPlayer(deps);
  const done = player.play({ pose: "wave", durationMs: 400 });
  await settle();
  const release = player.hold!();
  loaded(true);
  await settle();
  assert.deepEqual(log, ["start wave"], "onStep (and its spawn side effects) must not fire during the hold");
  release();
  await settle();
  assert.deepEqual(log, ["start wave", "step wave"], "onStep fires on resume");
  const timer = timers.find(entry => entry.live)!;
  timer.live = false;
  timer.fn();
  assert.deepEqual(await done, { played: 1, skipped: 0, cancelled: false });
  assert.deepEqual(log, ["start wave", "step wave", "halt"]);
});

test("stop during a held beat timer cancels the paused playback", async () => {
  const { log, player } = rig(["wave"]);
  const done = player.play({ pose: "wave", durationMs: 400 });
  await settle();
  const release = player.hold!();
  player.stop();
  assert.deepEqual(await done, { played: 1, skipped: 0, cancelled: true });
  assert.deepEqual(log, ["start wave", "halt"], "stop still hands the preview back exactly once");
  release();
});

test("more keeps the stage for the next playback; a later stop still hands it back", async () => {
  const { log, seqs, player, fire } = rig(["wave"]);
  const first = player.play({ pose: "wave", durationMs: 400 }, true);
  await fire();
  await first;
  assert.deepEqual(log, ["start wave"], "no halt between consecutive playbacks");
  const last = player.play({ pose: "wave", durationMs: 400 });
  await fire();
  await last;
  assert.deepEqual(log, ["start wave", "start wave", "halt"]);
  assert.deepEqual(seqs, [1, 2], "monotonic seq re-triggers repeated clips cleanly");
  const again = player.play({ pose: "wave", durationMs: 400 }, true);
  await settle();
  player.stop();
  await again;
  assert.equal(log.filter(entry => entry === "halt").length, 2, "stop after a held playback halts");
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
    async playBeat() { throw new Error("load failed"); },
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
