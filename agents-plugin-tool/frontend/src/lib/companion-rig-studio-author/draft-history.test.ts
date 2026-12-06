import assert from "node:assert/strict";
import { test } from "node:test";
import { createDraftHistory } from "./draft-history.ts";

interface MockDoc {
  value: number;
  nested?: { b: number; a: number };
}

test("draft-history records ungrouped edits, clones snapshots, and clears redo on new edit", () => {
  const history = createDraftHistory<MockDoc>();
  assert.equal(history.canUndo(), false);
  assert.equal(history.canRedo(), false);

  const first: MockDoc = { value: 1 };
  assert.equal(history.record(null, first), true);
  first.value = 999; // Mutating caller object must not mutate stored snapshot.

  const second: MockDoc = { value: 2 };
  assert.equal(history.record({ value: 1 }, second), true);
  assert.deepEqual(history.getDebugState(), { undoCount: 2, redoCount: 0, grouping: false, groupDepth: 0 });

  const undo1 = history.undo();
  assert.equal(undo1.applied, true);
  assert.deepEqual(undo1.state, { value: 1 });
  assert.equal(history.canUndo(), true);
  assert.equal(history.canRedo(), true);

  // Key-order differences only must not push a no-op entry or discard redo.
  assert.equal(history.record({ value: 1, nested: { a: 1, b: 2 } }, { nested: { b: 2, a: 1 }, value: 1 }), false);
  assert.equal(history.canRedo(), true);

  // Recording a real edit after undo clears redo.
  assert.equal(history.record({ value: 1 }, { value: 3 }), true);
  assert.equal(history.canRedo(), false);
  assert.equal(history.getDebugState().undoCount, 2);

  const undoA = history.undo();
  const undoB = history.undo();
  assert.equal(undoA.applied && undoA.state?.value, 1);
  assert.equal(undoB.applied && undoB.state, null);
  assert.equal(history.canUndo(), false);
  assert.deepEqual(history.undo(), { applied: false });

  const redoA = history.redo();
  assert.equal(redoA.applied && redoA.state?.value, 1);
  const redoB = history.redo();
  assert.equal(redoB.applied && redoB.state?.value, 3);
  assert.deepEqual(history.redo(), { applied: false });
});

test("draft-history coalesces begin/end drag or Inspector tweak bursts into a single entry", () => {
  const history = createDraftHistory<MockDoc>();
  history.record(null, { value: 10 });

  history.begin({ value: 10 });
  assert.equal(history.isActive(), true);
  assert.equal(history.canUndo(), false, "undo must pause while a gesture group is open");
  assert.equal(history.canRedo(), false);
  assert.equal(history.record({ value: 10 }, { value: 15 }), false, "ungrouped record is suppressed inside group");
  // Nested begin/end shares outer baseline.
  history.begin({ value: 15 });
  assert.equal(history.end({ value: 20 }), false, "inner end must not flush outer group");
  assert.equal(history.isActive(), true);

  assert.equal(history.end({ value: 25 }), true);
  assert.equal(history.isActive(), false);
  assert.deepEqual(history.getDebugState(), { undoCount: 2, redoCount: 0, grouping: false, groupDepth: 0 });

  const undone = history.undo();
  assert.equal(undone.applied && undone.state?.value, 10);
  const redone = history.redo();
  assert.equal(redone.applied && redone.state?.value, 25);
});

test("draft-history skips no-op begin/end groups and preserves redo when canceled back to start", () => {
  const history = createDraftHistory<MockDoc>();
  history.record(null, { value: 1 });
  history.record({ value: 1 }, { value: 2 });
  assert.deepEqual(history.peekUndo(), { applied: true, state: { value: 1 } });
  history.undo();
  assert.deepEqual(history.peekRedo(), { applied: true, state: { value: 2 } });
  assert.equal(history.canRedo(), true);

  history.begin({ value: 1 });
  assert.equal(history.end({ value: 1 }), false);
  assert.equal(history.canRedo(), true);
  assert.equal(history.getDebugState().undoCount, 1);

  history.clear();
  assert.deepEqual(history.getDebugState(), { undoCount: 0, redoCount: 0, grouping: false, groupDepth: 0 });
  assert.equal(history.canUndo(), false);
  assert.equal(history.canRedo(), false);
});

test("draft-history enforces maxEntries bound cleanly", () => {
  const history = createDraftHistory<MockDoc>({ maxEntries: 3 });
  for (let i = 1; i <= 5; i++) history.record(i === 1 ? null : { value: i - 1 }, { value: i });
  assert.equal(history.getDebugState().undoCount, 3);
  const states: (number | null)[] = [];
  while (history.canUndo()) {
    const step = history.undo();
    if (step.applied) states.push(step.state?.value ?? null);
  }
  assert.deepEqual(states, [4, 3, 2]);
});
