import assert from "node:assert/strict";
import test from "node:test";
import { createScheduler } from "./scheduler.ts";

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
