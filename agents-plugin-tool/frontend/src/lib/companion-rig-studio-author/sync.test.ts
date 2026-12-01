import assert from "node:assert/strict";
import { test } from "node:test";
import { createStudioEchoGuard } from "./sync.ts";
test("own PUT echo is consumed once, before or after ACK; old payload with newer revision is remote", async () => {
  const guard = createStudioEchoGuard(), clip = { steps: [["at", 0]] };
  guard.begin("a", clip);
  const early = guard.consume("a", clip, "r1");
  guard.settle("a", clip, "r1");
  assert.equal(await early, true);
  assert.equal(await guard.consume("a", clip, "r2"), false);
  guard.begin("a", clip); guard.settle("a", clip, '"r3"');
  assert.equal(await guard.consume("a", clip, "r4"), false);
  assert.equal(await guard.consume("a", clip, "r3"), true);
  assert.equal(await guard.consume("a", clip, "r3"), false);
  guard.begin("a", clip); guard.settle("a", clip);
  assert.equal(await guard.consume("a", clip, "r5"), false);
  guard.begin("a", clip); guard.clear();
  assert.equal(await guard.consume("a", clip, "r6"), false);
});

test("a competing PUT before our failed ACK is remote even when its payload matches", async () => {
  const guard = createStudioEchoGuard(), clip = { steps: [["at", 0]] };
  guard.begin("a", clip);
  const remote = guard.consume("a", clip, "other-window");
  guard.settle("a", clip);
  assert.equal(await remote, false);
});
