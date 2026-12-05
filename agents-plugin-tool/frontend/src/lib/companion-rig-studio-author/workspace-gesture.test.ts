import { fixture } from "./workspace-fixture.test.ts";
import type { Element } from "./workspace-fixture.test.ts";
import assert from "node:assert/strict";
import { test } from "node:test";

test("a chip drag whose edit refreshes the workspace keeps its captured chip until pointerup ends the gesture", async () => {
  const f = await fixture();
  // Production routes refresh() -> S.renderInspector() back into the workspace Inspector.
  f.S.renderInspector = () => f.workspace.inspector();
  f.workspace.inspector();
  const root = f.S.ui.inspBody as unknown as Element;
  const chip = root.querySelector('.rsa-cue[data-op="at"] .rsa-chip')!;
  assert.ok(chip, "the keyframe time chip renders");
  const before = JSON.stringify(f.get().clip);
  const pointer = (clientX: number) => ({ button: 0, pointerId: 7, clientX, preventDefault() {} });
  chip.listeners.get("pointerdown")!(pointer(0));
  chip.listeners.get("pointermove")!(pointer(40));
  assert.notEqual(JSON.stringify(f.get().clip), before, "the time chip edit rebuilds the clip mid-drag");
  assert.ok(chip.inside(root), "the pointer-captured chip stays attached while the gesture is active");
  await assert.rejects(f.workspace.flush(), /active Studio edit/);
  chip.listeners.get("pointerup")!(pointer(40));
  await f.workspace.flush();
  assert.equal(chip.inside(root), false, "end() re-renders the deferred Inspector");
  assert.ok(root.querySelector(".rsa-inspector-tools"), "the rebuilt Inspector is mounted");
});
