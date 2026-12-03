import assert from "node:assert/strict";
import { test } from "node:test";
import { createStageDriver, openForStage } from "./sm-stage-driver.ts";
import type { StageSnapshot, StageSurface } from "./sm-stage-driver.ts";

const settle = () => new Promise<void>(resolve => setImmediate(resolve));

/** A Studio stand-in: opens resolve when the test lets them, every call is logged. */
function studio(owner: StageSnapshot) {
  const log: string[] = [];
  const opens: { key: string; done: () => void }[] = [];
  let selected = owner.key;
  let manualPick: (() => void) | null = null;
  let held = false;
  let busy = false;
  const state = { ...owner };
  const surface: StageSurface = {
    has: name => name.startsWith("std:") || name === "mine",
    open(key) {
      log.push("open " + key);
      return new Promise<void>(resolve => {
        const finish = () => { selected = key; state.playing = false; state.playTime = 0; resolve(); manualPick?.(); };
        opens.push({ key, done: finish });
        if (!held) finish();
      });
    },
    snapshot: () => ({ ...state, key: selected }),
    selectedKey: () => selected,
    seek(playTime, v2Total) { log.push(`seek ${playTime}/${v2Total}`); state.playTime = playTime; state.v2Total = v2Total; },
    play(on) { log.push("play " + on); state.playing = on; },
    busy: () => busy,
  };
  const driver = createStageDriver(surface, (_ms, fn) => { fn(); return () => undefined; });
  // The Studio reports every selection, the driver's own included.
  manualPick = () => { log.push(driver.manual(selected) ? "event manual" : "event own"); };
  return {
    log, opens, driver, surface,
    hold: (on: boolean) => { held = on; },
    setBusy: (on: boolean) => { busy = on; },
    pick(key: string) { selected = key; state.playing = false; log.push(driver.manual(key) ? "event manual" : "event own"); },
  };
}

const OWNER: StageSnapshot = { key: "mine", playTime: 1.5, v2Total: 3, playing: true };

test("start plays from the top, and halt restores the owner's clip, playhead, and play state", async () => {
  const s = studio(OWNER);
  await s.driver.deps.start("std:motion/wave");
  assert.deepEqual(s.log, ["open std:motion/wave", "event own", "seek 0/0", "play true"]);
  s.log.length = 0;
  s.driver.deps.halt();
  await settle();
  assert.deepEqual(s.log, ["open mine", "event own", "seek 1.5/3", "play true"]);
});

test("a second start keeps the first snapshot, so the owner's state is what comes back", async () => {
  const s = studio(OWNER);
  await s.driver.deps.start("std:motion/wave");
  await s.driver.deps.start("std:motion/nod");
  s.log.length = 0;
  s.driver.deps.halt();
  await settle();
  assert.equal(s.log[0], "open mine");
  assert.equal(s.log.at(-2), "seek 1.5/3");
});

test("a clip that finishes loading after a halt never plays, and the restore runs after it", async () => {
  const s = studio(OWNER);
  s.hold(true);
  const started = s.driver.deps.start("std:motion/wave");
  await settle();
  s.driver.deps.halt();
  s.hold(false);
  s.opens[0]!.done();
  await started;
  await settle();
  assert.ok(!s.log.includes("play true") || s.log.lastIndexOf("play true") > s.log.indexOf("open mine"), "nothing played before the restore");
  assert.deepEqual(s.log.filter(entry => entry.startsWith("open ")), ["open std:motion/wave", "open mine"], "the restore queues behind the late load");
  assert.deepEqual(s.log.slice(-2), ["seek 1.5/3", "play true"]);
  assert.equal(s.log.filter(entry => entry === "seek 0/0").length, 0, "the cancelled start never seeked");
});

