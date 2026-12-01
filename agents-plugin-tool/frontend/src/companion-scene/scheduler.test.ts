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
