import assert from "node:assert/strict";
import test from "node:test";
import { createQualityGovernor, GOVERNOR_HEALTHY_MS, GOVERNOR_SAMPLES } from "./governor.ts";
import type { PackQuality } from "./targets.ts";
import { planTargets } from "./targets.ts";
import { pack } from "./testing/engine-fixtures.ts";

test("pressure steps down once per window; healthy recovery waits ten seconds and checks the higher plan", () => {
  let quality: PackQuality = "balanced", fits = false;
  const changed: PackQuality[] = [];
  const governor = createQualityGovernor({ quality: () => quality,
    setQuality(level) { quality = level; changed.push(level); return null; }, fits: () => fits });
  for (let i = 0; i < GOVERNOR_SAMPLES; i++) governor.observe(40, 33, i * 40);
  assert.deepEqual(changed, ["low"]);
  const start = 1000;
  for (let t = start; t < start + GOVERNOR_HEALTHY_MS; t += 100) governor.observe(5, 33, t);
  assert.equal(quality, "low");
  governor.observe(5, 33, start + GOVERNOR_HEALTHY_MS);
  assert.equal(quality, "low", "non-fitting higher plan is never applied");
  fits = true; governor.observe(5, 33, start + GOVERNOR_HEALTHY_MS + 100);
  assert.equal(quality, "balanced");
  governor.observe(5, 33, start + GOVERNOR_HEALTHY_MS * 3);
  assert.equal(quality, "balanced", "a long scheduling pause is not healthy rendering");
});

test("an overBudget replan steps down and never refuses the running revision", () => {
  let quality: PackQuality = "high";
  const governor = createQualityGovernor({ quality: () => quality,
    setQuality(level) { quality = level; return null; }, fits: () => true });
  const plan = planTargets(pack({ targets: { fixed: { size: [4096, 4096] } } }).manifest,
    { width: 320, height: 180, quality, floatColorSupported: true, running: true });
  assert.equal(plan.overBudget, true); assert.equal(plan.refused, undefined);
  governor.plan(plan, 0); assert.equal(quality, "balanced");
  governor.plan(plan, 1); assert.equal(quality, "low");
});