test("the owner picking a clip stands: no restore, and a start queued behind it never plays", async () => {
  const s = studio(OWNER);
  await s.driver.deps.start("std:motion/wave");
  s.log.length = 0;
  s.pick("other");
  s.driver.deps.halt();
  await settle();
  assert.deepEqual(s.log, ["event manual"], "the restore is skipped");

  const late = studio(OWNER);
  const queued = late.driver.deps.start("std:motion/wave");
  late.pick("other");
  await queued;
  assert.ok(!late.log.includes("play true"), "a start that lost the stage never plays");
});

test("an owner pick that arrives while the driver's own load is in flight is still manual", async () => {
  const s = studio(OWNER);
  s.hold(true);
  const started = s.driver.deps.start("std:motion/wave");
  await settle();
  s.pick("other");
  assert.equal(s.log.at(-1), "event manual", "a different key is the owner's, not the driver's");
  s.opens[0]!.done();
  await started;
  assert.ok(!s.log.includes("play true"), "the pick killed the start");
  s.log.length = 0;
  s.driver.deps.halt();
  await settle();
  assert.deepEqual(s.log, [], "and nothing is restored over it");
});

test("a manual pick before a queued restore runs is never overwritten by it", async () => {
  const s = studio(OWNER);
  s.hold(true);
  const started = s.driver.deps.start("std:motion/wave");
  await settle();
  s.driver.deps.halt();
  s.pick("other");
  s.hold(false);
  s.opens[0]!.done();
  await started;
  await settle();
  assert.deepEqual(s.log.filter(entry => entry.startsWith("open ")), ["open std:motion/wave"], "no restore open");
  assert.ok(!s.log.some(entry => entry.startsWith("seek")), "no transport change over the pick");
});

test("a manual pick while the restore's own load is in flight stands", async () => {
  const s = studio(OWNER);
  await s.driver.deps.start("std:motion/wave");
  s.log.length = 0;
  s.hold(true);
  s.driver.deps.halt();
  await settle();
  assert.deepEqual(s.log, ["open mine"]);
  s.pick("other");
  s.opens.at(-1)!.done();
  await settle();
  assert.ok(!s.log.some(entry => entry.startsWith("seek") || entry.startsWith("play")), "the old restore does not seek or play");
});

test("two halts in a row still restore the owner once", async () => {
  const s = studio(OWNER);
  await s.driver.deps.start("std:motion/wave");
  s.log.length = 0;
  s.driver.deps.halt();
  s.driver.deps.halt();
  await settle();
  assert.deepEqual(s.log, ["open mine", "event own", "seek 1.5/3", "play true"]);
});

test("restoring a dirty legacy v1 clip or a file-less builtin sentinel selects it in place, never as a std preview", async () => {
  const items = new Set(["legacy_v1", "idle", "v2clip"]);
  const calls: string[] = [];
  const open = openForStage(key => items.has(key), async key => { calls.push("select " + key); }, async ref => { calls.push("preview " + ref); });
  await open("legacy_v1");
  await open("idle");
  await open("v2clip");
  await open("std:motion/wave");
  assert.deepEqual(calls, ["select legacy_v1", "select idle", "select v2clip", "preview std:motion/wave"]);
});

test("the restore is dropped when a drag began before it ran", async () => {
  const s = studio(OWNER);
  await s.driver.deps.start("std:motion/wave");
  s.log.length = 0;
  s.setBusy(true);
  s.driver.deps.halt();
  await settle();
  assert.deepEqual(s.log, [], "no clip switch under the owner's pointer");
});

test("while the owner is mid-drag the stage is not ours: nothing resolves or starts", async () => {
  const s = studio(OWNER);
  s.setBusy(true);
  assert.equal(s.driver.deps.resolve(["std:motion/wave"]), null);
  await s.driver.deps.start("std:motion/wave");
  assert.deepEqual(s.log, []);
  s.setBusy(false);
  assert.equal(s.driver.deps.resolve(["nope", "mine", "std:x"]), "mine", "the first playable name wins");
});

test("halt without a start restores nothing", async () => {
  const s = studio(OWNER);
  s.driver.deps.halt();
  await settle();
  assert.deepEqual(s.log, []);
});
