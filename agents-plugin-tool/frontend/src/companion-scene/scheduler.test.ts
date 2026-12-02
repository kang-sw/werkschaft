import assert from "node:assert/strict";
import test from "node:test";
import { createScheduler } from "./scheduler.ts";

import { dueSlot } from "../companion-stage/cadence.ts";
import { fakeClock } from "./test-support.ts";

test("scheduler paces 30 active / 6 idle, removes hidden work, and draws one reduced-motion frame", () => {
  const clock=fakeClock(); let idle=false, draws=0;
  const scheduler=createScheduler(clock,() => draws++,() => idle);
  scheduler.refresh(true,false);
  assert.equal(draws,1); clock.advance(1000);
  assert.ok(draws >= 29 && draws <= 31);
  idle=true; scheduler.stop(); scheduler.refresh(true,false);
  const before=draws; clock.advance(1000);
  assert.ok(draws-before >= 5 && draws-before <= 6); assert.equal(scheduler.fps,6);
  scheduler.refresh(false,false); assert.equal(clock.pending,0); assert.equal(scheduler.fps,0);
  const hidden=draws; clock.advance(10000); assert.equal(draws,hidden);
  scheduler.refresh(true,true); assert.equal(draws,hidden+1); assert.equal(clock.pending,0);
  clock.advance(60000); assert.equal(draws,hidden+1);
  scheduler.refresh(true,true,true); assert.equal(draws,hidden+2);
  scheduler.stop(); assert.equal(clock.pending,0);
});

test("poke coalesces a scroll burst into one draw per frame, caps the rate, and ramps an idle timer back up", () => {
  const clock=fakeClock(); let idle=true, draws=0;
  const scheduler=createScheduler(clock,() => draws++,() => idle);
  scheduler.poke(false); assert.equal(draws,1,"a stopped scheduler starts with one draw");
  clock.advance(20);
  const base=draws;
  for (let i=0;i<500;i++) scheduler.poke(false);
  assert.equal(draws,base,"no synchronous draw");
  idle=false; clock.advance(1); assert.equal(draws,base+1,"one draw for the whole burst, past the idle wait");
  // A 1ms-frame clock (1000Hz) is still capped by the minimum draw spacing.
  const before=draws;
  for (let ms=0;ms<100;ms++) { scheduler.poke(false); clock.advance(1); }
  assert.ok(draws-before<=100/14+4+3,"capped near 70/s, got "+(draws-before)+" in 100ms (incl. 30fps ticks)");
  scheduler.stop(); assert.equal(clock.pending,0);
  const reduced=createScheduler(clock,() => draws++,() => false);
  reduced.refresh(true,true); const r=draws;
  for (let i=0;i<50;i++) reduced.poke(true);
  clock.advance(20); assert.equal(draws,r+1); assert.equal(clock.pending,0);
});

test("a poke inside the 14ms spacing window lands exactly one trailing draw after it", () => {
  const clock=fakeClock(); let draws=0;
  const scheduler=createScheduler(clock,() => draws++,() => false);
  scheduler.poke(false); assert.equal(draws,1);
  clock.advance(5); scheduler.poke(false); assert.equal(draws,1,"too soon: nothing synchronous");
  scheduler.poke(false);
  clock.advance(7); assert.equal(draws,1,"still inside the spacing window");
  clock.advance(13); assert.equal(draws,2,"exactly one trailing draw once the window passed");
  scheduler.stop(); assert.equal(clock.pending,0);
});

test("scheduler shares the guarded slot math: bad intervals, non-finite and backward timestamps never draw", () => {
  for (const interval of [0, -1, NaN, Infinity]) assert.equal(dueSlot(0, 100, interval), null, String(interval));
  let draws = 0;
  const captured: { tick?: (time: number) => void } = {};
  const scheduler = createScheduler({
    now: () => 0,
    request(cb) { captured.tick = cb; return 1; },
    cancel() {},
    timeout(cb) { cb(); return 2; },
    clear() {},
  }, () => draws++, () => false);
  scheduler.refresh(true, false);
  assert.equal(draws, 1);
  const tick = captured.tick;
  assert.ok(tick, "tick captured");
  for (const bad of [NaN, Infinity, -Infinity, -50, 0]) { tick(bad); assert.equal(draws, 1, String(bad)); }
  tick(34); assert.equal(draws, 2, "a valid later timestamp still draws");
  scheduler.stop();
});

test("rounded 60Hz animation timestamps retain the active and idle cadence without catch-up bursts", () => {
  let now = 0, id = 0, draws = 0, idle = false;
  const tasks = new Map<number, { at: number; run: () => void }>();
  const enqueue = (at: number, run: () => void) => {
    const key = ++id; tasks.set(key, { at, run }); return key;
  };
  const scheduler = createScheduler({
    now: () => now,
    request: callback => enqueue((Math.floor(now / (1000 / 60) + 1e-7) + 1) * (1000 / 60),
      () => callback(Math.round(now * 10) / 10)),
    cancel: key => { tasks.delete(key); },
    timeout: (callback, delay) => enqueue(now + delay, callback),
    clear: key => { tasks.delete(key); },
  }, () => draws++, () => idle);
  function advance(milliseconds: number) {
    const end = now + milliseconds;
    for (;;) {
      const next = [...tasks].sort((a, b) => a[1].at - b[1].at)[0];
      if (!next || next[1].at > end) break;
      tasks.delete(next[0]); now = next[1].at; next[1].run();
    }
    now = end;
  }
  scheduler.refresh(true, false);
  advance(10000);
  assert.ok(draws >= 299 && draws <= 301, String(draws));
  idle = true; scheduler.stop(); scheduler.refresh(true, false);
  const before = draws;
  advance(10000);
  assert.ok(draws - before >= 59 && draws - before <= 60, String(draws - before));
  // A long stalled callback consumes missed slots without rendering a burst.
  const pending = [...tasks][0]!;
  tasks.delete(pending[0]); now += 5000; pending[1].run();
  const resumed = draws;
  advance(1);
  assert.equal(draws, resumed);
  scheduler.stop(); assert.equal(tasks.size, 0);
});
