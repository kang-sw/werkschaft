import assert from "node:assert/strict";
import { test } from "node:test";
import { projectLaneDecoration } from "./wave2-timeline.ts";
import type { LaneDiamond, LaneOpcode } from "./lanes.ts";

const diamond = (atS: number, durS = 0, opcodes: LaneOpcode[] = ["ik"]): LaneDiamond =>
  ({ lane: "ik", step: 1, atS, durS, opcodes, dynamic: false, locked: false });

test("lane decoration labels use schema opcodes and holds start after dur, ending at the next diamond or clip end", () => {
  assert.deepEqual(projectLaneDecoration(diamond(.35, .2), 1, 2),
    { label: "ik", hold: { start: .55, end: 1 } });
  assert.deepEqual(projectLaneDecoration(diamond(.35), undefined, 2),
    { label: "ik", hold: { start: .35, end: 2 } });
  assert.equal(projectLaneDecoration(diamond(1, 1.5), 1.5, 2).hold, null);
  assert.equal(projectLaneDecoration(diamond(1), 1, 2).hold, null);
  assert.equal(projectLaneDecoration(diamond(3), undefined, 2).hold, null);
  assert.equal(projectLaneDecoration(diamond(1), 4, 2).hold?.end, 2);
  for (const op of ["mark", "ik_off", "blend_off"] as const) {
    assert.equal(projectLaneDecoration(diamond(.35, 0, [op]), undefined, 2).hold, null);
  }
  assert.deepEqual(projectLaneDecoration(diamond(.35, .2, ["prop", "mark"]), 1, 2),
    { label: "prop / mark", hold: { start: .55, end: 1 } });
});
