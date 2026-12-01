import assert from "node:assert/strict";
import { test } from "node:test";
import { createStudioEchoGuard } from "./sync.ts";
test("own PUT echo is consumed once, before or after ACK; old payload with newer revision is remote", () => {
  const guard = createStudioEchoGuard(), clip = { steps: [["at", 0]] };
  guard.begin("a", clip);
  assert.equal(guard.consume("a", clip, "r1"), true);
  guard.settle("a", clip, "r1");
  assert.equal(guard.consume("a", clip, "r2"), false);
  guard.begin("a", clip); guard.settle("a", clip, '"r3"');
  assert.equal(guard.consume("a", clip, "r4"), false);
  assert.equal(guard.consume("a", clip, "r3"), true);
  assert.equal(guard.consume("a", clip, "r3"), false);
  guard.begin("a", clip); guard.settle("a", clip);
  assert.equal(guard.consume("a", clip, "r5"), false);
  guard.begin("a", clip); guard.clear();
  assert.equal(guard.consume("a", clip, "r6"), false);
});
